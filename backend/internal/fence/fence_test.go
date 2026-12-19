package fence

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"testing"

	"geofencemonitor/backend/internal/geo"
)

func ptr(v float64) *float64 { return &v }

// vector is one row of the SPEC §3.4 and §3.5 tables.
type vector struct {
	name      string
	a, b      float64 // x, y in metres or lat, lon in degrees
	alt       float64
	clearance float64
	class     State
	reasons   []Reason
}

var (
	none      = []Reason{}
	outside   = []Reason{OutsideInclusion}
	excluded  = []Reason{InsideExclusion}
	overLimit = []Reason{AltMax}
)

func checkVector(t *testing.T, v vector, got Result, tol float64) {
	t.Helper()
	if math.Abs(got.ClearanceM-v.clearance) > tol {
		t.Errorf("clearance = %.4f, want %.3f ± %v", got.ClearanceM, v.clearance, tol)
	}
	if !slices.Equal(got.Reasons, v.reasons) {
		t.Errorf("reasons = %v, want %v", got.Reasons, v.reasons)
	}
	if class := classify(got.ClearanceM, 40); class != v.class {
		t.Errorf("class = %v, want %v", class, v.class)
	}
}

// All 18 rows of SPEC §3.4, in local metres.
func TestPlanarVectors(t *testing.T) {
	f := &Fence{
		cfg:        Config{AltMaxM: 120},
		inclusion:  []geo.Point{{X: 0, Y: 0}, {X: 600, Y: 0}, {X: 600, Y: 250}, {X: 300, Y: 250}, {X: 300, Y: 450}, {X: 0, Y: 450}},
		exclusions: [][]geo.Point{{{X: 100, Y: 100}, {X: 200, Y: 100}, {X: 200, Y: 200}, {X: 100, Y: 200}}},
	}
	vectors := []vector{
		{"deep inside lower leg", 400, 50, 50, 50, Inside, none},
		{"20 m below top edge", 400, 230, 50, 20, Warning, none},
		{"in the notch (outside)", 450, 350, 50, -100, Breach, outside},
		{"inside exclusion square", 150, 150, 50, -50, Breach, excluded},
		{"on vertical edge x=300", 300, 350, 50, 0, Warning, none},
		{"on reflex vertex", 300, 250, 50, 0, Warning, none},
		{"on horizontal edge y=250", 450, 250, 50, 0, Warning, none},
		{"collinear ray, interior", 100, 250, 50, 50, Inside, none},
		{"1 m left of west edge", -1, 100, 50, -1, Breach, outside},
		{"50 m east of east edge", 650, 100, 50, -50, Breach, outside},
		{"notch, 50 m from both edges", 350, 300, 50, -50, Breach, outside},
		{"0.1 m inside notch edge", 299.9, 300, 50, 0.1, Warning, none},
		{"polygon corner", 0, 0, 50, 0, Warning, none},
		{"ray level with top vertex", 450, 450, 50, -150, Breach, outside},
		{"ray level with reflex vertex", -50, 250, 50, -50, Breach, outside},
		{"1 m under ceiling", 400, 50, 119, 1, Warning, none},
		{"exactly at ceiling", 400, 50, 120, 0, Warning, none},
		{"over ceiling", 400, 50, 121, -1, Breach, overLimit},
	}
	if len(vectors) != 18 {
		t.Fatalf("%d vectors, SPEC §3.4 has 18", len(vectors))
	}
	for _, v := range vectors {
		t.Run(v.name, func(t *testing.T) {
			checkVector(t, v, f.evalLocal(geo.Point{X: v.a, Y: v.b}, v.alt), 1e-9)
		})
	}
}

// All 7 rows of SPEC §3.5, against the embedded fence.json.
func TestGeographicVectors(t *testing.T) {
	f, err := Demo()
	if err != nil {
		t.Fatal(err)
	}
	vectors := []vector{
		{"deep inside lower leg", 9.076950, 7.402243, 50, 50.04, Inside, none},
		{"20 m below top edge", 9.078568, 7.402243, 50, 20.02, Warning, none},
		{"in the notch", 9.079648, 7.402698, 50, -100.08, Breach, outside},
		{"inside exclusion", 9.077849, 7.399966, 50, -49.96, Breach, excluded},
		{"55 m outside east edge", 9.077399, 7.404565, 50, -55.01, Breach, outside},
		{"2 m outside east edge", 9.077399, 7.404083, 50, -2.09, Breach, outside},
		{"over ceiling", 9.076950, 7.402243, 121, -1.00, Breach, overLimit},
	}
	if len(vectors) != 7 {
		t.Fatalf("%d vectors, SPEC §3.5 has 7", len(vectors))
	}
	for _, v := range vectors {
		t.Run(v.name, func(t *testing.T) {
			got := f.Eval(v.a, v.b, v.alt)
			checkVector(t, v, got, 0.2)
			t.Logf("clearance %.3f, spec %.2f", got.ClearanceM, v.clearance)
		})
	}
}

