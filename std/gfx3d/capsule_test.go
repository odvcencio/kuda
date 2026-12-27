package gfx3d

import (
	"math"
	"math/rand/v2"
	"testing"
)

// Apply the returned rotations independently and measure against the finite
// segment directly. Only the second bone gets the additional middle turn.
func capsuleEnd(t *testing.T, a, b, c vec3d, goal TwoBoneTarget, obstacle Capsule) vec3d {
	t.Helper()
	first, second, ok := SolveTwoBoneOutsideCapsule(a, b, c, goal, obstacle)
	if !ok {
		t.Fatalf("no solution for %+v and %+v", goal, obstacle)
	}
	upper := jointTurn(first, b.sub(a))
	lower := jointTurn(second, jointTurn(first, c.sub(b)))
	end := a.add(upper).add(lower)
	if !(math.Abs(upper.length()-b.sub(a).length()) < 1e-12 && math.Abs(lower.length()-c.sub(b).length()) < 1e-12) {
		t.Fatal("bone lengths changed")
	}
	v := end.sub(obstacle.Start)
	axis := vec3d(obstacle.End).sub(obstacle.Start)
	if d2 := axis.dot(axis); d2 > 0 {
		v = v.sub(axis.scale(max(0, min(1, v.dot(axis)/d2))))
	}
	if !(v.length() >= obstacle.Radius-1e-10) {
		t.Fatalf("end %v is inside %+v", end, obstacle)
	}
	return end
}

func TestTwoBoneCapsuleReach(t *testing.T) {
	a, b, c := vec3d{}, vec3d{.355}, vec3d{.355, .285}
	for _, sign := range []float64{-1, 1} {
		obstacle := Capsule{Start: vec3d{.355, -1, -sign * .08}, End: vec3d{.355, 1, -sign * .08}, Radius: .22}
		goal := TwoBoneTarget{Target: vec3d{.355, -.285}, Weight: .5}
		// The correction moves the blended point through the full gap.
		checkPoint(t, capsuleEnd(t, a, b, c, goal, obstacle), vec3d{.355, 0, sign * .14})
		goal.Weight = 0
		checkPoint(t, capsuleEnd(t, a, b, c, goal, obstacle), vec3d{.355, .285, sign * .14})

		// The two end caps are hemispheres beyond the finite centerline.
		obstacle = Capsule{Start: vec3d{.355, -.08}, End: vec3d{.355, .08}, Radius: .2}
		goal = TwoBoneTarget{Target: vec3d{.355, sign * .18}, Weight: 1}
		checkPoint(t, capsuleEnd(t, a, b, c, goal, obstacle), vec3d{.355, sign * .28})

		// Reference positions using the GoSX browser's 12 sine steps
		// at full extension, then a separate axial case with 10 radial steps.
		obstacle = Capsule{Start: vec3d{.6, -1, -sign * .08}, End: vec3d{.6, 1, -sign * .08}, Radius: .22}
		goal = TwoBoneTarget{Target: vec3d{2}, Weight: 1}
		checkPoint(t, capsuleEnd(t, a, b, c, goal, obstacle), vec3d{.6246810891513144, 0, sign * .1387283203125})
		obstacle = Capsule{Start: vec3d{.55}, End: vec3d{.55}, Radius: .22}
		checkPoint(t, capsuleEnd(t, a, b, c, goal, obstacle), vec3d{.3299599609374999})
	}
}

func TestTwoBoneCapsuleCenter(t *testing.T) {
	a, b, c := vec3d{}, vec3d{.355}, vec3d{.355, .285}
	obstacle := Capsule{Start: vec3d{-1}, End: vec3d{1}, Radius: .22}
	for _, sign := range []float64{-1, 1} {
		goal := TwoBoneTarget{Target: vec3d{.4}, Weight: 1, Pole: &[3]float64{0, sign}}
		checkPoint(t, capsuleEnd(t, a, b, c, goal, obstacle), vec3d{.4, .22 * sign})
		// The entire ray lies inside the capsule. A clear point is only
		// reachable farther out and on the side chosen by the pole.
		thick := obstacle
		thick.Radius = .6
		v := capsuleEnd(t, a, b, c, goal, thick)
		if v[1]*sign < .6-1e-11 || math.Abs(v.length()-.6399) > 1e-11 {
			t.Fatalf("wrong escape: %v", v)
		}
	}
	// A folded arm and a sphere centered on its shoulder have no radial
	// direction. Keep the animated side, even without target attraction.
	checkPoint(t, capsuleEnd(t, a, b, a, TwoBoneTarget{}, Capsule{Radius: .1}), vec3d{.1})
}

