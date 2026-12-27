// Portions Copyright 2009 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style license, see LICENSE-GO.
// Adapted from GoSX det/inverse.go, Copyright (c) 2026 M31 Labs.
// See LICENSE-GOSX. The arctangent algorithm is based on the Cephes
// library by Stephen L. Moshier, as ported by the Go authors.

// Package detmath provides binary64 functions for replaying simulations
// across Go hosts. Results match m31labs.dev/gosx/det at commit 56bc5cd144a8.
// Explicit float64 conversions round products before additions, including
// on platforms that can otherwise fuse a multiply and an add.
package detmath

import "math"

// Acos returns the inverse cosine of x in radians in [0, π]. It returns
// math.NaN() outside [-1, 1].
func Acos(x float64) float64 {
	if math.IsNaN(x) {
		return x
	}
	a := math.Abs(x)
	if a > 1 {
		return math.NaN()
	}
	// Compute asin from the smaller ratio. Keep both subtractions
	// near ±1 to match the rounding of the replay calculation.
	b := math.Sqrt(1 - float64(a*a))
	var angle float64
	if a > .7 {
		angle = math.Pi/2 - atanPositive(b/a)
	} else {
		angle = atanPositive(a / b)
	}
	return math.Pi/2 - math.Copysign(angle, x)
}

// Atan2 returns the angle in radians from the positive x-axis to (x, y).
// The sign of y selects the side of the axis, including for signed zero.
// A NaN argument returns math.NaN().
func Atan2(y, x float64) float64 {
	var a float64
	switch {
	case math.IsNaN(y) || math.IsNaN(x):
		return math.NaN()
	case y == 0:
		a = 0
	case x == 0:
		return math.Copysign(math.Pi/2, y)
	case math.IsInf(y, 0) && math.IsInf(x, 0):
		a = math.Pi / 4
	default:
		a = atanPositive(math.Abs(y / x))
	}
	// Recover both signs from the inputs. A subnormal ratio may have
	// rounded to zero even though y is nonzero.
	if math.Signbit(x) {
		a = math.Pi - a
	}
	return math.Copysign(a, y)
}

func atanPositive(x float64) float64 {
	const halfPiTail = 6.123233995736765886130e-17
	switch {
	case x <= .66:
		return atanSmall(x)
	case x > 2.41421356237309504880: // tan(3π/8)
		return math.Pi/2 - atanSmall(1/x) + halfPiTail
	default:
		return math.Pi/4 + atanSmall((x-1)/(x+1)) + .5*halfPiTail
	}
}

// atanSmall evaluates the rational approximation for |x| <= 0.66.
func atanSmall(x float64) float64 {
	z := float64(x * x)
	p := float64(-8.750608600031904122785e-01*z) - 1.615753718733365076637e+01
	p = float64(p*z) - 7.500855792314704667340e+01
	p = float64(p*z) - 1.228866684490136173410e+02
	p = float64(p*z) - 6.485021904942025371773e+01
	q := z + 2.485846490142306297962e+01
	q = float64(q*z) + 1.650270098316988542046e+02
	q = float64(q*z) + 4.328810604912902668951e+02
	q = float64(q*z) + 4.853903996359136964868e+02
	q = float64(q*z) + 1.945506571482613964425e+02
	return float64(x*(float64(z*p)/q)) + x
}
