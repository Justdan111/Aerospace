// Package fence decides whether a position is allowed: the fence config and its
// validation, the clearance of a position, and the state machine that turns a
// stream of clearances into INSIDE, WARNING, BREACH or UNKNOWN (SPEC §3, §5).
// It is pure: no clock, no network, no goroutines.
package fence

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"geofencemonitor/backend/internal/geo"
)

const (
	minVertices = 3
	maxVertices = 70 // the ArduPilot limit
	maxExtentM  = 20_000
	maxLat      = 85
)

//go:embed fence.json
var demoJSON []byte

// LatLon is [latitude, longitude] in degrees.
type LatLon [2]float64

// Config is the fence as written in fence.json and as sent to clients.
type Config struct {
	Name              string     `json:"name"`
	Inclusion         []LatLon   `json:"inclusion"`
	Exclusion         [][]LatLon `json:"exclusion"`
	AltMaxM           float64    `json:"alt_max_m"`
	AltMinM           *float64   `json:"alt_min_m"` // nil means no floor
	WarnMarginM       float64    `json:"warn_margin_m"`
	HysteresisM       float64    `json:"hysteresis_m"`
	ClearTicks        int        `json:"clear_ticks"`
	UnknownClearTicks int        `json:"unknown_clear_ticks"`
}

// The kinds of mistake a config can contain. Compare with errors.Is.
var (
	ErrVertexCount      = errors.New("polygon needs 3 to 70 vertices")
	ErrCoordinate       = errors.New("coordinate not usable")
	ErrDuplicateVertex  = errors.New("consecutive vertices are the same")
	ErrSelfIntersection = errors.New("polygon touches or crosses itself")
	ErrExclusionOutside = errors.New("exclusion is not fully inside the inclusion")
	ErrAltitudeLimits   = errors.New("altitude limits make no sense")
	ErrParameter        = errors.New("parameter out of range")
	ErrExtent           = errors.New("fence is larger than 20 km or crosses the antimeridian")
)

// Validate returns everything that is wrong with the config, not just the first
// problem, so that a person can fix it in one go. Nil means it is usable.
func (c Config) Validate() []error {
	var errs []error
	add := func(kind error, format string, args ...any) {
		errs = append(errs, fmt.Errorf("%w: %s", kind, fmt.Sprintf(format, args...)))
	}

	if !finite(c.AltMaxM) {
		add(ErrAltitudeLimits, "alt_max_m is %v", c.AltMaxM)
	} else if c.AltMinM != nil && !(*c.AltMinM < c.AltMaxM) {
		add(ErrAltitudeLimits, "alt_min_m %v is not below alt_max_m %v", *c.AltMinM, c.AltMaxM)
	}
	if !(c.WarnMarginM >= 0) || !finite(c.WarnMarginM) {
		add(ErrParameter, "warn_margin_m is %v", c.WarnMarginM)
	}
	if !(c.HysteresisM >= 0) || !finite(c.HysteresisM) {
		add(ErrParameter, "hysteresis_m is %v", c.HysteresisM)
	}
	if c.ClearTicks < 1 {
		add(ErrParameter, "clear_ticks is %d", c.ClearTicks)
	}
	if c.UnknownClearTicks < 1 {
		add(ErrParameter, "unknown_clear_ticks is %d", c.UnknownClearTicks)
	}

	// Vertices first. The geometric checks below need usable numbers.
	usable := true
	checkVertices := func(name string, poly []LatLon) {
		if len(poly) < minVertices || len(poly) > maxVertices {
			add(ErrVertexCount, "%s has %d", name, len(poly))
			usable = false
		}
		for i, v := range poly {
			if !(math.Abs(v[0]) <= maxLat) || !(math.Abs(v[1]) <= 180) {
				add(ErrCoordinate, "%s vertex %d is %v", name, i, v)
				usable = false
			}
		}
	}
	checkVertices("inclusion", c.Inclusion)
	for i, ex := range c.Exclusion {
		checkVertices(fmt.Sprintf("exclusion %d", i), ex)
	}
	if !usable {
		return errs
	}

	proj, width, height := c.project()
	if width > maxExtentM || height > maxExtentM {
		// The flat-plane maths is not accurate out here, so do not go on to use it.
		add(ErrExtent, "%.0f × %.0f m", width, height)
		return errs
	}

	inclusion := toLocal(proj, c.Inclusion)
	simple := checkShape("inclusion", inclusion, add)
	for i, ex := range c.Exclusion {
		name, poly := fmt.Sprintf("exclusion %d", i), toLocal(proj, ex)
		if checkShape(name, poly, add) && simple && !within(poly, inclusion) {
			add(ErrExclusionOutside, "%s", name)
		}
	}
	return errs
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// project returns a projection centred on the inclusion's bounding box, and the
// size of that box in metres.
func (c Config) project() (proj geo.Projection, width, height float64) {
	lo, hi := c.Inclusion[0], c.Inclusion[0]
	for _, v := range c.Inclusion {
		lo = LatLon{min(lo[0], v[0]), min(lo[1], v[1])}
		hi = LatLon{max(hi[0], v[0]), max(hi[1], v[1])}
	}
	proj = geo.NewProjection((lo[0]+hi[0])/2, (lo[1]+hi[1])/2)
	a, b := proj.ToLocal(lo[0], lo[1]), proj.ToLocal(hi[0], hi[1])
	return proj, b.X - a.X, b.Y - a.Y
}

func toLocal(proj geo.Projection, poly []LatLon) []geo.Point {
	out := make([]geo.Point, len(poly))
	for i, v := range poly {
		out[i] = proj.ToLocal(v[0], v[1])
	}
	return out
}

// checkShape reports repeated vertices and self-intersection, and returns whether
// the polygon is free of both.
func checkShape(name string, poly []geo.Point, add func(error, string, ...any)) bool {
	n := len(poly)
	for i, a := range poly {
		j := (i + 1) % n
		if math.Hypot(poly[j].X-a.X, poly[j].Y-a.Y) <= geo.Eps {
			add(ErrDuplicateVertex, "%s vertices %d and %d", name, i, j)
			return false
		}
	}
	for i := range n {
		a, b, c := poly[i], poly[(i+1)%n], poly[(i+2)%n]
		// Neighbouring edges always share b. They are only wrong if one folds back
		// along the other.
		if geo.SegDist(c, a, b) <= geo.Eps || geo.SegDist(a, b, c) <= geo.Eps {
			add(ErrSelfIntersection, "%s folds back at vertex %d", name, (i+1)%n)
			return false
		}
		// Edges that are not neighbours may not meet at all.
		for j := i + 2; j < n; j++ {
			if (j+1)%n == i {
				continue // neighbours around the end of the list
			}
			if geo.SegmentsTouch(a, b, poly[j], poly[(j+1)%n]) {
				add(ErrSelfIntersection, "%s edges %d and %d", name, i, j)
				return false
			}
		}
	}
	return true
}

// within reports whether inner lies strictly inside outer. If no edges meet,
// inner is entirely on one side, so testing one vertex settles which.
func within(inner, outer []geo.Point) bool {
	for i, a := range inner {
		for j, c := range outer {
			if geo.SegmentsTouch(a, inner[(i+1)%len(inner)], c, outer[(j+1)%len(outer)]) {
				return false
			}
		}
	}
	return geo.RayInside(inner[0], outer)
}

// parse reads a config, rejecting keys it does not know. Otherwise a typo such as
// "alt_maxx_m" would quietly leave the real limit at zero.
func parse(data []byte) (Config, error) {
	var cfg Config
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("fence config: %w", err)
	}
	return cfg, nil
}
