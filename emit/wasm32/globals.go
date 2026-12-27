package wasm32

import (
	"fmt"
	"math"

	"github.com/odvcencio/kuda/ir"
)

// Place aggregate globals and borrowed scalars in zero-initialized linear memory
// after both the pooled literals and host scratch space. The first byte
// available for a function frame follows the last global. No zero-filled
// data segments need to travel in the module.
func layoutGlobalValues(m *moduleCtx, dataEnd uint64, scratch, requested uint32) (map[int]uint32, uint32, error) {
	const page = 65536
	cursor := max(dataEnd+4096, uint64(scratch)+16384)
	addresses := make(map[int]uint32)
	for _, g := range m.mod.Globals {
		if !valueInMemory(g.Type, m.enums) && !m.scalarGlobals[g.ID] {
			continue
		}
		size, align, ok := ir.TypeSizeAlign(g.Type, 4, m.structs, m.enums)
		if !ok || align == 0 {
			return nil, 0, fmt.Errorf("wasm32: cannot size global %s", g.Name)
		}
		if len(g.InitBytes) != 0 || g.InitStr != "" || !m.scalarGlobals[g.ID] && (g.InitU64 != 0 || g.InitF64 != 0) {
			return nil, 0, fmt.Errorf("wasm32: unsupported initializer for global %s", g.Name)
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

// Only scalars whose address escapes need a memory cell. Encode nonzero
// initializers as active segments so every function sees the same bytes
// from the first instruction. Include negative zero and NaN payloads.
type dataSegment struct {
	addr uint32
	data []byte
}

func scalarSegments(m *moduleCtx, addrs map[int]uint32) ([]dataSegment, error) {
	var out []dataSegment
	for _, g := range m.mod.Globals {
		if !m.scalarGlobals[g.ID] {
			continue
		}
		bits := g.InitU64
		switch g.Type.EffectiveKind() {
		case ir.TypeF32:
			bits = uint64(math.Float32bits(float32(g.InitF64)))
		case ir.TypeF64:
			bits = math.Float64bits(g.InitF64)
		}
		if bits == 0 {
			continue
		}
		size, _, ok := ir.TypeSizeAlign(g.Type, 4, m.structs, m.enums)
		if !ok || size == 0 || size > 8 {
			return nil, fmt.Errorf("wasm32: unsupported scalar global %s", g.Name)
		}
		b := make([]byte, size)
		for i := range b {
			j := i
			if g.Type.IsBigEndian() {
				j = len(b) - i - 1
			}
			b[j] = byte(bits >> (8 * i))
		}
		out = append(out, dataSegment{addrs[g.ID], b})
	}
	return out, nil
}
