package wasm32

import (
	"fmt"

	"github.com/odvcencio/kuda/ir"
)

func isPortableWasmSimdOp(v *ir.SimdOp) bool {
	if v.Ty.IsVector() || v.Ty.IsMask() {
		return true
	}
	for _, a := range v.Args {
		if a.Type().IsVector() || a.Type().IsMask() {
			return true
		}
	}
	switch v.Op {
	case "eq", "ne", "lt", "le", "gt", "ge", "select", "any", "all", "count",
		"reduce_add", "reduce_mul", "reduce_min", "reduce_max",
		"gather", "scatter", "shuffle", "sat_add", "sat_sub", "sat_mul",
		"from_vec4f", "to_vec4f", "from_vec4i", "to_vec4i", "from_vec16u8", "to_vec16u8":
		return true
	}
	return false
}

// emitLoadLane pushes element i (at byte offset base + i*elemSz) onto the wasm stack.
func (c *fnCompiler) emitLoadLaneConst(ptrLoc uint32, elem ir.Type, off uint32) error {
	c.emitLocalGet(ptrLoc)
	return c.emitTypedLoadOp(elem.Kind, off)
}

func (c *fnCompiler) emitTypedLoadOp(k ir.TypeKind, off uint32) error {
	switch k {
	case ir.TypeBool, ir.TypeU8:
		c.code.WriteByte(0x2D) // i32.load8_u
	case ir.TypeI8:
		c.code.WriteByte(0x2C) // i32.load8_s
	case ir.TypeU16:
		c.code.WriteByte(0x2F) // i32.load16_u
	case ir.TypeI16:
		c.code.WriteByte(0x2E) // i32.load16_s
	case ir.TypeU32, ir.TypeI32, ir.TypeUsize, ir.TypeIsize:
		c.code.WriteByte(0x28) // i32.load
	case ir.TypeU64, ir.TypeI64:
		c.code.WriteByte(0x29) // i64.load
	case ir.TypeF32:
		c.code.WriteByte(0x2A) // f32.load
	case ir.TypeF64:
		c.code.WriteByte(0x2B) // f64.load
	default:
		return fmt.Errorf("wasm32 simd: unsupported lane load %s", k)
	}
	writeULEB(&c.code, 0)
	writeULEB(&c.code, uint64(off))
	return nil
}

func (c *fnCompiler) emitTypedStoreOp(k ir.TypeKind, off uint32) error {
	switch k {
	case ir.TypeBool, ir.TypeU8, ir.TypeI8:
		c.code.WriteByte(0x3A) // i32.store8
	case ir.TypeU16, ir.TypeI16:
		c.code.WriteByte(0x3B) // i32.store16
	case ir.TypeU32, ir.TypeI32, ir.TypeUsize, ir.TypeIsize:
		c.code.WriteByte(0x36) // i32.store
	case ir.TypeU64, ir.TypeI64:
		c.code.WriteByte(0x37) // i64.store
	case ir.TypeF32:
		c.code.WriteByte(0x38) // f32.store
	case ir.TypeF64:
		c.code.WriteByte(0x39) // f64.store
	default:
		return fmt.Errorf("wasm32 simd: unsupported lane store %s", k)
	}
	writeULEB(&c.code, 0)
	writeULEB(&c.code, uint64(off))
	return nil
}

func (c *fnCompiler) emitMaskLaneLoadConst(ptrLoc uint32, idx uint32) {
	c.emitLocalGet(ptrLoc)
	c.code.WriteByte(0x2D) // i32.load8_u
	writeULEB(&c.code, 0)
	writeULEB(&c.code, uint64(idx))
}

func (c *fnCompiler) emitMaskLaneStoreConst(ptrLoc uint32, idx uint32) {
	// expects i32 value (0 or 0xff) on stack? No, push addr then val.
	_ = ptrLoc
	_ = idx
}

func wasmElemValType(elem ir.Type) byte {
	switch elem.Kind {
	case ir.TypeI64, ir.TypeU64:
		return valI64
	case ir.TypeF32:
		return valF32
	case ir.TypeF64:
		return valF64
	default:
		return valI32
	}
}

func wasmElemBytes(elem ir.Type) uint32 {
	sz, _, _ := ir.TypeSizeAlign(elem, 4, nil, nil)
	return sz
}

func (c *fnCompiler) emitNarrowWrap(elem ir.Type) {
	switch elem.Kind {
	case ir.TypeU8:
		c.emitI32Const(0xff)
		c.code.WriteByte(0x71) // i32.and
	case ir.TypeI8:
		c.code.WriteByte(0xC0) // i32.extend8_s
	case ir.TypeU16:
		c.emitI32Const(0xffff)
		c.code.WriteByte(0x71) // i32.and
	case ir.TypeI16:
		c.code.WriteByte(0xC1) // i32.extend16_s
	}
}

