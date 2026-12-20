package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
)

// closeCode reads until the connection ends and returns the code it ended with, or -1
// if it has not ended after a minute.
func closeCode(t *testing.T, c *websocket.Conn) websocket.StatusCode {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	for {
		if _, _, err := c.Read(ctx); err != nil {
			return websocket.CloseStatus(err)
		}
	}
}

// Every message a client should not send. Each gets an error or a close code, none
// breaks the server, and the next client is served as usual.
func TestAbuseTable(t *testing.T) {
	const keep = 0 // the connection stays open
	tests := []struct {
		name, msg string
		answer    string // error code, or "" for no answer
		close     websocket.StatusCode
	}{
		{"not JSON", `{{{`, "bad_message", keep},
		{"empty", ``, "bad_message", keep},
		{"half a message", `{"v":1,"type":"pi`, "bad_message", keep},
		{"two messages in one", `{"v":1,"type":"ping"}{"v":1,"type":"ping"}`, "bad_message", keep},
		{"array", `[1,2,3]`, "bad_message", keep},
		{"nested 4000 deep", strings.Repeat("[", 4000), "bad_message", keep},
		{"not UTF-8", "{\"v\":1,\"type\":\"\xff\xfe\"}", "", -1},
		{"null byte", "\x00", "bad_message", keep},
		{"unknown type", `{"v":1,"type":"land"}`, "unsupported", keep},
		{"server's own type", `{"v":1,"type":"alert","seq":99}`, "unsupported", keep},
		{"no version", `{"type":"ping"}`, "unsupported", keep},
		{"version 2", `{"v":2,"type":"ping"}`, "unsupported", keep},
		{"version -1", `{"v":-1,"type":"ping"}`, "unsupported", keep},
		{"version as text", `{"v":"1","type":"ping"}`, "bad_message", keep},
		{"version 1.5", `{"v":1.5,"type":"ping"}`, "bad_message", keep},
		{"resume from -1", `{"v":1,"type":"resume","instance_id":"TESTINSTANCE","last_alert_seq":-1}`, "bad_message", keep},
		{"resume from NaN", `{"v":1,"type":"resume","instance_id":"TESTINSTANCE","last_alert_seq":NaN}`, "bad_message", keep},
		{"resume from \"NaN\"", `{"v":1,"type":"resume","instance_id":"TESTINSTANCE","last_alert_seq":"NaN"}`, "bad_message", keep},
		{"resume from 1e400", `{"v":1,"type":"resume","instance_id":"TESTINSTANCE","last_alert_seq":1e400}`, "bad_message", keep},
		{"resume from 2^64", `{"v":1,"type":"resume","instance_id":"TESTINSTANCE","last_alert_seq":18446744073709551616}`, "bad_message", keep},
		{"resume from 2^64-1", `{"v":1,"type":"resume","instance_id":"TESTINSTANCE","last_alert_seq":18446744073709551615}`, "", keep},
		{"4096 bytes", strings.Repeat("x", 4096), "bad_message", keep},
		{"4097 bytes", strings.Repeat("x", 4097), "", websocket.StatusMessageTooBig},
		{"1 MB", strings.Repeat("x", 1<<20), "", websocket.StatusMessageTooBig},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t, 10, memory)
				c := r.dial(t)
				next(t, c)
				if err := c.Write(t.Context(), websocket.MessageText, []byte(tt.msg)); err != nil && tt.close == keep {
					t.Fatal(err)
				}
				if tt.close == -1 { // either is fine; what matters is that the server lives
					_, _, _ = c.Read(t.Context())
				} else if tt.close != keep {
					if got := closeCode(t, c); got != tt.close {
						t.Errorf("close code %v, want %v", got, tt.close)
					}
				} else {
					if tt.answer != "" {
						if m := nextOf(t, c, "error"); m["code"] != tt.answer {
							t.Errorf("answer %v, want %v", m["code"], tt.answer)
						}
					}
					send(t, c, `{"v":1,"type":"ping","client_time":1}`)
					nextOf(t, c, "pong")
				}
				if m := next(t, r.dial(t)); m["type"] != "hello" {
					t.Errorf("the next client got %v", m)
				}
			})
		})
	}
}

// Asking to resume from an alert that does not exist yet must not hide alerts when
// they do come.
func TestResumeFromTheFutureStillGetsNewAlerts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 10, memory)
		r.raise(1, 3)
		c := r.dial(t)
		next(t, c)
		send(t, c, resumeMsg("TESTINSTANCE", 1_000_000))
		synctest.Wait()
		r.raise(4, 4)
		if got, gap := alertSeqs(t, c, 1); got[0] != 4 || gap {
			t.Errorf("got %v gap %v, want 4", got, gap)
		}
		// Now that it is live, going back must not send alert 4 a second time.
		send(t, c, resumeMsg("TESTINSTANCE", 1))
		if got, _ := alertSeqs(t, c, 2); !slices.Equal(got, []int{2, 3}) {
			t.Errorf("got %v, want 2 and 3", got)
		}
		noMoreAlerts(t, c, 3*time.Second)
	})
}

