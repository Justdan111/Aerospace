package fence

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"geofencemonitor/backend/internal/geo"
)

var specParams = Config{WarnMarginM: 40, HysteresisM: 10, ClearTicks: 5, UnknownClearTicks: 3}

type change struct {
	tick     int
	from, to State
}

type input struct {
	valid bool
	c     float64
}

// replay feeds every input to a fresh tracker and records the transitions.
func replay(inputs []input) (changes []change, states []State) {
	tr := NewTracker(specParams)
	for i, in := range inputs {
		state, tn := tr.Step(in.valid, in.c)
		states = append(states, state)
		if tn != nil {
			changes = append(changes, change{i, tn.From, tn.To})
		}
	}
	return changes, states
}

func valid(cs ...float64) []input {
	var out []input
	for _, c := range cs {
		out = append(out, input{true, c})
	}
	return out
}

func repeat(c float64, n int) []input { return valid(slices.Repeat([]float64{c}, n)...) }

func expect(t *testing.T, got, want []change) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("transitions\n got %v\nwant %v", got, want)
	}
}

// SPEC §5.1, first table, from positions through evalLocal so that the
// clearances in the table are checked too.
func TestEastBreachSequence(t *testing.T) {
	f := &Fence{
		cfg:        Config{AltMaxM: 120},
		inclusion:  []geo.Point{{X: 0, Y: 0}, {X: 600, Y: 0}, {X: 600, Y: 250}, {X: 300, Y: 250}, {X: 300, Y: 450}, {X: 0, Y: 450}},
		exclusions: [][]geo.Point{{{X: 100, Y: 100}, {X: 200, Y: 100}, {X: 200, Y: 200}, {X: 100, Y: 200}}},
	}
	var xs []float64
	for x := 520.0; x <= 640; x += 2 {
		xs = append(xs, x)
	}
	for x := 638.0; x >= 520; x -= 2 {
		xs = append(xs, x)
	}
	var inputs []input
	for _, x := range xs {
		inputs = append(inputs, input{true, f.evalLocal(geo.Point{X: x, Y: 100}, 50).ClearanceM})
	}
	for _, row := range []struct {
		tick         int
		x, clearance float64
	}{{2, 524, 70}, {20, 560, 40}, {41, 602, -2}, {89, 582, 18}, {105, 550, 50}} {
		if xs[row.tick] != row.x || math.Abs(inputs[row.tick].c-row.clearance) > 1e-9 {
			t.Errorf("tick %d: x=%v clearance=%v, want x=%v clearance=%v", row.tick, xs[row.tick], inputs[row.tick].c, row.x, row.clearance)
		}
	}
	got, _ := replay(inputs)
	expect(t, got, []change{
		{2, Unknown, Inside}, {20, Inside, Warning}, {41, Warning, Breach}, {89, Breach, Warning}, {105, Warning, Inside},
	})
}

// SPEC §5.1: 16 ticks of jitter on the boundary give 2 transitions, not 16.
func TestBoundaryHoverDoesNotFlap(t *testing.T) {
	inputs := repeat(80, 3)
	for _, j := range []float64{-1.5, 1.5, -1.0, 1.0, -1.5, 1.5, -0.5, 0.5, 1.5, -1.5, 1.2, -1.2, 0.8, -0.8, 1.5, -1.5} {
		inputs = append(inputs, input{true, -j}) // x = 600 + j, so clearance = −j
	}
	got, states := replay(inputs)
	expect(t, got, []change{{2, Unknown, Inside}, {3, Inside, Warning}, {4, Warning, Breach}})
	for i, s := range states[4:] {
		if s != Breach {
			t.Errorf("jitter tick %d: %v, want BREACH", i+1, s)
		}
	}
}

// SPEC §5.1, third table.
func TestUnknownHandling(t *testing.T) {
	inputs := slices.Concat([]input{{false, 0}}, repeat(80, 4), []input{{false, 0}}, repeat(-5, 4))
	_, states := replay(inputs)
	want := []State{Unknown, Unknown, Unknown, Inside, Inside, Unknown, Unknown, Unknown, Breach, Breach}
	if !slices.Equal(states, want) {
		t.Errorf("states\n got %v\nwant %v", states, want)
	}
}

