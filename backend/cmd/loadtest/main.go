// Command loadtest connects many clients to a running server and reports how
// evenly telemetry reaches them. It can also add clients that never read, to
// measure how long the server puts up with them.
//
//	go run ./cmd/loadtest -n 50 -d 60s -pid $(pgrep -f bin/server)
//	go run ./cmd/loadtest -n 5 -stuck 3 -rcvbuf 4096 -d 10m
//	go run ./cmd/loadtest -tls -addr geofence-monitor.onrender.com -n 20 -d 60s
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/coder/websocket"
)

func main() {
	addr := flag.String("addr", "localhost:8080", "server address")
	n := flag.Int("n", 50, "clients that read normally")
	stuck := flag.Int("stuck", 0, "clients that never read")
	rcvbuf := flag.Int("rcvbuf", 0, "receive buffer of the stuck clients in bytes; 0 keeps the system's default")
	d := flag.Duration("d", time.Minute, "how long to measure")
	pid := flag.Int("pid", 0, "process ID of the server, to report its CPU and memory")
	secure := flag.Bool("tls", false, "use wss:// and https:// (a deployed server)")
	flag.Parse()
	if *secure {
		wsScheme, httpScheme = "wss://", "https://"
	}
	if err := run(*addr, *n, *stuck, *rcvbuf, *pid, *d); err != nil {
		fmt.Fprintln(os.Stderr, "loadtest:", err)
		os.Exit(1)
	}
}

// Schemes for the WebSocket and for /healthz. -tls changes both.
var wsScheme, httpScheme = "ws://", "http://"

func run(addr string, n, stuck, rcvbuf, pid int, d time.Duration) error {
	before, err := health(addr)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// All clients connect first, a few at a time, and the measurement starts after
	// that. Otherwise the cost of connecting would be mixed up with it.
	clients := make([]*client, n)
	var group sync.WaitGroup
	gate := make(chan struct{}, 50)
	for i := range clients {
		clients[i] = &client{}
		gate <- struct{}{}
		group.Go(func() {
			defer func() { <-gate }()
			clients[i].connect(ctx, addr)
		})
	}
	group.Wait()

	connected := 0
	for _, c := range clients {
		if c.conn != nil {
			connected++
		}
	}
	fmt.Printf("%d of %d clients connected\n", connected, n)

	var readers sync.WaitGroup
	measureFrom := time.Now().Add(time.Second)
	for _, c := range clients {
		if c.conn != nil {
			readers.Go(func() { c.read(ctx, measureFrom) })
			readers.Go(func() { c.ping(ctx) })
		}
	}
	for i := range stuck {
		if err := connectStuck(ctx, addr, rcvbuf); err != nil {
			return fmt.Errorf("stuck client %d: %w", i, err)
		}
	}
	stuckSince := time.Now()

	cpu0, rss0, _ := usage(pid)
	start, peak, left := time.Now(), rss0, connected+stuck
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for time.Since(start) < d {
		<-tick.C
		if h, err := health(addr); err == nil && stuck > 0 && h.Clients < left {
			fmt.Printf("%7.2f s: server has %d clients, was %d\n", time.Since(stuckSince).Seconds(), h.Clients, left)
			if left = h.Clients; left <= connected {
				break
			}
		}
		if _, rss, ok := usage(pid); ok {
			peak = max(peak, rss)
		}
	}
	elapsed := time.Since(start)
	cpu1, rss1, haveUsage := usage(pid)
	after, err := health(addr)
	if err != nil {
		return err
	}
	cancel()
	readers.Wait()

	report(clients, elapsed)
	fmt.Printf("server counted  %d telemetry messages replaced before they were sent\n", after.Dropped-before.Dropped)
	if haveUsage {
		fmt.Printf("server CPU      %.1f%% of one core\n", 100*(cpu1-cpu0).Seconds()/elapsed.Seconds())
		fmt.Printf("server memory   %.1f MB at the start, %.1f MB at the end, %.1f MB at most\n", rss0, rss1, peak)
	}
	return nil
}

// client is one normal client and what it saw.
type client struct {
	conn *websocket.Conn
	gaps []time.Duration // between telemetry messages
	lost uint64          // telemetry numbers that never came
	err  error           // why reading stopped early
}