func TestTwoBoneCapsuleIdentity(t *testing.T) {
	a, b, c := vec3d{}, vec3d{1, 1}, vec3d{2}
	goal := TwoBoneTarget{Target: vec3d{.2, .3}, Weight: .8, Pole: &[3]float64{0, 1}, FadePole: true}
	wantA, wantB, ok := SolveTwoBone(a, b, c, goal)
	if !ok {
		t.Fatal("invalid reference")
	}
	for _, obstacle := range []Capsule{{}, {Start: vec3d{3}, End: vec3d{3, 1}, Radius: .1}} {
		x, y, ok := SolveTwoBoneOutsideCapsule(a, b, c, goal, obstacle)
		if !ok || x != wantA || y != wantB {
			t.Fatalf("clear reach changed: %v %v", x, y)
		}
	}
	reject := func(g TwoBoneTarget, obstacle Capsule) {
		t.Helper()
		x, y, ok := SolveTwoBoneOutsideCapsule(a, b, c, g, obstacle)
		if ok || x != (Quat64{W: 1}) || y != (Quat64{W: 1}) {
			t.Fatalf("unexpected motion %v %v", x, y)
		}
	}
	reject(goal, Capsule{Radius: 3})
	reject(goal, Capsule{Start: vec3d{math.NaN()}, Radius: .1})
	reject(goal, Capsule{End: vec3d{0, math.Inf(-1)}, Radius: .1})
	for _, bad := range []float64{-1, math.NaN(), math.Inf(1)} {
		reject(goal, Capsule{Radius: bad})
		reject(TwoBoneTarget{Weight: bad}, Capsule{Radius: .2})
	}
	reject(TwoBoneTarget{}, Capsule{Radius: .1})
	reject(TwoBoneTarget{}, Capsule{})
}

func TestTwoBoneCapsuleMoving(t *testing.T) {
	rng := rand.New(rand.NewPCG(102, 41))
	point := func() vec3d { return vec3d{rng.Float64() - .5, rng.Float64() - .5, rng.Float64() - .5} }
	for i := range 1024 {
		a := point()
		b := a.add(vec3d{.355})
		c := b.add(vec3d{0, .285})
		obstacle := Capsule{Start: a.add(point()), End: a.add(point()), Radius: .22}
		goal := TwoBoneTarget{Target: a.add(point()), Weight: rng.Float64(), FadePole: i%2 == 1}
		if i%3 == 0 {
			pole := [3]float64(point())
			goal.Pole = &pole
		}
		capsuleEnd(t, a, b, c, goal, obstacle)
	}
}

func TestTwoBoneCapsuleReuse(t *testing.T) {
	if n := testing.AllocsPerRun(100, func() {
		_, _, ok := SolveTwoBoneOutsideCapsule(vec3d{}, vec3d{.355}, vec3d{.355, .285}, TwoBoneTarget{Target: vec3d{2}, Weight: 1}, Capsule{Start: vec3d{.6, -1, -.08}, End: vec3d{.6, 1, -.08}, Radius: .22})
		if !ok {
			t.Fatal("lost contact")
		}
	}); n != 0 {
		t.Fatalf("%g allocations", n)
	}
}

func BenchmarkTwoBoneCapsule(b *testing.B) {
	a, m, c := vec3d{}, vec3d{.355}, vec3d{.355, .285}
	goal := TwoBoneTarget{Target: vec3d{2}, Weight: 1}
	for _, tc := range []struct {
		name string
		x    float64
	}{{"clear", 1}, {"project", .73}, {"slide", .6}} {
		b.Run(tc.name, func(b *testing.B) {
			obstacle := Capsule{Start: vec3d{tc.x, -1, -.08}, End: vec3d{tc.x, 1, -.08}, Radius: .22}
			b.ReportAllocs()
			for b.Loop() {
				SolveTwoBoneOutsideCapsule(a, m, c, goal, obstacle)
			}
		})
	}
}