func (c *fnCompiler) emitPortableIndexGet(v *ir.IndexGet) error {
	bt := v.Base.Type()
	if err := c.emitExpr(v.Base); err != nil {
		return err
	}
	baseLoc := c.allocTemp(valI32)
	c.emitLocalSet(baseLoc)
	if err := c.emitSubscript(v.Index); err != nil {
		return err
	}
	idxLoc := c.allocTemp(valI32)
	c.emitLocalSet(idxLoc)

	// Bounds check: idx >= len => unreachable
	c.emitLocalGet(idxLoc)
	c.emitI32Const(int32(bt.ArrayLen))
	c.code.WriteByte(0x4F) // i32.ge_u
	c.code.WriteByte(0x04) // if
	c.code.WriteByte(0x40) // void
	c.code.WriteByte(0x00) // unreachable
	c.code.WriteByte(0x0B) // end

	if bt.IsMask() {
		c.emitLocalGet(baseLoc)
		c.emitLocalGet(idxLoc)
		c.code.WriteByte(0x6A) // i32.add
		c.code.WriteByte(0x2D) // i32.load8_u
		writeULEB(&c.code, 0)
		writeULEB(&c.code, 0)
		c.emitI32Const(0)
		c.code.WriteByte(0x47) // i32.ne
		return nil
	}
	elem := *bt.Elem
	esz := wasmElemBytes(elem)
	c.emitLocalGet(baseLoc)
	c.emitLocalGet(idxLoc)
	if esz > 1 {
		c.emitI32Const(int32(esz))
		c.code.WriteByte(0x6C) // i32.mul
	}
	c.code.WriteByte(0x6A) // i32.add
	return c.emitTypedLoadOp(elem.Kind, 0)
}

func (c *fnCompiler) emitVecMinMax(elem ir.Type, isMax bool) {
	if elem.Kind == ir.TypeF32 || elem.Kind == ir.TypeF64 {
		vt := valF32
		if elem.Kind == ir.TypeF64 {
			vt = valF64
		}
		bLoc := c.allocTemp(vt)
		aLoc := c.allocTemp(vt)
		c.emitLocalSet(bLoc)
		c.emitLocalSet(aLoc)
		// NaN check: a != a || b != b -> return NaN
		c.emitLocalGet(aLoc)
		c.emitLocalGet(aLoc)
		if elem.Kind == ir.TypeF32 {
			c.code.WriteByte(0x5C) // f32.ne
		} else {
			c.code.WriteByte(0x62) // f64.ne
		}
		c.emitLocalGet(bLoc)
		c.emitLocalGet(bLoc)
		if elem.Kind == ir.TypeF32 {
			c.code.WriteByte(0x5C) // f32.ne
		} else {
			c.code.WriteByte(0x62) // f64.ne
		}
		c.code.WriteByte(0x72) // i32.or
		c.code.WriteByte(0x04)
		c.code.WriteByte(vt)
		if elem.Kind == ir.TypeF32 {
			c.code.WriteByte(0x43) // f32.const NaN
			c.code.Write([]byte{0x00, 0x00, 0xc0, 0x7f})
		} else {
			c.code.WriteByte(0x44) // f64.const NaN
			c.code.Write([]byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0xf8, 0x7f})
		}
		c.code.WriteByte(0x05) // else
		// wasm f32.min/f64.min already preserves -0.0 vs +0.0 per IEEE-754!
		c.emitLocalGet(aLoc)
		c.emitLocalGet(bLoc)
		if elem.Kind == ir.TypeF32 {
			if isMax {
				c.code.WriteByte(0x97) // f32.max
			} else {
				c.code.WriteByte(0x96) // f32.min
			}
		} else {
			if isMax {
				c.code.WriteByte(0xA5) // f64.max
			} else {
				c.code.WriteByte(0xA4) // f64.min
			}
		}
		c.code.WriteByte(0x0B) // end
		return
	}
	vt := wasmElemValType(elem)
	bLoc := c.allocTemp(vt)
	aLoc := c.allocTemp(vt)
	c.emitLocalSet(bLoc)
	c.emitLocalSet(aLoc)
	c.emitLocalGet(aLoc)
	c.emitLocalGet(bLoc)
	c.emitLocalGet(aLoc)
	c.emitLocalGet(bLoc)
	c.emitCmpOp(elem, func() string {
		if isMax {
			return ">"
		}
		return "<"
	}())
	c.code.WriteByte(0x1B) // select
}

func (c *fnCompiler) emitCmpOp(elem ir.Type, op string) {
	switch elem.Kind {
	case ir.TypeF32:
		switch op {
		case "==":
			c.code.WriteByte(0x5B)
		case "!=":
			c.code.WriteByte(0x5C)
		case "<":
			c.code.WriteByte(0x5D)
		case ">":
			c.code.WriteByte(0x5E)
		case "<=":
			c.code.WriteByte(0x5F)
		case ">=":
			c.code.WriteByte(0x60)
		}
	case ir.TypeF64:
		switch op {
		case "==":
			c.code.WriteByte(0x61)
		case "!=":
			c.code.WriteByte(0x62)
		case "<":
			c.code.WriteByte(0x63)
		case ">":
			c.code.WriteByte(0x64)
		case "<=":
			c.code.WriteByte(0x65)
		case ">=":
			c.code.WriteByte(0x66)
		}
	case ir.TypeI64, ir.TypeU64:
		switch op {
		case "==":
			c.code.WriteByte(0x51)
		case "!=":
			c.code.WriteByte(0x52)
		case "<":
			if elem.IsSigned() {
				c.code.WriteByte(0x53)
			} else {
				c.code.WriteByte(0x54)
			}
		case ">":
			if elem.IsSigned() {
				c.code.WriteByte(0x55)
			} else {
				c.code.WriteByte(0x56)
			}
		case "<=":
			if elem.IsSigned() {
				c.code.WriteByte(0x57)
			} else {
				c.code.WriteByte(0x58)
			}
		case ">=":
			if elem.IsSigned() {
				c.code.WriteByte(0x59)
			} else {
				c.code.WriteByte(0x5A)
			}
		}
	default:
		switch op {
		case "==":
			c.code.WriteByte(0x46)
		case "!=":
			c.code.WriteByte(0x47)
		case "<":
			if elem.IsSigned() {
				c.code.WriteByte(0x48)
			} else {
				c.code.WriteByte(0x49)
			}
		case ">":
			if elem.IsSigned() {
				c.code.WriteByte(0x4A)
			} else {
				c.code.WriteByte(0x4B)
			}
		case "<=":
			if elem.IsSigned() {
				c.code.WriteByte(0x4C)
			} else {
				c.code.WriteByte(0x4D)
			}
		case ">=":
			if elem.IsSigned() {
				c.code.WriteByte(0x4E)
			} else {
				c.code.WriteByte(0x4F)
			}
		}
	}
}

