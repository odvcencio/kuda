package pkg

import (
	"encoding/gob"
	"math"
	"os"
	"testing"

	"github.com/odvcencio/kuda/ir"
)

func TestCacheFloatBits(t *testing.T) {
	cache, err := OpenCache(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := ir.NewModule("values")
	fn := &ir.Func{Name: "Probe"}
	m.Funcs = append(m.Funcs, fn)
	words := []uint64{0, 1, 1 << 63, 0x7ff0000000000000, 0xfff8000000000042}
	for _, w := range words {
		value := math.Float64frombits(w)
		m.Consts = append(m.Consts, &ir.ConstDef{Type: ir.TyF64, ValF64: value})
		m.Globals = append(m.Globals, &ir.Global{Type: ir.TyF64, InitF64: value})
		fn.Body = append(fn.Body, &ir.Return{Val: &ir.ConstFloat{Ty: ir.TyF64, Val: value}})
	}
	key := HashBytes([]byte("float-bits"))
	if err = cache.Put(key, m); err != nil {
		t.Fatal(err)
	}
	got, ok := cache.Get(key)
	if !ok {
		t.Fatal("cache missed")
	}
	for i, w := range words {
		literal := got.Funcs[0].Body[i].(*ir.Return).Val.(*ir.ConstFloat)
		for name, v := range map[string]float64{"const": got.Consts[i].ValF64, "global": got.Globals[i].InitF64, "literal": literal.Val} {
			if bits := math.Float64bits(v); bits != w {
				t.Errorf("%s %d got %#x, want %#x", name, i, bits, w)
			}
		}
	}

	// Entries from an older compiler lack the declaration bit patterns.
	f, err := os.Create(cache.entryPath(key))
	if err != nil {
		t.Fatal(err)
	}
	if err := gob.NewEncoder(f).Encode(m); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, hit := cache.Get(key); hit {
		t.Fatal("accepted legacy entry")
	}
}
