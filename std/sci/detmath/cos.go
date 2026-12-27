// Portions Copyright 2009 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style license, see LICENSE-GO.
// Adapted from GoSX det/trig.go, Copyright (c) 2026 M31 Labs.
// See LICENSE-GOSX. The sine and cosine algorithms are based on the Cephes
// library by Stephen L. Moshier, as ported by the Go authors.

package detmath

import (
	"math"
	"math/bits"
)

// Cos returns the cosine of x in radians. A NaN or infinite argument
// returns math.NaN().
func Cos(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return math.NaN()
	}
	j, z := reduce(math.Abs(x))
	zz := float64(z * z)
	var result float64
	if j&2 != 0 {
		// Odd quarter turns require the sine of the remainder.
		result = sinPoly(z, zz)
	} else {
		result = cosPoly(zz)
	}
	if j == 2 || j == 4 {
		return -result
	}
	return result
}

// Sin returns the sine of x in radians, preserving signed zero and NaN.
// An infinite argument returns math.NaN().
func Sin(x float64) float64 {
	if x == 0 || math.IsNaN(x) {
		return x
	}
	if math.IsInf(x, 0) {
		return math.NaN()
	}
	j, z := reduce(math.Abs(x))
	zz := float64(z * z)
	var result float64
	if j&2 == 0 {
		result = sinPoly(z, zz)
	} else {
		result = cosPoly(zz)
	}
	if (j >= 4) != (x < 0) {
		return -result
	}
	return result
}

func sinPoly(z, zz float64) float64 {
	p := float64(1.58962301576546568060e-10*zz) - 2.50507477628578072866e-8
	p = float64(p*zz) + 2.75573136213857245213e-6
	p = float64(p*zz) - 1.98412698295895385996e-4
	p = float64(p*zz) + 8.33333333332211858878e-3
	p = float64(p*zz) - 1.66666666666666307295e-1
	return z + float64(float64(z*zz)*p)
}

func cosPoly(zz float64) float64 {
	p := float64(-1.13585365213876817300e-11*zz) + 2.08757008419747316778e-9
	p = float64(p*zz) - 2.75573141792967388112e-7
	p = float64(p*zz) + 2.48015872888517045348e-5
	p = float64(p*zz) - 1.38888888888730564116e-3
	p = float64(p*zz) + 4.16666666666665929218e-2
	return (1 - float64(.5*zz)) + float64(float64(zz*zz)*p)
}

// reduce returns an even octant modulo eight and the signed remainder.
func reduce(x float64) (uint64, float64) {
	if x >= 1<<29 {
		return reduceLarge(x)
	}
	const (
		pi4A = 7.85398125648498535156e-1
		pi4B = 3.77489470793079817668e-8
		pi4C = 2.69515142907905952645e-15
	)
	j := uint64(x * (4 / math.Pi))
	j += j & 1
	y := float64(j)
	z := ((x - float64(y*pi4A)) - float64(y*pi4B)) - float64(y*pi4C)
	return j & 7, z
}

// reduceLarge uses Payne-Hanek reduction. Multiply the significand by
// the 192 bits of 4/π aligned with the octant and fractional bits.
func reduceLarge(x float64) (uint64, float64) {
	const bias, shift = 1023, 52
	word := math.Float64bits(x)
	exp := int(word>>shift) - bias - shift
	mant := word&(1<<shift-1) | 1<<shift
	i, s := uint(exp+61)/64, uint(exp+61)%64
	a := fourOverPi[i]<<s | fourOverPi[i+1]>>(64-s)
	b := fourOverPi[i+1]<<s | fourOverPi[i+2]>>(64-s)
	c := fourOverPi[i+2]<<s | fourOverPi[i+3]>>(64-s)
	ch, _ := bits.Mul64(c, mant)
	bh, bl := bits.Mul64(b, mant)
	lo, carry := bits.Add64(bl, ch, 0)
	hi, _ := bits.Add64(a*mant, bh, carry)

	// The high three bits select the octant. Normalize the fraction
	// directly as a binary64 significand before multiplying by π/4.
	j := hi >> 61
	hi = hi<<3 | lo>>61
	n := uint(bits.LeadingZeros64(hi)) + 1
	frac := (hi<<n | lo>>(64-n)) >> (64 - shift)
	z := math.Float64frombits(uint64(bias-n)<<shift | frac)
	if j&1 != 0 {
		j = (j + 1) & 7
		z--
	}
	return j, float64(z * (math.Pi / 4))
}

// Integer part followed by 19 fractional words, covering all finite inputs.
var fourOverPi = [...]uint64{
	0x0000000000000001, 0x45f306dc9c882a53, 0xf84eafa3ea69bb81, 0xb6c52b3278872083,
	0xfca2c757bd778ac3, 0x6e48dc74849ba5c0, 0x0c925dd413a32439, 0xfc3bd63962534e7d,
	0xd1046bea5d768909, 0xd338e04d68befc82, 0x7323ac7306a673e9, 0x3908bf177bf25076,
	0x3ff12fffbc0b301f, 0xde5e2316b414da3e, 0xda6cfd9e4f96136e, 0x9e8c7ecd3cbfd45a,
	0xea4f758fd7cbe2f6, 0x7a0e73ef14a525d4, 0xd7f6bf623f1aba10, 0xac06608df8f6d757,
}
