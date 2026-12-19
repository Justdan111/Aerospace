package telemetry

import (
	"errors"
	"math"
	"testing"
)

func goodFrame() Frame {
	return Frame{Lat: 9.0774, Lon: 7.4041, RelAltM: 50, VNorth: 10, HeadingDeg: ptr(0), Fix: 3, Sats: 14}
}

func TestValidate(t *testing.T) {
	nan, inf := math.NaN(), math.Inf(1)
	tests := []struct {
		name   string
		change func(*Frame)
		want   error // nil means the frame is trusted
	}{
		{"good frame", func(f *Frame) {}, nil},
		{"unknown heading is still a trusted position", func(f *Frame) { f.HeadingDeg = nil }, nil},

		{"lat +90", func(f *Frame) { f.Lat = 90 }, nil},
		{"lat -90", func(f *Frame) { f.Lat = -90 }, nil},
		{"lat above 90", func(f *Frame) { f.Lat = 90.0000001 }, ErrPosition},
		{"lat below -90", func(f *Frame) { f.Lat = -90.0000001 }, ErrPosition},
		{"lat NaN", func(f *Frame) { f.Lat = nan }, ErrPosition},
		{"lat +Inf", func(f *Frame) { f.Lat = inf }, ErrPosition},
		{"lon +180", func(f *Frame) { f.Lon = 180 }, nil},
		{"lon -180", func(f *Frame) { f.Lon = -180 }, nil},
		{"lon above 180", func(f *Frame) { f.Lon = 180.0000001 }, ErrPosition},
		{"lon NaN", func(f *Frame) { f.Lon = nan }, ErrPosition},
		{"lon -Inf", func(f *Frame) { f.Lon = -inf }, ErrPosition},

		{"fix 2 (2D) is not enough", func(f *Frame) { f.Fix = 2 }, ErrNoFix},
		{"fix 0", func(f *Frame) { f.Fix = 0 }, ErrNoFix},
		{"fix 4", func(f *Frame) { f.Fix = 4 }, nil},

		{"fix 266 does not exist", func(f *Frame) { f.Fix = 266 }, ErrNoFix},

		{"alt -500", func(f *Frame) { f.RelAltM = -500 }, nil},
		{"alt below -500", func(f *Frame) { f.RelAltM = -500.001 }, ErrAltitude},
		{"alt 20000", func(f *Frame) { f.RelAltM = 20000 }, nil},
		{"alt above 20000", func(f *Frame) { f.RelAltM = 20000.001 }, ErrAltitude},
		{"alt NaN", func(f *Frame) { f.RelAltM = nan }, ErrAltitude},

		{"speed exactly 100", func(f *Frame) { f.VNorth, f.VEast, f.VDown = 60, 80, 0 }, nil},
		{"speed is the 3D magnitude", func(f *Frame) { f.VNorth, f.VEast, f.VDown = 60, 80, 10 }, ErrSpeed},
		{"speed NaN", func(f *Frame) { f.VEast = nan }, ErrSpeed},
		{"speed Inf", func(f *Frame) { f.VDown = -inf }, ErrSpeed},

		{"heading NaN", func(f *Frame) { f.HeadingDeg = ptr(nan) }, ErrHeading},
		{"heading 360", func(f *Frame) { f.HeadingDeg = ptr(360) }, ErrHeading},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := goodFrame()
			tt.change(&f)
			err := f.Validate()
			if !errors.Is(err, tt.want) {
				t.Errorf("Validate() = %v, want %v", err, tt.want)
			}
		})
	}
}
