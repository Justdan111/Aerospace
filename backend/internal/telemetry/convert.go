package telemetry

import (
	"fmt"
	"math"
)

// FromWire converts wire integers to a domain Frame (SPEC §1.3). It fails only
// for a heading that is neither 0..35999 nor HeadingUnknown; use Validate to
// decide whether the resulting position can be trusted.
func FromWire(w WireFrame) (Frame, error) {
	f := Frame{
		TBootMs: w.TimeBootMs,
		Lat:     float64(w.LatE7) / 1e7,
		Lon:     float64(w.LonE7) / 1e7,
		RelAltM: float64(w.RelAltMM) / 1000,
		VNorth:  float64(w.VxCms) / 100,
		VEast:   float64(w.VyCms) / 100,
		VDown:   float64(w.VzCms) / 100, // both sides are down-positive: no sign change
		Fix:     int(w.FixType),
		Sats:    int(w.Sats),
	}
	if w.HdgCdeg == HeadingUnknown {
		return f, nil // HeadingDeg stays nil
	}
	if w.HdgCdeg > 35999 {
		return Frame{}, fmt.Errorf("%w: %d cdeg", ErrHeading, w.HdgCdeg)
	}
	heading := float64(w.HdgCdeg) / 100
	f.HeadingDeg = &heading
	return f, nil
}

// ToWire converts a domain Frame to wire integers, rounding to the nearest
// unit. homeAltM is the home point's height above sea level, which the wire
// format needs for AltMM and Frame does not carry.
//
// It returns an error for anything the integers cannot hold. Go's conversion
// of NaN or an oversized float to an integer does not fail: it silently yields
// an implementation-defined number, so the check has to be explicit.
func ToWire(f Frame, homeAltM float64) (WireFrame, error) {
	hdg := HeadingUnknown
	if f.HeadingDeg != nil {
		if !validHeading(*f.HeadingDeg) {
			return WireFrame{}, fmt.Errorf("%w: %v°", ErrHeading, *f.HeadingDeg)
		}
		// 359.996° rounds up to 36000, which is illegal on the wire; wrap it to 0.
		hdg = uint16(math.Round(*f.HeadingDeg*100)) % 36000
	}
	if f.Fix < 0 || f.Fix > math.MaxUint8 || f.Sats < 0 || f.Sats > math.MaxUint8 {
		return WireFrame{}, fmt.Errorf("fix %d or sats %d does not fit in a uint8", f.Fix, f.Sats)
	}

	w := WireFrame{TimeBootMs: f.TBootMs, HdgCdeg: hdg, FixType: uint8(f.Fix), Sats: uint8(f.Sats)}
	for _, c := range []struct {
		name  string
		value float64
		dst   *int32
	}{
		{"lat", f.Lat * 1e7, &w.LatE7},
		{"lon", f.Lon * 1e7, &w.LonE7},
		{"alt", (homeAltM + f.RelAltM) * 1000, &w.AltMM},
		{"rel_alt", f.RelAltM * 1000, &w.RelAltMM},
	} {
		v, err := roundTo(c.name, c.value, math.MinInt32, math.MaxInt32)
		if err != nil {
			return WireFrame{}, err
		}
		*c.dst = int32(v)
	}
	for _, c := range []struct {
		name  string
		value float64
		dst   *int16
	}{
		{"vx", f.VNorth * 100, &w.VxCms},
		{"vy", f.VEast * 100, &w.VyCms},
		{"vz", f.VDown * 100, &w.VzCms},
	} {
		v, err := roundTo(c.name, c.value, math.MinInt16, math.MaxInt16)
		if err != nil {
			return WireFrame{}, err
		}
		*c.dst = int16(v)
	}
	return w, nil
}

// roundTo rounds v to the nearest whole number and checks it lies in [lo, hi].
// The !(...) form also rejects NaN.
func roundTo(name string, v, lo, hi float64) (float64, error) {
	r := math.Round(v)
	if !(r >= lo && r <= hi) {
		return 0, fmt.Errorf("%s = %v does not fit the wire format", name, v)
	}
	return r, nil
}