func (c *fnCompiler) emitBinOp(elem ir.Type, op string) {
	switch elem.Kind {
	case ir.TypeF32:
		switch op {
		case "add":
			c.code.WriteByte(0x92)
		case "sub":
			c.code.WriteByte(0x93)
		case "mul":
			c.code.WriteByte(0x94)
		case "div":
			c.code.WriteByte(0x95)
		}
	case ir.TypeF64:
		switch op {
		case "add":
			c.code.WriteByte(0xA0)
		case "sub":
			c.code.WriteByte(0xA1)
		case "mul":
			c.code.WriteByte(0xA2)
		case "div":
			c.code.WriteByte(0xA3)
		}
	case ir.TypeI64, ir.TypeU64:
		switch op {
		case "add":
			c.code.WriteByte(0x7C)
		case "sub":
			c.code.WriteByte(0x7D)
		case "mul":
			c.code.WriteByte(0x7E)
		case "div":
			if elem.IsSigned() {
				c.code.WriteByte(0x7F)
			} else {
				c.code.WriteByte(0x80)
			}
		}
	default:
		switch op {
		case "add":
			c.code.WriteByte(0x6A)
		case "sub":
			c.code.WriteByte(0x6B)
		case "mul":
			c.code.WriteByte(0x6C)
		case "div":
			if elem.IsSigned() {
				c.code.WriteByte(0x6D)
			} else {
				c.code.WriteByte(0x6E)
			}
		}
		c.emitNarrowWrap(elem)
	}
}

