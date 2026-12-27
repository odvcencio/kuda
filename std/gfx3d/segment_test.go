package gfx3d

import (
	"math"
	"math/rand/v2"
	"testing"
)

func TestClosestSegmentPoints(t *testing.T) {
	const e = 0x1p-40 // the Gram determinant rounds to zero for this crossing
	o, x := vec3d{}, vec3d{4}
	for _, tc := range []struct {
		name       string
		a, b, c, d vec3d
		p, q       vec3d
	}{
		{"points", o, o, x, x, o, x},
		{"coincident points", x, x, x, x, x, x},
		{"point against side", o, o, vec3d{1, -2}, vec3d{1, 2}, o, vec3d{1}},
		{"side against point", o, x, vec3d{2, 1}, vec3d{2, 1}, vec3d{2}, vec3d{2, 1}},
		{"point past end", o, x, vec3d{5}, vec3d{5}, x, vec3d{5}},
		{"crossing", o, x, vec3d{3, -1}, vec3d{3, 1}, vec3d{3}, vec3d{3}},
		{"skew", o, x, vec3d{3, -1, 2}, vec3d{3, 1, 2}, vec3d{3}, vec3d{3, 0, 2}},
		{"first cap", o, x, vec3d{1, 1}, vec3d{2, 2}, vec3d{1}, vec3d{1, 1}},
		{"last cap", o, x, vec3d{1, 3}, vec3d{3, 1}, vec3d{3}, vec3d{3, 1}},
		{"both ends", o, x, vec3d{5, 1}, vec3d{6, 3}, x, vec3d{5, 1}},
		{"parallel apart", o, x, vec3d{5, 1}, vec3d{7, 1}, x, vec3d{5, 1}},
		{"parallel overlap", o, x, vec3d{1, 1}, vec3d{5, 1}, vec3d{1}, vec3d{1, 1}},
		{"nested", o, x, vec3d{1}, vec3d{3}, vec3d{1}, vec3d{1}},
		{"identical", o, x, x, o, o, o},
		{"vertical", vec3d{1, 2, -2}, vec3d{1, 2, 4}, vec3d{1, 3, 3}, vec3d{1, 3, -1}, vec3d{1, 2, -1}, vec3d{1, 3, -1}},
		{"almost parallel", o, x, vec3d{0, e, .25}, vec3d{4, -3 * e, .25}, vec3d{1}, vec3d{1, 0, .25}},
		{"tiny crossing", o, x, vec3d{0, 1e-180}, vec3d{4, -3e-180}, vec3d{1}, vec3d{1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, q, ok := ClosestSegmentPoints(tc.a, tc.b, tc.c, tc.d)
			if !ok {
				t.Fatal("valid segments rejected")
			}
			checkPoint(t, p, tc.p)
			checkPoint(t, q, tc.q)
			for _, ab := range [][2]vec3d{{tc.a, tc.b}, {tc.b, tc.a}} {
				for _, cd := range [][2]vec3d{{tc.c, tc.d}, {tc.d, tc.c}} {
					if u, v, ok := ClosestSegmentPoints(ab[0], ab[1], cd[0], cd[1]); !ok || u != p || v != q {
						t.Fatalf("reversing endpoints gave %v, %v, %t", u, v, ok)
					}
					if v, u, ok := ClosestSegmentPoints(cd[0], cd[1], ab[0], ab[1]); !ok || u != p || v != q {
						t.Fatalf("swapping segments gave %v, %v, %t", v, u, ok)
					}
				}
			}
		})
	}
}

func TestClosestSegmentPointsRange(t *testing.T) {
	origin := vec3d{0x1p40, -0x1p42, 0x1p44}
	p, q, ok := ClosestSegmentPoints(origin, origin.add(vec3d{4}), origin.add(vec3d{1, -1, 2}), origin.add(vec3d{1, 3, 2}))
	if !ok || p != origin.add(vec3d{1}) || q != origin.add(vec3d{1, 0, 2}) {
		t.Fatalf("translation changed closest pair: %v, %v, %t", p, q, ok)
	}
	for _, s := range []float64{math.SmallestNonzeroFloat64, 1e-150, 1e150, math.MaxFloat64} {
		p, q, ok := ClosestSegmentPoints(vec3d{-s}, vec3d{s}, vec3d{0, -s}, vec3d{0, s})
		if !ok || p != (vec3d{}) || q != (vec3d{}) {
			t.Fatalf("crossing at scale %g: %v, %v, %t", s, p, q, ok)
		}
	}
	if p, q, ok := ClosestSegmentPoints(vec3d{}, vec3d{math.SmallestNonzeroFloat64}, vec3d{1}, vec3d{2}); ok || p != (vec3d{}) || q != (vec3d{}) {
		t.Fatalf("silently collapsed a nonzero segment: %v, %v, %t", p, q, ok)
	}
	for _, v := range []float64{math.NaN(), math.Inf(-1), math.Inf(1)} {
		for i := range 4 {
			var pts [4]vec3d
			pts[i][i%3] = v
			if p, q, ok := ClosestSegmentPoints(pts[0], pts[1], pts[2], pts[3]); ok || p != (vec3d{}) || q != (vec3d{}) {
				t.Fatalf("invalid endpoint %d: %v, %v, %t", i, p, q, ok)
			}
		}
	}
}

func TestClosestSegmentPointsOptimality(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 27))
	point := func() vec3d { return vec3d{r.Float64(), r.Float64(), r.Float64()} }
	// Squared distance is convex in the two segment parameters. At a
	// minimum neither point can approach the other by moving toward
	// either of its endpoints.
	check := func(a, b, p, q vec3d) {
		t.Helper()
		link := b.sub(a)
		u := p.sub(a).dot(link) / link.dot(link)
		checkPoint(t, p, a.add(link.scale(min(1, max(0, u)))))
		if q.sub(p).dot(a.sub(p)) > 1e-12 || q.sub(p).dot(b.sub(p)) > 1e-12 {
			t.Fatalf("%v on [%v,%v] can move closer to %v", p, a, b, q)
		}
	}
	for range 512 {
		a, b, c, d := point(), point(), point(), point()
		p, q, ok := ClosestSegmentPoints(a, b, c, d)
		if !ok {
			t.Fatal("ordinary coordinates rejected")
		}
		check(a, b, p, q)
		check(c, d, q, p)
	}
}

func TestClosestSegmentPointsAllocations(t *testing.T) {
	if n := testing.AllocsPerRun(100, func() {
		if _, _, ok := ClosestSegmentPoints(vec3d{}, vec3d{.3}, vec3d{.12, .04, -.2}, vec3d{.16, .06, .2}); !ok {
			t.Fatal("ordinary coordinates rejected")
		}
	}); n != 0 {
		t.Fatalf("%g allocations per query", n)
	}
}

func BenchmarkClosestSegmentPoints(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		ClosestSegmentPoints(vec3d{}, vec3d{.3}, vec3d{.12, .04, -.2}, vec3d{.16, .06, .2})
	}
}
