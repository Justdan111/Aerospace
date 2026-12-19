package telemetry

import (
	"errors"
	"math"
	"testing"
)

func ptr(v float64) *float64 { return &v }

// near reports whether got is within tol of want. NaN is never near anything.
func near(got, want, tol float64) bool { return math.Abs(got-want) <= tol }

func TestFromWireConvertsUnits(t *testing.T) {
	tests := []struct {
		name string
		wire WireFrame
		want Frame
	}{
		{
			name: "typical cruise",
			wire: WireFrame{
				TimeBootMs: 201500, LatE7: 90774000, LonE7: 74041000, AltMM: 410000, RelAltMM: 50000,
				VxCms: 300, VyCms: 950, VzCms: 0, HdgCdeg: 7250, FixType: 3, Sats: 14,
			},
			want: Frame{
				TBootMs: 201500, Lat: 9.0774, Lon: 7.4041, RelAltM: 50,
				VNorth: 3, VEast: 9.5, VDown: 0, HeadingDeg: ptr(72.5), Fix: 3, Sats: 14,
			},
		},
		{
			name: "south-west quadrant, below home, flying south-west",
			wire: WireFrame{LatE7: -337654321, LonE7: -1512345678, RelAltMM: -1500, VxCms: -123, VyCms: -456, HdgCdeg: 35999, FixType: 4},
			want: Frame{Lat: -33.7654321, Lon: -151.2345678, RelAltM: -1.5, VNorth: -1.23, VEast: -4.56, HeadingDeg: ptr(359.99), Fix: 4},
		},
		{
			name: "largest legal coordinates and int16 velocities",
			wire: WireFrame{TimeBootMs: math.MaxUint32, LatE7: 900000000, LonE7: 1800000000, RelAltMM: math.MaxInt32, VxCms: math.MaxInt16, VyCms: math.MinInt16, VzCms: math.MaxInt16, HdgCdeg: 0, FixType: 255, Sats: 255},
			want: Frame{TBootMs: math.MaxUint32, Lat: 90, Lon: 180, RelAltM: 2147483.647, VNorth: 327.67, VEast: -327.68, VDown: 327.67, HeadingDeg: ptr(0), Fix: 255, Sats: 255},
		},
		{
			name: "smallest legal coordinates",
			wire: WireFrame{LatE7: -900000000, LonE7: -1800000000, RelAltMM: math.MinInt32, HdgCdeg: 18000},
			want: Frame{Lat: -90, Lon: -180, RelAltM: -2147483.648, HeadingDeg: ptr(180)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := FromWire(tt.wire)
			if err != nil {
				t.Fatalf("FromWire: %v", err)
			}
			checks := []struct {
				field     string
				got, want float64
			}{
				{"Lat", got.Lat, tt.want.Lat},
				{"Lon", got.Lon, tt.want.Lon},
				{"RelAltM", got.RelAltM, tt.want.RelAltM},
				{"VNorth", got.VNorth, tt.want.VNorth},
				{"VEast", got.VEast, tt.want.VEast},
				{"VDown", got.VDown, tt.want.VDown},
			}
			for _, c := range checks {
				if !near(c.got, c.want, 1e-9) {
					t.Errorf("%s = %v, want %v", c.field, c.got, c.want)
				}
			}
			if got.HeadingDeg == nil || !near(*got.HeadingDeg, *tt.want.HeadingDeg, 1e-9) {
				t.Errorf("HeadingDeg = %v, want %v", got.HeadingDeg, *tt.want.HeadingDeg)
			}
			if got.TBootMs != tt.want.TBootMs || got.Fix != tt.want.Fix || got.Sats != tt.want.Sats {
				t.Errorf("boot/fix/sats = %d/%d/%d, want %d/%d/%d",
					got.TBootMs, got.Fix, got.Sats, tt.want.TBootMs, tt.want.Fix, tt.want.Sats)
			}
		})
	}
}

// The classic bug: MAVLink vz is positive DOWN, so a climb is NEGATIVE.
func TestVzIsDownPositiveInBothDirections(t *testing.T) {
	tests := []struct {
		name  string
		vz    int16
		vdown float64
	}{
		{"climb at 2 m/s is negative", -200, -2},
		{"descend at 2 m/s is positive", 200, 2},
		{"level", 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := FromWire(WireFrame{VzCms: tt.vz, HdgCdeg: HeadingUnknown})
			if err != nil {
				t.Fatal(err)
			}
			if !near(f.VDown, tt.vdown, 1e-9) {
				t.Errorf("wire→domain: VDown = %v, want %v", f.VDown, tt.vdown)
			}
			w, err := ToWire(Frame{VDown: tt.vdown}, 0)
			if err != nil {
				t.Fatal(err)
			}
			if w.VzCms != tt.vz {
				t.Errorf("domain→wire: VzCms = %v, want %v", w.VzCms, tt.vz)
			}
		})
	}
}

