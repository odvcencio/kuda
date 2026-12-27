// Adapted from GoSX motion/animgraph/endaim.go, Copyright (c) 2026 M31 Labs.
// See ../sci/detmath/LICENSE-GOSX.

package gfx3d

import (
	"math"

	"github.com/odvcencio/kuda/std/sci/detmath"
)

// EndAimLimits bounds the change from the end joint's local rest pose.
// All angles are nonnegative radians. Zero allows no turn.
type EndAimLimits struct {
	MaxSwing     float64 // Bend away from the forearm axis.
	MaxTwist     float64 // Turn about the axis at the wrist.
	ForearmTwist float64 // Additional turn available from the parent.
}

// AimEnd turns a palm toward a world normal after a two-bone reach.
// Supply unit rotations for the hand and forearm in world space and the
// hand at rest in forearm space. palmLocal points out of the palm in hand
// space. twistAxis points from elbow to wrist in forearm space.
//
// Set the hand's local rotation to local and postmultiply the forearm's
// local rotation by Quat64FromAxisAngle(twistAxis, midTwist). This keeps
// the wrist in place. Weight blends from the animated pose to the limited
// pose, with full effect at 1 and above. Nonpositive weight, directions
// shorter than 1e-6 and invalid targets return the animated local rotation
// with no parent twist. Invalid world rotations return identity and zero.
func AimEnd(endWorld, parentWorld, restLocal Quat64, palmLocal, twistAxis, normal [3]float64, weight float64, limits EndAimLimits) (local Quat64, midTwist float64) {
	if !aimUnit(endWorld) || !aimUnit(parentWorld) {
		return Quat64{W: 1}, 0
	}
	inv := parentWorld.Conjugate()
	local = inv.Mul(endWorld)
	if !(weight > 0 && weight <= math.MaxFloat64) || !aimUnit(restLocal) ||
		!(min(limits.MaxSwing, limits.MaxTwist, limits.ForearmTwist) >= 0 &&
			max(limits.MaxSwing, limits.MaxTwist, limits.ForearmTwist) <= math.MaxFloat64) {
		return local, 0
	}
	axis := vec3d(twistAxis)
	a, b, c := axis.length(), vec3d(palmLocal).length(), vec3d(normal).length()
	if !(min(a, b, c) >= directionEpsilon && max(a, b, c) <= math.MaxFloat64) {
		return local, 0
	}
	axis = axis.div(a)
	palm := vec3d(palmLocal).rotate(endWorld)
	turn := Quat64FromTo(palm, normal, 1)
	wanted := inv.Mul(turn.Mul(endWorld))
	delta := wanted.Mul(restLocal.Conjugate()).unitKey()

	// Factor the turn relative to rest as twist * swing. Only the part
	// of the twist kept at the wrist belongs in the new local rotation.
	if delta.W < 0 {
		delta = delta.negated()
	}
	projection := vec3d{delta.X, delta.Y, delta.Z}.dot(axis)
	twist := 2 * detmath.Atan2(projection, delta.W)
	swing := aimTurn(axis, 1, twist).Conjugate().Mul(delta)
	if swing.W < 0 {
		swing = swing.negated()
	}
	v := vec3d{swing.X, swing.Y, swing.Z}
	if length := v.length(); 2*detmath.Atan2(length, swing.W) > limits.MaxSwing {
		swing = aimTurn(v, length, limits.MaxSwing)
	}
	kept := max(-limits.MaxTwist, min(limits.MaxTwist, twist))
	excess := max(-limits.ForearmTwist, min(limits.ForearmTwist, twist-kept))
	aimed := aimTurn(axis, 1, kept).Mul(swing.Mul(restLocal)).unitKey()
	weight = min(weight, 1)
	return blendAim(local, aimed, weight), excess * weight
}

// Allow rounding of unit keys decoded from float32 without perturbing
// valid replay keys by normalizing them again.
func aimUnit(q Quat64) bool { return math.Abs(q.dot(q)-1) <= 1e-6 }

func (q Quat64) negated() Quat64 { return Quat64{-q.X, -q.Y, -q.Z, -q.W} }

// Preserve the key sampler's rounding order even for a very small swing.
func aimTurn(axis vec3d, length, angle float64) Quat64 {
	if length < 1e-12 {
		return Quat64{W: 1}
	}
	v := axis.scale(detmath.Sin(angle/2) / length)
	return Quat64{v[0], v[1], v[2], detmath.Cos(angle / 2)}
}

// End-joint clips use weighted keys for close rotations and spherical
// interpolation below a dot product of .95. Both paths round products
// before addition, including when the host supports fused operations.
func blendAim(a, b Quat64, t float64) Quat64 {
	a, b = a.unitKey(), b.unitKey()
	d := a.dot(b)
	if d < 0 {
		d, b = -d, b.negated()
	}
	u, v := 1-t, t
	if d < .95 {
		angle := detmath.Acos(d)
		s := detmath.Sin(angle)
		u, v = detmath.Sin(u*angle)/s, detmath.Sin(v*angle)/s
	}
	return Quat64{
		float64(a.X*u) + float64(b.X*v),
		float64(a.Y*u) + float64(b.Y*v),
		float64(a.Z*u) + float64(b.Z*v),
		float64(a.W*u) + float64(b.W*v),
	}.unitKey()
}
