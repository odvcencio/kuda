package gfx3d

import (
	"math"
	"math/rand/v2"
	"testing"
)

func TestSpringTipMotion(t *testing.T) {
	var s SpringTip
	root, rest := vec3d{}, vec3d{2, 0, 0}
	p := SpringParams{Length: 5, Drag: .5}
	step := func(dt float64) vec3d {
		t.Helper()
		tip, ok := s.Step(root, rest, p, nil, dt)
		if !ok {
			t.Fatalf("step failed at %v", root)
		}
		return tip
	}
	checkPoint(t, step(0), vec3d{5})
	// Moving the root leaves the tip behind, projected to the same length.
	root = vec3d{5, 4}
	checkPoint(t, step(1.0/30), vec3d{5, -1})
	saved := s
	p.Stiffness = 6
	p.Force = vec3d{0, 15}
	checkPoint(t, step(0), vec3d{5, -1})
	if s != saved {
		t.Fatal("paused step altered momentum")
	}
	// 1/30 s retains .25 of the previous step, pulls one unit toward
	// +X, and adds .5 along Y before the length projection.
	next := step(1.0 / 30)
	v := vec3d{1, -4.75}
	checkPoint(t, next, root.add(v.scale(5/math.Sqrt(1+4.75*4.75))))
	s = saved
	if step(1.0/30) != next {
		t.Fatal("restored step differs")
	}

	// Reset and paused moves both initialize from rest with force bias.
	p = SpringParams{Length: 4, Stiffness: 1, Force: vec3d{0, 183}}
	root = vec3d{100, 2, -4}
	s.Reset()
	checkPoint(t, step(1.0/60), root.add(vec3d{3.2, 2.4}))
	root[0] = -20
	checkPoint(t, step(0), root.add(vec3d{3.2, 2.4}))
	p = SpringParams{Length: 1}
	checkPoint(t, step(1.0/30), root.add(vec3d{1}))
	// An exact collapse onto the moving joint uses its new rest direction.
	root[0]++
	rest = vec3d{0, -1}
	checkPoint(t, step(1.0/30), root.add(rest))
}

func TestSpringDecay(t *testing.T) {
	for _, drag := range []float64{0, 0x1p-53, .03, .36, .4, .9, .999999, 1} {
		x := 1 - drag
		for dt, want := range map[float64]float64{1.0 / 120: math.Sqrt(x), 1.0 / 60: x, 1.0 / 30: x * x} {
			if got := springDecay(drag, dt); got != want {
				t.Fatalf("drag %g at %g s: %.17g, want %.17g", drag, dt, got, want)
			}
		}
		for i := 1; i <= 200; i++ {
			dt := float64(i) / 1440
			got, want := springDecay(drag, dt), math.Pow(x, 60*dt)
			if !(math.Abs(got-want) < 8e-15 && got >= 0 && got <= 1) {
				t.Fatalf("drag %g at %g s: %.17g, want %.17g", drag, dt, got, want)
			}
		}
	}
}

func TestSpringTipContacts(t *testing.T) {
	root := vec3d{1, 2, -3}
	x, y := vec3d{1}, vec3d{0, 1}
	p := SpringParams{Length: 1, Radius: .125}
	a := SpringSphere{Center: root.add(x), Radius: .875}
	b := SpringSphere{Center: root.add(y), Radius: .875}
	var s SpringTip
	tip := func(rest vec3d, spheres ...SpringSphere) vec3d {
		t.Helper()
		s.Reset()
		v, ok := s.Step(root, rest, p, spheres, 0)
		if !ok {
			t.Fatalf("unexpected failure for %v", spheres)
		}
		return vec3d(v).sub(root)
	}
	checkPoint(t, tip(vec3d{1, 1, .2}, a, b), vec3d{.5, .5, math.Sqrt(.5)})
	checkPoint(t, tip(vec3d{1, 1, -.2}, b, a), vec3d{.5, .5, -math.Sqrt(.5)})
	checkPoint(t, tip(vec3d{1, .1}, a, a), vec3d{.5, math.Sqrt(.75)})
	axial := tip(x, a)
	if v := tip(x, a); v != axial || math.Abs(v[0]-.5) > 1e-12 || math.Abs(v.length()-1) > 1e-12 {
		t.Fatalf("coincident tip and center: %v", v)
	}
	a.Radius = 1.875 // Internal tangency leaves just the opposite pole.
	checkPoint(t, tip(x, a), x.scale(-1))
	p.Radius = 0
	a.Radius = 1e-9
	if v := tip(x, a); math.Abs(v.sub(x).length()-a.Radius) > 1e-15 {
		t.Fatalf("tiny contact: %v", v)
	}
}

