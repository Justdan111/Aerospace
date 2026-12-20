package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"geofencemonitor/backend/internal/engine"
	"geofencemonitor/backend/internal/fence"
	"geofencemonitor/backend/internal/hub"
	"geofencemonitor/backend/internal/telemetry"
	"geofencemonitor/backend/internal/testnet"

	"github.com/coder/websocket"
)

// rig is a running server plus the channel that feeds it telemetry.
type rig struct {
	api    *Server
	hub    *hub.Hub
	http   *httptest.Server
	frames chan telemetry.Frame

	bootMs atomic.Uint32 // of the last frame made by frame
}

// frame is the golden frame with the next time stamp.
func (r *rig) frame() telemetry.Frame {
	f := goldenFrame()
	f.TBootMs = r.bootMs.Add(200)
	return f
}

// network is the transport a rig runs on.
type network int

const (
	tcp    network = iota // real sockets on localhost, real time
	memory                // httptest's in-memory network; works in synctest, writes never block
	pipe                  // net.Pipe: no buffer at all, so a write blocks until the client reads
)

func newRig(t *testing.T, maxClients int, nw network, origins ...string) *rig {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	h := hub.New(maxClients)
	fc, err := fence.Demo()
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(Config{
		Hub: h, Log: slog.New(slog.DiscardHandler), InstanceID: "TESTINSTANCE",
		TickHz: 5, DroneID: "sim-1", OriginPatterns: origins, Fence: fc.Config(),
	})
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{api: s, hub: h, frames: make(chan telemetry.Frame)}
	switch nw {
	case tcp:
		r.http = httptest.NewServer(s.Handler())
	case memory:
		r.http = httptest.NewTestServer(t, s.Handler())
		r.http.Client() // the in-memory server only sets its URL on the first call
	case pipe:
		ln := testnet.Listen()
		r.http = httptest.NewUnstartedServer(s.Handler())
		r.http.Listener.Close()
		r.http.Listener = ln
		r.http.Start()
		r.http.Client().Transport.(*http.Transport).DialContext = ln.DialContext
	}
	go h.Run(ctx)
	go s.Heartbeats(ctx)
	go engine.New(fc, s, nil).Run(ctx, r.frames)
	t.Cleanup(func() {
		s.BeginShutdown()
		r.http.Close()
		waitCtx, done := context.WithTimeout(context.Background(), 20*time.Second)
		defer done()
		if err := s.Wait(waitCtx); err != nil {
			t.Errorf("Wait: %v", err)
		}
		cancel()
	})
	return r
}

// feed sends a frame every 200 ms until ctx ends, like the simulator.
func (r *rig) feed(ctx context.Context) {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		select {
		case <-ctx.Done():
			return
		case r.frames <- r.frame():
		}
	}
}

func (r *rig) tryDial(ctx context.Context, header http.Header) (*websocket.Conn, *http.Response, error) {
	url := "ws" + strings.TrimPrefix(r.http.URL, "http") + "/ws"
	return websocket.Dial(ctx, url, &websocket.DialOptions{HTTPClient: r.http.Client(), HTTPHeader: header})
}

func (r *rig) dial(t *testing.T) *websocket.Conn {
	t.Helper()
	c, _, err := r.tryDial(t.Context(), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { c.CloseNow() })
	return c
}

func next(t *testing.T, c *websocket.Conn) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	_, data, err := c.Read(ctx)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("server sent invalid JSON %q: %v", data, err)
	}
	return m
}

// nextOf skips messages until one of the given type arrives.
func nextOf(t *testing.T, c *websocket.Conn, typ string) map[string]any {
	t.Helper()
	for range 100 {
		if m := next(t, c); m["type"] == typ {
			return m
		}
	}
	t.Fatalf("no %q in 100 messages", typ)
	return nil
}

