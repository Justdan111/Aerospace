// Package geo is the flat-plane geometry under the geofence: projecting
// latitude and longitude to metres, point-in-polygon, and distance to edges.
// It is pure: no clock, no network, no state (SPEC §2, §3.2, §3.3).
package geo

import "math"

// Eps is how close to an edge, in metres, counts as being on it.
const Eps = 1e-6

const metresPerDegree = 6371008.8 * math.Pi / 180 // mean earth radius, SPEC §2

// Point is a position in metres: X east and Y north of some origin.
type Point struct{ X, Y float64 }

// Projection maps lat/lon to metres around a centre, treating the earth as flat
// there. The error is millimetres at fence scale and grows with distance, which
// is why fences are limited to 20 km.
type Projection struct {
	lat0, lon0 float64
	cosLat0    float64 // a degree of longitude shrinks towards the poles by this factor
}

// NewProjection returns a projection centred on (lat0, lon0), in degrees.
func NewProjection(lat0, lon0 float64) Projection {
	return Projection{lat0: lat0, lon0: lon0, cosLat0: math.Cos(lat0 * math.Pi / 180)}
}

// ToLocal converts degrees to metres from the centre.
func (p Projection) ToLocal(lat, lon float64) Point {
	return Point{
		X: (lon - p.lon0) * p.cosLat0 * metresPerDegree,
		Y: (lat - p.lat0) * metresPerDegree,
	}
}

// ToGeo is the inverse of ToLocal.
func (p Projection) ToGeo(pt Point) (lat, lon float64) {
	return p.lat0 + pt.Y/metresPerDegree, p.lon0 + pt.X/(metresPerDegree*p.cosLat0)
}

// SegDist is the distance from p to the segment a-b (not to the infinite line).
func SegDist(p, a, b Point) float64 {
	dx, dy := b.X-a.X, b.Y-a.Y
	lenSq := dx*dx + dy*dy
	if lenSq == 0 {
		return math.Hypot(p.X-a.X, p.Y-a.Y)
	}
	// t is how far along a-b the closest point lies, 0 at a and 1 at b. Clamping
	// it keeps that point on the segment.
	t := ((p.X-a.X)*dx + (p.Y-a.Y)*dy) / lenSq
	t = max(0, min(1, t))
	return math.Hypot(p.X-(a.X+t*dx), p.Y-(a.Y+t*dy))
}

// EdgeDist is the distance from p to the nearest edge of poly.
func EdgeDist(p Point, poly []Point) float64 {
	d := math.Inf(1)
	for i, a := range poly {
		d = min(d, SegDist(p, a, poly[(i+1)%len(poly)]))
	}
	return d
}

// RayInside reports whether p is inside poly, by counting how many edges a ray
// going east from p crosses: an odd number means inside.
//
// The comparison is half-open: an edge owns its lower end but not its upper one.
// So when the ray passes exactly through a vertex, of the two edges meeting
// there either one counts (the boundary really is crossed) or none or both (it
// is only touched), and the answer stays right. Horizontal edges never count.
//
// For a p on the boundary itself the answer is arbitrary; see SignedDistance.
func RayInside(p Point, poly []Point) bool {
	inside := false
	for i, a := range poly {
		b := poly[(i+1)%len(poly)]
		if (a.Y > p.Y) != (b.Y > p.Y) {
			crossX := a.X + (p.Y-a.Y)/(b.Y-a.Y)*(b.X-a.X)
			if p.X < crossX {
				inside = !inside
			}
		}
	}
	return inside
}

// SignedDistance is the horizontal clearance of SPEC §3.2: the distance in metres
// to the nearest edge of any polygon, positive where flight is allowed and
// negative where it is not. Within Eps of an edge it is exactly 0.
//
// outside and excluded say which rule is broken; both are false at 0.
func SignedDistance(p Point, inclusion []Point, exclusions [][]Point) (d float64, outside, excluded bool) {
	d = EdgeDist(p, inclusion)
	for _, ex := range exclusions {
		d = min(d, EdgeDist(p, ex))
	}
	if d <= Eps {
		return 0, false, false
	}
	outside = !RayInside(p, inclusion)
	for _, ex := range exclusions {
		excluded = excluded || RayInside(p, ex)
	}
	if outside || excluded {
		d = -d
	}
	return d, outside, excluded
}

// SegmentsTouch reports whether segments a-b and c-d cross, or come within Eps of
// each other at an end.
func SegmentsTouch(a, b, c, d Point) bool {
	if min(SegDist(a, c, d), SegDist(b, c, d), SegDist(c, a, b), SegDist(d, a, b)) <= Eps {
		return true
	}
	// They cross if each segment has its ends on opposite sides of the other.
	return (side(a, b, c) > 0) != (side(a, b, d) > 0) && (side(c, d, a) > 0) != (side(c, d, b) > 0)
}

// side is positive if p is to the left of the line from a to b, negative if it is
// to the right.
func side(a, b, p Point) float64 {
	return (b.X-a.X)*(p.Y-a.Y) - (b.Y-a.Y)*(p.X-a.X)
}
