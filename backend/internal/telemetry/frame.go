// Package telemetry holds the vehicle data model: the MAVLink-shaped wire
// integers, the domain Frame the rest of the program uses, the conversions
// between them, and the check that decides whether a position can be trusted.
//
// It has no network, no clock and no goroutines (SPEC §1).
package telemetry

import (
	"errors"
	"fmt"
	"math"
)

// HeadingUnknown is the MAVLink sentinel for "heading not known".
const HeadingUnknown uint16 = 65535

// WireFrame mirrors MAVLink GLOBAL_POSITION_INT, plus the fix type and
// satellite count from GPS_RAW_INT (SPEC §1.1). It is exported so a future
// MAVLinkSource can fill it in directly.
type WireFrame struct {
	TimeBootMs uint32 // ms since vehicle boot
	LatE7      int32  // degrees × 1e7
	LonE7      int32  // degrees × 1e7
	AltMM      int32  // mm above mean sea level
	RelAltMM   int32  // mm above home; the fence altitude uses this one
	VxCms      int16  // cm/s north
	VyCms      int16  // cm/s east
	VzCms      int16  // cm/s DOWN-positive: a climb is negative
	HdgCdeg    uint16 // centidegrees 0..35999, or HeadingUnknown
	FixType    uint8  // 0-1 no fix, 2 2D, 3 3D, 4+ better
	Sats       uint8
}

// Frame is one telemetry sample in SI units (SPEC §1.2).
type Frame struct {
	TBootMs    uint32
	Lat, Lon   float64  // degrees
	RelAltM    float64  // metres above home
	VNorth     float64  // m/s
	VEast      float64  // m/s
	VDown      float64  // m/s, DOWN-positive: a climb is negative
	HeadingDeg *float64 // nil means unknown; 0 means due north
	Fix        int
	Sats       int

	// NewTrack is set by a source on the first frame after an operator deliberately
	// put the vehicle somewhere else (today only the simulator's scenario switch). The
	// engine then does not compare this one frame with the last, so the move is not
	// called an impossible jump (SPEC §5.3). Nothing on the wire sets it: FromWire
	// leaves it false, so a real autopilot can never use it to hide a jump.
	NewTrack bool `json:",omitempty"`
}

// Reasons a frame cannot be trusted. Callers compare with errors.Is.
var (
	ErrPosition = errors.New("position out of range")
	ErrNoFix    = errors.New("no 3D GPS fix")
	ErrAltitude = errors.New("altitude out of range")
	ErrSpeed    = errors.New("speed out of range")
	ErrHeading  = errors.New("heading out of range")
)

// Validate reports why the frame's position must not be trusted, or nil if it
// can be (SPEC §1.4). An untrusted frame is data, not a crash: it is still
// forwarded to clients, and from Phase 2 it drives the UNKNOWN state.
//
// Every test is written as !(in range) rather than (out of range) because all
// comparisons with NaN are false, so this form rejects NaN as well.
func (f Frame) Validate() error {
	if !(f.Lat >= -90 && f.Lat <= 90) || !(f.Lon >= -180 && f.Lon <= 180) {
		return fmt.Errorf("%w: lat %v lon %v", ErrPosition, f.Lat, f.Lon)
	}
	if f.Fix < 3 || f.Fix > math.MaxUint8 { // more than a byte can hold is not a fix type at all
		return fmt.Errorf("%w: fix type %d", ErrNoFix, f.Fix)
	}
	if !(f.RelAltM >= -500 && f.RelAltM <= 20000) {
		return fmt.Errorf("%w: %v m", ErrAltitude, f.RelAltM)
	}
	if speed := f.Speed(); !(speed <= 100) {
		return fmt.Errorf("%w: %v m/s", ErrSpeed, speed)
	}
	if f.HeadingDeg != nil && !validHeading(*f.HeadingDeg) {
		return fmt.Errorf("%w: %v°", ErrHeading, *f.HeadingDeg)
	}
	return nil
}

// Speed is how fast the vehicle moves in any direction, in m/s.
func (f Frame) Speed() float64 {
	return math.Sqrt(f.VNorth*f.VNorth + f.VEast*f.VEast + f.VDown*f.VDown)
}

func validHeading(deg float64) bool { return deg >= 0 && deg < 360 }
