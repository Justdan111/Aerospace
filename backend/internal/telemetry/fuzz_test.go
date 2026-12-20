package telemetry

import (
	"math"
	"testing"
)

// A frame that passes Validate must really be usable, whatever the numbers were.
func FuzzValidate(f *testing.F) {
	f.Add(9.0774, 7.4041, 50.0, 3.0, 9.5, -0.38, 72.5, true, 3)
	f.Add(math.NaN(), math.Inf(1), -10000.0, 1e308, -1e308, 0.0, 400.0, true, 0)
	f.Add(90.0, -180.0, 20000.0, 100.0, 0.0, 0.0, 360.0, false, 4)
	f.Fuzz(func(t *testing.T, lat, lon, alt, vn, ve, vd, hdg float64, hasHdg bool, fix int) {
		fr := Frame{Lat: lat, Lon: lon, RelAltM: alt, VNorth: vn, VEast: ve, VDown: vd, Fix: fix}
		if hasHdg {
			fr.HeadingDeg = &hdg
		}
		if fr.Validate() != nil {
			return
		}
		for _, v := range []float64{lat, lon, alt, vn, ve, vd} {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				t.Fatalf("accepted %+v", fr)
			}
		}
		if math.Abs(lat) > 90 || math.Abs(lon) > 180 || alt < -500 || alt > 20000 || fix < 3 ||
			math.Abs(vn) > 100 || math.Abs(ve) > 100 || math.Abs(vd) > 100 || (hasHdg && (math.IsNaN(hdg) || hdg < 0 || hdg >= 360)) {
			t.Fatalf("accepted %+v", fr)
		}
		// A trusted frame also survives the trip through the wire format.
		w, err := ToWire(fr, 360)
		if err != nil {
			t.Fatalf("%+v is valid but does not fit the wire: %v", fr, err)
		}
		back, err := FromWire(w)
		if err != nil || math.Abs(back.Lat-lat) > 5.1e-8 || math.Abs(back.Lon-lon) > 5.1e-8 {
			t.Fatalf("%+v came back as %+v, %v", fr, back, err)
		}
	})
}

// Any 11 integers give either an error or a frame whose fields are in their range. A
// caller that ignores the error holds a frame without a GPS fix, which is not trusted.
func FuzzFromWire(f *testing.F) {
	f.Add(uint32(201500), int32(90774000), int32(74041000), int32(410000), int32(50000), int16(300), int16(950), int16(-38), uint16(7250), uint8(3), uint8(14))
	f.Add(uint32(0), int32(math.MinInt32), int32(math.MaxInt32), int32(0), int32(-10000000), int16(math.MinInt16), int16(0), int16(0), uint16(40000), uint8(0), uint8(0))
	f.Fuzz(func(t *testing.T, ms uint32, lat, lon, alt, rel int32, vx, vy, vz int16, hdg uint16, fix, sats uint8) {
		fr, err := FromWire(WireFrame{ms, lat, lon, alt, rel, vx, vy, vz, hdg, fix, sats})
		if bad := hdg > 35999 && hdg != HeadingUnknown; bad != (err != nil) {
			t.Fatalf("heading %d: err = %v", hdg, err)
		}
		if err != nil && fr.Validate() == nil {
			t.Fatal("the frame that comes with an error is trusted")
		}
		if fr.HeadingDeg != nil && !validHeading(*fr.HeadingDeg) {
			t.Fatalf("heading %v", *fr.HeadingDeg)
		}
	})
}
