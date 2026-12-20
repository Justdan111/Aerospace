package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"geofencemonitor/backend/internal/engine"
	"geofencemonitor/backend/internal/fence"
	"geofencemonitor/backend/internal/hub"
	"geofencemonitor/backend/internal/sim"

	"github.com/coder/websocket"
)

// raise publishes alerts from..to straight into the server, as the engine would.
func (r *rig) raise(from, to uint64) {
	for seq := from; seq <= to; seq++ {
		v := engine.Verdict{State: fence.Unknown, Reasons: []fence.Reason{}}
		a := engine.Alert{Seq: seq, From: fence.Inside, To: fence.Unknown, Verdict: v}
		if seq%2 == 0 {
			a.From, a.To = fence.Unknown, fence.Inside
			a.State, a.ClearanceM = fence.Inside, new(float64)
		}
		r.api.Alert(a)
	}
}

// alertSeqs reads n alerts, ignoring other messages, and returns their numbers and
// whether the first one was marked as following a gap.
func alertSeqs(t *testing.T, c *websocket.Conn, n int) (seqs []int, gap bool) {
	t.Helper()
	for len(seqs) < n {
		m := nextOf(t, c, "alert")
		if g, ok := m["gap"]; ok {
			if len(seqs) > 0 || g != true {
				t.Errorf("gap = %v on alert number %d of the replay", g, len(seqs)+1)
			}
			gap = true
		}
		seqs = append(seqs, int(m["seq"].(float64)))
	}
	return seqs, gap
}

// noMoreAlerts checks that d passes without an alert.
func noMoreAlerts(t *testing.T, c *websocket.Conn, d time.Duration) {
	t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); {
		if m := next(t, c); m["type"] == "alert" { // heartbeats keep this loop moving
			t.Fatalf("unexpected alert %v", m)
		}
	}
}

func upTo(from, to int) (out []int) {
	for i := from; i <= to; i++ {
		out = append(out, i)
	}
	return out
}

func resumeMsg(instance string, last int) string {
	return fmt.Sprintf(`{"v":1,"type":"resume","instance_id":%q,"last_alert_seq":%d}`, instance, last)
}

func TestHelloDescribesTheCurrentSituation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 10, memory)
		hello := next(t, r.dial(t))
		if hello["state"] != "UNKNOWN" || hello["latest_alert_seq"] != float64(0) {
			t.Errorf("before any alert: %v", hello)
		}
		if f, ok := hello["fence"].(map[string]any); !ok || f["alt_max_m"] != float64(120) || len(f["inclusion"].([]any)) != 6 {
			t.Errorf("fence = %v", hello["fence"])
		}
		r.raise(1, 2)
		hello = next(t, r.dial(t))
		if hello["state"] != "INSIDE" || hello["latest_alert_seq"] != float64(2) {
			t.Errorf("after two alerts: state %v seq %v", hello["state"], hello["latest_alert_seq"])
		}
	})
}

func TestResume(t *testing.T) {
	tests := []struct {
		name     string
		existing uint64
		instance string
		last     int
		want     []int
		gap      bool
	}{
		{"same instance, some missed", 10, "TESTINSTANCE", 7, upTo(8, 10), false},
		{"same instance, nothing missed", 10, "TESTINSTANCE", 10, nil, false},
		{"same instance, too old", 250, "TESTINSTANCE", 5, upTo(51, 250), true},
		// The client's number belongs to another process. 7 means nothing here, so
		// it must get the whole history and not just 8..10.
		{"different instance gets everything", 10, "PREVIOUSINSTANCE", 7, upTo(1, 10), false},
		{"different instance with a higher number", 10, "PREVIOUSINSTANCE", 900, upTo(1, 10), false},
		{"no instance at all", 10, "", 0, upTo(1, 10), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t, 10, memory)
				r.raise(1, tt.existing)
				c := r.dial(t)
				next(t, c) // hello
				send(t, c, resumeMsg(tt.instance, tt.last))
				got, gap := alertSeqs(t, c, len(tt.want))
				if !slices.Equal(got, tt.want) || gap != tt.gap {
					t.Errorf("replayed %v gap=%v, want %v gap=%v", got, gap, tt.want, tt.gap)
				}
				// And then live, with nothing repeated.
				r.raise(tt.existing+1, tt.existing+1)
				if got, _ := alertSeqs(t, c, 1); got[0] != int(tt.existing)+1 {
					t.Errorf("first live alert is %d, want %d", got[0], tt.existing+1)
				}
				noMoreAlerts(t, c, 3*time.Second)
			})
		})
	}
}

// The golden resume message, which the app's tests will use too, really works.
func TestGoldenResumeMessage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 10, memory)
		r.raise(1, 5)
		c := r.dial(t)
		next(t, c)
		send(t, c, string(readGolden(t, "resume.json")))
		if got, _ := alertSeqs(t, c, 2); !slices.Equal(got, []int{4, 5}) {
			t.Errorf("got %v, want 4 and 5", got)
		}
	})
}

