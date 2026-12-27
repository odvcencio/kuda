package detmath

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash"
	"math"
	"math/rand/v2"
	"testing"
)

// The vectors and digests were evaluated independently with
// m31labs.dev/gosx/det v0.70.1-0.20261226014417-56bc5cd144a8.
// The raw bits include the sign of zero and the NaN payload.
func TestAtan2(t *testing.T) {
	nz, inf := math.Copysign(0, -1), math.Inf(1)
	tiny, huge := math.SmallestNonzeroFloat64, math.MaxFloat64
	nan := math.Float64frombits(0xfff8cefefabcd123)
	for _, v := range []struct {
		y, x float64
		want uint64
	}{
		{0, 0, 0},
		{nz, 0, 0x8000000000000000},
		{0, nz, 0x400921fb54442d18},
		{nz, nz, 0xc00921fb54442d18},
		{1, nz, 0x3ff921fb54442d18},
		{-1, nz, 0xbff921fb54442d18},
		{tiny, 1, 1},
		{huge, -tiny, 0x3ff921fb54442d18},
		{tiny, huge, 0},
		{-tiny, huge, 0x8000000000000000},
		{tiny, -huge, 0x400921fb54442d18},
		{-tiny, -huge, 0xc00921fb54442d18},
		{2, 3, 0x3fe2d0ead6066395},
		{2, -3, 0x40046dc09ec29433},
		{-2, -3, 0xc0046dc09ec29433},
		{-2, 3, 0xbfe2d0ead6066395},
		{.66, 1, 0x3fe2aafdde4d0c9f},
		{math.Nextafter(.66, inf), 1, 0x3fe2aafdde4d0c9f},
		{2.414213562373095, 1, 0x3ff2d97c7f3321d2},
		{math.Nextafter(2.414213562373095, inf), 1, 0x3ff2d97c7f3321d2},
		{inf, inf, 0x3fe921fb54442d18},
		{inf, -inf, 0x4002d97c7f3321d2},
		{-inf, inf, 0xbfe921fb54442d18},
		{-inf, -inf, 0xc002d97c7f3321d2},
		{inf, 3, 0x3ff921fb54442d18},
		{-inf, -3, 0xbff921fb54442d18},
		{1, inf, 0},
		{-1, -inf, 0xc00921fb54442d18},
		{nan, 0, 0x7ff8000000000001},
		{1, nan, 0x7ff8000000000001},
	} {
		if got := math.Float64bits(Atan2(v.y, v.x)); got != v.want {
			t.Errorf("Atan2(%g, %g) = %016x, want %016x", v.y, v.x, got, v.want)
		}
	}
}

func TestCosExp(t *testing.T) {
	inf := math.Inf(1)
	for _, v := range []struct {
		x        float64
		cos, exp uint64
	}{
		{0, 0x3ff0000000000000, 0x3ff0000000000000},
		{math.Copysign(0, -1), 0x3ff0000000000000, 0x3ff0000000000000},
		{math.SmallestNonzeroFloat64, 0x3ff0000000000000, 0x3ff0000000000000},
		{-math.SmallestNonzeroFloat64, 0x3ff0000000000000, 0x3ff0000000000000},
		{.22, 0x3fef3a8d49a3fe19, 0x3ff3efee2762ded6},
		{-1, 0x3fe14a280fb5068c, 0x3fd78b56362cef38},
		{1, 0x3fe14a280fb5068c, 0x4005bf0a8b145769},
		{math.Pi / 4, 0x3fe6a09e667f3bcd, 0x40018bd669471caa},
		{math.Pi / 2, 0x3c91a62633145c00, 0x40133dedc855935f},
		{math.Pi, 0xbff0000000000000, 0x403724046eb09339},
		{math.Nextafter(0x1p29, 0), 0xbfee3edd238bb17a, 0x7ff0000000000000},
		{0x1p29, 0xbfee3edd2dfeef90, 0x7ff0000000000000},
		{math.Nextafter(0x1p29, inf), 0xbfee3edd42e56b61, 0x7ff0000000000000},
		{1e50, 0x3fec105714551004, 0x7ff0000000000000},
		{math.MaxFloat64, 0xbfefffe62ecfab75, 0x7ff0000000000000},
		{-math.MaxFloat64, 0xbfefffe62ecfab75, 0},
		{math.Nextafter(0x1p-28, 0), 0x3ff0000000000000, 0x3ff0000001000000},
		{0x1p-28, 0x3ff0000000000000, 0x3ff0000001000000},
		{math.Ln2 / 2, 0x3fee18ebc184046e, 0x3ff6a09e667f3bcc},
		{-math.Ln2 / 2, 0x3fee18ebc184046e, 0x3fe6a09e667f3bcc},
		{709.782712893384, 0x3fef3f7a97bc6780, 0x7fefffffffffff2a},
		{math.Nextafter(709.782712893384, inf), 0x3fef3f7a97bc685d, 0x7ff0000000000000},
		{-744, 0xbfeb27bfbd71e459, 2},
		{-745.1332191019411, 0xbfead7464b59047e, 1},
		{math.Nextafter(-745.1332191019411, -inf), 0xbfead7464b590251, 0},
		{inf, 0x7ff8000000000001, 0x7ff0000000000000},
		{-inf, 0x7ff8000000000001, 0},
		{math.Float64frombits(0xfff8cefefabcd123), 0x7ff8000000000001, 0xfff8cefefabcd123},
	} {
		if got := math.Float64bits(Cos(v.x)); got != v.cos {
			t.Errorf("Cos(%g) = %016x, want %016x", v.x, got, v.cos)
		}
		if got := math.Float64bits(Exp(v.x)); got != v.exp {
			t.Errorf("Exp(%g) = %016x, want %016x", v.x, got, v.exp)
		}
	}
}

func TestReplayDigest(t *testing.T) {
	// Sample common angles and log odds densely, then use all exponent
	// ranges for argument reduction and widely separated coordinates.
	rng := rand.NewPCG(0xd2b74407b1ce6e93, 0x9e3779b97f4a7c15)
	var sums [3]hash.Hash
	for i := range sums {
		sums[i] = sha256.New()
	}
	for range 32768 {
		x, y := math.Float64frombits(rng.Uint64()), math.Float64frombits(rng.Uint64())
		a, b := float64(int64(rng.Uint64()))*0x1p-60, float64(int64(rng.Uint64()))*0x1p-60
		for i, pair := range [3][2]float64{
			{Atan2(a, b), Atan2(x, y)},
			{Cos(a), Cos(x)},
			{Exp(a), Exp(b * 96)},
		} {
			var buf [16]byte
			binary.LittleEndian.PutUint64(buf[:], math.Float64bits(pair[0]))
			binary.LittleEndian.PutUint64(buf[8:], math.Float64bits(pair[1]))
			sums[i].Write(buf[:])
		}
	}
	for i, tc := range []struct{ name, want string }{
		{"Atan2", "16ac1b334af33a8956e98f8e35ca2cdffaf33f707faff71d539db042e5d71fdb"},
		{"Cos", "92feec77e1867afa0949c63be11690111728b463454b1508cedef0e6f3f9c1c1"},
		{"Exp", "aa18da0a99f718cad4822f9aaa5b52433a7aee26b360d5d21e3c52283af50130"},
	} {
		if got := hex.EncodeToString(sums[i].Sum(nil)); got != tc.want {
			t.Errorf("%s replay digest %s, want %s", tc.name, got, tc.want)
		}
	}
}
