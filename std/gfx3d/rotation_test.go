package gfx3d

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
)

// The digest was evaluated independently with GoSX physics at 56bc5cd144a8.
// Alternate full arcs and nearly coincident keys, including negative dots
// and extrapolation. Normalize the source keys before the interpolation
// to retain the original key decoding order.
func TestQuat64Replay(t *testing.T) {
	rng := rand.NewPCG(121, 27)
	next := func() float64 { return float64(int64(rng.Uint64())) * 0x1p-63 }
	h := sha256.New()
	for i := range 4096 {
		a := Quat64{next(), next(), next(), next()}
		b := Quat64{next(), next(), next(), next()}
		if i%2 == 1 {
			b = a
			b.Y += .01
		}
		r := Quat64FromAxisAngle([3]float64{next(), next(), next()}, next()*8)
		q := a.Normalize().Slerp(b.Normalize(), next()).Mul(r).Normalize()
		for _, v := range [4]float64{q.X, q.Y, q.Z, q.W} {
			var buf [8]byte
			binary.LittleEndian.PutUint64(buf[:], math.Float64bits(v))
			h.Write(buf[:])
		}
	}
	if got := fmt.Sprintf("%x", h.Sum(nil)); got != "899da7b7806160540d95bb2fbfbffd9f3dfbd4403415d2ae0b3d428544d53104" {
		t.Fatalf("rotation digest %s", got)
	}
}

// Independently evaluated with GoSX animgraph's quatConj and quatNlerp
// at 56bc5cd144a8, including signed keys and extrapolated weights.
func TestQuat64LayerReplay(t *testing.T) {
	rng := rand.NewPCG(456, 3)
	next := func() float64 { return float64(int64(rng.Uint64())) * 0x1p-63 }
	h := sha256.New()
	for i := range 1024 {
		a := Quat64{next(), next(), next(), next()}
		b := Quat64{next(), next(), next(), next()}
		switch i % 32 {
		case 0:
			a = Quat64{}
		case 1:
			b = Quat64{X: 1e-12}
		}
		q := a.Conjugate().Nlerp(b, next())
		for _, v := range [4]float64{q.X, q.Y, q.Z, q.W} {
			var buf [8]byte
			binary.LittleEndian.PutUint64(buf[:], math.Float64bits(v))
			h.Write(buf[:])
		}
	}
	if got := fmt.Sprintf("%x", h.Sum(nil)); got != "40ae74df43fac71646092d452f17235261b6159db593e848f87b968264afbb3d" {
		t.Fatalf("blend digest %s", got)
	}
}

func TestQuat64LayerBlend(t *testing.T) {
	id := Quat64{W: 1}
	if got := (Quat64{Y: 2, Z: -3, W: -4}).Conjugate(); got != (Quat64{Y: -2, Z: 3, W: -4}) || !math.Signbit(got.X) {
		t.Fatalf("conjugate changed the length, scalar or zero sign: %v", got)
	}
	if (Quat64{}).Nlerp(Quat64{W: -2}, .5) != id ||
		id.Nlerp(Quat64{Y: math.Nextafter(1e-12, 0)}, 1) != id ||
		id.Nlerp(Quat64{Y: 1e-12}, 1) != (Quat64{Y: 1}) {
		t.Fatal("incorrect handling of antipodes or short animation keys")
	}
	if got := id.Nlerp(Quat64{X: 3}, .25); got != (Quat64{X: .25, W: .75}).Normalize() {
		t.Fatalf("expected a normalized linear blend, got %v", got)
	}
	key := Quat64{X: 3, W: 4}
	if id.Nlerp(key, .25) != id.Nlerp(Quat64{X: -3, W: -4}, .25) {
		t.Fatal("the key sign changed the blend")
	}
}

func TestQuat64Composition(t *testing.T) {
	id := Quat64{0, 0, 0, 1}
	if (Quat64{}).Normalize() != id || Quat64FromAxisAngle([3]float64{1e-9}, 1) != id || id.Slerp(Quat64{0, 0, 0, -1}, .5) != id {
		t.Fatal("degenerate or antipodal identity")
	}
	x := Quat64FromAxisAngle([3]float64{2}, math.Pi/2)
	y := Quat64FromAxisAngle([3]float64{0, 3}, math.Pi/2)
	tr := IdentityTransform()
	tr.Rotation = y.Mul(x).Float32()
	m := tr.ToMat4()
	// A quarter turn about X takes +Y to +Z, then Y takes +Z to +X.
	if math.Abs(float64(m[4])-1) > 1e-6 || math.Abs(float64(m[5])) > 1e-6 || math.Abs(float64(m[6])) > 1e-6 {
		t.Fatalf("composition reversed: %v", m)
	}
}