func (c *fnCompiler) emitSatOp(elem ir.Type, op string) {
	var minV, maxV int64
	var uMax uint64
	switch elem.Kind {
	case ir.TypeI8:
		minV, maxV = -128, 127
	case ir.TypeU8:
		uMax = 255
	case ir.TypeI16:
		minV, maxV = -32768, 32767
	case ir.TypeU16:
		uMax = 65535
	case ir.TypeI32:
		minV, maxV = -2147483648, 2147483647
	case ir.TypeU32:
		uMax = 4294967295
	case ir.TypeI64:
		minV, maxV = -9223372036854775808, 9223372036854775807
	case ir.TypeU64:
		uMax = 18446744073709551615
	}
	if elem.Kind == ir.TypeI64 {
		bLoc := c.allocTemp(valI64)
		aLoc := c.allocTemp(valI64)
		c.emitLocalSet(bLoc)
		c.emitLocalSet(aLoc)
		switch op {
		case "sat_add":
			// if b > 0 && a > MAX - b => MAX; else if b < 0 && a < MIN - b => MIN; else a + b
			c.emitLocalGet(bLoc)
			c.emitI64Const(0)
			c.code.WriteByte(0x55) // gt_s
			c.emitLocalGet(aLoc)
			c.emitI64Const(maxV)
			c.emitLocalGet(bLoc)
			c.code.WriteByte(0x7D)
			c.code.WriteByte(0x55) // gt_s
			c.code.WriteByte(0x71) // and
			c.code.WriteByte(0x04)
			c.code.WriteByte(valI64)
			c.emitI64Const(maxV)
			c.code.WriteByte(0x05)
			c.emitLocalGet(bLoc)
			c.emitI64Const(0)
			c.code.WriteByte(0x53) // lt_s
			c.emitLocalGet(aLoc)
			c.emitI64Const(minV)
			c.emitLocalGet(bLoc)
			c.code.WriteByte(0x7D)
			c.code.WriteByte(0x53) // lt_s
			c.code.WriteByte(0x71) // and
			c.code.WriteByte(0x04)
			c.code.WriteByte(valI64)
			c.emitI64Const(minV)
			c.code.WriteByte(0x05)
			c.emitLocalGet(aLoc)
			c.emitLocalGet(bLoc)
			c.code.WriteByte(0x7C)
			c.code.WriteByte(0x0B)
			c.code.WriteByte(0x0B)
		case "sat_sub":
			c.emitLocalGet(bLoc)
			c.emitI64Const(0)
			c.code.WriteByte(0x53) // lt_s
			c.emitLocalGet(aLoc)
			c.emitI64Const(maxV)
			c.emitLocalGet(bLoc)
			c.code.WriteByte(0x7C)
			c.code.WriteByte(0x55) // gt_s
			c.code.WriteByte(0x71)
			c.code.WriteByte(0x04)
			c.code.WriteByte(valI64)
			c.emitI64Const(maxV)
			c.code.WriteByte(0x05)
			c.emitLocalGet(bLoc)
			c.emitI64Const(0)
			c.code.WriteByte(0x55) // gt_s
			c.emitLocalGet(aLoc)
			c.emitI64Const(minV)
			c.emitLocalGet(bLoc)
			c.code.WriteByte(0x7C)
			c.code.WriteByte(0x53) // lt_s
			c.code.WriteByte(0x71)
			c.code.WriteByte(0x04)
			c.code.WriteByte(valI64)
			c.emitI64Const(minV)
			c.code.WriteByte(0x05)
			c.emitLocalGet(aLoc)
			c.emitLocalGet(bLoc)
			c.code.WriteByte(0x7D)
			c.code.WriteByte(0x0B)
			c.code.WriteByte(0x0B)
		case "sat_mul":
			rLoc := c.allocTemp(valI64)
			c.emitLocalGet(aLoc)
			c.emitLocalGet(bLoc)
			c.code.WriteByte(0x7E)
			c.emitLocalTee(rLoc)
			_ = rLoc
			// simple exact overflow check: a != 0 && (a*b)/a != b (guard MIN * -1)
			c.code.WriteByte(0x1A) // drop
			c.emitLocalGet(aLoc)
			c.emitI64Const(0)
			c.code.WriteByte(0x52) // ne
			c.code.WriteByte(0x04)
			c.code.WriteByte(valI64)
			c.emitLocalGet(aLoc)
			c.emitI64Const(minV)
			c.code.WriteByte(0x51) // eq
			c.emitLocalGet(bLoc)
			c.emitI64Const(-1)
			c.code.WriteByte(0x51) // eq
			c.code.WriteByte(0x71) // and
			c.code.WriteByte(0x04)
			c.code.WriteByte(valI64)
			c.emitI64Const(maxV)
			c.code.WriteByte(0x05)
			c.emitLocalGet(rLoc)
			c.emitLocalGet(aLoc)
			c.code.WriteByte(0x7F) // div_s
			c.emitLocalGet(bLoc)
			c.code.WriteByte(0x52) // ne
			c.code.WriteByte(0x04)
			c.code.WriteByte(valI64)
			c.emitLocalGet(aLoc)
			c.emitI64Const(0)
			c.code.WriteByte(0x53)
			c.emitLocalGet(bLoc)
			c.emitI64Const(0)
			c.code.WriteByte(0x53)
			c.code.WriteByte(0x73) // xor
			c.code.WriteByte(0x04)
			c.code.WriteByte(valI64)
			c.emitI64Const(minV)
			c.code.WriteByte(0x05)
			c.emitI64Const(maxV)
			c.code.WriteByte(0x0B)
			c.code.WriteByte(0x05)
			c.emitLocalGet(rLoc)
			c.code.WriteByte(0x0B)
			c.code.WriteByte(0x0B)
			c.code.WriteByte(0x05)
			c.emitI64Const(0)
			c.code.WriteByte(0x0B)
		}
		return
	}
	if elem.Kind == ir.TypeU64 {
		bLoc := c.allocTemp(valI64)
		aLoc := c.allocTemp(valI64)
		c.emitLocalSet(bLoc)
		c.emitLocalSet(aLoc)
		switch op {
		case "sat_add":
			rLoc := c.allocTemp(valI64)
			c.emitLocalGet(aLoc)
			c.emitLocalGet(bLoc)
			c.code.WriteByte(0x7C)
			c.emitLocalTee(rLoc)
			c.emitLocalGet(aLoc)
			c.code.WriteByte(0x54) // lt_u
			c.code.WriteByte(0x04)
			c.code.WriteByte(valI64)
			c.emitI64Const(int64(uMax))
			c.code.WriteByte(0x05)
			c.emitLocalGet(rLoc)
			c.code.WriteByte(0x0B)
		case "sat_sub":
			c.emitLocalGet(aLoc)
			c.emitLocalGet(bLoc)
			c.code.WriteByte(0x54) // lt_u
			c.code.WriteByte(0x04)
			c.code.WriteByte(valI64)
			c.emitI64Const(0)
			c.code.WriteByte(0x05)
			c.emitLocalGet(aLoc)
			c.emitLocalGet(bLoc)
			c.code.WriteByte(0x7D)
			c.code.WriteByte(0x0B)
		case "sat_mul":
			rLoc := c.allocTemp(valI64)
			c.emitLocalGet(aLoc)
			c.emitLocalGet(bLoc)
			c.code.WriteByte(0x7E)
			c.emitLocalSet(rLoc)
			c.emitLocalGet(aLoc)
			c.emitI64Const(0)
			c.code.WriteByte(0x52) // ne
			c.code.WriteByte(0x04)
			c.code.WriteByte(valI64)
			c.emitLocalGet(rLoc)
			c.emitLocalGet(aLoc)
			c.code.WriteByte(0x80) // div_u
			c.emitLocalGet(bLoc)
			c.code.WriteByte(0x52) // ne
			c.code.WriteByte(0x04)
			c.code.WriteByte(valI64)
			c.emitI64Const(int64(uMax))
			c.code.WriteByte(0x05)
			c.emitLocalGet(rLoc)
			c.code.WriteByte(0x0B)
			c.code.WriteByte(0x05)
			c.emitI64Const(0)
			c.code.WriteByte(0x0B)
		}
		return
	}
	// i8/u8/i16/u16/i32/u32: widen to i64, operate, clamp, wrap to i32!
	bLoc := c.allocTemp(valI32)
	aLoc := c.allocTemp(valI32)
	c.emitLocalSet(bLoc)
	c.emitLocalSet(aLoc)
	c.emitLocalGet(aLoc)
	if elem.IsSigned() {
		c.code.WriteByte(0xAC) // i64.extend_i32_s
	} else {
		c.code.WriteByte(0xAD) // i64.extend_i32_u
	}
	c.emitLocalGet(bLoc)
	if elem.IsSigned() {
		c.code.WriteByte(0xAC)
	} else {
		c.code.WriteByte(0xAD)
	}
	switch op {
	case "sat_add":
		c.code.WriteByte(0x7C)
	case "sat_sub":
		c.code.WriteByte(0x7D)
	case "sat_mul":
		c.code.WriteByte(0x7E)
	}
	wLoc := c.allocTemp(valI64)
	c.emitLocalTee(wLoc)
	if elem.IsSigned() {
		c.emitI64Const(minV)
		c.code.WriteByte(0x53) // lt_s
		c.code.WriteByte(0x04)
		c.code.WriteByte(valI32)
		c.emitI32Const(int32(minV))
		c.code.WriteByte(0x05)
		c.emitLocalGet(wLoc)
		c.emitI64Const(maxV)
		c.code.WriteByte(0x55) // gt_s
		c.code.WriteByte(0x04)
		c.code.WriteByte(valI32)
		c.emitI32Const(int32(maxV))
		c.code.WriteByte(0x05)
		c.emitLocalGet(wLoc)
		c.code.WriteByte(0xA7) // i32.wrap_i64
		c.code.WriteByte(0x0B)
		c.code.WriteByte(0x0B)
	} else {
		c.emitI64Const(0)
		c.code.WriteByte(0x53) // lt_s (catches negative u-sub)
		c.code.WriteByte(0x04)
		c.code.WriteByte(valI32)
		c.emitI32Const(0)
		c.code.WriteByte(0x05)
		c.emitLocalGet(wLoc)
		c.emitI64Const(int64(uMax))
		c.code.WriteByte(0x55) // gt_s
		c.code.WriteByte(0x04)
		c.code.WriteByte(valI32)
		c.emitI32Const(int32(uMax))
		c.code.WriteByte(0x05)
		c.emitLocalGet(wLoc)
		c.code.WriteByte(0xA7)
		c.code.WriteByte(0x0B)
		c.code.WriteByte(0x0B)
	}
}