// One small message must not be a way to make the server send 200 alerts again and
// again.
func TestRepeatedResumeReplaysOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 10, memory)
		r.raise(1, 200)
		c := r.dial(t)
		next(t, c)
		for range 9 {
			send(t, c, resumeMsg("TESTINSTANCE", 0))
		}
		alertSeqs(t, c, 200)
		noMoreAlerts(t, c, 3*time.Second)
	})
}

func TestMessageFloodIsClosedWith1008(t *testing.T) {
	floods := map[string]func(ctx context.Context, c *websocket.Conn) error{
		"pings": func(ctx context.Context, c *websocket.Conn) error {
			return c.Write(ctx, websocket.MessageText, []byte(`{"v":1,"type":"ping"}`))
		},
		"resumes": func(ctx context.Context, c *websocket.Conn) error {
			return c.Write(ctx, websocket.MessageText, []byte(resumeMsg("TESTINSTANCE", 0)))
		},
		"junk": func(ctx context.Context, c *websocket.Conn) error {
			return c.Write(ctx, websocket.MessageText, []byte(`x`))
		},
		// These never reach the code that handles messages, so they need their own check.
		"WebSocket pings": func(ctx context.Context, c *websocket.Conn) error {
			ctx, cancel := context.WithTimeout(ctx, time.Millisecond)
			defer cancel()
			c.Ping(ctx) // the answer does not matter
			return nil
		},
	}
	for name, sendOne := range floods {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t, 10, memory)
				victim := r.dial(t)
				next(t, victim)
				c := r.dial(t)
				next(t, c)
				code := make(chan websocket.StatusCode)
				go func() { code <- closeCode(t, c) }()
				for range 50 {
					if err := sendOne(t.Context(), c); err != nil {
						break // already closed
					}
				}
				if got := <-code; got != websocket.StatusPolicyViolation {
					t.Errorf("close code %v, want 1008", got)
				}
				synctest.Wait()
				if r.hub.Count() != 1 {
					t.Errorf("%d clients left, want only the other one", r.hub.Count())
				}
				nextOf(t, victim, "heartbeat")
			})
		})
	}
}

// While the server closes a connection, the goroutine that closes also reads, and it
// can meet a ping while the reader is still busy with the message before it.
func TestLimiterIsSafeForTwoGoroutines(t *testing.T) {
	for range 200 {
		l := &limiter{flooded: make(chan struct{})}
		var allowed atomic.Int64
		var wg sync.WaitGroup
		now := time.Now()
		for range 2 {
			wg.Go(func() {
				for range 20 {
					if l.allow(now) {
						allowed.Add(1)
					}
				}
			})
		}
		wg.Wait()
		<-l.flooded
		if allowed.Load() != messagesPerSecond {
			t.Fatalf("%d allowed, want %d", allowed.Load(), messagesPerSecond)
		}
	}
}

// The same through the socket: clients send messages and pings as fast as they can
// while the server closes them.
func TestFloodDuringShutdown(t *testing.T) {
	for range 20 {
		r := newRig(t, 50, tcp)
		var wg sync.WaitGroup
		for range 10 {
			c := r.dial(t)
			wg.Go(func() {
				for {
					if _, _, err := c.Read(context.Background()); err != nil {
						return
					}
				}
			})
			wg.Go(func() {
				for c.Write(context.Background(), websocket.MessageText, []byte(`{"v":1,"type":"ping"}`)) == nil {
				}
			})
			wg.Go(func() {
				for {
					ctx, cancel := context.WithTimeout(context.Background(), 100*time.Microsecond)
					err := c.Ping(ctx)
					cancel()
					if err != nil && !errors.Is(err, context.DeadlineExceeded) {
						return
					}
				}
			})
		}
		r.api.BeginShutdown()
		wg.Wait()
	}
}

func TestTenMessagesASecondAreAllowed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 10, memory)
		c := r.dial(t)
		next(t, c)
		for range 300 { // 30 s
			send(t, c, `{"v":1,"type":"ping","client_time":1}`)
			nextOf(t, c, "pong")
			synctest.Sleep(100 * time.Millisecond)
		}
	})
}