// A client that never resumes gets live alerts, including any raised while the
// server was waiting to see whether it would.
func TestClientThatDoesNotResumeGoesLive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 10, memory)
		r.raise(1, 5)
		c := r.dial(t)
		next(t, c)
		r.raise(6, 7) // during the grace period
		start := time.Now()
		if got, _ := alertSeqs(t, c, 2); !slices.Equal(got, []int{6, 7}) {
			t.Errorf("got %v, want 6 and 7", got)
		}
		if waited := time.Since(start); waited > resumeGrace {
			t.Errorf("waited %v, want at most %v", waited, resumeGrace)
		}
		r.raise(8, 8)
		if got, _ := alertSeqs(t, c, 1); got[0] != 8 {
			t.Errorf("got %v, want 8", got)
		}
	})
}

// A client that stops reading while alerts pile up is cut off, and after it
// reconnects and resumes it has every alert exactly once.
func TestOverflowThenResumeLosesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 10, pipe)
		c := r.dial(t)
		next(t, c)
		send(t, c, resumeMsg("TESTINSTANCE", 0))
		synctest.Wait()
		r.raise(1, 100) // the client reads nothing meanwhile
		synctest.Wait()

		var seqs []int
		var err error
		for {
			var data []byte
			if _, data, err = c.Read(t.Context()); err != nil {
				break
			}
			var m struct {
				Type string
				Seq  int
			}
			if err := json.Unmarshal(data, &m); err != nil {
				t.Fatal(err)
			}
			if m.Type == "alert" {
				seqs = append(seqs, m.Seq)
			}
		}
		if got := websocket.CloseStatus(err); got != 4001 {
			t.Errorf("close status = %v (%v), want 4001", got, err)
		}
		if len(seqs) == 0 || !slices.Equal(seqs, upTo(1, len(seqs))) || len(seqs) >= 100 {
			t.Fatalf("before the cut: %v, want an unbroken run from 1, short of 100", seqs)
		}

		c = r.dial(t)
		next(t, c)
		send(t, c, resumeMsg("TESTINSTANCE", len(seqs)))
		rest, gap := alertSeqs(t, c, 100-len(seqs))
		if !slices.Equal(append(seqs, rest...), upTo(1, 100)) || gap {
			t.Errorf("after resuming from %d: %v gap=%v", len(seqs), rest, gap)
		}
	})
}

func TestHeartbeatCarriesTheLatestAlertNumber(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 10, memory)
		r.raise(1, 3)
		if m := nextOf(t, r.dial(t), "heartbeat"); m["latest_alert_seq"] != float64(3) {
			t.Errorf("latest_alert_seq = %v, want 3", m["latest_alert_seq"])
		}
	})
}

func TestGetAlerts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 10, memory)
		get := func(query string) (status int, seqs []int, latest int) {
			resp, err := r.http.Client().Get(r.http.URL + "/v1/alerts" + query)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			var body struct {
				InstanceID     string `json:"instance_id"`
				LatestAlertSeq int    `json:"latest_alert_seq"`
				Alerts         []struct{ Seq int }
			}
			if resp.StatusCode == http.StatusOK {
				if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				if body.InstanceID != "TESTINSTANCE" || body.Alerts == nil {
					t.Errorf("%q: body = %+v", query, body)
				}
			}
			for _, a := range body.Alerts {
				seqs = append(seqs, a.Seq)
			}
			return resp.StatusCode, seqs, body.LatestAlertSeq
		}
		if status, seqs, latest := get(""); status != 200 || len(seqs) != 0 || latest != 0 {
			t.Errorf("empty history: %d %v %d", status, seqs, latest)
		}
		r.raise(1, 5)
		if status, seqs, latest := get(""); status != 200 || !slices.Equal(seqs, upTo(1, 5)) || latest != 5 {
			t.Errorf("no since: %d %v %d", status, seqs, latest)
		}
		if status, seqs, _ := get("?since=3"); status != 200 || !slices.Equal(seqs, upTo(4, 5)) {
			t.Errorf("since=3: %d %v", status, seqs)
		}
		for _, bad := range []string{"?since=-1", "?since=x"} {
			if status, _, _ := get(bad); status != 400 {
				t.Errorf("%s: %d, want 400", bad, status)
			}
		}
	})
}

func getJSON(t *testing.T, r *rig, path string) map[string]any {
	t.Helper()
	resp, err := r.http.Client().Get(r.http.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("GET %s: %d %s", path, resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	return body
}

func TestGetFenceIsTheOneInHello(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 10, memory)
		hello := next(t, r.dial(t))
		if got := getJSON(t, r, "/v1/fence"); !reflect.DeepEqual(got, hello["fence"]) {
			t.Errorf("/v1/fence = %v\nhello has  %v", got, hello["fence"])
		}
	})
}

