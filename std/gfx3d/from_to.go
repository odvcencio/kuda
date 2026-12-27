// Based on GoSX motion/animgraph/endaim.go, Copyright (c) 2026 M31 Labs.
// See ../sci/detmath/LICENSE-GOSX.

package gfx3d

import (
	"math"

	"github.com/odvcencio/kuda/std/sci/detmath"
)

// Quat64FromTo rotates from toward to along the shortest arc. Weight is
// the fraction of the angle, clamped to [0,1]. Opposite directions choose
// a stable perpendicular axis. Directions shorter than 1e-6, non-finite
// inputs and nonpositive weights give the identity.
func Quat64FromTo(from, to [3]float64, weight float64) Quat64 {
	return Quat64FromToLimited(from, to, math.Pi, weight)
}

// Quat64FromToLimited caps the shortest arc at maxAngle radians before
// applying weight. A cap of pi or more gives Quat64FromTo. A nonpositive
// or non-finite cap gives the identity. Direction and weight rules match
// Quat64FromTo, including the choice of axis for opposite directions.
func Quat64FromToLimited(from, to [3]float64, maxAngle, weight float64) Quat64 {
	if !(maxAngle > 0 && maxAngle <= math.MaxFloat64) {
		return Quat64{W: 1}
	}
	if !(weight > 0 && weight <= math.MaxFloat64) {
		return Quat64{W: 1}
	}
	a, okA := vec3d(from).turnDirection()
	b, okB := vec3d(to).turnDirection()
	if !okA || !okB {
		return Quat64{W: 1}
	}
	axis := a.cross(b)
	dot := a.dot(b)
	sine := axis.length()
	length := sine
	// A resolvable cross product chooses the side of a partial turn.
	// Reserve the fallback axis for collinearity within roundoff.
	const parallelTolerance = 4 * 0x1p-52
	if sine <= parallelTolerance {
		if dot > 0 {
			return Quat64{W: 1}
		}
		axis = vec3d{0, -a[2], a[1]}
		if axis.length() < directionEpsilon {
			axis = vec3d{a[2], 0, -a[0]}
		}
		length = axis.length()
	}
	half := .5 * min(weight, 1) * min(maxAngle, detmath.Atan2(sine, dot))
	k := detmath.Sin(half) / length
	return Quat64{X: axis[0] * k, Y: axis[1] * k, Z: axis[2] * k, W: detmath.Cos(half)}
}

// Preserve ordinary replay arithmetic. Only rescale when squaring a
// finite component overflowed, before dividing by the vector length.
func (v vec3d) turnDirection() (vec3d, bool) {
	n := v.length()
	if math.IsInf(n, 1) {
		largest := max(math.Abs(v[0]), math.Abs(v[1]), math.Abs(v[2]))
		if math.IsInf(largest, 1) {
			return vec3d{}, false
		}
		v = v.div(largest)
		n = v.length()
	}
	if !(n >= directionEpsilon) {
		return vec3d{}, false
	}
	return v.div(n), true
}

const directionEpsilon = 1e-6

// Round products before addition, matching the replay quaternion operations.
type vec3d [3]float64

func (v vec3d) dot(w vec3d) float64 {
	return float64(v[0]*w[0]) + float64(v[1]*w[1]) + float64(v[2]*w[2])
}

func (v vec3d) cross(w vec3d) vec3d {
	return vec3d{
		float64(v[1]*w[2]) - float64(v[2]*w[1]),
		float64(v[2]*w[0]) - float64(v[0]*w[2]),
		float64(v[0]*w[1]) - float64(v[1]*w[0]),
	}
}

func (v vec3d) length() float64     { return math.Sqrt(v.dot(v)) }
func (v vec3d) div(d float64) vec3d { return vec3d{v[0] / d, v[1] / d, v[2] / d} }
func (v vec3d) scale(s float64) vec3d {
	return vec3d{float64(v[0] * s), float64(v[1] * s), float64(v[2] * s)}
}
func (v vec3d) add(w vec3d) vec3d { return vec3d{v[0] + w[0], v[1] + w[1], v[2] + w[2]} }
func (v vec3d) sub(w vec3d) vec3d { return vec3d{v[0] - w[0], v[1] - w[1], v[2] - w[2]} }
