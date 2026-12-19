package geo

import (
	"math"
	"testing"
)

// SPEC §3.4, in local metres.
var (
	lShape    = []Point{{0, 0}, {600, 0}, {600, 250}, {300, 250}, {300, 450}, {0, 450}}
	square    = []Point{{100, 100}, {200, 100}, {200, 200}, {100, 200}}
	exclusion = [][]Point{square}
)

// SPEC §3.5: the demo fence, as lat/lon.
var demoVertices = []struct {
	name     string
	lat, lon float64
	// planar is the §3.4 vertex this was made from. The published coordinates
	// are rounded to 6 decimals (about 0.11 m), so it only matches roughly.
	planar Point
}{
	{"V0", 9.076500, 7.398600, Point{0, 0}},
	{"V1", 9.076500, 7.404064, Point{600, 0}},
	{"V2", 9.078748, 7.404064, Point{600, 250}},
	{"V3", 9.078748, 7.401332, Point{300, 250}},
	{"V4", 9.080547, 7.401332, Point{300, 450}},
	{"V5", 9.080547, 7.398600, Point{0, 450}},
	{"E0", 9.077399, 7.399511, Point{100, 100}},
	{"E1", 9.077399, 7.400421, Point{200, 100}},
	{"E2", 9.078299, 7.400421, Point{200, 200}},
	{"E3", 9.078299, 7.399511, Point{100, 200}},
}

func TestProjectionAgainstDemoFence(t *testing.T) {
	proj := NewProjection(9.0785235, 7.401332) // bounding-box centre, SPEC §3.5
	sw := proj.ToLocal(9.076500, 7.398600)
	for _, v := range demoVertices {
		t.Run(v.name, func(t *testing.T) {
			p := proj.ToLocal(v.lat, v.lon)
			got := Point{p.X - sw.X, p.Y - sw.Y}
			if d := math.Hypot(got.X-v.planar.X, got.Y-v.planar.Y); d > 0.2 {
				t.Errorf("projects to (%.3f, %.3f), %.3f m from planar (%v, %v)", got.X, got.Y, d, v.planar.X, v.planar.Y)
			}
			lat, lon := proj.ToGeo(p)
			back := proj.ToLocal(lat, lon)
			if d := math.Hypot(back.X-p.X, back.Y-p.Y); d > 0.05 {
				t.Errorf("round trip moved it %.6f m, want at most 0.05", d)
			}
			if math.Abs(lat-v.lat) > 1e-9 || math.Abs(lon-v.lon) > 1e-9 {
				t.Errorf("ToGeo = %.9f, %.9f, want %.6f, %.6f", lat, lon, v.lat, v.lon)
			}
		})
	}
}

// SPEC §2 claims 0.003 m of error against haversine between demo vertices.
func TestProjectionErrorAgainstHaversine(t *testing.T) {
	proj := NewProjection(9.0785235, 7.401332)
	worst := 0.0
	for _, a := range demoVertices {
		for _, b := range demoVertices {
			pa, pb := proj.ToLocal(a.lat, a.lon), proj.ToLocal(b.lat, b.lon)
			flat := math.Hypot(pa.X-pb.X, pa.Y-pb.Y)
			worst = max(worst, math.Abs(flat-haversine(a.lat, a.lon, b.lat, b.lon)))
		}
	}
	t.Logf("worst error between any two vertices: %.4f m", worst)
	if worst > 0.0035 {
		t.Errorf("worst error %.4f m, SPEC §2 says 0.003", worst)
	}
}

func haversine(lat1, lon1, lat2, lon2 float64) float64 {
	const r, rad = 6371008.8, math.Pi / 180
	sLat, sLon := math.Sin((lat2-lat1)*rad/2), math.Sin((lon2-lon1)*rad/2)
	return 2 * r * math.Asin(math.Sqrt(sLat*sLat+math.Cos(lat1*rad)*math.Cos(lat2*rad)*sLon*sLon))
}

func TestSegDist(t *testing.T) {
	a, b := Point{0, 0}, Point{10, 0}
	tests := []struct {
		name string
		p    Point
		want float64
	}{
		{"beside the middle", Point{5, 3}, 3},
		{"on the segment", Point{4, 0}, 0},
		{"at an end", Point{10, 0}, 0},
		{"past b: distance to the end, not the infinite line", Point{13, 4}, 5},
		{"past a", Point{-3, -4}, 5},
		{"in line with it but past the end", Point{12, 0}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SegDist(tt.p, a, b); math.Abs(got-tt.want) > 1e-12 {
				t.Errorf("SegDist = %v, want %v", got, tt.want)
			}
			if got := SegDist(tt.p, b, a); math.Abs(got-tt.want) > 1e-12 {
				t.Errorf("reversed segment: SegDist = %v, want %v", got, tt.want)
			}
		})
	}
	if got := SegDist(Point{3, 4}, a, a); got != 5 {
		t.Errorf("zero-length segment: SegDist = %v, want 5", got)
	}
}

