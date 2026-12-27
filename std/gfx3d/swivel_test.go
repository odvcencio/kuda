package gfx3d

import (
	"math"
	"testing"
)

// Independently minimize squared distance to the capsule axis along the
// distal link. The derivative of this convex function is monotone.
func swivelGap(mid, end vec3d, c Capsule) float64 {
	link, span := end.sub(mid), vec3d(c.End).sub(c.Start)
	lo, hi := 0., 1.
	var v vec3d
	for range 64 {
		t := (lo + hi) / 2
		v = mid.add(link.scale(t)).sub(c.Start)
		if n := span.dot(span); n > 0 {
			v = v.sub(span.scale(min(1, max(0, v.dot(span)/n))))
		}
		if v.dot(link) > 0 {
			hi = t
		} else {
			lo = t
		}
	}
	return v.length() - c.Radius
}

func checkSwivel(t *testing.T, root, mid, end vec3d, c Capsule, lo, hi float64) float64 {
	t.Helper()
	q, angle, ok := SwivelOutsideCapsule(root, mid, end, c, lo, hi)
	if !ok || !(angle >= lo && angle <= hi) {
		t.Fatalf("bounds [%g,%g], capsule %+v: angle=%g ok=%t", lo, hi, c, angle, ok)
	}
	turned := root.add(jointTurn(q, mid.sub(root)))
	tip := root.add(jointTurn(q, end.sub(root)))
	checkPoint(t, tip, end)
	if !(math.Abs(turned.sub(root).length()-mid.sub(root).length()) < 1e-12 &&
		math.Abs(turned.sub(tip).length()-mid.sub(end).length()) < 1e-12) {
		t.Fatal("swivel changed bone lengths")
	}
	if gap := swivelGap(turned, tip, c); !(gap >= -c.Radius*1e-10-1e-13) {
		t.Fatalf("angle %g leaves gap %g for %+v", angle, gap, c)
	}
	return angle
}

func TestSwivelOutsideCapsule(t *testing.T) {
	root, mid, end := vec3d{0, 0, -1}, vec3d{1}, vec3d{}
	// The link sweeps a unit radius in the XY plane. Both joints clear
	// the vertical cylinder even at zero, but the link crosses its axis.
	wall := Capsule{vec3d{.5, 0, -1}, vec3d{.5, 0, 1}, .25}
	cap := Capsule{vec3d{.5, 0, .15}, vec3d{.5, 0, .7}, .25}
	for _, tc := range []struct {
		name         string
		c            Capsule
		lo, hi, want float64
	}{
		{"equal turns", wall, -math.Pi, math.Pi, math.Pi / 6},
		{"negative only", wall, -.8, -.02, -math.Pi / 6},
		{"narrow exit", wall, 0, math.Pi/6 + 1e-11, math.Pi / 6},
		{"window", wall, .75, .95, .75},
		{"fixed", wall, -.75, -.75, -.75},
		{"first cap", cap, 0, 1, math.Asin(.4)},
		{"last cap", Capsule{cap.End, cap.Start, cap.Radius}, 0, 1, math.Asin(.4)},
		{"sphere at mid", Capsule{vec3d{1.25}, vec3d{1.25}, .5}, 0, 1, math.Acos(.925)},
		{"parallel", Capsule{vec3d{.25}, vec3d{.75}, .05}, 0, 1, math.Asin(.2)},
		{"oblique", Capsule{vec3d{.5, -.2, -.2}, vec3d{.5, .2, .2}, .1}, 0, 1, math.Asin(1 / math.Sqrt(13))},
		{"past cap", Capsule{vec3d{.5, 0, .4}, vec3d{.5, 0, 1}, .2}, -.5, .5, 0},
		{"disabled", Capsule{wall.Start, wall.End, 0}, -.5, .5, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := checkSwivel(t, root, mid, end, tc.c, tc.lo, tc.hi)
			if math.Abs(got-tc.want) > 1e-8 {
				t.Fatalf("got %g radians, want %g", got, tc.want)
			}
		})
	}

	// At a planted tip tangent to the capsule, the distance error is
	// quadratic in the remaining angle.
	wall.Radius = .5
	if a := checkSwivel(t, root, mid, end, wall, 0, math.Pi/2); math.Pi/2-a > 2e-5 {
		t.Fatalf("planted tip turned only %g radians", a)
	}
}

