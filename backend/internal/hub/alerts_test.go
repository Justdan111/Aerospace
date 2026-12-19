package hub

import (
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
)

// publish sends alerts from..to. Alert n is "n", or "n-gap" in its gap form.
func publish(h *Hub, from, to uint64) {
	for seq := from; seq <= to; seq++ {
		h.PublishAlert(Alert{Seq: seq, Msg: []byte(fmt.Sprint(seq)), GapMsg: []byte(fmt.Sprintf("%d-gap", seq))})
	}
	synctest.Wait()
}

// drain empties the client's alert queue and returns the messages in order.
func drain(c *Client) []string {
	synctest.Wait()
	out := []string{}
	for {
		select {
		case batch := <-c.Alerts():
			for _, m := range batch {
				out = append(out, string(m))
			}
		default:
			return out
		}
	}
}

func seqs(from, to int) []string {
	out := []string{}
	for i := from; i <= to; i++ {
		out = append(out, fmt.Sprint(i))
	}
	return out
}

func wantAlerts(t *testing.T, c *Client, want []string) {
	t.Helper()
	if got := drain(c); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func isSlow(c *Client) bool {
	select {
	case <-c.Slow():
		return true
	default:
		return false
	}
}

func TestNewClientGoesLiveFromWhereItJoined(t *testing.T) {
	inBubble(t, 2, func(t *testing.T, h *Hub, _ func()) {
		publish(h, 1, 3)
		c := register(t, h)
		if c.JoinedAt() != 3 {
			t.Errorf("JoinedAt = %d, want 3", c.JoinedAt())
		}
		publish(h, 4, 5)
		wantAlerts(t, c, seqs(1, 0)) // held back: it may still send resume
		h.GoLive(c)
		wantAlerts(t, c, seqs(4, 5))
		publish(h, 6, 6)
		wantAlerts(t, c, seqs(6, 6))
	})
}

// Replay, alerts that happened meanwhile, then live: in order, none twice.
func TestResumeReplaysInOrderThenGoesLive(t *testing.T) {
	inBubble(t, 2, func(t *testing.T, h *Hub, _ func()) {
		publish(h, 1, 10)
		c := register(t, h)
		publish(h, 11, 12) // between hello and resume
		h.Resume(c, 7)
		publish(h, 13, 13)
		wantAlerts(t, c, seqs(8, 13))
		h.GoLive(c) // the grace timer firing late must change nothing
		wantAlerts(t, c, seqs(1, 0))
	})
}

// On a slow link resume can arrive after the client has gone live. It must still
// fill the hole, and still not repeat what was already sent.
func TestLateResumeFillsTheHole(t *testing.T) {
	inBubble(t, 2, func(t *testing.T, h *Hub, _ func()) {
		publish(h, 1, 10)
		c := register(t, h)
		h.GoLive(c)
		publish(h, 11, 11)
		wantAlerts(t, c, seqs(11, 11))
		h.Resume(c, 7)
		wantAlerts(t, c, seqs(8, 10))
		h.Resume(c, 7) // a repeat has nothing left to fill
		wantAlerts(t, c, seqs(1, 0))
	})
}

func TestResumeWithNothingMissed(t *testing.T) {
	inBubble(t, 2, func(t *testing.T, h *Hub, _ func()) {
		publish(h, 1, 3)
		c := register(t, h)
		h.Resume(c, 3)
		wantAlerts(t, c, seqs(1, 0))
		publish(h, 4, 4)
		wantAlerts(t, c, seqs(4, 4))
	})
}

// SPEC §7: the last 200 are kept, and a hole is marked on the first replayed alert.
func TestRingKeepsTwoHundredAndMarksTheGap(t *testing.T) {
	tests := []struct {
		name  string
		after uint64
		want  []string
	}{
		{"older than the ring", 10, append([]string{"51-gap"}, seqs(52, 250)...)},
		{"one missing", 49, append([]string{"51-gap"}, seqs(52, 250)...)},
		{"exactly at the edge, nothing missing", 50, seqs(51, 250)},
		{"inside the ring", 248, seqs(249, 250)},
		{"a number from the future", 9999, seqs(1, 0)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inBubble(t, 2, func(t *testing.T, h *Hub, _ func()) {
				publish(h, 1, 250)
				c := register(t, h)
				h.Resume(c, tt.after)
				wantAlerts(t, c, tt.want)
				if isSlow(c) {
					t.Error("a replay longer than the queue marked the client as slow")
				}
				msgs, latest := h.AlertsAfter(tt.after)
				got := []string{}
				for _, m := range msgs {
					got = append(got, string(m))
				}
				if !slices.Equal(got, tt.want) || latest != 250 {
					t.Errorf("AlertsAfter = %v, %d", got, latest)
				}
			})
		})
	}
}

// Alerts are never dropped quietly: a client that falls 64 behind is let go, and
// what it has queued is unbroken, so it can resume from there.
func TestAlertQueueOverflowDropsTheClientNotTheAlert(t *testing.T) {
	inBubble(t, 2, func(t *testing.T, h *Hub, _ func()) {
		slow, healthy := register(t, h), register(t, h)
		h.GoLive(slow)
		h.GoLive(healthy)
		publish(h, 1, 64)
		if isSlow(slow) {
			t.Fatal("dropped with the queue exactly full; the limit is 64")
		}
		wantAlerts(t, healthy, seqs(1, 64))
		publish(h, 65, 70)
		if !isSlow(slow) {
			t.Fatal("not dropped after the 65th unread alert")
		}
		if h.Count() != 1 {
			t.Errorf("Count = %d, want 1", h.Count())
		}
		wantAlerts(t, slow, seqs(1, 64))
		wantAlerts(t, healthy, seqs(65, 70))
		h.Unregister(slow) // its handler will still do this
		if isSlow(healthy) {
			t.Error("the healthy client was dropped too")
		}
	})
}

func TestAlertCallsDoNotBlockAfterTheHubStops(t *testing.T) {
	inBubble(t, 2, func(t *testing.T, h *Hub, stop func()) {
		c := register(t, h)
		stop()
		publish(h, 1, 2)
		h.Resume(c, 0)
		h.GoLive(c)
		if msgs, latest := h.AlertsAfter(0); len(msgs) != 0 || latest != 0 {
			t.Errorf("AlertsAfter = %v, %d", msgs, latest)
		}
	})
}
