package hub

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

// inBubble runs f with a running hub inside a fake-clock bubble. A broadcast
// that blocks for ever shows up as a synctest deadlock rather than a hang.
func inBubble(t *testing.T, maxClients int, f func(t *testing.T, h *Hub, stop func())) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		h := New(maxClients)
		go h.Run(ctx)
		f(t, h, func() { cancel(); synctest.Wait() })
	})
}

func register(t *testing.T, h *Hub) *Client {
	t.Helper()
	c, err := h.Register(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// receive returns the message waiting in a slot, or nil if it is empty.
func receive(slot <-chan []byte) []byte {
	select {
	case m := <-slot:
		return m
	default:
		return nil
	}
}

func TestSlowClientSeesOnlyTheLatestTelemetry(t *testing.T) {
	inBubble(t, 10, func(t *testing.T, h *Hub, _ func()) {
		c := register(t, h)
		for _, m := range []string{"1", "2", "3", "4"} {
			h.BroadcastTelemetry([]byte(m)) // c never reads, and this must not block
		}
		synctest.Wait()
		if got := string(receive(c.Telemetry())); got != "4" {
			t.Errorf("got %q, want the latest, 4", got)
		}
		if got := receive(c.Telemetry()); got != nil {
			t.Errorf("an old frame %q was queued behind the latest", got)
		}
	})
}

func TestHeartbeatAndTelemetryDoNotOverwriteEachOther(t *testing.T) {
	inBubble(t, 10, func(t *testing.T, h *Hub, _ func()) {
		c := register(t, h)
		h.BroadcastTelemetry([]byte("tel"))
		h.BroadcastHeartbeat([]byte("hb"))
		synctest.Wait()
		if tel, hb := string(receive(c.Telemetry())), string(receive(c.Heartbeat())); tel != "tel" || hb != "hb" {
			t.Errorf("got telemetry %q heartbeat %q, want tel and hb", tel, hb)
		}
	})
}

// SPEC §8: encoded once and shared. Comparing the address of the first byte
// catches anything that copies or re-encodes per client.
func TestAllClientsShareOneEncodedSlice(t *testing.T) {
	inBubble(t, 10, func(t *testing.T, h *Hub, _ func()) {
		a, b := register(t, h), register(t, h)
		msg := []byte(`{"type":"telemetry"}`)
		h.BroadcastTelemetry(msg)
		synctest.Wait()
		ma, mb := receive(a.Telemetry()), receive(b.Telemetry())
		if len(ma) == 0 || len(mb) == 0 {
			t.Fatal("a client got nothing")
		}
		if &ma[0] != &msg[0] || &mb[0] != &msg[0] {
			t.Error("clients received copies instead of the shared slice")
		}
	})
}

func TestClientLimit(t *testing.T) {
	inBubble(t, 2, func(t *testing.T, h *Hub, _ func()) {
		a := register(t, h)
		register(t, h)
		if _, err := h.Register(t.Context()); !errors.Is(err, ErrFull) {
			t.Fatalf("third client: err = %v, want ErrFull", err)
		}
		if h.Count() != 2 {
			t.Errorf("Count = %d, want 2", h.Count())
		}
		h.Unregister(a)
		h.Unregister(a) // a second call must be harmless
		synctest.Wait()
		if h.Count() != 1 {
			t.Errorf("Count after leaving = %d, want 1", h.Count())
		}
		register(t, h)
	})
}

func TestUnregisteredClientGetsNothing(t *testing.T) {
	inBubble(t, 2, func(t *testing.T, h *Hub, _ func()) {
		c := register(t, h)
		h.Unregister(c)
		h.BroadcastTelemetry([]byte("x"))
		synctest.Wait()
		if m := receive(c.Telemetry()); m != nil {
			t.Errorf("got %q after unregistering", m)
		}
	})
}

// Callers outlive the hub during shutdown. None of them may hang.
func TestNothingBlocksAfterTheHubStops(t *testing.T) {
	inBubble(t, 2, func(t *testing.T, h *Hub, stop func()) {
		c := register(t, h)
		stop()
		h.BroadcastTelemetry([]byte("x"))
		h.BroadcastHeartbeat([]byte("x"))
		h.Unregister(c)
		if _, err := h.Register(t.Context()); !errors.Is(err, ErrStopped) {
			t.Errorf("Register after stop: err = %v, want ErrStopped", err)
		}
	})
}

func TestRegisterHonoursItsContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := New(1) // Run is never started, so Register can only end via ctx
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if _, err := h.Register(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want DeadlineExceeded", err)
		}
	})
}
