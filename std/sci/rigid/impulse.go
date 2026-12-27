// Based on GoSX physics/body.go, math.go and support.go, Copyright (c) 2026 M31 Labs.
// See ../detmath/LICENSE-GOSX.

// Package rigid computes rigid-body velocity changes in world space.
package rigid

import "math"

// PointImpulse returns the changes in linear and angular velocity from one
// impulse. Offset is the application point minus the center of mass. Supply
// the world inverse inertia tensor as three columns, invInertia[column][row].
// All vectors use the same right-handed world frame.
//
// Zero inverse mass locks translation. A zero tensor locks rotation. The
// caller supplies a physically valid tensor and any desired lever dead zone.
// Negative inverse mass, nonfinite inputs or overflow return zero deltas and
// false. A zero impulse is valid.
func PointImpulse(offset, impulse [3]float64, invMass float64, invInertia [3][3]float64) (linear, angular [3]float64, ok bool) {
	if !(invMass >= 0 && invMass <= math.MaxFloat64) || !finite(offset) || !finite(impulse) ||
		!finite(invInertia[0]) || !finite(invInertia[1]) || !finite(invInertia[2]) {
		return [3]float64{}, [3]float64{}, false
	}
	for i := range linear {
		linear[i] = float64(impulse[i] * invMass)
	}
	if !finite(linear) {
		return [3]float64{}, [3]float64{}, false
	}
	if offset == [3]float64{} || invInertia == [3][3]float64{} {
		return linear, angular, true
	}

	// Round each product before addition or subtraction, including on
	// machines with fused multiply-add. Angular impulse is offset × impulse.
	x := float64(offset[1]*impulse[2]) - float64(offset[2]*impulse[1])
	y := float64(offset[2]*impulse[0]) - float64(offset[0]*impulse[2])
	z := float64(offset[0]*impulse[1]) - float64(offset[1]*impulse[0])
	for i := range angular {
		angular[i] = float64(invInertia[0][i]*x) + float64(invInertia[1][i]*y) + float64(invInertia[2][i]*z)
	}
	if !finite(angular) {
		return [3]float64{}, [3]float64{}, false
	}
	return linear, angular, true
}

func finite(v [3]float64) bool {
	return math.Abs(v[0]) <= math.MaxFloat64 && math.Abs(v[1]) <= math.MaxFloat64 && math.Abs(v[2]) <= math.MaxFloat64
}
