package rigid

import (
	"math"
	"math/rand/v2"
	"testing"
)

type vec = [3]float64
type tensor = [3][3]float64

func TestPointImpulse(t *testing.T) {
	r, j := vec{2, -1, 3}, vec{1, 4, -2}
	inv := tensor{{1, .25, 0}, {.25, .5, -.125}, {0, -.125, .75}}
	v, w := vec{.5, 2, -1}, vec{-8.25, -.125, 5.875}
	for _, tc := range []struct {
		name            string
		offset, impulse vec
		massInv         float64
		inertia         tensor
		linear, angular vec
	}{
		{"off-center", r, j, .5, inv, v, w},
		{"center", vec{}, j, .5, inv, v, vec{}},
		{"parallel", j, j, .5, inv, v, vec{}},
		{"no impulse", r, vec{}, .5, inv, vec{}, vec{}},
		{"pivot", r, j, 0, inv, vec{}, w},
		{"rotation locked", r, j, .5, tensor{}, v, vec{}},
		{"stationary", r, j, 0, tensor{}, vec{}, vec{}},
		{"y locked", r, j, .5, tensor{{1}, {}, {0, 0, 1}}, v, vec{-10, 0, 9}},
		{"small offset", vec{1e-12}, vec{0, 1}, 1, tensor{{}, {}, {0, 0, 1}}, vec{0, 1}, vec{0, 0, 1e-12}},
		// Reflect across the YZ plane. Angular velocity is an axial vector.
		{"mirror", vec{-2, -1, 3}, vec{-1, 4, -2}, .5,
			tensor{{1, -.25, 0}, {-.25, .5, -.125}, {0, -.125, .75}}, vec{-.5, 2, -1}, vec{w[0], -w[1], -w[2]}},
	} {
		gotV, gotW, ok := PointImpulse(tc.offset, tc.impulse, tc.massInv, tc.inertia)
		if !ok || gotV != tc.linear || gotW != tc.angular {
			t.Errorf("%s: got %v %v %t, want %v %v true", tc.name, gotV, gotW, ok, tc.linear, tc.angular)
		}
	}
}

func TestPointImpulseMatrix(t *testing.T) {
	// Compute (I^-1 [r]×) J by matrix composition. Use exact dyadic values
	// and include asymmetric matrices to catch a row/column transposition.
	rng := rand.New(rand.NewPCG(88, 19))
	next := func() vec {
		return vec{float64(rng.IntN(129)-64) / 8, float64(rng.IntN(129)-64) / 8, float64(rng.IntN(129)-64) / 8}
	}
	for range 1024 {
		r, j, inv := next(), next(), tensor{next(), next(), next()}
		skew := tensor{{0, -r[2], r[1]}, {r[2], 0, -r[0]}, {-r[1], r[0], 0}} // rows
		var want vec
		for i := range 3 {
			for k := range 3 {
				var entry float64
				for l := range 3 {
					entry += inv[l][i] * skew[l][k]
				}
				want[i] += entry * j[k]
			}
		}
		v, w, ok := PointImpulse(r, j, 1, inv)
		if !ok || v != j || w != want {
			t.Fatalf("r=%v J=%v columns=%v: got %v %v %t, want %v %v true", r, j, inv, v, w, ok, j, want)
		}
	}
}

func TestPointImpulseRounding(t *testing.T) {
	// Binary64 products rounded before each subtraction and sum.
	inv := tensor{{3.4, .61, -.72}, {.61, 1.9, .85}, {-.72, .85, 4.6}}
	v, w, ok := PointImpulse(vec{.23, -.31, .07}, vec{-41.8, 2.7, 17.4}, .037, inv)
	want := [...]uint64{0xbff8bedfa43fe5c8, 0x3fb9930be0ded289, 0x3fe49a027525460a,
		0xc02ca6ba493c89f4, 0xc03b0e26d4801f74, 0xc04d4f43419e2fff}
	for i, x := range [...]float64{v[0], v[1], v[2], w[0], w[1], w[2]} {
		if !ok || math.Float64bits(x) != want[i] {
			t.Fatalf("component %d: got %#x, want %#x", i, math.Float64bits(x), want[i])
		}
	}
}

func TestPointImpulseInvalid(t *testing.T) {
	reject := func(r, j vec, m float64, inv tensor) {
		t.Helper()
		if v, w, ok := PointImpulse(r, j, m, inv); ok || v != (vec{}) || w != (vec{}) {
			t.Fatalf("invalid impulse returned %v %v %t", v, w, ok)
		}
	}
	for _, x := range []float64{math.NaN(), math.Inf(-1), math.Inf(1)} {
		reject(vec{0, 0, x}, vec{}, 1, tensor{})
		reject(vec{}, vec{0, x}, 1, tensor{})
		reject(vec{}, vec{}, x, tensor{})
		reject(vec{}, vec{}, 1, tensor{{}, {}, {0, 0, x}})
	}
	reject(vec{}, vec{}, -1, tensor{})
	reject(vec{}, vec{math.MaxFloat64}, 2, tensor{})
	reject(vec{math.MaxFloat64}, vec{0, 2}, 1, tensor{{}, {}, {0, 0, 1}})
	reject(vec{1}, vec{0, 2}, 1, tensor{{}, {}, {0, 0, math.MaxFloat64}})
}

func TestPointImpulseAllocations(t *testing.T) {
	n := testing.AllocsPerRun(100, func() {
		_, w, ok := PointImpulse(vec{1}, vec{0, 2}, 1, tensor{{}, {}, {0, 0, 1}})
		if !ok || w[2] != 2 {
			t.Fatal("missing spin")
		}
	})
	if n != 0 {
		t.Fatalf("got %v allocations per impulse", n)
	}
}

func BenchmarkPointImpulse(b *testing.B) {
	inv := tensor{{3.4, .61, -.72}, {.61, 1.9, .85}, {-.72, .85, 4.6}}
	for _, tc := range []struct {
		name   string
		offset vec
	}{{"centered", vec{}}, {"oblique", vec{.23, -.31, .07}}} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				PointImpulse(tc.offset, vec{-41.8, 2.7, 17.4}, .037, inv)
			}
		})
	}
}