func send(t *testing.T, c *websocket.Conn, msg string) {
	t.Helper()
	if err := c.Write(t.Context(), websocket.MessageText, []byte(msg)); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func TestStreamCadence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 10, memory)
		c := r.dial(t)

		hello := next(t, c)
		if hello["type"] != "hello" || hello["state"] != "UNKNOWN" || hello["instance_id"] != "TESTINSTANCE" {
			t.Fatalf("first message = %v, want hello", hello)
		}

		go r.feed(t.Context())
		start := time.Now()
		telemetryCount, heartbeats := 0, 0
		for telemetryCount < 50 {
			switch m := next(t, c); m["type"] {
			case "telemetry":
				telemetryCount++
				// goldenFrame is outside the fence; leaving UNKNOWN takes 3 ticks.
				if want := map[bool]string{true: "UNKNOWN", false: "BREACH"}[telemetryCount < 3]; m["state"] != want {
					t.Fatalf("frame %d: state = %v, want %v", telemetryCount, m["state"], want)
				}
				if m["seq_tel"] != float64(telemetryCount) {
					t.Fatalf("seq_tel = %v, want %d", m["seq_tel"], telemetryCount)
				}
			case "heartbeat":
				heartbeats++
			case "alert":
			default:
				t.Fatalf("unexpected message %v", m)
			}
		}
		if got := time.Since(start); got != 10*time.Second {
			t.Errorf("50 telemetry messages took %v, want exactly 10s (5 Hz)", got)
		}
		// The 10th heartbeat and the 50th frame fall on the same instant.
		if heartbeats != 9 && heartbeats != 10 {
			t.Errorf("%d heartbeats in 10s, want 9 or 10 (1 Hz)", heartbeats)
		}
	})
}

// With no telemetry at all the heartbeat must still flow: "the server is alive"
// and "the drone is talking" are different facts.
func TestHeartbeatContinuesWithoutTelemetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 10, memory)
		c := r.dial(t)
		next(t, c) // hello
		start := time.Now()
		for range 5 {
			if m := next(t, c); m["type"] != "heartbeat" {
				t.Fatalf("got %v, want heartbeat", m)
			}
		}
		if got := time.Since(start); got != 5*time.Second {
			t.Errorf("5 heartbeats took %v, want 5s", got)
		}
	})
}

func TestPingIsAnsweredWithPong(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 10, memory)
		c := r.dial(t)
		send(t, c, string(readGolden(t, "ping.json")))
		pong := nextOf(t, c, "pong")
		if pong["client_time"] != float64(1797692645123) {
			t.Errorf("client_time = %v, want it echoed unchanged", pong["client_time"])
		}
		if _, err := time.Parse(time.RFC3339Nano, pong["server_time"].(string)); err != nil {
			t.Errorf("server_time: %v", err)
		}
	})
}

// SPEC §6: tell the client, and keep the connection.
func TestBadInputGetsAnErrorAndTheConnectionSurvives(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 10, memory)
		c := r.dial(t)
		next(t, c) // hello
		for _, tt := range []struct{ msg, code string }{
			{"not json", "bad_message"},
			{"", "bad_message"},
			{"[]", "bad_message"},
			{`{"v":1,"type":"resume","last_alert_seq":-1}`, "bad_message"},
			{`{"v":1,"type":"resume","last_alert_seq":"3"}`, "bad_message"},
			{"null", "unsupported"},
			{`{"v":1,"type":"nope"}`, "unsupported"},
			{`{"v":2,"type":"ping","client_time":1}`, "unsupported"},
		} {
			send(t, c, tt.msg)
			if m := nextOf(t, c, "error"); m["code"] != tt.code {
				t.Errorf("%q: code = %v, want %v", tt.msg, m["code"], tt.code)
			}
		}
		if err := c.Write(t.Context(), websocket.MessageBinary, []byte(`{"v":1,"type":"ping","client_time":2}`)); err != nil {
			t.Fatal(err)
		}
		if m := nextOf(t, c, "error"); m["code"] != "unsupported" {
			t.Errorf("binary message: %v", m)
		}
		send(t, c, `{"v":1,"type":"ping","client_time":3}`)
		if pong := nextOf(t, c, "pong"); pong["client_time"] != float64(3) {
			t.Errorf("pong echoes %v, want 3", pong["client_time"])
		}
	})
}

