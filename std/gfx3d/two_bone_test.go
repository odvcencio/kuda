package gfx3d

import (
	"math"
	"math/rand/v2"
	"testing"
)

// Rotate a vector by conjugation independently of the solver's cross products.
func jointTurn(q Quat64, v vec3d) vec3d {
	r := q.Mul(Quat64{X: v[0], Y: v[1], Z: v[2]}).Mul(q.Conjugate())
	return vec3d{r.X, r.Y, r.Z}
}

func checkPoint(t *testing.T, got, want vec3d) {
	t.Helper()
	if d := got.sub(want).length(); !(d < 1e-11) {
		t.Fatalf("got %v, want %v (distance %g)", got, want, d)
	}
}

func TestQuat64FromTo(t *testing.T) {
	x, y, z := vec3d{1}, vec3d{0, 1}, vec3d{0, 0, 1}
	checkPoint(t, jointTurn(Quat64FromTo(x, y, .5), x), vec3d{math.Sqrt(.5), math.Sqrt(.5), 0})
	checkPoint(t, jointTurn(Quat64FromTo(x, x.scale(-1), .5), x), y.scale(-1))
	checkPoint(t, jointTurn(Quat64FromTo(z, z.scale(-1), 1), z), z.scale(-1))
	checkPoint(t, jointTurn(Quat64FromTo(y.scale(7), x.scale(9), 2), y), x)
	for _, q := range []Quat64{
		Quat64FromTo(x, y, 0), Quat64FromTo(x, y, math.NaN()),
		Quat64FromTo(x, vec3d{1e-7}, 1), Quat64FromTo(vec3d{math.Inf(1)}, x, 1),
		Quat64FromTo(x, x, 1),
	} {
		if q != (Quat64{W: 1}) {
			t.Fatalf("expected identity, got %v", q)
		}
	}
}

// Apply each world delta in order, as an animated rig would. Both segments
// inherit the first rotation, only the distal segment gets the second.
func solveJointPositions(t *testing.T, a, b, c vec3d, goal TwoBoneTarget) (vec3d, vec3d) {
	t.Helper()
	root, mid, ok := SolveTwoBone(a, b, c, goal)
	if !ok || !(math.Abs(root.dot(root)-1) < 1e-12 && math.Abs(mid.dot(mid)-1) < 1e-12) {
		t.Fatalf("invalid rotations %v %v, solved %v", root, mid, ok)
	}
	elbow := a.add(jointTurn(root, b.sub(a)))
	wrist := elbow.add(jointTurn(mid, jointTurn(root, c.sub(b))))
	return elbow, wrist
}

func TestTwoBoneGripReference(t *testing.T) {
	// World-space fixtures from the game's independent grip evaluator.
	// The first wrist reaches the target, the second reaches its limit.
	for _, tc := range []struct{ a, b, c, target, mid, end vec3d }{
		{
			vec3d{12.323042153727837, 1.5569115488796055, -75.12998268368172},
			vec3d{12.217638814042433, 1.2230702607900144, -75.18884804148956},
			vec3d{12.260542631442275, .9591853207335008, -75.28758507032825},
			vec3d{12.693759855089509, 1.4306055978312977, -74.8152240433315},
			vec3d{12.410396566362365, 1.4573759839102993, -74.80060922102949},
			vec3d{12.693759855089509, 1.4306055978312977, -74.8152240433315},
		}, {
			vec3d{12.715931938864566, 1.5569115488796055, -74.96021337922649},
			vec3d{12.837958990248643, 1.224167636764947, -74.93982005480058},
			vec3d{12.882508940638912, .958663286052744, -75.033349417426},
			vec3d{12.239164562525035, .5728482051552073, -75.07740393496935},
			vec3d{12.563838038871191, 1.2378144726756712, -74.99291661366753},
			vec3d{12.438517020503033, .9843181506948542, -75.02840262636784},
		},
	} {
		mid, end := solveJointPositions(t, tc.a, tc.b, tc.c, TwoBoneTarget{Target: tc.target, Weight: 1})
		checkPoint(t, mid, tc.mid)
		checkPoint(t, end, tc.end)
	}
}