func TestHeadingUnknownIsNilNotZero(t *testing.T) {
	f, err := FromWire(WireFrame{HdgCdeg: 65535})
	if err != nil {
		t.Fatal(err)
	}
	if f.HeadingDeg != nil {
		t.Errorf("HeadingDeg = %v, want nil: 0 would mean a real heading of due north", *f.HeadingDeg)
	}
	w, err := ToWire(Frame{HeadingDeg: nil}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if w.HdgCdeg != 65535 {
		t.Errorf("HdgCdeg = %d, want 65535", w.HdgCdeg)
	}
}

func TestFromWireRejectsImpossibleHeading(t *testing.T) {
	for _, hdg := range []uint16{36000, 40000, 65534} {
		if _, err := FromWire(WireFrame{HdgCdeg: hdg}); !errors.Is(err, ErrHeading) {
			t.Errorf("hdg %d: err = %v, want ErrHeading", hdg, err)
		}
	}
}

func TestToWireRoundsToNearest(t *testing.T) {
	w, err := ToWire(Frame{
		TBootMs: 400, Lat: 9.07740006, Lon: -7.40410006, RelAltM: 49.9996,
		VNorth: 1.239, VEast: -1.239, VDown: -0.389, HeadingDeg: ptr(12.349), Fix: 3, Sats: 14,
	}, 360)
	if err != nil {
		t.Fatal(err)
	}
	want := WireFrame{
		TimeBootMs: 400, LatE7: 90774001, LonE7: -74041001, AltMM: 410000, RelAltMM: 50000,
		VxCms: 124, VyCms: -124, VzCms: -39, HdgCdeg: 1235, FixType: 3, Sats: 14,
	}
	if w != want {
		t.Errorf("ToWire =\n %+v, want\n %+v", w, want)
	}
}

// 359.996° rounds to 36000 cdeg, which is not a legal wire value. It must wrap to 0.
func TestToWireHeadingWrapsAtNorth(t *testing.T) {
	w, err := ToWire(Frame{HeadingDeg: ptr(359.996)}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if w.HdgCdeg != 0 {
		t.Errorf("HdgCdeg = %d, want 0", w.HdgCdeg)
	}
}

func TestToWireRejectsUnrepresentableValues(t *testing.T) {
	tests := []struct {
		name  string
		frame Frame
	}{
		{"NaN latitude", Frame{Lat: math.NaN()}},
		{"+Inf longitude", Frame{Lon: math.Inf(1)}},
		{"-Inf altitude", Frame{RelAltM: math.Inf(-1)}},
		{"latitude overflows int32", Frame{Lat: 215}},
		{"velocity overflows int16", Frame{VNorth: 327.68}},
		{"NaN velocity", Frame{VDown: math.NaN()}},
		{"NaN heading", Frame{HeadingDeg: ptr(math.NaN())}},
		{"heading 360", Frame{HeadingDeg: ptr(360)}},
		{"negative heading", Frame{HeadingDeg: ptr(-1)}},
		{"negative fix", Frame{Fix: -1}},
		{"sats overflow uint8", Frame{Sats: 256}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if w, err := ToWire(tt.frame, 0); err == nil {
				t.Errorf("ToWire accepted it and produced %+v", w)
			}
		})
	}
}

// SPEC §1.3: deg → E7 → deg must be within 5e-8° (about 5 mm).
func TestDegreeRoundTripError(t *testing.T) {
	const limit = 5e-8
	const slack = 1e-13 // float64 representation error near 180, far below the limit
	worst := 0.0
	for lon := -180.0; lon <= 180; lon += 0.0137731 {
		lat := lon / 2
		w, err := ToWire(Frame{Lat: lat, Lon: lon}, 0)
		if err != nil {
			t.Fatal(err)
		}
		f, err := FromWire(w)
		if err != nil {
			t.Fatal(err)
		}
		worst = max(worst, math.Abs(f.Lat-lat), math.Abs(f.Lon-lon))
	}
	if worst > limit+slack {
		t.Errorf("worst round-trip error %.3g°, limit %.3g°", worst, limit)
	}
	t.Logf("worst round-trip error: %.3g° (limit %.3g°)", worst, limit)
}