func TestEvalReportsEveryReason(t *testing.T) {
	cfg := demoConfig(t)
	cfg.AltMinM = ptr(10)
	f, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name          string
		lat, lon, alt float64
		clearance     float64
		want          []Reason
	}{
		{"too low", 9.076950, 7.402243, 7, -3, []Reason{AltMin}},
		{"exactly at the floor", 9.076950, 7.402243, 10, 0, none},
		{"outside and too high", 9.079648, 7.402698, 130, -100.08, []Reason{OutsideInclusion, AltMax}},
		{"excluded and too low", 9.077849, 7.399966, 0, -49.96, []Reason{InsideExclusion, AltMin}},
		{"altitude breach is the larger one", 9.077399, 7.404083, 150, -30, []Reason{OutsideInclusion, AltMax}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := f.Eval(tt.lat, tt.lon, tt.alt)
			if math.Abs(got.ClearanceM-tt.clearance) > 0.2 || !slices.Equal(got.Reasons, tt.want) {
				t.Errorf("got %+v, want %v %v", got, tt.clearance, tt.want)
			}
		})
	}
}

// oldHorizontal is the formula SPEC §3.2 had before: the distance to the nearest
// edge of any polygon, signed by the region the point is in. It is kept only to
// show that the per-polygon formula gives the same numbers wherever both are right.
func oldHorizontal(p geo.Point, inclusion []geo.Point, exclusions [][]geo.Point) float64 {
	d := geo.EdgeDist(p, inclusion)
	allowed := geo.RayInside(p, inclusion)
	for _, ex := range exclusions {
		d = min(d, geo.EdgeDist(p, ex))
		allowed = allowed && !geo.RayInside(p, ex)
	}
	switch {
	case d <= geo.Eps:
		return 0
	case allowed:
		return d
	default:
		return -d
	}
}

func TestNewFormulaMatchesTheOldOneOnTheDemoFence(t *testing.T) {
	f, err := Demo()
	if err != nil {
		t.Fatal(err)
	}
	points, inside, different := 0, 0, 0
	for x := -450.0; x <= 450; x += 1.5 {
		for y := -375.0; y <= 375; y += 1.5 {
			p := geo.Point{X: x, Y: y}
			got, _, _ := f.horizontal(p)
			want := oldHorizontal(p, f.inclusion, f.exclusions)
			points++
			if want > 0 {
				inside++
			}
			if got != want { // exactly equal, not just close
				different++
				t.Errorf("(%v, %v): new %v, old %v", x, y, got, want)
			}
		}
	}
	t.Logf("%d differences over %d points (%d of them allowed positions)", different, points, inside)
}

// SPEC §3.2: zones A (100..200, 100..200) and B (150..300, 50..240) overlap.
func TestOverlappingExclusions(t *testing.T) {
	zoneA := []geo.Point{{X: 100, Y: 100}, {X: 200, Y: 100}, {X: 200, Y: 200}, {X: 100, Y: 200}}
	zoneB := []geo.Point{{X: 150, Y: 50}, {X: 300, Y: 50}, {X: 300, Y: 240}, {X: 150, Y: 240}}
	field := []geo.Point{{X: 0, Y: 0}, {X: 600, Y: 0}, {X: 600, Y: 450}, {X: 0, Y: 450}}
	tests := []struct {
		name      string
		x, y      float64
		clearance float64
		reasons   []Reason
	}{
		{"on A's edge, 50 m inside B (the seam)", 200, 150, -50, excluded},
		{"on B's edge, 50 m inside A", 150, 150, -50, excluded},
		{"in both, deeper in B", 190, 150, -40, excluded},
		{"in both, deeper in A", 160, 150, -40, excluded},
		{"only in A", 110, 150, -10, excluded},
		{"only in B", 280, 150, -20, excluded},
		{"on A's edge, outside B", 100, 150, 0, none},
		{"where the two outlines cross", 200, 200, -40, excluded},
		{"outside both", 320, 150, 20, none},
	}
	for _, zones := range [][][]geo.Point{{zoneA, zoneB}, {zoneB, zoneA}} { // the order must not matter
		f := &Fence{cfg: Config{AltMaxM: 120}, inclusion: field, exclusions: zones}
		for _, tt := range tests {
			got := f.evalLocal(geo.Point{X: tt.x, Y: tt.y}, 50)
			if math.Abs(got.ClearanceM-tt.clearance) > 1e-9 || !slices.Equal(got.Reasons, tt.reasons) {
				t.Errorf("%s: got %+v, want %v %v", tt.name, got, tt.clearance, tt.reasons)
			}
		}
	}
	// And a config with overlapping zones is valid.
	cfg := demoConfig(t)
	cfg.Exclusion = append(cfg.Exclusion, []LatLon{{9.0778, 7.4000}, {9.0778, 7.4009}, {9.0781, 7.4009}, {9.0781, 7.4000}})
	if errs := cfg.Validate(); len(errs) != 0 {
		t.Errorf("overlapping exclusions rejected: %v", errs)
	}
}