func TestGetState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, 10, memory)
		got := getJSON(t, r, "/v1/state")
		if got["state"] != "UNKNOWN" || got["telemetry"] != nil || got["telemetry_age_ms"] != nil || got["instance_id"] != "TESTINSTANCE" {
			t.Errorf("before any telemetry: %v", got)
		}
		for range 3 {
			r.frames <- r.frame()
		}
		synctest.Sleep(700 * time.Millisecond)
		got = getJSON(t, r, "/v1/state")
		tel, _ := got["telemetry"].(map[string]any)
		if got["state"] != "BREACH" || got["latest_alert_seq"] != float64(1) || got["telemetry_age_ms"] != float64(700) ||
			tel["seq_tel"] != float64(3) || tel["state"] != "BREACH" {
			t.Errorf("after three frames: %v", got)
		}
		// Silence: the last telemetry is still there, but the state must not pretend.
		synctest.Sleep(time.Second)
		got = getJSON(t, r, "/v1/state")
		if got["state"] != "UNKNOWN" || got["telemetry_age_ms"] != float64(1700) {
			t.Errorf("after 1.7 s of silence: state %v age %v, want UNKNOWN and 1700", got["state"], got["telemetry_age_ms"])
		}
	})
}

const testToken = "correct-horse-battery"

// controlServer is a server with the control endpoint on, or off if token is "".
func controlServer(t *testing.T, token string) (post func(auth, body string) int, calls *[]string) {
	t.Helper()
	calls = new([]string)
	s, err := New(Config{
		Hub: hub.New(1), SimToken: token,
		SwitchScenario: func(_ context.Context, name string, seed uint64) error {
			if name == "broken" {
				return errors.New("not running")
			}
			if !slices.Contains(sim.Scenarios(), name) {
				return fmt.Errorf("%w: %s", sim.ErrUnknownScenario, name)
			}
			*calls = append(*calls, fmt.Sprintf("%s/%d", name, seed))
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	post = func(auth, body string) int {
		req, _ := http.NewRequest("POST", "http://example.com/v1/sim/scenario", strings.NewReader(body))
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		return w.Code
	}
	return post, calls
}

func TestScenarioEndpoint(t *testing.T) {
	const good = `{"name":"east_breach","seed":7}`
	tests := []struct {
		name, token, auth, body string
		status                  int
		call                    string
	}{
		{"no SIM_TOKEN means no endpoint", "", "Bearer " + testToken, good, 404, ""},
		{"no SIM_TOKEN and an empty bearer", "", "Bearer ", good, 404, ""},
		{"no header", testToken, "", good, 401, ""},
		{"wrong token", testToken, "Bearer wrong-horse-battery!", good, 401, ""},
		{"prefix of the token", testToken, "Bearer correct", good, 401, ""},
		{"empty bearer", testToken, "Bearer ", good, 401, ""},
		{"wrong scheme", testToken, "Basic " + testToken, good, 401, ""},
		{"accepted", testToken, "Bearer " + testToken, good, 200, "east_breach/7"},
		{"seed is optional", testToken, "Bearer " + testToken, `{"name":"patrol"}`, 200, "patrol/42"},
		{"seed 0 is a real seed", testToken, "Bearer " + testToken, `{"name":"patrol","seed":0}`, 200, "patrol/0"},
		{"unknown scenario", testToken, "Bearer " + testToken, `{"name":"nope"}`, 400, ""},
		{"not JSON", testToken, "Bearer " + testToken, `nope`, 400, ""},
		{"simulator not answering", testToken, "Bearer " + testToken, `{"name":"broken"}`, 503, ""},
		{"body too large", testToken, "Bearer " + testToken, `{"name":"` + strings.Repeat("x", 2000) + `"}`, 413, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			post, calls := controlServer(t, tt.token)
			if got := post(tt.auth, tt.body); got != tt.status {
				t.Errorf("status %d, want %d", got, tt.status)
			}
			if got := strings.Join(*calls, ","); got != tt.call {
				t.Errorf("switched to %q, want %q", got, tt.call)
			}
		})
	}
}

func TestScenarioEndpointRateLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		post, calls := controlServer(t, testToken)
		const body = `{"name":"patrol"}`
		// Strangers are turned away before the limit, so they cannot use it up.
		for range 5 {
			post("Bearer nope", body)
		}
		if got := post("Bearer "+testToken, body); got != 200 {
			t.Fatalf("first: %d, want 200", got)
		}
		if got := post("Bearer "+testToken, body); got != 429 {
			t.Errorf("at once: %d, want 429", got)
		}
		synctest.Sleep(scenarioInterval)
		if got := post("Bearer "+testToken, body); got != 200 {
			t.Errorf("after %v: %d, want 200", scenarioInterval, got)
		}
		if len(*calls) != 2 {
			t.Errorf("%d switches, want 2", len(*calls))
		}
	})
}
