package fence

import (
	"errors"

	"geofencemonitor/backend/internal/geo"
)

// Reason says which rule a position breaks.
type Reason string

const (
	OutsideInclusion Reason = "OUTSIDE_INCLUSION"
	InsideExclusion  Reason = "INSIDE_EXCLUSION"
	AltMax           Reason = "ALT_MAX"
	AltMin           Reason = "ALT_MIN"
)

// Fence is a validated config, projected to metres and ready to evaluate
// positions. It never changes after New, so any goroutine may use it.
type Fence struct {
	cfg        Config
	proj       geo.Projection
	inclusion  []geo.Point
	exclusions [][]geo.Point
}

// Result is the verdict on one position.
type Result struct {
	ClearanceM float64  // metres of room left; negative means a rule is broken
	Reasons    []Reason // every broken rule; empty, never nil, when none is
}

// New validates cfg and builds a Fence. The error joins every problem found.
func New(cfg Config) (*Fence, error) {
	if errs := cfg.Validate(); len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	if cfg.Exclusion == nil {
		cfg.Exclusion = [][]LatLon{} // so that clients get [] and not null
	}
	proj, _, _ := cfg.project()
	f := &Fence{cfg: cfg, proj: proj, inclusion: toLocal(proj, cfg.Inclusion)}
	for _, ex := range cfg.Exclusion {
		f.exclusions = append(f.exclusions, toLocal(proj, ex))
	}
	return f, nil
}

// Demo returns the fence embedded in the binary (SPEC §3.5). It is a made-up field.
func Demo() (*Fence, error) {
	cfg, err := parse(demoJSON)
	if err != nil {
		return nil, err
	}
	return New(cfg)
}

// Config returns the config the fence was built from. Treat it as read-only.
func (f *Fence) Config() Config { return f.cfg }

// Eval returns the clearance of a position and the rules it breaks.
func (f *Fence) Eval(lat, lon, relAltM float64) Result {
	return f.evalLocal(f.proj.ToLocal(lat, lon), relAltM)
}

// horizontal is the clearance to the fence lines alone, and which kinds of line are
// crossed (SPEC §3.2).
//
// Every polygon gives its own answer and the worst one wins. Inside the inclusion
// is good, so its signed distance counts as it is. Inside an exclusion is bad, so
// there the sign is turned round. Taking the worst stays right when exclusions
// overlap: being on the edge of one zone does not excuse being deep inside another.
func (f *Fence) horizontal(p geo.Point) (clearance float64, outside, excluded bool) {
	clearance = geo.SignedDistance(p, f.inclusion)
	outside = clearance < 0
	for _, ex := range f.exclusions {
		d := geo.SignedDistance(p, ex)
		excluded = excluded || d > 0
		clearance = min(clearance, 0-d) // 0-d and not -d, which would turn 0 into -0
	}
	return clearance, outside, excluded
}

// evalLocal is Eval in local metres. The boundary cases of SPEC §3.4 can only be
// tested here, because rounded lat/lon never lands exactly on an edge.
func (f *Fence) evalLocal(p geo.Point, altM float64) Result {
	clearance, outside, excluded := f.horizontal(p)
	reasons := []Reason{}
	if outside {
		reasons = append(reasons, OutsideInclusion)
	}
	if excluded {
		reasons = append(reasons, InsideExclusion)
	}
	below := f.cfg.AltMaxM - altM
	if below < -geo.Eps {
		reasons = append(reasons, AltMax)
	}
	clearance = min(clearance, below)
	if f.cfg.AltMinM != nil {
		above := altM - *f.cfg.AltMinM
		if above < -geo.Eps {
			reasons = append(reasons, AltMin)
		}
		clearance = min(clearance, above)
	}
	return Result{ClearanceM: clearance, Reasons: reasons}
}
