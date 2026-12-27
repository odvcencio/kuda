package wasm32

import (
	"testing"

	"github.com/odvcencio/kuda/ir"
)

func TestGlobalStorageLayout(t *testing.T) {
	m := &moduleCtx{mod: &ir.Module{Globals: []*ir.Global{
		{ID: 1, Name: "scalar", Type: ir.TyU64},
		{ID: 5, Name: "prefix", Type: ir.ArrayOf(ir.TyU8, 3)},
		{ID: 9, Name: "values", Type: ir.ArrayOf(ir.TyU64, 16390)},
	}}}
	for _, tc := range []struct {
		data    uint64
		scratch uint32
		first   uint32
	}{{0, 0, 16384}, {79000, 0, 83096}, {0, 100000, 116384}} {
		addresses, base, err := layoutGlobalValues(m, tc.data, tc.scratch, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(addresses) != 2 || addresses[5] != tc.first || addresses[9] != tc.first+8 ||
			base%16 != 0 || base < addresses[9]+16390*8 {
			t.Fatalf("overlapping or misaligned globals %v, arena %d", addresses, base)
		}
	}
	m.mod.Globals[1].InitBytes = []byte{1, 2, 3}
	if _, _, err := layoutGlobalValues(m, 0, 0, 0); err == nil {
		t.Fatal("silently discarded initializer")
	}
	m.mod.Globals[1].InitBytes = nil
	m.mod.Globals[2].Type = ir.ArrayOf(ir.TyU8, ^uint32(0))
	if _, _, err := layoutGlobalValues(m, 0, 0, 0); err == nil {
		t.Fatal("global storage wrapped")
	}
}

func TestMemoryLimits(t *testing.T) {
	const limit = ^uint32(0)
	for _, tc := range []struct {
		mod     ir.Module
		options Options
	}{
		{ir.Module{DataBase: limit}, Options{}},
		{ir.Module{HostScratchBase: limit}, Options{}},
		{ir.Module{}, Options{ArenaBase: limit}},
		{ir.Module{}, Options{MaxPages: 65537}},
		{ir.Module{}, Options{MinPages: 65537}},
		{ir.Module{}, Options{ArenaBase: 65537, MaxPages: 2}},
	} {
		if _, err := Emit(&tc.mod, tc.options); err == nil {
			t.Errorf("invalid storage limits accepted for %+v", tc)
		}
	}
	if _, err := Emit(&ir.Module{}, Options{ArenaBase: 65536, MaxPages: 2}); err != nil {
		t.Fatal(err)
	}
}