func (c *fnCompiler) emitPortableSimdOp(v *ir.SimdOp) error {
	switch v.Op {
	case "splat":
		elem := *v.Ty.Elem
		n := v.Ty.ArrayLen
		esz := wasmElemBytes(elem)
		vt := wasmElemValType(elem)
		if err := c.emitExprCoerced(v.Args[0], elem); err != nil {
			return err
		}
		valLoc := c.allocTemp(vt)
		c.emitLocalSet(valLoc)
		dst := c.emitArenaBumpConst(n * esz)
		for i := uint32(0); i < n; i++ {
			c.emitLocalGet(dst)
			c.emitLocalGet(valLoc)
			if err := c.emitTypedStoreOp(elem.Kind, i*esz); err != nil {
				return err
			}
		}
		c.emitLocalGet(dst)
		return nil

	case "make":
		elem := *v.Ty.Elem
		n := v.Ty.ArrayLen
		esz := wasmElemBytes(elem)
		dst := c.emitArenaBumpConst(n * esz)
		for i := uint32(0); i < n; i++ {
			c.emitLocalGet(dst)
			if err := c.emitExprCoerced(v.Args[i], elem); err != nil {
				return err
			}
			if err := c.emitTypedStoreOp(elem.Kind, i*esz); err != nil {
				return err
			}
		}
		c.emitLocalGet(dst)
		return nil

	case "load":
		elem := *v.Ty.Elem
		n := v.Ty.ArrayLen
		esz := wasmElemBytes(elem)
		srcTy := v.Args[0].Type()
		ptrLoc, lenLoc, err := c.emitSlicePtrLen(v.Args[0], srcTy)
		if err != nil {
			return err
		}
		if err := c.emitSubscript(v.Args[1]); err != nil {
			return err
		}
		offLoc := c.allocTemp(valI32)
		c.emitLocalSet(offLoc)
		// Bounds check: off + n > len || off + n wraps
		c.emitLocalGet(offLoc)
		c.emitI32Const(int32(n))
		c.code.WriteByte(0x6A)
		c.emitLocalGet(lenLoc)
		c.code.WriteByte(0x4B) // gt_u
		c.emitLocalGet(offLoc)
		c.emitLocalGet(lenLoc)
		c.code.WriteByte(0x4B) // gt_u
		c.code.WriteByte(0x72) // or
		c.code.WriteByte(0x04)
		c.code.WriteByte(0x40)
		c.code.WriteByte(0x00) // unreachable
		c.code.WriteByte(0x0B)

		dst := c.emitArenaBumpConst(n * esz)
		srcAddr := c.allocTemp(valI32)
		c.emitLocalGet(ptrLoc)
		c.emitLocalGet(offLoc)
		if esz > 1 {
			c.emitI32Const(int32(esz))
			c.code.WriteByte(0x6C)
		}
		c.code.WriteByte(0x6A)
		c.emitLocalSet(srcAddr)
		for i := uint32(0); i < n; i++ {
			c.emitLocalGet(dst)
			if err := c.emitLoadLaneConst(srcAddr, elem, i*esz); err != nil {
				return err
			}
			if err := c.emitTypedStoreOp(elem.Kind, i*esz); err != nil {
				return err
			}
		}
		c.emitLocalGet(dst)
		return nil

	case "store":
		vecTy := v.Args[2].Type()
		elem := *vecTy.Elem
		n := vecTy.ArrayLen
		esz := wasmElemBytes(elem)
		ptrLoc, lenLoc, err := c.emitSlicePtrLen(v.Args[0], v.Args[0].Type())
		if err != nil {
			return err
		}
		if err := c.emitSubscript(v.Args[1]); err != nil {
			return err
		}
		offLoc := c.allocTemp(valI32)
		c.emitLocalSet(offLoc)
		if err := c.emitExpr(v.Args[2]); err != nil {
			return err
		}
		valPtr := c.allocTemp(valI32)
		c.emitLocalSet(valPtr)

		c.emitLocalGet(offLoc)
		c.emitI32Const(int32(n))
		c.code.WriteByte(0x6A)
		c.emitLocalGet(lenLoc)
		c.code.WriteByte(0x4B) // gt_u
		c.code.WriteByte(0x04)
		c.code.WriteByte(0x40)
		c.code.WriteByte(0x00)
		c.code.WriteByte(0x0B)

		dstAddr := c.allocTemp(valI32)
		c.emitLocalGet(ptrLoc)
		c.emitLocalGet(offLoc)
		if esz > 1 {
			c.emitI32Const(int32(esz))
			c.code.WriteByte(0x6C)
		}
		c.code.WriteByte(0x6A)
		c.emitLocalSet(dstAddr)
		for i := uint32(0); i < n; i++ {
			c.emitLocalGet(dstAddr)
			if err := c.emitLoadLaneConst(valPtr, elem, i*esz); err != nil {
				return err
			}
			if err := c.emitTypedStoreOp(elem.Kind, i*esz); err != nil {
				return err
			}
		}
		return nil

	case "add", "sub", "mul", "div", "sat_add", "sat_sub", "sat_mul":
		elem := *v.Ty.Elem
		n := v.Ty.ArrayLen
		esz := wasmElemBytes(elem)
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		aLoc := c.allocTemp(valI32)
		c.emitLocalSet(aLoc)
		if err := c.emitExpr(v.Args[1]); err != nil {
			return err
		}
		bLoc := c.allocTemp(valI32)
		c.emitLocalSet(bLoc)
		dst := c.emitArenaBumpConst(n * esz)
		for i := uint32(0); i < n; i++ {
			c.emitLocalGet(dst)
			if err := c.emitLoadLaneConst(aLoc, elem, i*esz); err != nil {
				return err
			}
			if err := c.emitLoadLaneConst(bLoc, elem, i*esz); err != nil {
				return err
			}
			if len(v.Op) > 4 && v.Op[:4] == "sat_" {
				c.emitSatOp(elem, v.Op)
			} else {
				c.emitBinOp(elem, v.Op)
			}
			if err := c.emitTypedStoreOp(elem.Kind, i*esz); err != nil {
				return err
			}
		}
		c.emitLocalGet(dst)
		return nil

	case "eq", "ne", "lt", "le", "gt", "ge":
		vTy := v.Args[0].Type()
		elem := *vTy.Elem
		n := vTy.ArrayLen
		esz := wasmElemBytes(elem)
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		aLoc := c.allocTemp(valI32)
		c.emitLocalSet(aLoc)
		if err := c.emitExpr(v.Args[1]); err != nil {
			return err
		}
		bLoc := c.allocTemp(valI32)
		c.emitLocalSet(bLoc)
		dst := c.emitArenaBumpConst(n)
		cmp := map[string]string{"eq": "==", "ne": "!=", "lt": "<", "le": "<=", "gt": ">", "ge": ">="}[v.Op]
		for i := uint32(0); i < n; i++ {
			c.emitLocalGet(dst)
			c.emitI32Const(0xff)
			c.emitI32Const(0x00)
			if err := c.emitLoadLaneConst(aLoc, elem, i*esz); err != nil {
				return err
			}
			if err := c.emitLoadLaneConst(bLoc, elem, i*esz); err != nil {
				return err
			}
			c.emitCmpOp(elem, cmp)
			c.code.WriteByte(0x1B) // select
			c.code.WriteByte(0x3A) // i32.store8
			writeULEB(&c.code, 0)
			writeULEB(&c.code, uint64(i))
		}
		c.emitLocalGet(dst)
		return nil

	case "select":
		elem := *v.Ty.Elem
		n := v.Ty.ArrayLen
		esz := wasmElemBytes(elem)
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		mLoc := c.allocTemp(valI32)
		c.emitLocalSet(mLoc)
		if err := c.emitExpr(v.Args[1]); err != nil {
			return err
		}
		aLoc := c.allocTemp(valI32)
		c.emitLocalSet(aLoc)
		if err := c.emitExpr(v.Args[2]); err != nil {
			return err
		}
		bLoc := c.allocTemp(valI32)
		c.emitLocalSet(bLoc)
		dst := c.emitArenaBumpConst(n * esz)
		for i := uint32(0); i < n; i++ {
			c.emitLocalGet(dst)
			if err := c.emitLoadLaneConst(aLoc, elem, i*esz); err != nil {
				return err
			}
			if err := c.emitLoadLaneConst(bLoc, elem, i*esz); err != nil {
				return err
			}
			c.emitMaskLaneLoadConst(mLoc, i)
			c.code.WriteByte(0x1B) // select
			if err := c.emitTypedStoreOp(elem.Kind, i*esz); err != nil {
				return err
			}
		}
		c.emitLocalGet(dst)
		return nil

	case "any":
		n := v.Args[0].Type().ArrayLen
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		mLoc := c.allocTemp(valI32)
		c.emitLocalSet(mLoc)
		c.emitI32Const(0)
		for i := uint32(0); i < n; i++ {
			c.emitMaskLaneLoadConst(mLoc, i)
			c.code.WriteByte(0x72) // or
		}
		c.emitI32Const(0)
		c.code.WriteByte(0x47) // ne
		return nil

	case "all":
		n := v.Args[0].Type().ArrayLen
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		mLoc := c.allocTemp(valI32)
		c.emitLocalSet(mLoc)
		c.emitI32Const(1)
		for i := uint32(0); i < n; i++ {
			c.emitMaskLaneLoadConst(mLoc, i)
			c.emitI32Const(0)
			c.code.WriteByte(0x47) // ne
			c.code.WriteByte(0x71) // and
		}
		return nil

	case "count":
		n := v.Args[0].Type().ArrayLen
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		mLoc := c.allocTemp(valI32)
		c.emitLocalSet(mLoc)
		c.emitI32Const(0)
		for i := uint32(0); i < n; i++ {
			c.emitMaskLaneLoadConst(mLoc, i)
			c.emitI32Const(0)
			c.code.WriteByte(0x47) // ne -> 0 or 1
			c.code.WriteByte(0x6A) // add
		}
		return nil

	case "reduce_add", "reduce_mul", "reduce_min", "reduce_max":
		vTy := v.Args[0].Type()
		elem := *vTy.Elem
		n := vTy.ArrayLen
		esz := wasmElemBytes(elem)
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		vLoc := c.allocTemp(valI32)
		c.emitLocalSet(vLoc)
		if err := c.emitLoadLaneConst(vLoc, elem, 0); err != nil {
			return err
		}
		for i := uint32(1); i < n; i++ {
			if err := c.emitLoadLaneConst(vLoc, elem, i*esz); err != nil {
				return err
			}
			switch v.Op {
			case "reduce_add":
				c.emitBinOp(elem, "add")
			case "reduce_mul":
				c.emitBinOp(elem, "mul")
			case "reduce_min":
				c.emitVecMinMax(elem, false)
			case "reduce_max":
				c.emitVecMinMax(elem, true)
			}
		}
		return nil

	case "gather":
		elem := *v.Ty.Elem
		n := v.Ty.ArrayLen
		esz := wasmElemBytes(elem)
		ptrLoc, lenLoc, err := c.emitSlicePtrLen(v.Args[0], v.Args[0].Type())
		if err != nil {
			return err
		}
		if err := c.emitExpr(v.Args[1]); err != nil {
			return err
		}
		ixLoc := c.allocTemp(valI32)
		c.emitLocalSet(ixLoc)
		if err := c.emitExpr(v.Args[2]); err != nil {
			return err
		}
		mLoc := c.allocTemp(valI32)
		c.emitLocalSet(mLoc)
		if err := c.emitExpr(v.Args[3]); err != nil {
			return err
		}
		fLoc := c.allocTemp(valI32)
		c.emitLocalSet(fLoc)

		dst := c.emitArenaBumpConst(n * esz)
		vt := wasmElemValType(elem)
		for i := uint32(0); i < n; i++ {
			c.emitLocalGet(dst)
			c.emitMaskLaneLoadConst(mLoc, i)
			c.code.WriteByte(0x04) // if active
			c.code.WriteByte(vt)
			// load index
			idxTmp := c.allocTemp(valI32)
			c.emitLocalGet(ixLoc)
			c.code.WriteByte(0x28) // i32.load
			writeULEB(&c.code, 0)
			writeULEB(&c.code, uint64(i*4))
			c.emitLocalTee(idxTmp)
			c.emitLocalGet(lenLoc)
			c.code.WriteByte(0x4F) // ge_u
			c.code.WriteByte(0x04)
			c.code.WriteByte(0x40)
			c.code.WriteByte(0x00) // unreachable
			c.code.WriteByte(0x0B)
			c.emitLocalGet(ptrLoc)
			c.emitLocalGet(idxTmp)
			if esz > 1 {
				c.emitI32Const(int32(esz))
				c.code.WriteByte(0x6C)
			}
			c.code.WriteByte(0x6A)
			if err := c.emitTypedLoadOp(elem.Kind, 0); err != nil {
				return err
			}
			c.code.WriteByte(0x05) // else fill
			if err := c.emitLoadLaneConst(fLoc, elem, i*esz); err != nil {
				return err
			}
			c.code.WriteByte(0x0B)
			if err := c.emitTypedStoreOp(elem.Kind, i*esz); err != nil {
				return err
			}
		}
		c.emitLocalGet(dst)
		return nil

	case "shuffle":
		elem := *v.Ty.Elem
		n := v.Ty.ArrayLen
		esz := wasmElemBytes(elem)
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		aLoc := c.allocTemp(valI32)
		c.emitLocalSet(aLoc)
		if err := c.emitExpr(v.Args[1]); err != nil {
			return err
		}
		bLoc := c.allocTemp(valI32)
		c.emitLocalSet(bLoc)
		dst := c.emitArenaBumpConst(n * esz)
		for i := uint32(0); i < n; i++ {
			lane := uint32(0)
			if int(i) < len(v.Indices) {
				lane = uint32(v.Indices[i])
			}
			c.emitLocalGet(dst)
			if lane < n {
				if err := c.emitLoadLaneConst(aLoc, elem, lane*esz); err != nil {
					return err
				}
			} else {
				if err := c.emitLoadLaneConst(bLoc, elem, (lane-n)*esz); err != nil {
					return err
				}
			}
			if err := c.emitTypedStoreOp(elem.Kind, i*esz); err != nil {
				return err
			}
		}
		c.emitLocalGet(dst)
		return nil

	case "from_vec4f", "from_vec4i", "from_vec16u8":
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		dst := c.emitArenaBumpConst(16)
		vTmp := c.allocTemp(valV128)
		c.emitLocalSet(vTmp)
		c.emitLocalGet(dst)
		c.emitLocalGet(vTmp)
		c.emitSIMD(simdV128Store)
		writeULEB(&c.code, 0)
		writeULEB(&c.code, 0)
		c.emitLocalGet(dst)
		return nil

	case "to_vec4f", "to_vec4i", "to_vec16u8":
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		c.emitSIMD(simdV128Load)
		writeULEB(&c.code, 0)
		writeULEB(&c.code, 0)
		return nil
	}
	return fmt.Errorf("wasm32: unsupported portable SimdOp %q", v.Op)
}