// Construct obstacles around a known clear direction. The solver can land
// elsewhere, but must keep the length and clear every obstacle together.
func TestSpringTipFeasible(t *testing.T) {
	rng := rand.New(rand.NewPCG(33, 68))
	random := func() vec3d { return vec3d{rng.Float64() - .5, rng.Float64() - .5, rng.Float64() - .5} }
	var s SpringTip
	p := SpringParams{Length: .35, Stiffness: 5, Drag: .36, Force: vec3d{0, -6.4}}
	for i := range 1000 {
		root := random()
		witness, _ := random().turnDirection()
		var spheres [3]SpringSphere
		for j := range spheres {
			c := random()
			spheres[j] = SpringSphere{Center: root.add(c), Radius: witness.scale(p.Length).sub(c).length() * .99}
		}
		tip, ok := s.Step(root, random(), p, spheres[:], 1.0/30)
		if !ok || !(math.Abs(vec3d(tip).sub(root).length()-p.Length) < 1e-12) {
			t.Fatalf("step %d: length or feasibility failure at %v", i, tip)
		}
		for _, c := range spheres {
			if d := vec3d(tip).sub(c.Center).length(); !(d >= c.Radius-1e-12) {
				t.Fatalf("step %d: distance %g to sphere %v", i, d, c)
			}
		}
	}
}

func TestSpringTipRejectedStep(t *testing.T) {
	var s SpringTip
	root, rest := vec3d{}, vec3d{1}
	p := SpringParams{Length: 1}
	if _, ok := s.Step(root, rest, p, nil, 0); !ok {
		t.Fatal("initialization failed")
	}
	prior := s
	reject := func(a, b vec3d, q SpringParams, c []SpringSphere, dt float64, want vec3d) {
		t.Helper()
		if tip, ok := s.Step(a, b, q, c, dt); ok || tip != want || s != prior {
			t.Fatalf("bad rejection: tip=%v, ok=%t, history changed=%t", tip, ok, s != prior)
		}
	}
	var zero vec3d
	reject(root, zero, p, nil, 1, zero)
	reject(root, rest, SpringParams{}, nil, 1, zero)
	reject(root, rest, SpringParams{Length: 1, Drag: 1.01}, nil, 1, zero)
	for _, bad := range []float64{-1, math.Inf(1), math.NaN()} {
		reject(root, rest, p, nil, bad, zero)
		reject(root, rest, SpringParams{Length: bad}, nil, 1, zero)
		reject(root, rest, SpringParams{Length: 1, Stiffness: bad}, nil, 1, zero)
		reject(root, rest, SpringParams{Length: 1, Drag: bad}, nil, 1, zero)
		reject(root, rest, SpringParams{Length: 1, Radius: bad}, nil, 1, zero)
		reject(root, rest, p, []SpringSphere{{Radius: bad}}, 0, zero)
	}
	reject(vec3d{math.NaN()}, rest, p, nil, 1, zero)
	reject(root, vec3d{0, math.Inf(1)}, p, nil, 1, zero)
	reject(root, rest, SpringParams{Length: 1, Force: vec3d{math.NaN()}}, nil, 1, zero)
	reject(root, rest, p, []SpringSphere{{Center: vec3d{math.Inf(-1)}}}, 1, zero)
	reject(root, rest, SpringParams{Length: 1, Force: vec3d{math.MaxFloat64}}, nil, 2, zero)
	// Impossible obstacles preserve the unconstrained tip and the history.
	reject(root, rest, p, []SpringSphere{{Radius: 2}}, 0, rest)
	reject(root, rest, p, []SpringSphere{{Center: rest, Radius: 1.5}, {Center: rest.scale(-1), Radius: 1.5}}, 1, rest)
}

func TestSpringTipAllocations(t *testing.T) {
	var s SpringTip
	p := SpringParams{Length: 1, Stiffness: 5, Drag: .36}
	c := []SpringSphere{{Center: vec3d{1}, Radius: 1}, {Center: vec3d{0, 1}, Radius: 1}}
	if n := testing.AllocsPerRun(100, func() {
		s.Reset()
		for i := range 2 {
			if _, ok := s.Step(vec3d{float64(i) * .01}, vec3d{1, 1, .2}, p, c, 1.0/30); !ok {
				t.Fatal("lost contact")
			}
		}
	}); n != 0 {
		t.Fatalf("%g allocations per replay", n)
	}
}
