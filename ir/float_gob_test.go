package ir

import (
	"math"
	"testing"
)

func TestConstFloatCacheEncoding(t *testing.T) {
	for _, ty := range []Type{TyF32, TyF64, {Kind: TypeF64, Name: "frequency", UnitDim: "s^-1"}} {
		v := ConstFloat{Ty: ty, Val: math.Copysign(0, -1)}
		encoded, err := v.GobEncode()
		if err != nil {
			t.Fatal(err)
		}
		var out ConstFloat
		if err := out.GobDecode(encoded); err != nil {
			t.Fatal(err)
		}
		if !out.Ty.Equal(v.Ty) || out.Ty.UnitDim != v.Ty.UnitDim || out.Ty.Name != v.Ty.Name || math.Float64bits(out.Val) != math.Float64bits(v.Val) {
			t.Fatalf("lost value for %v: %+v", ty, out)
		}
	}
	for _, bad := range [][]byte{nil, make([]byte, 9), {0, 0, 0, 0, 0, 0, 0, 0, 255}} {
		var out ConstFloat
		if out.GobDecode(bad) == nil {
			t.Fatalf("accepted invalid encoding %x", bad)
		}
	}
}