func (c *fnCompiler) emitSlicePtrLen(ex ir.Expr, ty ir.Type) (ptrLoc, lenLoc uint32, err error) {
	ptrLoc = c.allocTemp(valI32)
	lenLoc = c.allocTemp(valI32)
	if ty.Kind == ir.TypeArray {
		if err := c.emitExpr(ex); err != nil {
			return 0, 0, err
		}
		c.emitLocalSet(ptrLoc)
		c.emitI32Const(int32(ty.ArrayLen))
		c.emitLocalSet(lenLoc)
		return ptrLoc, lenLoc, nil
	}
	if err := c.emitExpr(ex); err != nil {
		return 0, 0, err
	}
	packed := c.allocTemp(valI64)
	c.emitLocalSet(packed)
	c.emitLocalGet(packed)
	c.code.WriteByte(0xA7) // i32.wrap_i64
	c.emitLocalSet(ptrLoc)
	c.emitLocalGet(packed)
	c.emitI64Const(32)
	c.code.WriteByte(0x88) // i64.shr_u
	c.code.WriteByte(0xA7) // i32.wrap_i64
	c.emitLocalSet(lenLoc)
	return ptrLoc, lenLoc, nil
}

func (c *fnCompiler) emitSimdStore(s *ir.SimdStore) error {
	valTy := s.Value.Type()
	elem := *valTy.Elem
	n := valTy.ArrayLen
	esz := wasmElemBytes(elem)
	ptrLoc, lenLoc, err := c.emitSlicePtrLen(s.Base, s.Base.Type())
	if err != nil {
		return err
	}
	if s.Index.Type().Kind == ir.TypeArray {
		if err := c.emitExpr(s.Index); err != nil {
			return err
		}
		ixLoc := c.allocTemp(valI32)
		c.emitLocalSet(ixLoc)
		if err := c.emitExpr(s.Value); err != nil {
			return err
		}
		valPtr := c.allocTemp(valI32)
		c.emitLocalSet(valPtr)
		if err := c.emitExpr(s.Mask); err != nil {
			return err
		}
		mLoc := c.allocTemp(valI32)
		c.emitLocalSet(mLoc)

		// Pass 1: validate ALL active indices before writing!
		for i := uint32(0); i < n; i++ {
			c.emitMaskLaneLoadConst(mLoc, i)
			c.code.WriteByte(0x04)
			c.code.WriteByte(0x40)
			c.emitLocalGet(ixLoc)
			c.code.WriteByte(0x28)
			writeULEB(&c.code, 0)
			writeULEB(&c.code, uint64(i*4))
			c.emitLocalGet(lenLoc)
			c.code.WriteByte(0x4F) // ge_u
			c.code.WriteByte(0x04)
			c.code.WriteByte(0x40)
			c.code.WriteByte(0x00)
			c.code.WriteByte(0x0B)
			c.code.WriteByte(0x0B)
		}
		// Pass 2: write active lanes in ascending order (highest active lane wins duplicates).
		for i := uint32(0); i < n; i++ {
			c.emitMaskLaneLoadConst(mLoc, i)
			c.code.WriteByte(0x04)
			c.code.WriteByte(0x40)
			c.emitLocalGet(ptrLoc)
			c.emitLocalGet(ixLoc)
			c.code.WriteByte(0x28)
			writeULEB(&c.code, 0)
			writeULEB(&c.code, uint64(i*4))
			if esz > 1 {
				c.emitI32Const(int32(esz))
				c.code.WriteByte(0x6C)
			}
			c.code.WriteByte(0x6A)
			if err := c.emitLoadLaneConst(valPtr, elem, i*esz); err != nil {
				return err
			}
			if err := c.emitTypedStoreOp(elem.Kind, 0); err != nil {
				return err
			}
			c.code.WriteByte(0x0B)
		}
		return nil
	}

	// Masked contiguous store
	if err := c.emitSubscript(s.Index); err != nil {
		return err
	}
	offLoc := c.allocTemp(valI32)
	c.emitLocalSet(offLoc)
	if err := c.emitExpr(s.Value); err != nil {
		return err
	}
	valPtr := c.allocTemp(valI32)
	c.emitLocalSet(valPtr)
	if err := c.emitExpr(s.Mask); err != nil {
		return err
	}
	mLoc := c.allocTemp(valI32)
	c.emitLocalSet(mLoc)

	for i := uint32(0); i < n; i++ {
		c.emitMaskLaneLoadConst(mLoc, i)
		c.code.WriteByte(0x04)
		c.code.WriteByte(0x40)
		c.emitLocalGet(offLoc)
		c.emitI32Const(int32(i))
		c.code.WriteByte(0x6A)
		c.emitLocalGet(lenLoc)
		c.code.WriteByte(0x4F)
		c.code.WriteByte(0x04)
		c.code.WriteByte(0x40)
		c.code.WriteByte(0x00)
		c.code.WriteByte(0x0B)
		c.code.WriteByte(0x0B)
	}
	for i := uint32(0); i < n; i++ {
		c.emitMaskLaneLoadConst(mLoc, i)
		c.code.WriteByte(0x04)
		c.code.WriteByte(0x40)
		c.emitLocalGet(ptrLoc)
		c.emitLocalGet(offLoc)
		c.emitI32Const(int32(i))
		c.code.WriteByte(0x6A)
		if esz > 1 {
			c.emitI32Const(int32(esz))
			c.code.WriteByte(0x6C)
		}
		c.code.WriteByte(0x6A)
		if err := c.emitLoadLaneConst(valPtr, elem, i*esz); err != nil {
			return err
		}
		if err := c.emitTypedStoreOp(elem.Kind, 0); err != nil {
			return err
		}
		c.code.WriteByte(0x0B)
	}
	return nil
}
