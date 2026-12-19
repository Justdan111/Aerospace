package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"geofencemonitor/backend/internal/sim"
)

const (
	scenarioBodyLimit = 1024 // bytes
	scenarioInterval  = time.Second
	scenarioTimeout   = 2 * time.Second // for the simulator to pick up the request
	defaultSeed       = 42
)

// scenarioControl handles POST /v1/sim/scenario (SPEC §9). It can only change what
// the simulated drone does.
type scenarioControl struct {
	tokenHash [sha256.Size]byte
	start     func(ctx context.Context, name string, seed uint64) error

	mu   sync.Mutex // guards last
	last time.Time  // when a request was last let through
}

func newScenarioControl(token string, start func(context.Context, string, uint64) error) *scenarioControl {
	return &scenarioControl{tokenHash: sha256.Sum256([]byte(token)), start: start}
}

// authorized compares in constant time, so the time taken does not reveal how much
// of a guess was right. Comparing hashes rather than the tokens themselves hides
// the length too: ConstantTimeCompare returns at once if the lengths differ.
func (c *scenarioControl) authorized(r *http.Request) bool {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	hash := sha256.Sum256([]byte(token))
	return ok && subtle.ConstantTimeCompare(hash[:], c.tokenHash[:]) == 1
}

// allow lets one request through per scenarioInterval.
func (c *scenarioControl) allow() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if now := time.Now(); c.last.IsZero() || now.Sub(c.last) >= scenarioInterval {
		c.last = now
		return true
	}
	return false
}

func (c *scenarioControl) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// The token is checked before the rate limit. The other way round, a stranger
	// could use up the limit and lock out the owner.
	if !c.authorized(r) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !c.allow() {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "too many requests", http.StatusTooManyRequests)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, scenarioBodyLimit))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "could not read body", http.StatusBadRequest)
		return
	}
	var req struct {
		Name string  `json:"name"`
		Seed *uint64 `json:"seed"` // a pointer, to tell "absent" from 0
	}
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, "body must be JSON with a name and an optional seed", http.StatusBadRequest)
		return
	}
	seed := uint64(defaultSeed)
	if req.Seed != nil {
		seed = *req.Seed
	}
	ctx, cancel := context.WithTimeout(r.Context(), scenarioTimeout)
	defer cancel()
	switch err := c.start(ctx, req.Name, seed); {
	case errors.Is(err, sim.ErrUnknownScenario):
		http.Error(w, "unknown scenario; known: "+strings.Join(sim.Scenarios(), ", "), http.StatusBadRequest)
	case err != nil:
		http.Error(w, "simulator is not responding", http.StatusServiceUnavailable)
	default:
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"name": req.Name, "seed": seed})
	}
}