func TestTwoBonePole(t *testing.T) {
	a, b, c := vec3d{}, vec3d{1, 1}, vec3d{2}
	goal := TwoBoneTarget{Target: c, Weight: .5, Pole: &[3]float64{0, -1}}
	mid, end := solveJointPositions(t, a, b, c, goal)
	checkPoint(t, mid, vec3d{1, -1})
	checkPoint(t, end, c)
	goal.FadePole = true
	for _, jitter := range []float64{-1e-8, 0, 1e-8} {
		goal.Pole[2] = jitter
		mid, end = solveJointPositions(t, a, b, c, goal)
		checkPoint(t, mid, vec3d{1, 0, 1})
		checkPoint(t, end, c)
	}
	goal.Pole = nil
	goal.Target = vec3d{1}
	mid, end = solveJointPositions(t, a, b, c, goal)
	checkPoint(t, end, vec3d{1.5})
	checkPoint(t, mid, vec3d{.75, math.Sqrt(2 - .75*.75)})
	// The pole and both bones lie along Z. A perpendicular fallback must
	// still provide a bend when the goal shortens the chain.
	mid, end = solveJointPositions(t, a, vec3d{0, 0, 1}, vec3d{0, 0, 2}, TwoBoneTarget{Target: vec3d{0, 0, 1}, Pole: &[3]float64{0, 0, 3}, Weight: 1})
	checkPoint(t, mid, vec3d{0, -math.Sqrt(.75), .5})
	checkPoint(t, end, vec3d{0, 0, 1})
}

func TestTwoBoneLimits(t *testing.T) {
	a, b, c := vec3d{}, vec3d{2, 1e-10}, vec3d{3}
	for _, tc := range []struct{ target, expected float64 }{{1e-5, 1.0001}, {100, 2.9999}, {-100, -2.9999}} {
		_, end := solveJointPositions(t, a, b, c, TwoBoneTarget{Target: vec3d{tc.target}, Weight: 1})
		checkPoint(t, end, vec3d{tc.expected})
	}
	for _, tc := range []struct {
		mid  vec3d
		goal TwoBoneTarget
	}{
		{a, TwoBoneTarget{Target: c, Weight: 1}}, {c, TwoBoneTarget{Target: c, Weight: 1}},
		{b, TwoBoneTarget{Target: a, Weight: 1}}, {b, TwoBoneTarget{Target: b}},
		{b, TwoBoneTarget{Target: c, Weight: math.NaN()}}, {b, TwoBoneTarget{Target: vec3d{math.NaN()}, Weight: 1}},
		{b, TwoBoneTarget{Target: c, Weight: 1, Pole: &[3]float64{math.Inf(1)}}},
	} {
		r, m, ok := SolveTwoBone(a, tc.mid, c, tc.goal)
		if ok || r != (Quat64{W: 1}) || m != (Quat64{W: 1}) {
			t.Fatalf("moved degenerate chain: %v %v", r, m)
		}
	}
}

func TestTwoBoneWeightedReach(t *testing.T) {
	rng := rand.New(rand.NewPCG(46, 103))
	point := func() vec3d { return vec3d{rng.Float64(), rng.Float64(), rng.Float64()} }
	for i := range 512 {
		a, b, c, target, pole := point(), point(), point(), point(), [3]float64(point())
		goal := TwoBoneTarget{Target: target, Weight: rng.Float64(), FadePole: i%2 == 1}
		if i%3 != 0 {
			goal.Pole = &pole
		}
		mid, end := solveJointPositions(t, a, b, c, goal)
		l1, l2 := b.sub(a).length(), c.sub(b).length()
		if math.Abs(mid.sub(a).length()-l1) > 1e-12 || math.Abs(end.sub(mid).length()-l2) > 1e-12 {
			t.Fatal("changed bone length")
		}
		dir := c.scale(1 - goal.Weight).add(target.scale(goal.Weight)).sub(a)
		d := dir.length()
		distance := min(l1+l2-1e-4, max(math.Abs(l1-l2)+1e-4, d))
		checkPoint(t, end, a.add(dir.scale(distance/d)))
	}
}

func TestTwoBoneReuse(t *testing.T) {
	if n := testing.AllocsPerRun(100, func() {
		_, _, ok := SolveTwoBone(vec3d{}, vec3d{1, 1}, vec3d{2}, TwoBoneTarget{Target: vec3d{1, 1}, Weight: .6, Pole: &[3]float64{0, 1}, FadePole: true})
		if !ok {
			t.Fatal("no reach")
		}
	}); n != 0 {
		t.Fatalf("allocated %g times", n)
	}
}