// windingInside is the independent second opinion on RayInside. It adds up the
// angle the polygon turns through as seen from p: a full turn when p is
// inside, nothing when it is outside. It shares no idea and no code with ray
// casting, and only exists to check it.
func windingInside(p Point, poly []Point) bool {
	total := 0.0
	for i, a := range poly {
		b := poly[(i+1)%len(poly)]
		ax, ay, bx, by := a.X-p.X, a.Y-p.Y, b.X-p.X, b.Y-p.Y
		total += math.Atan2(ax*by-ay*bx, ax*bx+ay*by)
	}
	return math.Abs(total) > math.Pi
}

// A 5 m grid is aligned with every vertex, so many of its rays pass exactly
// through vertices and along edges: the cases where ray casting goes wrong.
func TestRayAgreesWithWindingOnAGrid(t *testing.T) {
	polygons := map[string][]Point{
		"L-shape": lShape,
		"square":  square,
		// Slanted edges, a spike and a reflex vertex, on grid coordinates.
		"star-ish": {{0, 0}, {300, 50}, {600, 0}, {450, 225}, {600, 450}, {300, 300}, {0, 450}, {100, 225}},
	}
	for name, poly := range polygons {
		t.Run(name, func(t *testing.T) {
			reversed := make([]Point, len(poly))
			for i, p := range poly {
				reversed[len(poly)-1-i] = p
			}
			checked, inside, onEdge := 0, 0, 0
			for x := -100.0; x <= 700; x += 5 {
				for y := -100.0; y <= 550; y += 5 {
					p := Point{x, y}
					if EdgeDist(p, poly) <= Eps { // on the boundary neither answer is right
						onEdge++
						continue
					}
					checked++
					want := windingInside(p, poly)
					if want {
						inside++
					}
					if RayInside(p, poly) != want || RayInside(p, reversed) != want {
						t.Fatalf("(%v, %v): ray %v, reversed ray %v, winding %v", x, y, RayInside(p, poly), RayInside(p, reversed), want)
					}
				}
			}
			if inside == 0 || onEdge == 0 {
				t.Fatalf("grid is not a real test: %d inside, %d on edges", inside, onEdge)
			}
			t.Logf("0 disagreements over %d points (%d inside); %d on the boundary skipped", checked, inside, onEdge)
		})
	}
}

func TestSignedDistance(t *testing.T) {
	tests := []struct {
		name              string
		p                 Point
		want              float64
		outside, excluded bool
	}{
		{"deep inside lower leg", Point{400, 50}, 50, false, false},
		{"in the notch", Point{450, 350}, -100, true, false},
		{"centre of the exclusion", Point{150, 150}, -50, false, true},
		{"nearest edge belongs to the exclusion", Point{230, 150}, 30, false, false},
		{"inside the exclusion near its edge", Point{195, 150}, -5, false, true},
		{"on the inclusion boundary", Point{300, 350}, 0, false, false},
		{"on the exclusion boundary", Point{200, 150}, 0, false, false},
		{"within eps of the boundary, outside", Point{600.0000005, 100}, 0, false, false},
		{"just beyond eps, outside", Point{600.00001, 100}, -0.00001, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, outside, excluded := SignedDistance(tt.p, lShape, exclusion)
			if math.Abs(d-tt.want) > 1e-9 || outside != tt.outside || excluded != tt.excluded {
				t.Errorf("got %v outside=%v excluded=%v, want %v %v %v", d, outside, excluded, tt.want, tt.outside, tt.excluded)
			}
		})
	}
}

func TestSegmentsTouch(t *testing.T) {
	tests := []struct {
		name       string
		a, b, c, d Point
		want       bool
	}{
		{"crossing", Point{0, 0}, Point{10, 10}, Point{0, 10}, Point{10, 0}, true},
		{"parallel", Point{0, 0}, Point{10, 0}, Point{0, 1}, Point{10, 1}, false},
		{"would cross if longer", Point{0, 0}, Point{1, 1}, Point{0, 10}, Point{10, 0}, false},
		{"T-junction", Point{0, 0}, Point{10, 0}, Point{5, 0}, Point{5, 9}, true},
		{"overlapping on one line", Point{0, 0}, Point{10, 0}, Point{5, 0}, Point{20, 0}, true},
		{"on one line but apart", Point{0, 0}, Point{10, 0}, Point{11, 0}, Point{20, 0}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SegmentsTouch(tt.a, tt.b, tt.c, tt.d); got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
			if got := SegmentsTouch(tt.d, tt.c, tt.b, tt.a); got != tt.want {
				t.Errorf("swapped: got %v, want %v", got, tt.want)
			}
		})
	}
}
