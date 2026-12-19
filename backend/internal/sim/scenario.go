package sim

// waypoint is a point to fly through.
type waypoint struct {
	lat, lon float64 // degrees
	relAltM  float64 // metres above home
}

// scenario is a scripted flight: a closed loop of waypoints flown at constant
// speed. Phase 2 adds the breach scenarios of SPEC §10.
type scenario struct {
	waypoints []waypoint
	speedMps  float64
	noiseM    float64 // standard deviation of the simulated GPS error, per axis
}

var scenarios = map[string]scenario{
	// A 260 × 120 m rectangle in the lower leg of the demo fence, flown
	// anticlockwise. SPEC §3.5 gives the fence: measured from its SW corner
	// (9.076500, 7.398600) the rectangle spans 270..530 m east and 65..185 m
	// north, which keeps it 64 m or more from every edge (SPEC §10 asks for 60).
	// The altitude changes so that the stream contains real climbs and
	// descents; it stays 60 m under the 120 m ceiling.
	"patrol": {
		waypoints: []waypoint{
			{9.077085, 7.401059, 40},
			{9.077085, 7.403427, 60},
			{9.078164, 7.403427, 60},
			{9.078164, 7.401059, 40},
		},
		speedMps: 10,
		noiseM:   0.3,
	},
}