func TestTransformRotationTracks(t *testing.T) {
	tr := IdentityTransform()
	tr.Translation.X = 7
	tr.Scale.Y = 3
	id := tr.Rotation
	// At one third of the way to a half turn, a normalized linear
	// blend gives the wrong angle. The +Z direction must turn 60°.
	tr.SetRotationSlerp(id, Quat{Y: 1}, 1.0/3)
	m := tr.ToMat4()
	if math.Abs(float64(m[8])-math.Sqrt(.75)) > 1e-6 || math.Abs(float64(m[10])-.5) > 1e-6 {
		t.Fatalf("wrong arc: %v", m)
	}
	tr.SetRotationSlerp(id, Quat{W: -1}, .5)
	if tr.Rotation != id {
		t.Fatalf("antipodal keys: %v", tr)
	}
	tr.SetRotationSlerp(id, Quat{Y: -.6, W: -.8}, 0)
	if tr.Rotation != id {
		t.Fatal("first key changed")
	}
	// Near-coincident keys retain the unnormalized blend until ToMat4.
	tr.SetRotationSlerp(id, Quat{Y: -.02, W: -.9998}, .5)
	if tr.Rotation != (Quat{Y: .01, W: .9999}) {
		t.Fatalf("short linear blend: %v", tr.Rotation)
	}
	// The follower must pick the short arc even for a negative scalar
	// or an input whose length has yet to be normalized.
	tr.SetHalfRotation(Quat{Y: -6, W: -8})
	half := tr.ToMat4()
	if math.Abs(float64(half[8])-.6) > 1e-6 || math.Abs(float64(half[10])-.8) > 1e-6 || half[12] != 7 || half[5] != 3 {
		t.Fatalf("wrong follower transform: %v", half)
	}
}

func TestHalfRotationRounding(t *testing.T) {
	// A sampled elbow. Fusing X² into rounded Y² yields 0x3fb3a635
	// instead of the follower's original scalar on ARM64. Starting
	// with rounded X² gives the same answer here with or without FMA.
	q := Quat{
		X: math.Float32frombits(0x3f697c9e), Y: math.Float32frombits(0x3d069707),
		Z: math.Float32frombits(0xbd8587da), W: math.Float32frombits(0x3ece98d0),
	}
	for _, sign := range []float32{1, -1} {
		tr := IdentityTransform()
		tr.SetHalfRotation(Quat{X: q.X * sign, Y: q.Y * sign, Z: q.Z * sign, W: q.W * sign})
		if got := math.Float32bits(tr.Rotation.W * sign); got != 0x3fb3a634 {
			t.Fatalf("half rotation with sign %g: scalar bits %#x", sign, got)
		}
	}
}

func TestHalfRotationScale(t *testing.T) {
	tr := IdentityTransform()
	for _, scale := range []float32{math.SmallestNonzeroFloat32, 0x1p-75, 1, 0x1p60, math.MaxFloat32 / 4} {
		for _, k := range []float32{scale, -scale} {
			tr.SetHalfRotation(Quat{Y: 3 * k, W: 4 * k})
			m := tr.ToMat4()
			if !(math.Abs(float64(m[8])-.6) < 1e-6 && math.Abs(float64(m[10])-.8) < 1e-6) {
				t.Fatalf("wrong midpoint at scale %g: %v", k, m)
			}
		}
	}
	tr.SetHalfRotation(Quat{})
	if tr != IdentityTransform() {
		t.Fatalf("zero rotation: %v", tr)
	}
}

func TestRotationReuse(t *testing.T) {
	tr := IdentityTransform()
	if n := testing.AllocsPerRun(100, func() {
		a := Quat64FromAxisAngle([3]float64{0, 1}, .4)
		q := a.Slerp(Quat64{0, 0, 0, 1}, .25).Mul(a).Nlerp(a.Conjugate(), .5)
		tr.SetRotationSlerp(a.Float32(), q.Float32(), .25)
		tr.SetHalfRotation(tr.Rotation)
	}); n != 0 {
		t.Fatalf("rotation allocated %g times", n)
	}
}