// A client can stop reading without its connection breaking: a frozen phone, or one
// that drove into a tunnel. Network buffers then swallow what is sent, so writes keep
// succeeding. This network has endless buffers: only asking for an answer helps.
func TestSilentClientIsDroppedWhateverTheBuffersHold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 10, memory)
		healthy := r.dial(t)
		next(t, healthy)
		silent := r.dial(t) // never reads
		start := time.Now()
		go r.feed(t.Context())

		dropped := time.Duration(0)
		for want := 1; want <= 300; want++ { // 60 s
			if m := nextOf(t, healthy, "telemetry"); m["seq_tel"] != float64(want) {
				t.Fatalf("the healthy client got message %v, want %d", m["seq_tel"], want)
			}
			if dropped == 0 && r.hub.Count() == 1 {
				dropped = time.Since(start)
			}
		}
		if limit := pingEvery + pongTimeout + 6*time.Second; dropped == 0 || dropped > limit {
			t.Errorf("dropped after %v, want within %v", dropped, limit)
		}
		t.Logf("dropped after %v", dropped)
		// When it wakes up its connection is gone. The code is not checked: the server
		// sends 4001, but the client first finds the old pings and fails to answer them.
		closeCode(t, silent)
	})
}

// A state that flips as fast as it can, at the highest rate the server accepts. Telemetry
// may be thinned out; alerts may not.
func TestNoAlertIsLostInABurst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 10, pipe)
		const alerts = 1000
		got := make(chan []int, 3)
		for range 3 {
			c := r.dial(t)
			next(t, c)
			send(t, c, resumeMsg("TESTINSTANCE", 0))
			go func() {
				var seqs []int
				for len(seqs) < alerts {
					_, data, err := c.Read(t.Context())
					if err != nil {
						break
					}
					var m struct {
						Type string `json:"type"`
						Seq  int    `json:"seq"`
					}
					if json.Unmarshal(data, &m) == nil && m.Type == "alert" {
						seqs = append(seqs, m.Seq)
					}
				}
				got <- seqs
			}()
		}
		synctest.Wait()
		// Three good frames make it INSIDE and one without a GPS fix makes it UNKNOWN, so
		// half of all frames raise an alert.
		for i := range 2 * alerts {
			f := r.frame()
			if i%4 == 3 {
				f.Fix = 0
			}
			r.frames <- f
			synctest.Sleep(20 * time.Millisecond)
		}
		for range 3 {
			seqs := <-got
			if len(seqs) != alerts {
				t.Errorf("a client got %d alerts, want %d", len(seqs), alerts)
			}
			for i, seq := range seqs {
				if seq != i+1 {
					t.Fatalf("alert %d has number %d: %v", i+1, seq, seqs[:min(12, len(seqs))])
				}
			}
		}
	})
}

func TestHealthzCountsReplacedTelemetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 10, pipe)
		c := r.dial(t)
		next(t, c)
		if got := getJSON(t, r, "/healthz")["dropped_telemetry"]; got != float64(0) {
			t.Fatalf("dropped_telemetry = %v at the start", got)
		}
		// The client reads nothing. The first message is stuck in the writer, the second
		// waits in the slot, and each of the next eight replaces the one before it.
		for range 10 {
			r.frames <- r.frame()
			synctest.Wait()
		}
		if got := getJSON(t, r, "/healthz")["dropped_telemetry"]; got != float64(8) {
			t.Errorf("dropped_telemetry = %v, want 8", got)
		}
	})
}

func TestScenarioEndpointNeverPanics(t *testing.T) {
	for _, body := range []string{``, `null`, `[]`, `"x"`, `{"name":5}`, `{"name":"patrol","seed":-1}`, `{"name":"patrol","seed":1e99}`, `{"name":"../fence"}`, "\xff", strings.Repeat("[", 1000)} {
		post, calls := controlServer(t, testToken)
		if got := post("Bearer "+testToken, body); got != http.StatusBadRequest {
			t.Errorf("%.20q: status %d, want 400", body, got)
		}
		if len(*calls) != 0 {
			t.Errorf("%.20q: switched to %v", body, *calls)
		}
	}
}

// FuzzClientMessage feeds arbitrary bytes to the code behind the socket. It may
// answer anything, as long as the answer is valid JSON and nothing breaks.
func FuzzClientMessage(f *testing.F) {
	for _, seed := range []string{`{"v":1,"type":"ping","client_time":1}`, `{"v":1,"type":"resume","instance_id":"TESTINSTANCE","last_alert_seq":3}`, `{"v":2}`, `null`, `[`, "\xff"} {
		f.Add([]byte(seed), true)
	}
	f.Fuzz(func(t *testing.T, data []byte, text bool) {
		r := fuzzRig(t)
		client, err := r.hub.Register(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer r.hub.Unregister(client)
		typ := websocket.MessageText
		if !text {
			typ = websocket.MessageBinary
		}
		answer := r.api.handleMessage(client, typ, data)
		if answer == nil {
			return
		}
		encoded, err := json.Marshal(answer)
		if err != nil {
			t.Fatalf("%q: the answer cannot be encoded: %v", data, err)
		}
		if len(encoded) > 2*readLimit && len(data) <= readLimit {
			t.Fatalf("%d bytes in, %d bytes out", len(data), len(encoded))
		}
	})
}
