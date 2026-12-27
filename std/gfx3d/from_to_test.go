package gfx3d

import (
	"math"
	"math/rand/v2"
	"testing"
)

func TestQuat64FromToLimited(t *testing.T) {
	x, y, z := vec3d{1}, vec3d{0, 1}, vec3d{0, 0, 1}
	// A cap applied after the weight would give pi/4, twice this angle.
	for _, sign := range []float64{-1, 1} {
		turn := Quat64FromToLimited(x.scale(8), y.scale(2*sign), math.Pi/4, .5)
		checkPoint(t, jointTurn(turn, x), vec3d{math.Cos(math.Pi / 8), sign * math.Sin(math.Pi/8)})
		checkPoint(t, jointTurn(turn, z), z)
	}
	checkPoint(t, jointTurn(Quat64FromToLimited(x, x.scale(-1), math.Pi/2, 2), x), y.scale(-1))
	checkPoint(t, jointTurn(Quat64FromToLimited(z, z.scale(-1), math.Pi/2, 1), z), x.scale(-1))
	// Even a nearly opposite target retains the side of approach.
	for _, offset := range []float64{1e-7, -1e-7, 1e-12, -1e-12} {
		q := Quat64FromToLimited(x, vec3d{-1, offset}, math.Pi/2, 1)
		checkPoint(t, jointTurn(q, x), y.scale(math.Copysign(1, offset)))
	}
	for _, scale := range []float64{1e160, math.MaxFloat64} {
		q := Quat64FromToLimited(x.scale(scale), y.scale(scale), math.Pi/4, .5)
		checkPoint(t, jointTurn(q, x), vec3d{math.Cos(math.Pi / 8), math.Sin(math.Pi / 8)})
	}
	for _, limit := range []float64{math.Pi, 2 * math.Pi, math.MaxFloat64} {
		if got, want := Quat64FromToLimited(z, x, limit, .7), Quat64FromTo(z, x, .7); got != want {
			t.Fatalf("limit %g: %v, want %v", limit, got, want)
		}
	}
	if got := Quat64FromToLimited(x, vec3d{1, 1e-7}, 2e-8, .5); !(math.Abs(got.Z-5e-9) < 1e-20) {
		t.Fatalf("lost small turn %v", got)
	}
}

func TestQuat64FromToLimitedInactive(t *testing.T) {
	x, y := vec3d{1}, vec3d{0, 1}
	for _, v := range []float64{0, -1, math.Inf(1), math.Inf(-1), math.NaN()} {
		for _, q := range []Quat64{
			Quat64FromToLimited(x, y, v, 1), Quat64FromToLimited(x, y, 1, v),
		} {
			if q != (Quat64{W: 1}) {
				t.Fatalf("invalid limit or weight %g gave %v", v, q)
			}
		}
	}
	for _, v := range []vec3d{{}, {1e-7}, {math.NaN()}, {0, math.Inf(1)}, {0, 0, math.Inf(-1)}} {
		if Quat64FromToLimited(x, v, 1, .5) != (Quat64{W: 1}) || Quat64FromToLimited(v, y, 1, .5) != (Quat64{W: 1}) {
			t.Fatalf("invalid direction %v", v)
		}
	}
	if q := Quat64FromToLimited(x, x, 1, 1); q != (Quat64{W: 1}) {
		t.Fatalf("parallel directions gave %v", q)
	}
}

// Compare with the one-joint look-at sequence: limit the target direction,
// then turn toward the limited direction by the requested fraction.
func TestQuat64FromToLimitedLookAt(t *testing.T) {
	rng := rand.New(rand.NewPCG(73, 85))
	random := func() vec3d { return vec3d{rng.Float64() - .5, rng.Float64() - .5, rng.Float64() - .5} }
	for i := range 4096 {
		from, to := random(), random()
		from, to = from.div(from.length()), to.div(to.length())
		limit := []float64{.72, 1, 2.9}[i%3]
		w := rng.Float64()
		got := Quat64FromToLimited(from, to, limit, w)
		if angle := math.Acos(max(-1, min(1, from.dot(to)))); angle > limit {
			to = jointTurn(Quat64FromTo(from, to, limit/angle), from)
		}
		want := Quat64FromTo(from, to, w)
		if d := math.Abs(got.dot(got) - 1); !(d < 1e-12) {
			t.Fatalf("nonunit turn %v", got)
		}
		checkPoint(t, jointTurn(got, from), jointTurn(want, from))
		checkPoint(t, jointTurn(got, vec3d{0, 0, 1}), jointTurn(want, vec3d{0, 0, 1}))
	}
	if allocs := testing.AllocsPerRun(100, func() {
		if q := Quat64FromToLimited(vec3d{1}, vec3d{0, 1}, .8, .5); !(q.Z > 0) {
			t.Fatal("lost turn")
		}
	}); allocs != 0 {
		t.Fatalf("allocated %g per turn", allocs)
	}
}