func TestReadLimitIsFourKilobytes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 10, memory)
		c := r.dial(t)
		send(t, c, strings.Repeat("x", 4096))
		send(t, c, `{"v":1,"type":"ping","client_time":1}`)
		nextOf(t, c, "pong") // exactly 4 KB is allowed

		send(t, c, strings.Repeat("x", 4097))
		for {
			if _, _, err := c.Read(t.Context()); err != nil {
				if got := websocket.CloseStatus(err); got != websocket.StatusMessageTooBig {
					t.Errorf("close status = %v (%v), want 1009", got, err)
				}
				return
			}
		}
	})
}

// A client that never reads must be dropped after the 5 s write timeout, and
// must not cost the healthy client a single frame.
func TestStuckClientIsDroppedAndOthersAreUnaffected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 10, pipe)
		healthy := r.dial(t)
		next(t, healthy) // hello
		r.dial(t)        // the stuck one: never reads, not even its hello
		synctest.Wait()
		if r.hub.Count() != 2 {
			t.Fatalf("Count = %d, want 2", r.hub.Count())
		}

		go r.feed(t.Context())
		for want := 1; want <= 100; want++ { // 20 simulated seconds
			if m := nextOf(t, healthy, "telemetry"); m["seq_tel"] != float64(want) {
				t.Fatalf("healthy client got seq_tel %v, want %d", m["seq_tel"], want)
			}
		}
		synctest.Wait()
		if r.hub.Count() != 1 {
			t.Errorf("Count = %d after 20s, want 1: the stuck client was not dropped", r.hub.Count())
		}
	})
}

// The reader hands pongs to the writer. If the writer gives up on a client while
// the reader is waiting to hand one over, the reader must give up too, or its
// goroutine and the client's place in the hub are lost for ever.
func TestStuckClientThatPingedIsFullyReleased(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 10, pipe)
		c := r.dial(t) // never reads, so the server's writer is stuck on hello
		send(t, c, `{"v":1,"type":"ping","client_time":1}`)
		synctest.Sleep(writeTimeout + time.Second)
		if r.hub.Count() != 0 {
			t.Errorf("Count = %d after the write timeout, want 0: the handler is stuck", r.hub.Count())
		}
	})
}

func TestShutdownClosesClientsWith1001(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 10, memory)
		clients := []*websocket.Conn{r.dial(t), r.dial(t), r.dial(t)}
		for _, c := range clients {
			next(t, c)
		}
		r.api.BeginShutdown()
		r.api.BeginShutdown() // twice is harmless
		for i, c := range clients {
			_, _, err := c.Read(t.Context())
			if got := websocket.CloseStatus(err); got != websocket.StatusGoingAway {
				t.Errorf("client %d: close status %v (%v), want 1001", i, got, err)
			}
		}
		if err := r.api.Wait(t.Context()); err != nil {
			t.Errorf("Wait: %v", err)
		}
		if _, resp, err := r.tryDial(t.Context(), nil); err == nil || resp == nil || resp.StatusCode != http.StatusServiceUnavailable {
			t.Errorf("dial during shutdown: resp %v err %v, want 503", resp, err)
		}
	})
}

func TestWaitGivesUpWhenItsContextEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 10, memory)
		next(t, r.dial(t)) // connected, and nobody asked it to leave
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := r.api.Wait(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Wait = %v, want DeadlineExceeded", err)
		}
	})
}

func TestHealthzAndClientLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 2, memory)
		for range 2 {
			c := r.dial(t)
			next(t, c)
			go func() { // keep reading, or the server lets it go
				for {
					if _, _, err := c.Read(t.Context()); err != nil {
						return
					}
				}
			}()
		}
		synctest.Sleep(90 * time.Second)

		if _, resp, err := r.tryDial(t.Context(), nil); err == nil || resp == nil || resp.StatusCode != http.StatusServiceUnavailable {
			t.Errorf("third client: resp %v err %v, want 503", resp, err)
		}

		resp, err := r.http.Client().Get(r.http.URL + "/healthz")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var got map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 200 || got["status"] != "ok" || got["instance_id"] != "TESTINSTANCE" ||
			got["uptime_s"] != float64(90) || got["clients"] != float64(2) {
			t.Errorf("healthz = %d %v", resp.StatusCode, got)
		}
	})
}

