// Binary64 rotations adapted from GoSX physics/math.go and
// motion/animgraph/{fk,endaim}.go, Copyright (c) 2026 M31 Labs.
// See ../sci/detmath/LICENSE-GOSX.

package gfx3d

import (
	"math"

	"github.com/odvcencio/kuda/std/sci/detmath"
)

// Quat64 is a replay rotation in XYZW order. Its products round before
// addition, including on machines that support fused multiply-add.
// Convert to the 16-byte Quat only at the rendering boundary.
type Quat64 struct{ X, Y, Z, W float64 }

const rotationEpsilon = 1e-9

// Quat64FromAxisAngle rotates about an axis by radians, right-handed.
// An axis of length at most 1e-9 gives the identity.
func Quat64FromAxisAngle(axis [3]float64, radians float64) Quat64 {
	x, y, z := axis[0], axis[1], axis[2]
	length := math.Sqrt(float64(x*x) + float64(y*y) + float64(z*z))
	if length <= rotationEpsilon || math.IsInf(length, 0) {
		return Quat64{0, 0, 0, 1}
	}
	half := radians * .5
	s := detmath.Sin(half)
	return Quat64{(x / length) * s, (y / length) * s, (z / length) * s, detmath.Cos(half)}.Normalize()
}

// Normalize returns a unit rotation, or the identity at lengths up to 1e-9.
func (q Quat64) Normalize() Quat64 {
	length := math.Sqrt(q.dot(q))
	if length <= rotationEpsilon {
		return Quat64{0, 0, 0, 1}
	}
	return q.div(length)
}

func (q Quat64) div(length float64) Quat64 {
	return Quat64{q.X / length, q.Y / length, q.Z / length, q.W / length}
}

func (q Quat64) dot(r Quat64) float64 {
	return float64(q.X*r.X) + float64(q.Y*r.Y) + float64(q.Z*r.Z) + float64(q.W*r.W)
}

// Conjugate negates the vector part. For a unit rotation it is the inverse.
func (q Quat64) Conjugate() Quat64 {
	return Quat64{-q.X, -q.Y, -q.Z, q.W}
}

// Mul returns the Hamilton product q*r, applying r first. It leaves the
// length unchanged for unit inputs up to rounding error.
func (q Quat64) Mul(r Quat64) Quat64 {
	x, y, z, w := q.X, q.Y, q.Z, q.W
	return Quat64{
		float64(w*r.X) + float64(x*r.W) + float64(y*r.Z) - float64(z*r.Y),
		float64(w*r.Y) - float64(x*r.Z) + float64(y*r.W) + float64(z*r.X),
		float64(w*r.Z) + float64(x*r.Y) - float64(y*r.X) + float64(z*r.W),
		float64(w*r.W) - float64(x*r.X) - float64(y*r.Y) - float64(z*r.Z),
	}
}

// Nlerp blends joint rotations linearly in the closer hemisphere, then
// normalizes. It normalizes both inputs first. For animation keys, lengths
// strictly below 1e-12 give the identity. Values outside [0,1] extrapolate.
func (q Quat64) Nlerp(to Quat64, t float64) Quat64 {
	a, b := q.unitKey(), to.unitKey()
	if a.dot(b) < 0 {
		b = Quat64{-b.X, -b.Y, -b.Z, -b.W}
	}
	return a.lerp(b, t).unitKey()
}

func (q Quat64) unitKey() Quat64 {
	length := math.Sqrt(q.dot(q))
	if length < 1e-12 {
		return Quat64{0, 0, 0, 1}
	}
	return q.div(length)
}

func (a Quat64) lerp(b Quat64, t float64) Quat64 {
	return Quat64{
		a.X + float64((b.X-a.X)*t),
		a.Y + float64((b.Y-a.Y)*t),
		a.Z + float64((b.Z-a.Z)*t),
		a.W + float64((b.W-a.W)*t),
	}
}

// Slerp takes the shortest arc between rotations. It normalizes both
// inputs and the output. A dot product above .9995 after sign selection
// uses linear interpolation. Values of t outside [0,1] extrapolate.
func (q Quat64) Slerp(to Quat64, t float64) Quat64 {
	a, b := q.Normalize(), to.Normalize()
	dot := a.dot(b)
	if dot < 0 {
		b = Quat64{-b.X, -b.Y, -b.Z, -b.W}
		dot = -dot
	}
	if dot > .9995 {
		return a.lerp(b, t).Normalize()
	}
	angle := detmath.Acos(dot)
	step := angle * t
	sinStep, sinAngle := detmath.Sin(step), detmath.Sin(angle)
	u, v := detmath.Cos(step)-dot*sinStep/sinAngle, sinStep/sinAngle
	return Quat64{
		float64(a.X*u) + float64(b.X*v),
		float64(a.Y*u) + float64(b.Y*v),
		float64(a.Z*u) + float64(b.Z*v),
		float64(a.W*u) + float64(b.W*v),
	}.Normalize()
}

// Float32 rounds each component once for Transform.Rotation.
func (q Quat64) Float32() Quat {
	return Quat{X: float32(q.X), Y: float32(q.Y), Z: float32(q.Z), W: float32(q.W)}
}

// SetRotationSlerp samples a glTF LINEAR rotation channel between unit
// keys along the shortest arc. It computes the weights in float64, then
// blends in float32. ToMat4 performs the final normalization.
func (tr *Transform) SetRotationSlerp(a, b Quat, t float64) {
	if t == 0 {
		tr.Rotation = a
		return
	}
	dot := float64(a.X)*float64(b.X) + float64(a.Y)*float64(b.Y) + float64(a.Z)*float64(b.Z) + float64(a.W)*float64(b.W)
	u, v := 1-t, t
	if math.Abs(dot) <= .9995 {
		theta := math.Acos(math.Abs(dot))
		sin := math.Sin(theta)
		u, v = math.Sin(u*theta)/sin, math.Sin(v*theta)/sin
	}
	if dot < 0 {
		v = -v
	}
	x, y := float32(u), float32(v)
	tr.Rotation = Quat{X: a.X*x + b.X*y, Y: a.Y*x + b.Y*y, Z: a.Z*x + b.Z*y, W: a.W*x + b.W*y}
}

// SetHalfRotation follows half of a finite local rotation, useful for
// twist joints. It sums q with the identity of equal length in the same
// hemisphere. ToMat4 normalizes this midpoint on the shorter arc. A zero
// quaternion gives the identity.
func (tr *Transform) SetHalfRotation(q Quat) {
	// Accumulate from rounded X². Otherwise a fused multiply-add can
	// round Y² first and move the twist joint by one ULP.
	n2 := float32(q.X*q.X) + q.Y*q.Y + q.Z*q.Z + q.W*q.W
	if n2 < 0x1p-120 || n2 > 0x1p120 {
		// The midpoint can have four times the squared length of q.
		// Keep both norms in the normal range. Divide components directly
		// because the reciprocal of a subnormal scale can overflow.
		s := max(gosxAbsf(q.X), gosxAbsf(q.Y), gosxAbsf(q.Z), gosxAbsf(q.W))
		if s == 0 {
			tr.Rotation = Quat{W: 1}
			return
		}
		q = Quat{X: q.X / s, Y: q.Y / s, Z: q.Z / s, W: q.W / s}
		n2 = float32(q.X*q.X) + q.Y*q.Y + q.Z*q.Z + q.W*q.W
	}
	length := gosxSqrtf(n2)
	if q.W < 0 {
		length = -length
	}
	q.W += length
	tr.Rotation = q
}