func TestSwivelMirroredSweep(t *testing.T) {
	// Transform all fixtures into the same oblique world frame.
	q := Quat64FromAxisAngle([3]float64{1, -3, 2}, 1.1)
	at := func(p vec3d) vec3d { return jointTurn(q, p).add(vec3d{5, .2, -7}) }
	root, mid, end := at(vec3d{0, 0, -1}), at(vec3d{1}), at(vec3d{})
	var previous float64
	for i := -40; i <= 40; i++ {
		y := float64(i) / 400
		c := Capsule{at(vec3d{.5, y, -1}), at(vec3d{.5, y, 1}), .25}
		// Keep the same side through the symmetric crossing.
		a := checkSwivel(t, root, mid, end, c, 0, 1)
		turn := math.Asin(.25 / math.Hypot(.5, y))
		bearing := math.Atan2(y, .5)
		if math.Abs(a-(bearing+turn)) > 1e-8 || (i > -40 && math.Abs(a-previous) > .01) {
			t.Fatalf("sweep %d: %g after %g", i, a, previous)
		}
		previous = a
		if i != 0 {
			want := bearing - math.Copysign(turn, y)
			if got := checkSwivel(t, root, mid, end, c, -1, 1); math.Abs(got-want) > 1e-8 {
				t.Fatalf("nearest turn at %g: got %g, want %g", y, got, want)
			}
		}
	}
}

func TestSwivelUnavailable(t *testing.T) {
	root, mid, end := vec3d{0, 0, -1}, vec3d{1}, vec3d{}
	wall := Capsule{vec3d{.5, 0, -1}, vec3d{.5, 0, 1}, .25}
	reject := func(r, m, e vec3d, c Capsule, lo, hi float64) {
		t.Helper()
		q, angle, ok := SwivelOutsideCapsule(r, m, e, c, lo, hi)
		if ok || q != (Quat64{W: 1}) || angle != 0 {
			t.Fatalf("got %v %g %t, want identity, zero, false", q, angle, ok)
		}
	}
	reject(root, mid, end, wall, -.5, .5)
	reject(root, mid, end, wall, .6, -.6)
	reject(root, mid, end, wall, -4, 1)
	reject(root, mid, end, wall, -1, math.NaN())
	reject(root, mid, end, Capsule{Radius: -1}, -1, 1)
	reject(root, mid, end, Capsule{Start: vec3d{math.Inf(1)}}, -1, 1)
	reject(root, vec3d{math.NaN()}, end, wall, -1, 1)
	reject(root, mid, root, wall, -1, 1)
	reject(root, mid, mid, wall, -1, 1)
	reject(root, mid, end, Capsule{Radius: .1}, -math.Pi, math.Pi)
	reject(root, vec3d{0, 0, -.5}, end, Capsule{vec3d{0, 0, -.3}, vec3d{0, 0, -.3}, .1}, -1, 1)
}

func TestSwivelAllocations(t *testing.T) {
	c := Capsule{vec3d{.5, 0, -1}, vec3d{.5, 0, 1}, .25}
	if n := testing.AllocsPerRun(100, func() {
		if _, _, ok := SwivelOutsideCapsule(vec3d{0, 0, -1}, vec3d{1}, vec3d{}, c, -1, 1); !ok {
			t.Fatal("expected a clear turn")
		}
	}); n != 0 {
		t.Fatalf("%g allocations per swivel", n)
	}
}

func BenchmarkSwivelOutsideCapsule(b *testing.B) {
	for _, tc := range []struct {
		name string
		x    float64
	}{{"clear", .6}, {"blocked", .025}, {"swivel", .15}} {
		b.Run(tc.name, func(b *testing.B) {
			c := Capsule{vec3d{tc.x, .02, -.3}, vec3d{tc.x, .02, .3}, .075}
			b.ReportAllocs()
			for b.Loop() {
				SwivelOutsideCapsule(vec3d{0, 0, -.2}, vec3d{.28}, vec3d{}, c, -.9, .9)
			}
		})
	}
}
