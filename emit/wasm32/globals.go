package wasm32

import (
	"fmt"

	"github.com/odvcencio/kuda/ir"
)

// Place fixed-size aggregate globals in zero-initialized linear memory
// after both the pooled literals and host scratch space. The first byte
// available for a function frame follows the last global. No zero-filled
// data segments need to travel in the module.
func layoutGlobalValues(m *moduleCtx, dataEnd uint64, scratch, requested uint32) (map[int]uint32, uint32, error) {
	const page = 65536
	cursor := max(dataEnd+4096, uint64(scratch)+16384)
	addresses := make(map[int]uint32)
	for _, g := range m.mod.Globals {
		if !valueInMemory(g.Type, m.enums) {
			continue
		}
		size, align, ok := ir.TypeSizeAlign(g.Type, 4, m.structs, m.enums)
		if !ok || align == 0 {
			return nil, 0, fmt.Errorf("wasm32: cannot size global %s", g.Name)
		}
		if len(g.InitBytes) != 0 || g.InitStr != "" || g.InitU64 != 0 || g.InitF64 != 0 {
			return nil, 0, fmt.Errorf("wasm32: unsupported initializer for aggregate global %s", g.Name)
		}
		if rem := cursor % uint64(align); rem != 0 {
			cursor += uint64(align) - rem
		}
		if cursor+uint64(size) > 1<<32-page {
			return nil, 0, fmt.Errorf("wasm32: global %s exceeds linear memory", g.Name)
		}
		addresses[g.ID] = uint32(cursor)
		cursor += uint64(size)
	}
	if requested == 0 {
		requested = page
	}
	base := (max(cursor, uint64(requested)) + 15) &^ 15
	if base > 1<<32-page {
		return nil, 0, fmt.Errorf("wasm32: no room for a function frame after static storage")
	}
	return addresses, uint32(base), nil
}
