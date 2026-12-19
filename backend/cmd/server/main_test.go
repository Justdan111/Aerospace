package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"reflect"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestLoadConfig(t *testing.T) {
	defaults := config{port: 8080, tickHz: 5, scenario: "patrol", maxClients: 50}
	tests := []struct {
		name string
		env  map[string]string
		want config
		ok   bool
	}{
		{"defaults", nil, defaults, true},
		{"everything set", map[string]string{
			"PORT": "9000", "TICK_HZ": "10", "SIM_SCENARIO": "other", "MAX_CLIENTS": "3",
			"ALLOWED_ORIGINS": "a.example, b.example",
		}, config{port: 9000, tickHz: 10, scenario: "other", maxClients: 3, origins: []string{"a.example", "b.example"}}, true},
		{"port not a number", map[string]string{"PORT": "http"}, config{}, false},
		{"port too big", map[string]string{"PORT": "65536"}, config{}, false},
		{"zero clients", map[string]string{"MAX_CLIENTS": "0"}, config{}, false},
		{"tick rate not a number", map[string]string{"TICK_HZ": "fast"}, config{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := loadConfig(func(key string) string { return tt.env[key] })
			if (err == nil) != tt.ok {
				t.Fatalf("err = %v, want ok = %v", err, tt.ok)
			}
			if tt.ok && !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

// The whole program over real TCP: connect, see hello and telemetry, then stop
// the server the way a signal does and see close code 1001.
func TestRunEndToEnd(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stopServer := context.WithCancel(t.Context())
	defer stopServer()
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, config{tickHz: 50, scenario: "patrol", maxClients: 2}, ln, slog.New(slog.DiscardHandler))
	}()

	testCtx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(testCtx, "ws://"+ln.Addr().String()+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()

	for i, want := range []string{"hello", "telemetry", "telemetry"} {
		_, data, err := c.Read(testCtx)
		if err != nil {
			t.Fatal(err)
		}
		var msg struct{ Type string }
		if err := json.Unmarshal(data, &msg); err != nil {
			t.Fatal(err)
		}
		if msg.Type != want {
			t.Errorf("message %d is %q, want %q", i, msg.Type, want)
		}
	}

	stopServer()
	for {
		if _, _, err = c.Read(testCtx); err != nil {
			break
		}
	}
	if got := websocket.CloseStatus(err); got != websocket.StatusGoingAway {
		t.Errorf("close status %v (%v), want 1001", got, err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("run returned %v, want nil", err)
		}
	case <-testCtx.Done():
		t.Fatal("run did not return after its context was cancelled")
	}
}

func TestRunReportsABadScenario(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if err := run(t.Context(), config{tickHz: 5, scenario: "nope", maxClients: 1}, ln, slog.New(slog.DiscardHandler)); err == nil {
		t.Error("run accepted an unknown scenario")
	}
}