func (c *client) connect(ctx context.Context, addr string) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	c.conn, _, c.err = websocket.Dial(ctx, wsScheme+addr+"/ws", nil)
}

func (c *client) read(ctx context.Context, from time.Time) {
	var last time.Time
	var lastSeq uint64
	for {
		_, data, err := c.conn.Read(ctx)
		now := time.Now() // before parsing, which is our own cost and not the server's
		if err != nil {
			if ctx.Err() == nil {
				c.err = err
			}
			return
		}
		var msg struct {
			Type string `json:"type"`
			Seq  uint64 `json:"seq_tel"`
		}
		if err := json.Unmarshal(data, &msg); err != nil {
			c.err = err
			return
		}
		if msg.Type != "telemetry" || now.Before(from) {
			continue
		}
		if lastSeq != 0 {
			c.gaps = append(c.gaps, now.Sub(last))
			c.lost += msg.Seq - lastSeq - 1
		}
		last, lastSeq = now, msg.Seq
	}
}

// ping does what the app does: one message every 5 s.
func (c *client) ping(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if c.conn.Write(ctx, websocket.MessageText, []byte(`{"v":1,"type":"ping","client_time":1}`)) != nil {
				return
			}
		}
	}
}

// connectStuck opens a connection on which nothing is ever read.
func connectStuck(ctx context.Context, addr string, rcvbuf int) error {
	dialer := &net.Dialer{}
	if rcvbuf > 0 {
		// Before connecting, because the size of the window is settled then.
		dialer.Control = func(_, _ string, raw syscall.RawConn) error {
			var err error
			if err2 := raw.Control(func(fd uintptr) {
				err = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, rcvbuf)
			}); err2 != nil {
				return err2
			}
			return err
		}
	}
	_, _, err := websocket.Dial(ctx, wsScheme+addr+"/ws", &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: &http.Transport{DialContext: dialer.DialContext}},
	})
	return err
}

func report(clients []*client, elapsed time.Duration) {
	var gaps []time.Duration
	var lost uint64
	failed := map[string]int{}
	for _, c := range clients {
		gaps = append(gaps, c.gaps...)
		lost += c.lost
		if c.err != nil {
			failed[c.err.Error()]++
		}
	}
	for reason, count := range failed {
		fmt.Printf("%d clients failed: %s\n", count, reason)
	}
	if len(gaps) == 0 {
		fmt.Println("no telemetry measured")
		return
	}
	slices.Sort(gaps)
	at := func(p float64) float64 { return float64(gaps[int(p*float64(len(gaps)-1))].Microseconds()) / 1000 }
	fmt.Printf("telemetry       %d intervals in %.1f s, %d messages never arrived\n", len(gaps), elapsed.Seconds(), lost)
	fmt.Printf("time between    p1 %.1f  p50 %.1f  p99 %.1f  p99.9 %.1f  max %.1f ms\n", at(.01), at(.5), at(.99), at(.999), at(1))
}

type healthz struct {
	Clients int    `json:"clients"`
	Dropped uint64 `json:"dropped_telemetry"`
}

func health(addr string) (healthz, error) {
	var h healthz
	resp, err := http.Get(httpScheme + addr + "/healthz")
	if err != nil {
		return h, err
	}
	defer resp.Body.Close()
	return h, json.NewDecoder(resp.Body).Decode(&h)
}

// usage asks ps for the CPU time used so far and the resident memory in MB.
func usage(pid int) (cpu time.Duration, rssMB float64, ok bool) {
	if pid == 0 {
		return 0, 0, false
	}
	out, err := exec.Command("ps", "-o", "time=,rss=", "-p", strconv.Itoa(pid)).Output()
	fields := strings.Fields(string(out))
	if err != nil || len(fields) != 2 {
		return 0, 0, false
	}
	// The time is [[days-]hours:]minutes:seconds.
	var seconds float64
	for part := range strings.FieldsFuncSeq(fields[0], func(r rune) bool { return r == ':' || r == '-' }) {
		v, err := strconv.ParseFloat(part, 64)
		if err != nil {
			return 0, 0, false
		}
		seconds = seconds*60 + v
	}
	kb, err := strconv.ParseFloat(fields[1], 64)
	return time.Duration(seconds * float64(time.Second)), kb / 1024, err == nil
}
