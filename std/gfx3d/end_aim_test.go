package gfx3d

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
)

// Computed independently with GoSX animgraph.AimEnd at 56bc5cd144a8.
// Covers both interpolation branches, negative quaternion signs, limits
// and weights at and beyond the endpoints.
func TestAimEndReplay(t *testing.T) {
	rng := rand.NewPCG(671, 23)
	next := func() float64 { return float64(int64(rng.Uint64())) * 0x1p-63 }
	vec := func() vec3d { return vec3d{next(), next(), next()} }
	key := func() Quat64 { return Quat64{next(), next(), next(), next()}.Normalize() }
	h := sha256.New()
	for i := range 4096 {
		end, parent, rest := key(), key(), key()
		palm, axis, target := vec(), vec(), vec()
		weight := [...]float64{0, .01, .375, .95, 1, 2}[i%6]
		q, mid := AimEnd(end, parent, rest, palm, axis, target, weight, EndAimLimits{.9, .3, .7})
		for _, v := range [...]float64{q.X, q.Y, q.Z, q.W, mid} {
			var buf [8]byte
			binary.LittleEndian.PutUint64(buf[:], math.Float64bits(v))
			h.Write(buf[:])
		}
		if weight == 0 && (q != parent.Conjugate().Mul(end) || mid != 0) {
			t.Fatalf("case %d changed the animated key at zero weight", i)
		}
		// With wide limits, arbitrary world targets must be reachable.
		free, spin := AimEnd(end, parent, rest, palm, axis, target, 1, EndAimLimits{math.Pi, math.Pi, 0})
		if spin != 0 {
			t.Fatalf("case %d moved the forearm with no allowance", i)
		}
		checkPoint(t, jointTurn(parent.Mul(free), palm.div(palm.length())), target.div(target.length()))
	}
	if got := fmt.Sprintf("%x", h.Sum(nil)); got != "22ab39b35bd0d9ad7be6b11642ce48c577e023c931148d88e498cd60b5014376" {
		t.Fatalf("end aim digest %s", got)
	}
}

func TestAimEndLimits(t *testing.T) {
	x, y, z := vec3d{1}, vec3d{0, 1}, vec3d{0, 0, 1}
	turn := Quat64FromAxisAngle
	parent, rest := turn(y, .4), turn(x, -.2)
	limits := EndAimLimits{MaxSwing: .25, MaxTwist: .3, ForearmTwist: .4}
	// Aim along the existing palm. The animated swing and twist already
	// exceed the limits, so only full weight should impose the full clamp.
	for _, sign := range []float64{-1, 1} {
		animated := turn(z, sign*.95).Mul(turn(x, .6)).Mul(rest)
		end := parent.Mul(animated)
		target := jointTurn(end, y)
		clamped := turn(z, sign*.3).Mul(turn(x, .25)).Mul(rest)
		for _, w := range []float64{0, 1e-8, .5, 1, 1.5} {
			local, mid := AimEnd(end, parent, rest, y, z.scale(4), target, w, limits)
			if !(math.Abs(mid-sign*.4*min(w, 1)) < 1e-12) {
				t.Fatalf("weight %g forearm spin %g", w, mid)
			}
			// This arc is wide enough for spherical interpolation.
			want := animated.Slerp(clamped, min(w, 1))
			checkPoint(t, jointTurn(local, x), jointTurn(want, x))
			checkPoint(t, jointTurn(local, y), jointTurn(want, y))
			forearm := parent.Mul(turn(z, mid))
			checkPoint(t, jointTurn(forearm, z), jointTurn(parent, z))
		}
	}
}

func TestAimEndPalm(t *testing.T) {
	id := Quat64{W: 1}
	x, z := vec3d{1}, vec3d{0, 0, 1}
	for _, angle := range []float64{-.6, .1, .6, math.Pi - 1e-7, math.Pi} {
		target := jointTurn(Quat64FromAxisAngle(z, angle), x)
		local, mid := AimEnd(id, id, id, x, z, target, 1, EndAimLimits{MaxTwist: .2, ForearmTwist: math.Pi})
		// At exactly pi either sign of the twist leads to the same palm.
		if !(math.Abs(math.Abs(mid)-max(math.Abs(angle)-.2, 0)) < 1e-12) {
			t.Fatalf("turn %g gave forearm spin %g", angle, mid)
		}
		checkPoint(t, jointTurn(Quat64FromAxisAngle(z, mid).Mul(local), x), target)
	}
}

func TestAimEndInvalid(t *testing.T) {
	id, x, y, z := Quat64{W: 1}, vec3d{1}, vec3d{0, 1}, vec3d{0, 0, 1}
	end := Quat64FromAxisAngle(x, .2)
	bad, tiny := vec3d{math.Inf(1)}, vec3d{1e-8}
	for _, tc := range []struct {
		palm, axis, normal vec3d
		weight             float64
		limits             EndAimLimits
	}{
		{bad, z, y, 1, EndAimLimits{}}, {x, bad, y, 1, EndAimLimits{}}, {x, z, bad, 1, EndAimLimits{}},
		{tiny, z, y, 1, EndAimLimits{}}, {x, vec3d{}, y, 1, EndAimLimits{}}, {x, z, tiny, 1, EndAimLimits{}},
		{x, z, y, -1, EndAimLimits{}}, {x, z, y, math.NaN(), EndAimLimits{}}, {x, z, y, math.Inf(1), EndAimLimits{}},
		{x, z, y, 1, EndAimLimits{MaxSwing: -1}}, {x, z, y, 1, EndAimLimits{MaxTwist: math.NaN()}},
		{x, z, y, 1, EndAimLimits{ForearmTwist: math.Inf(1)}},
	} {
		if q, m := AimEnd(end, id, id, tc.palm, tc.axis, tc.normal, tc.weight, tc.limits); q != end || m != 0 {
			t.Fatalf("invalid target %+v moved the hand: %v %g", tc, q, m)
		}
	}
	for _, q := range []Quat64{{}, {W: math.NaN()}, {X: math.Inf(1)}} {
		if local, m := AimEnd(end, id, q, x, z, y, 1, EndAimLimits{}); local != end || m != 0 {
			t.Errorf("invalid rest %v moved hand", q)
		}
		if local, m := AimEnd(q, id, id, x, z, y, 1, EndAimLimits{}); local != id || m != 0 {
			t.Errorf("invalid world %v returned %v %g", q, local, m)
		}
		if local, m := AimEnd(end, q, id, x, z, y, 1, EndAimLimits{}); local != id || m != 0 {
			t.Errorf("invalid parent %v returned %v %g", q, local, m)
		}
	}
}

func TestAimEndReuse(t *testing.T) {
	id := Quat64{W: 1}
	if n := testing.AllocsPerRun(100, func() {
		q, m := AimEnd(id, id, id, vec3d{1}, vec3d{0, 0, 1}, vec3d{0, 1, 1}, .6, EndAimLimits{.9, .25, .5})
		if q == id || m == 0 {
			t.Fatal("no aim")
		}
	}); n != 0 {
		t.Fatalf("allocated %g times", n)
	}
}