func TestOnlyGetIsAllowed(t *testing.T) {
	r := newRig(t, 1, tcp)
	resp, err := r.http.Client().Post(r.http.URL+"/healthz", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST /healthz = %d, want 405", resp.StatusCode)
	}
}

func TestOriginCheck(t *testing.T) {
	r := newRig(t, 10, tcp, "monitor.example")
	tests := []struct {
		origin string
		ok     bool
	}{
		{"", true}, // native apps and command-line clients
		{"https://monitor.example", true},
		{"https://evil.example", false},
	}
	for _, tt := range tests {
		header := http.Header{}
		if tt.origin != "" {
			header.Set("Origin", tt.origin)
		}
		c, resp, err := r.tryDial(t.Context(), header)
		if (err == nil) != tt.ok {
			t.Errorf("origin %q: err = %v, want accepted = %v", tt.origin, err, tt.ok)
		}
		if err != nil && resp != nil && resp.StatusCode != http.StatusForbidden {
			t.Errorf("origin %q: status %d, want 403", tt.origin, resp.StatusCode)
		}
		if c != nil {
			c.CloseNow()
		}
	}
}

// 100 clients over real TCP, half leaving politely and half vanishing. Every
// goroutine they caused must be gone afterwards.
func TestNoGoroutineLeakAfter100Clients(t *testing.T) {
	r := newRig(t, 100, tcp)
	ctx, stopFeed := context.WithCancel(t.Context())
	feedDone := make(chan struct{})
	go func() { defer close(feedDone); r.feed(ctx) }()
	defer func() { stopFeed(); <-feedDone }()

	// One throwaway client first, so lazily started goroutines are in the baseline.
	r.dial(t).Close(websocket.StatusNormalClosure, "")
	waitFor(t, "warm-up client to leave", func() bool { return r.hub.Count() == 0 })
	r.http.Client().CloseIdleConnections()
	baseline := settledGoroutines()

	clients := make([]*websocket.Conn, 100)
	for i := range clients {
		clients[i] = r.dial(t)
	}
	for _, c := range clients { // separate loop, so all 100 wait for the same frame
		nextOf(t, c, "telemetry")
	}
	peak := runtime.NumGoroutine()
	if r.hub.Count() != 100 || peak < baseline+100 {
		t.Fatalf("clients = %d, goroutines %d → %d: the test is not exercising anything", r.hub.Count(), baseline, peak)
	}
	for i, c := range clients {
		if i%2 == 0 {
			c.Close(websocket.StatusNormalClosure, "")
		} else {
			c.CloseNow()
		}
	}
	waitFor(t, "clients to leave the hub", func() bool { return r.hub.Count() == 0 })
	waitFor(t, "goroutines to return to the baseline", func() bool { return runtime.NumGoroutine() <= baseline })
	t.Logf("goroutines: baseline %d, peak %d with 100 clients, after %d", baseline, peak, runtime.NumGoroutine())
}

// settledGoroutines waits for the goroutine count to stop changing.
func settledGoroutines() int {
	last, same := runtime.NumGoroutine(), 0
	poll := time.NewTicker(5 * time.Millisecond)
	defer poll.Stop()
	for range 200 {
		<-poll.C
		if n := runtime.NumGoroutine(); n == last {
			if same++; same == 10 {
				break
			}
		} else {
			last, same = n, 0
		}
	}
	return last
}

// waitFor polls until cond is true, for at most 10 s.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	poll := time.NewTicker(5 * time.Millisecond)
	defer poll.Stop()
	for !cond() {
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<16)
			t.Fatalf("timed out waiting for %s (goroutines: %d)\n%s",
				what, runtime.NumGoroutine(), buf[:runtime.Stack(buf, true)])
		}
		<-poll.C
	}
}

// fuzzRig is a hub with some history and a server, without a network.
func fuzzRig(t *testing.T) *rig {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h := hub.New(1)
	go h.Run(ctx)
	s, err := New(Config{Hub: h, Log: slog.New(slog.DiscardHandler), InstanceID: "TESTINSTANCE"})
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{api: s, hub: h}
	r.raise(1, 5)
	return r
}