// Hand-written sequences for the rules the §5.1 tables do not reach.
func TestTransitionRules(t *testing.T) {
	inside := repeat(80, 3)                      // ticks 0..2, INSIDE at 2
	breached := slices.Concat(inside, valid(-5)) // BREACH at tick 3
	warned := slices.Concat(inside, valid(30))   // WARNING at tick 3
	toBreach := []change{{2, Unknown, Inside}, {3, Inside, Breach}}
	toWarning := []change{{2, Unknown, Inside}, {3, Inside, Warning}}

	tests := []struct {
		name   string
		inputs []input
		want   []change
	}{
		{
			// A drone leaving a small exclusion zone at speed: 5 ticks at 10 m or
			// more, and 50 m or more on the fifth.
			"BREACH to INSIDE directly when earned",
			slices.Concat(breached, valid(12, 22, 32, 42, 52)),
			append(slices.Clone(toBreach), change{8, Breach, Inside}),
		},
		{
			"exactly warn+hyst on the fifth tick is enough for INSIDE",
			slices.Concat(breached, valid(10, 10, 10, 10, 50)),
			append(slices.Clone(toBreach), change{8, Breach, Inside}),
		},
		{
			"just under warn+hyst clears to WARNING",
			slices.Concat(breached, valid(60, 60, 60, 60, 49.999)),
			append(slices.Clone(toBreach), change{8, Breach, Warning}),
		},
		{
			"four good ticks do not clear a breach, however far inside",
			slices.Concat(breached, repeat(80, 4)),
			toBreach,
		},
		{
			"one tick under hyst restarts the count",
			slices.Concat(breached, repeat(80, 4), valid(9.999), repeat(80, 4)),
			toBreach,
		},
		{
			"the count starts again from zero, not from where it was",
			slices.Concat(breached, repeat(80, 4), valid(9.999), repeat(80, 5)),
			append(slices.Clone(toBreach), change{13, Breach, Inside}),
		},
		{
			"a second breach needs its own five ticks",
			slices.Concat(breached, repeat(20, 5), valid(-1), repeat(20, 4)),
			append(slices.Clone(toBreach), change{8, Breach, Warning}, change{9, Warning, Breach}),
		},
		{
			"WARNING holds between 40 and 50",
			slices.Concat(warned, valid(40.1, 45, 49.999)),
			toWarning,
		},
		{
			"WARNING clears at exactly 50",
			slices.Concat(warned, valid(50)),
			append(slices.Clone(toWarning), change{4, Warning, Inside}),
		},
		{
			"exactly on the boundary is WARNING, not BREACH",
			slices.Concat(inside, valid(0, -1e-7)),
			toWarning,
		},
		{
			"losing the fix in BREACH is UNKNOWN, and forgets clear progress",
			slices.Concat(breached, repeat(80, 4), []input{{false, 0}}, repeat(-5, 3), repeat(80, 4)),
			append(slices.Clone(toBreach), change{8, Breach, Unknown}, change{11, Unknown, Breach}),
		},
		{
			"an interrupted recovery from UNKNOWN starts counting again",
			slices.Concat(repeat(80, 2), []input{{false, 0}}, repeat(80, 2)),
			nil,
		},
		{
			"a NaN clearance is unknown, not safe",
			slices.Concat(inside, valid(math.NaN())),
			[]change{{2, Unknown, Inside}, {3, Inside, Unknown}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := replay(tt.inputs)
			expect(t, got, tt.want)
		})
	}
}

// Random walks, checked against rules stated independently of the code.
func TestTrackerProperties(t *testing.T) {
	seen := map[[2]State]int{}
	for seed := range uint64(200) {
		rng := rand.New(rand.NewPCG(seed, seed))
		tr := NewTracker(specParams)
		state, c := Unknown, 80.0
		var history []input
		for tick := range 500 {
			c = max(-60, min(100, c+rng.NormFloat64()*12))
			in := input{rng.IntN(60) != 0, c}
			history = append(history, in)
			next, tn := tr.Step(in.valid, in.c)

			if (tn != nil) != (next != state) {
				t.Fatalf("seed %d tick %d: %v → %v but transition = %v", seed, tick, state, next, tn)
			}
			if !in.valid && next != Unknown {
				t.Fatalf("seed %d tick %d: invalid input gave %v", seed, tick, next)
			}
			if in.valid && in.c < -geo.Eps && next != Breach && next != Unknown {
				t.Fatalf("seed %d tick %d: clearance %v gave %v", seed, tick, in.c, next)
			}
			if tn != nil {
				if tn.From != state || tn.To != next || tn.From == tn.To {
					t.Fatalf("seed %d tick %d: bad transition %+v for %v → %v", seed, tick, *tn, state, next)
				}
				seen[[2]State{tn.From, tn.To}]++
				if tn.From == Breach && tn.To != Unknown {
					for _, h := range history[len(history)-5:] {
						if !h.valid || h.c < 10 {
							t.Fatalf("seed %d tick %d: left BREACH after %v", seed, tick, history[len(history)-5:])
						}
					}
					if (tn.To == Inside) != (in.c >= 50) {
						t.Fatalf("seed %d tick %d: BREACH → %v at clearance %v", seed, tick, tn.To, in.c)
					}
				}
			}
			state = next
		}
	}
	for _, pair := range [][2]State{{Breach, Inside}, {Breach, Warning}, {Unknown, Breach}, {Warning, Inside}, {Inside, Breach}} {
		if seen[pair] == 0 {
			t.Errorf("the random walks never went %v → %v, so that rule was not tested", pair[0], pair[1])
		}
	}
}
