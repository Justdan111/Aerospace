package fence

import (
	"encoding/binary"
	"errors"
	"math"
	"testing"

	"geofencemonitor/backend/internal/geo"
)

type corner struct{ lat, lon int64 } // whole steps of 1e-6 degrees, about 11 cm

// crossing is a second opinion on self-intersection, in exact whole-number
// arithmetic and without tolerances. It looks only for edges that properly cross,
// which no tolerance may excuse. (Scaling the axes, as the projection does, cannot
// make or undo a crossing.)
func crossing(poly []corner) bool {
	side := func(a, b, c corner) int {
		v := (b.lon-a.lon)*(c.lat-a.lat) - (b.lat-a.lat)*(c.lon-a.lon)
		switch {
		case v > 0:
			return 1
		case v < 0:
			return -1
		}
		return 0
	}
	n := len(poly)
	for i := range n {
		for j := i + 1; j < n; j++ {
			a, b, c, d := poly[i], poly[(i+1)%n], poly[j], poly[(j+1)%n]
			if side(a, b, c)*side(a, b, d) < 0 && side(c, d, a)*side(c, d, b) < 0 {
				return true
			}
		}
	}
	return false
}

func configOf(inclusion []corner) Config {
	cfg := Config{Name: "fuzz", AltMaxM: 120, WarnMarginM: 40, HysteresisM: 10, ClearTicks: 5, UnknownClearTicks: 3}
	for _, c := range inclusion {
		cfg.Inclusion = append(cfg.Inclusion, LatLon{9 + float64(c.lat)/1e6, 7 + float64(c.lon)/1e6})
	}
	return cfg
}

// cornersFrom turns fuzz data into corners within about 3.6 km of 9,7.
func cornersFrom(data []byte) []corner {
	var out []corner
	for ; len(data) >= 4 && len(out) < 80; data = data[4:] {
		out = append(out, corner{int64(int16(binary.LittleEndian.Uint16(data))), int64(int16(binary.LittleEndian.Uint16(data[2:])))})
	}
	return out
}

// Random polygons are either refused, or give sensible answers everywhere.
func FuzzPolygon(f *testing.F) {
	add := func(corners ...int16) {
		var data []byte
		for _, v := range corners {
			data = binary.LittleEndian.AppendUint16(data, uint16(v))
		}
		f.Add(data, int16(500), int16(500))
	}
	add(0, 0, 0, 1000, 1000, 1000, 1000, 0)                     // square
	add(0, 0, 1000, 1000, 1000, 0, 0, 1000)                     // bow tie
	add(0, 0, 0, 1000, 500, 1000, 500, 500, 1000, 500, 1000, 0) // L
	add(0, 0, 0, 1000, 0, 500, 1000, 500)                       // folds back
	add(0, 0, 0, 1000)                                          // two corners
	add(0, 0, 0, 0, 0, 0)                                       // one point
	add(0, 0, 1000, 400, 0, 800, 800, 0, 800, 1000)             // star
	f.Fuzz(func(t *testing.T, data []byte, lat, lon int16) {
		corners := cornersFrom(data)
		fc, err := New(configOf(corners))
		if err != nil {
			return
		}
		if crossing(corners) {
			t.Fatalf("accepted a polygon that crosses itself: %v", corners)
		}
		got := fc.Eval(9+float64(lat)/1e6, 7+float64(lon)/1e6, 50)
		if math.IsNaN(got.ClearanceM) || math.IsInf(got.ClearanceM, 0) {
			t.Fatalf("clearance %v", got.ClearanceM)
		}
		if (got.ClearanceM < -geo.Eps) != (len(got.Reasons) > 0) {
			t.Fatalf("clearance %v with reasons %v", got.ClearanceM, got.Reasons)
		}
		// No position may be further inside than the fence is wide.
		if got.ClearanceM > 4000 {
			t.Fatalf("clearance %v m", got.ClearanceM)
		}
		for _, c := range corners { // corners are on the boundary, so there is no room left
			if r := fc.Eval(9+float64(c.lat)/1e6, 7+float64(c.lon)/1e6, 50); math.Abs(r.ClearanceM) > 1e-3 {
				t.Fatalf("clearance %v m at a corner", r.ClearanceM)
			}
		}
	})
}

// A star whose corners are joined in every-other order always crosses itself, however
// it is stretched. Every one must be refused, and for that reason.
func FuzzStarIsRefused(f *testing.F) {
	f.Add(uint8(5), int16(1000), int16(1000))
	f.Add(uint8(31), int16(3), int16(-20000))
	f.Fuzz(func(t *testing.T, points uint8, height, width int16) {
		n := int(points)%34*2 + 5 // odd, 5..71, so that skipping one visits them all
		if math.Abs(float64(height)) < 1000 || math.Abs(float64(width)) < 1000 {
			return // corners would fall together
		}
		var star []corner
		for i := range n {
			angle := 2 * math.Pi * float64(i*2%n) / float64(n)
			star = append(star, corner{int64(math.Round(float64(height) * math.Sin(angle))), int64(math.Round(float64(width) * math.Cos(angle)))})
		}
		_, err := New(configOf(star))
		if n > maxVertices {
			if !errors.Is(err, ErrVertexCount) {
				t.Fatalf("%d corners: %v", n, err)
			}
			return
		}
		if !errors.Is(err, ErrSelfIntersection) {
			t.Fatalf("a star with %d points gave %v", n, err)
		}
	})
}