// Zero must not become "minus zero", which JSON would show as -0.
func TestClearanceOnAnExclusionEdgeIsPlainZero(t *testing.T) {
	f := &Fence{
		cfg:        Config{AltMaxM: 120},
		inclusion:  []geo.Point{{X: 0, Y: 0}, {X: 600, Y: 0}, {X: 600, Y: 450}, {X: 0, Y: 450}},
		exclusions: [][]geo.Point{{{X: 100, Y: 100}, {X: 200, Y: 100}, {X: 200, Y: 200}, {X: 100, Y: 200}}},
	}
	if c := f.evalLocal(geo.Point{X: 100, Y: 150}, 50).ClearanceM; c != 0 || math.Signbit(c) {
		t.Errorf("clearance = %v, want 0", c)
	}
}

func demoConfig(t *testing.T) Config {
	t.Helper()
	var cfg Config
	if err := json.Unmarshal(demoJSON, &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestValidate(t *testing.T) {
	// box is a rectangle inside the demo fence's lower leg, away from E0..E3.
	box := func(south, west, north, east float64) []LatLon {
		return []LatLon{{south, west}, {south, east}, {north, east}, {north, west}}
	}
	circle := func(n int) []LatLon {
		var out []LatLon
		for i := range n {
			a := 2 * math.Pi * float64(i) / float64(n)
			out = append(out, LatLon{9 + 0.01*math.Sin(a), 7 + 0.01*math.Cos(a)})
		}
		return out
	}
	only := func(inclusion []LatLon) func(*Config) {
		return func(c *Config) { c.Inclusion, c.Exclusion = inclusion, nil }
	}
	tests := []struct {
		name   string
		change func(*Config)
		want   []error // the kinds that must be reported, and no others
	}{
		{"demo fence", func(c *Config) {}, nil},
		{"no exclusions", func(c *Config) { c.Exclusion = nil }, nil},
		{"with a floor", func(c *Config) { c.AltMinM = ptr(5) }, nil},
		{"triangle", only([]LatLon{{9, 7}, {9, 7.01}, {9.01, 7}}), nil},
		{"70 vertices", only(circle(70)), nil},
		{"zero margins", func(c *Config) { c.WarnMarginM, c.HysteresisM = 0, 0 }, nil},

		{"no inclusion", only(nil), []error{ErrVertexCount}},
		{"2 vertices", only([]LatLon{{9, 7}, {9, 7.01}}), []error{ErrVertexCount}},
		{"71 vertices", only(circle(71)), []error{ErrVertexCount}},
		{"exclusion with 2 vertices", func(c *Config) { c.Exclusion = [][]LatLon{{{9.077, 7.403}, {9.077, 7.4031}}} }, []error{ErrVertexCount}},

		{"NaN vertex", func(c *Config) { c.Inclusion[2][0] = math.NaN() }, []error{ErrCoordinate}},
		{"infinite vertex", func(c *Config) { c.Inclusion[2][1] = math.Inf(1) }, []error{ErrCoordinate}},
		{"longitude 181", func(c *Config) { c.Inclusion[2][1] = 181 }, []error{ErrCoordinate}},
		{"too near the pole", only(box(85.001, 7, 85.002, 7.001)), []error{ErrCoordinate}},

		{"repeated vertex", func(c *Config) { c.Inclusion = slices.Insert(c.Inclusion, 1, c.Inclusion[0]) }, []error{ErrDuplicateVertex}},
		{"first vertex repeated at the end", func(c *Config) { c.Inclusion = append(c.Inclusion, c.Inclusion[0]) }, []error{ErrDuplicateVertex}},

		{"bow tie", only([]LatLon{{9, 7}, {9.01, 7.01}, {9, 7.01}, {9.01, 7}}), []error{ErrSelfIntersection}},
		{"edge through a vertex", only([]LatLon{{9, 7}, {9, 7.02}, {9.01, 7.02}, {9, 7.01}, {9.01, 7}}), []error{ErrSelfIntersection}},
		{"spike that folds back", only([]LatLon{{9, 7}, {9, 7.02}, {9, 7.01}, {9.01, 7}}), []error{ErrSelfIntersection}},
		{"flat triangle", only([]LatLon{{9, 7}, {9, 7.01}, {9, 7.02}}), []error{ErrSelfIntersection}},

		{"exclusion crosses the fence", func(c *Config) { c.Exclusion = [][]LatLon{box(9.0770, 7.4035, 9.0775, 7.4045)} }, []error{ErrExclusionOutside}},
		{"exclusion in the notch", func(c *Config) { c.Exclusion = [][]LatLon{box(9.0790, 7.4020, 9.0795, 7.4025)} }, []error{ErrExclusionOutside}},
		{"exclusion around the fence", func(c *Config) { c.Exclusion = [][]LatLon{box(9.07, 7.39, 9.09, 7.41)} }, []error{ErrExclusionOutside}},
		// Every vertex of this triangle is inside the fence, but its long edge cuts
		// across the notch. Checking only the vertices would accept it.
		{"exclusion edge cuts the notch", func(c *Config) {
			c.Exclusion = [][]LatLon{{{9.0804, 7.4012}, {9.0786, 7.4012}, {9.0786, 7.4039}}}
		}, []error{ErrExclusionOutside}},

		{"floor above ceiling", func(c *Config) { c.AltMinM = ptr(121) }, []error{ErrAltitudeLimits}},
		{"floor equals ceiling", func(c *Config) { c.AltMinM = ptr(120) }, []error{ErrAltitudeLimits}},
		{"ceiling NaN", func(c *Config) { c.AltMaxM = math.NaN() }, []error{ErrAltitudeLimits}},

		{"negative margin", func(c *Config) { c.WarnMarginM = -1 }, []error{ErrParameter}},
		{"NaN hysteresis", func(c *Config) { c.HysteresisM = math.NaN() }, []error{ErrParameter}},
		{"zero clear ticks", func(c *Config) { c.ClearTicks = 0 }, []error{ErrParameter}},
		{"zero unknown clear ticks", func(c *Config) { c.UnknownClearTicks = 0 }, []error{ErrParameter}},

		{"19.9 km wide", only(box(0, 7, 0.01, 7.17896)), nil},
		{"20.1 km wide", only(box(0, 7, 0.01, 7.18077)), []error{ErrExtent}},
		{"20.1 km tall", only(box(0, 7, 0.18077, 7.01)), []error{ErrExtent}},
		{"crosses the antimeridian", only(box(9, -179.99, 9.01, 179.99)), []error{ErrExtent}},

		{"everything wrong at once", func(c *Config) {
			c.Inclusion[0] = LatLon{math.NaN(), 0}
			c.Exclusion[0] = c.Exclusion[0][:2]
			c.AltMinM = ptr(500)
			c.ClearTicks = 0
		}, []error{ErrCoordinate, ErrVertexCount, ErrAltitudeLimits, ErrParameter}},
	}
	kinds := []error{ErrVertexCount, ErrCoordinate, ErrDuplicateVertex, ErrSelfIntersection,
		ErrExclusionOutside, ErrAltitudeLimits, ErrParameter, ErrExtent}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := demoConfig(t)
			tt.change(&cfg)
			errs := cfg.Validate()
			for _, kind := range kinds {
				got := slices.ContainsFunc(errs, func(e error) bool { return errors.Is(e, kind) })
				if want := slices.Contains(tt.want, kind); got != want {
					t.Errorf("reported %q = %v, want %v (all errors: %v)", kind, got, want, errs)
				}
			}
			if _, err := New(cfg); (err == nil) != (len(tt.want) == 0) {
				t.Errorf("New: err = %v", err)
			}
		})
	}
}

// A typo in a config key must not silently leave a limit at zero.
func TestParseRejectsUnknownKeysAndGarbage(t *testing.T) {
	for _, bad := range []string{`{"alt_maxx_m":120}`, `nope`, ``} {
		if _, err := parse([]byte(bad)); err == nil {
			t.Errorf("parse(%q) accepted it", bad)
		}
	}
}

func TestNoExclusionsEncodesAsAnEmptyList(t *testing.T) {
	cfg := demoConfig(t)
	cfg.Exclusion = nil
	f, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if f.Config().Exclusion == nil {
		t.Error("Exclusion is nil, which clients would receive as null")
	}
}
