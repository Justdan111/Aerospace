package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"geofencemonitor/backend/internal/testnet"

	"github.com/coder/websocket"
)

// Slowloris: hold connections open by sending, or reading, as slowly as possible. The
// server has to hang up by itself. Each attacker sends one byte a second.
func TestSlowClientsAreCutOff(t *testing.T) {
	tests := []struct {
		name  string
		start string        // sent at once
		limit time.Duration // the connection may live this long
	}{
		{"headers that never end", "GET /healthz HTTP/1.1\r\nHost: x\r\nX-Slow: ", 6 * time.Second},
		{"first line that never ends", "GET /", 6 * time.Second},
		{"body that never ends", "GET /healthz HTTP/1.1\r\nHost: x\r\nContent-Length: 100000\r\n\r\n", 11 * time.Second},
		{"body for an unknown path", "POST /nothing HTTP/1.1\r\nHost: x\r\nContent-Length: 100000\r\n\r\n", 11 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ln := serveOnPipe(t)
				conn, err := ln.DialContext(t.Context(), "", "")
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				go io.Copy(io.Discard, conn) // take whatever it answers
				start := time.Now()
				if _, err := io.WriteString(conn, tt.start); err != nil {
					t.Fatal(err)
				}
				for {
					if _, err := conn.Write([]byte("a")); err != nil {
						break
					}
					if time.Since(start) > 2*time.Minute {
						t.Fatal("still connected after 2 minutes")
					}
					synctest.Sleep(time.Second)
				}
				took := time.Since(start)
				t.Logf("cut off after %v", took)
				if took > tt.limit {
					t.Errorf("cut off after %v, want within %v", took, tt.limit)
				}
			})
		})
	}
}

func TestClientThatDoesNotReadItsAnswerIsCutOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ln := serveOnPipe(t)
		conn, err := ln.DialContext(t.Context(), "", "")
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if _, err := io.WriteString(conn, "GET /v1/fence HTTP/1.1\r\nHost: x\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		synctest.Sleep(11 * time.Second)
		conn.SetReadDeadline(time.Now().Add(time.Second))
		if _, err := conn.Read(make([]byte, 1)); err != io.EOF {
			t.Errorf("read after 11 s: %v, want EOF", err)
		}
	})
}

func TestHugeHeadersAreRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := &http.Client{Transport: &http.Transport{DialContext: serveOnPipe(t).DialContext, DisableKeepAlives: true}}
		req, _ := http.NewRequestWithContext(t.Context(), "GET", "http://x/healthz", nil)
		req.Header.Set("X-Big", strings.Repeat("a", 100_000))
		resp, err := client.Do(req)
		if err != nil {
			return // hung up before we finished sending: also refused
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusRequestHeaderFieldsTooLarge {
			t.Errorf("status %d, want 431", resp.StatusCode)
		}
	})
}

// The limits above are for plain HTTP. A WebSocket must outlive them.
func TestWebSocketOutlivesTheHTTPTimeouts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _, err := websocket.Dial(t.Context(), "ws://x/ws", &websocket.DialOptions{
			HTTPClient: &http.Client{Transport: &http.Transport{DialContext: serveOnPipe(t).DialContext}},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer c.CloseNow()
		for start := time.Now(); time.Since(start) < 5*time.Minute; {
			if _, _, err := c.Read(t.Context()); err != nil {
				t.Fatalf("after %v: %v", time.Since(start), err)
			}
		}
	})
}

// serveOnPipe runs the whole server until the test ends.
func serveOnPipe(t *testing.T) *testnet.Listener {
	ln := testnet.Listen()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, config{tickHz: 5, scenario: "patrol", maxClients: 5}, ln, slog.New(slog.DiscardHandler))
	}()
	t.Cleanup(func() { cancel(); <-done })
	return ln
}

// Shutting down with clients connected, some of them not reading, leaves no goroutine.
func TestShutdownWith60ClientsLeavesNoGoroutines(t *testing.T) {
	before := runtime.NumGoroutine()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, config{tickHz: 50, scenario: "patrol", maxClients: 60}, ln, slog.New(slog.DiscardHandler))
	}()
	transport := &http.Transport{}
	var readers sync.WaitGroup
	for i := range 60 {
		c, _, err := websocket.Dial(t.Context(), "ws://"+ln.Addr().String()+"/ws", &websocket.DialOptions{HTTPClient: &http.Client{Transport: transport}})
		if err != nil {
			t.Fatal(err)
		}
		defer c.CloseNow()
		if i%10 == 0 {
			continue // never reads, so it will not answer the close frame either
		}
		readers.Go(func() {
			for {
				if _, _, err := c.Read(context.Background()); err != nil {
					return
				}
			}
		})
	}
	during := runtime.NumGoroutine()
	stop()
	if err := <-done; err != nil {
		t.Errorf("run: %v", err)
	}
	readers.Wait()
	transport.CloseIdleConnections()

	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for range 500 {
		if runtime.NumGoroutine() <= before {
			break
		}
		<-tick.C
	}
	t.Logf("goroutines: %d before, %d with 60 clients, %d after", before, during, runtime.NumGoroutine())
	if runtime.NumGoroutine() > before {
		var buf bytes.Buffer
		stack := make([]byte, 1<<16)
		buf.Write(stack[:runtime.Stack(stack, true)])
		t.Errorf("goroutines leaked:\n%s", buf.String())
	}
}
