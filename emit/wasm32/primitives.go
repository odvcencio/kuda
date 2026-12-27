package wasm32

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// Native descriptor operations have no ambient WASM host. Explicitly
// declared imports still take precedence over these freestanding stubs.
func isNativeIO(name string) bool {
	switch name {
	case "net::listen", "net::local_port", "net::accept", "net::accept_timeout",
		"net::dial", "net::dial_timeout", "net::read", "net::read_timeout",
		"net::write", "net::write_timeout", "net::shutdown", "net::peer_addr",
		"net::udp_bind", "net::udp_send_to", "net::udp_recv_from", "net::poll",
		"net::close", "rand::fill", "proc::run":
		return true
	}
	return false
}

func isPrimitiveCall(name string) bool {
	if isNativeIO(name) {
		return true
	}
	if strings.HasSuffix(name, ".is_some") ||
		strings.HasSuffix(name, ".is_none") ||
		strings.HasSuffix(name, ".unwrap_or") {
		return true
	}
	switch name {
	case "none", "is_some", "is_none", "unwrap_or",
		"opt::is_some", "opt::is_none", "opt::unwrap_or",
		"str::eq", "str::starts_with", "str::contains", "str::index_of", "str::len", "str::parse_i64", "str::as_bytes", "str::from_bytes",
		"arena::alloc_bytes", "Arena.alloc_bytes", "&mut Arena.alloc_bytes", "arena.alloc_bytes", "&mut arena.alloc_bytes",
		"arena::remaining", "Arena.remaining", "&mut Arena.remaining", "arena.remaining", "&mut arena.remaining",
		"money_mul_bps", "money::mul_bps":
		return true
	default:
		return false
	}
}

func (c *fnCompiler) emitP9MountBind(sym string, src, dst, flags ir.Expr) error {
	srcLoc := c.allocTemp(valI64)
	dstLoc := c.allocTemp(valI64)
	if err := c.emitExpr(src); err != nil {
		return err
	}
	c.emitLocalSet(srcLoc)
	if err := c.emitExpr(dst); err != nil {
		return err
	}
	c.emitLocalSet(dstLoc)

	// (src_ptr, src_len, dst_ptr, dst_len, flags)
	c.emitLocalGet(srcLoc)
	c.code.WriteByte(0xA7)
	c.emitLocalGet(srcLoc)
	c.emitI64Const(32)
	c.code.WriteByte(0x88)
	c.code.WriteByte(0xA7)

	c.emitLocalGet(dstLoc)
	c.code.WriteByte(0xA7)
	c.emitLocalGet(dstLoc)
	c.emitI64Const(32)
	c.code.WriteByte(0x88)
	c.code.WriteByte(0xA7)

	if flags != nil {
		if err := c.emitExprAsI32(flags); err != nil {
			return err
		}
	} else {
		c.emitI32Const(0)
	}
	if fidx, ok := c.mctx.funcIndices[sym]; ok {
		c.code.WriteByte(0x10)
		writeULEB(&c.code, uint64(fidx))
		c.code.WriteByte(0x1A) // drop i32 result
	}
	return nil
}

func (c *fnCompiler) emitPrimitiveCall(v *ir.Call) (bool, error) {
	name := v.FuncName
	if _, resolved := c.mctx.funcIndices[name]; !resolved && isNativeIO(name) {
		// Evaluate even unused arguments for their effects and traps.
		for _, a := range v.Args {
			if err := c.emitExpr(a); err != nil {
				return true, err
			}
			c.code.WriteByte(0x1a) // drop
		}
		if name != "net::close" {
			// Narrow result ABI: low word errno, high word value.
			result := int64(95)
			if v.Ty.Elem != nil && v.Ty.Elem.Kind == ir.TypeI32 {
				result |= -1 << 32
			}
			c.emitI64Const(result)
		}
		return true, nil
	}
	switch {
	case name == "log::debug" || name == "log::info" || name == "log::warn" || name == "log::error":
		// Freestanding WASM32 has no host stderr import; keep log.* zero-import.
		for _, a := range v.Args {
			if err := c.emitExpr(a); err != nil {
				return true, err
			}
			c.code.WriteByte(0x1a) // drop
		}
		return true, nil

	case name == "none":
		return true, c.emitExpr(&ir.ConstNull{Ty: v.Ty})

	case name == "is_some" || name == "opt::is_some" || strings.HasSuffix(name, ".is_some"):
		if len(v.Args) != 1 {
			return true, fmt.Errorf("%s expects 1 arg", name)
		}
		return true, c.emitOptHasVal(v.Args[0], false)

	case name == "is_none" || name == "opt::is_none" || strings.HasSuffix(name, ".is_none"):
		if len(v.Args) != 1 {
			return true, fmt.Errorf("%s expects 1 arg", name)
		}
		return true, c.emitOptHasVal(v.Args[0], true)

	case name == "unwrap_or" || name == "opt::unwrap_or" || strings.HasSuffix(name, ".unwrap_or"):
		if len(v.Args) != 2 {
			return true, fmt.Errorf("%s expects (opt, default)", name)
		}
		return true, c.emitOptUnwrapOr(v.Args[0], v.Args[1], v.Ty)

	case name == "str::len":
		if len(v.Args) != 1 {
			return true, fmt.Errorf("str::len expects 1 arg")
		}
		if err := c.emitExpr(v.Args[0]); err != nil {
			return true, err
		}
		c.emitI64Const(32)
		c.code.WriteByte(0x88) // i64.shr_u
		if !v.Ty.Is64Bit() {
			c.code.WriteByte(0xA7) // i32.wrap_i64
		}
		return true, nil

	case name == "str::as_bytes", name == "str::from_bytes":
		if len(v.Args) != 1 {
			return true, fmt.Errorf("%s expects 1 arg", name)
		}
		return true, c.emitExpr(v.Args[0])

	case name == "str::eq":
		if len(v.Args) != 2 {
			return true, fmt.Errorf("str::eq expects (a, b)")
		}
		return true, c.emitStrEq(v.Args[0], v.Args[1])

	case name == "str::starts_with":
		if len(v.Args) != 2 {
			return true, fmt.Errorf("str::starts_with expects (s, prefix)")
		}
		return true, c.emitStrStartsWith(v.Args[0], v.Args[1])

	case name == "str::index_of":
		if len(v.Args) != 2 {
			return true, fmt.Errorf("str::index_of expects (s, needle)")
		}
		if err := c.emitStrIndexOf(v.Args[0], v.Args[1]); err != nil {
			return true, err
		}
		// The byte offset is computed in linear-memory units. Kuda returns
		// i64, including the signed -1 sentinel for a missing match.
		if v.Type().Kind == ir.TypeI64 {
			c.code.WriteByte(0xAC) // i64.extend_i32_s
		}
		return true, nil

	case name == "str::contains":
		if len(v.Args) != 2 {
			return true, fmt.Errorf("str::contains expects (s, needle)")
		}
		if err := c.emitStrIndexOf(v.Args[0], v.Args[1]); err != nil {
			return true, err
		}
		c.emitI32Const(0)
		c.code.WriteByte(0x4E) // i32.ge_s
		return true, nil

	case name == "str::parse_i64":
		if len(v.Args) != 1 {
			return true, fmt.Errorf("str::parse_i64 expects (s)")
		}
		return true, c.emitStrParseI64(v.Args[0])

	case name == "arena::alloc_bytes" || name == "Arena.alloc_bytes" || name == "&mut Arena.alloc_bytes" ||
		name == "arena.alloc_bytes" || name == "&mut arena.alloc_bytes":
		if len(v.Args) < 1 {
			return true, fmt.Errorf("%s expects byte count", name)
		}
		sizeArg := v.Args[len(v.Args)-1]
		szLoc := c.allocTemp(valI32)
		if err := c.emitExprAsI32(sizeArg); err != nil {
			return true, err
		}
		c.emitLocalSet(szLoc)
		ptrLoc, err := c.emitArenaBumpDynamic(&rawLocalAddrExpr{localID: szLoc})
		if err != nil {
			return true, err
		}
		// Return packed []u8 = (len << 32) | ptr.
		c.emitLocalGet(szLoc)
		c.code.WriteByte(0xAD)
		c.emitI64Const(32)
		c.code.WriteByte(0x86)
		c.emitLocalGet(ptrLoc)
		c.code.WriteByte(0xAD)
		c.code.WriteByte(0x84)
		return true, nil

	case name == "arena::remaining" || name == "Arena.remaining" || name == "&mut Arena.remaining" ||
		name == "arena.remaining" || name == "&mut arena.remaining":
		// remaining = max(0, (memory.size << 16) - $__kd_arena_sp)
		totLoc := c.allocTemp(valI32)
		spLoc := c.allocTemp(valI32)
		c.code.Write([]byte{0x3F, 0x00}) // memory.size 0
		c.emitI32Const(16)
		c.code.WriteByte(0x74) // i32.shl (pages * 65536)
		c.emitLocalSet(totLoc)
		c.emitGlobalGet(c.mctx.arenaGlobalIdx)
		c.emitLocalSet(spLoc)
		c.emitLocalGet(totLoc)
		c.emitLocalGet(spLoc)
		c.code.WriteByte(0x4B) // i32.gt_u
		c.code.Write([]byte{0x04, valI32})
		c.emitLocalGet(totLoc)
		c.emitLocalGet(spLoc)
		c.code.WriteByte(0x6B) // i32.sub
		c.code.WriteByte(0x05)
		c.emitI32Const(0)
		c.code.WriteByte(0x0B)
		if v.Ty.Is64Bit() {
			c.code.WriteByte(0xAD)
		}
		return true, nil

	case name == "money_mul_bps" || name == "money::mul_bps":
		if len(v.Args) != 2 {
			return true, fmt.Errorf("%s expects (amount, bps)", name)
		}
		return true, c.emitMoneyMulBps(v.Args[0], v.Args[1])
	}
	return false, nil
}

// emitOptHasVal leaves i32 (0 or 1) on stack representing is_some (invert=false) or is_none (invert=true).
func (c *fnCompiler) emitOptHasVal(opt ir.Expr, invert bool) error {
	ot := opt.Type()
	if err := c.emitExpr(opt); err != nil {
		return err
	}
	if ot.Kind != ir.TypeOptional || ot.Elem == nil {
		// Defensive fallback: compare against 0.
		vt, _ := wasmValType(ot, c.mctx.enums)
		if vt == valI64 {
			c.code.WriteByte(0x50) // i64.eqz
		} else {
			c.code.WriteByte(0x45) // i32.eqz
		}
		if !invert {
			c.code.WriteByte(0x45)
		}
		return nil
	}
	switch ot.Elem.Kind {
	case ir.TypeFid:
		c.emitI32Const(-1) // 0xffffffff niche == None
		if invert {
			c.code.WriteByte(0x46) // i32.eq (is None)
		} else {
			c.code.WriteByte(0x47) // i32.ne (is Some)
		}
	case ir.TypeIdx, ir.TypePtr, ir.TypeRef:
		c.code.WriteByte(0x45) // i32.eqz (is None)
		if !invert {
			c.code.WriteByte(0x45) // is Some
		}
	case ir.TypeSlice, ir.TypeStr:
		c.code.WriteByte(0x50) // i64.eqz (is None)
		if !invert {
			c.code.WriteByte(0x45)
		}
	default:
		ovt, _ := wasmValType(ot, c.mctx.enums)
		if ovt == valI64 {
			// Packed 32-bit scalar optional: low bit == 1 iff Some.
			c.emitI64Const(1)
			c.code.WriteByte(0x83) // i64.and
			c.code.WriteByte(0xA7) // i32.wrap_i64
			if invert {
				c.code.WriteByte(0x45) // i32.eqz
			}
		} else {
			// Arena-allocated 64-bit scalar optional: ptr != 0 iff Some.
			c.code.WriteByte(0x45) // i32.eqz (is None)
			if !invert {
				c.code.WriteByte(0x45)
			}
		}
	}
	return nil
}

func (c *fnCompiler) emitOptUnwrapOr(opt, def ir.Expr, retTy ir.Type) error {
	ot := opt.Type()
	elemTy := retTy
	if ot.Kind == ir.TypeOptional && ot.Elem != nil {
		elemTy = *ot.Elem
	}
	dstVT, err := wasmValType(elemTy, c.mctx.enums)
	if err != nil {
		return err
	}
	ovt, err := wasmValType(ot, c.mctx.enums)
	if err != nil {
		return err
	}
	optTmp := c.allocTemp(ovt)
	if err := c.emitExpr(opt); err != nil {
		return err
	}
	c.emitLocalSet(optTmp)

	if ot.Kind == ir.TypeOptional && ot.Elem != nil {
		switch ot.Elem.Kind {
		case ir.TypeFid:
			c.emitLocalGet(optTmp)
			c.emitI32Const(-1)
			c.code.WriteByte(0x47) // != -1
		case ir.TypeIdx, ir.TypePtr, ir.TypeRef:
			c.emitLocalGet(optTmp)
			c.code.WriteByte(0x45)
			c.code.WriteByte(0x45)
		case ir.TypeSlice, ir.TypeStr:
			c.emitLocalGet(optTmp)
			c.code.WriteByte(0x50)
			c.code.WriteByte(0x45)
		default:
			if ovt == valI64 {
				c.emitLocalGet(optTmp)
				c.emitI64Const(1)
				c.code.WriteByte(0x83)
				c.code.WriteByte(0xA7)
			} else {
				c.emitLocalGet(optTmp)
				c.code.WriteByte(0x45)
				c.code.WriteByte(0x45)
			}
		}
	} else {
		c.emitLocalGet(optTmp)
		if ovt == valI64 {
			c.code.WriteByte(0x50)
		} else {
			c.code.WriteByte(0x45)
		}
		c.code.WriteByte(0x45)
	}

	c.code.Write([]byte{0x04, dstVT}) // if has_val
	c.pushLabel(lblOther)
	if ot.Kind == ir.TypeOptional && ot.Elem != nil {
		switch ot.Elem.Kind {
		case ir.TypeFid, ir.TypeIdx, ir.TypePtr, ir.TypeRef, ir.TypeSlice, ir.TypeStr:
			c.emitLocalGet(optTmp)
		default:
			if ovt == valI64 {
				c.emitLocalGet(optTmp)
				c.emitI64Const(32)
				c.code.WriteByte(0x88) // i64.shr_u
				c.code.WriteByte(0xA7) // i32.wrap_i64
				if dstVT == valF32 {
					c.code.WriteByte(0xBE) // f32.reinterpret_i32
				}
			} else {
				// Load 64-bit payload from offset 8 of arena cell.
				if err := c.emitTypedLoad(elemTy.Kind, &rawLocalAddrExpr{localID: optTmp}, 8, elemTy); err != nil {
					return err
				}
			}
		}
	} else {
		c.emitLocalGet(optTmp)
	}
	c.code.WriteByte(0x05) // else -> default
	if err := c.emitExprCoerced(def, elemTy); err != nil {
		return err
	}
	c.popLabel()
	c.code.WriteByte(0x0B)
	return nil
}

func (c *fnCompiler) unpackStr(e ir.Expr) (ptrLoc, lenLoc uint32, err error) {
	tmp := c.allocTemp(valI64)
	ptrLoc = c.allocTemp(valI32)
	lenLoc = c.allocTemp(valI32)
	if err = c.emitExpr(e); err != nil {
		return 0, 0, err
	}
	c.emitLocalTee(tmp)
	c.code.WriteByte(0xA7) // i32.wrap_i64
	c.emitLocalSet(ptrLoc)
	c.emitLocalGet(tmp)
	c.emitI64Const(32)
	c.code.WriteByte(0x88)
	c.code.WriteByte(0xA7)
	c.emitLocalSet(lenLoc)
	return ptrLoc, lenLoc, nil
}

func (c *fnCompiler) emitBytesEqLoop(pa, pb, ln uint32) {
	idx := c.allocTemp(valI32)
	res := c.allocTemp(valI32)
	c.emitI32Const(0)
	c.emitLocalSet(idx)
	c.emitI32Const(1)
	c.emitLocalSet(res)

	c.code.Write([]byte{0x02, valVoid})
	bIdx := c.pushLabel(lblOther)
	c.code.Write([]byte{0x03, valVoid})
	lIdx := c.pushLabel(lblOther)

	c.emitLocalGet(idx)
	c.emitLocalGet(ln)
	c.code.WriteByte(0x4F) // i32.ge_u
	c.code.WriteByte(0x0D)
	writeULEB(&c.code, uint64(c.depthTo(bIdx)))

	c.emitLocalGet(pa)
	c.emitLocalGet(idx)
	c.code.WriteByte(0x6A)
	c.code.Write([]byte{0x2D, 0x00, 0x00}) // i32.load8_u
	c.emitLocalGet(pb)
	c.emitLocalGet(idx)
	c.code.WriteByte(0x6A)
	c.code.Write([]byte{0x2D, 0x00, 0x00}) // i32.load8_u
	c.code.WriteByte(0x47)                 // i32.ne
	c.code.Write([]byte{0x04, valVoid})
	c.pushLabel(lblOther)
	c.emitI32Const(0)
	c.emitLocalSet(res)
	c.code.WriteByte(0x0C)
	writeULEB(&c.code, uint64(c.depthTo(bIdx)))
	c.popLabel()
	c.code.WriteByte(0x0B)

	c.emitLocalGet(idx)
	c.emitI32Const(1)
	c.code.WriteByte(0x6A)
	c.emitLocalSet(idx)
	c.code.WriteByte(0x0C)
	writeULEB(&c.code, uint64(c.depthTo(lIdx)))

	c.popLabel()
	c.code.WriteByte(0x0B)
	c.popLabel()
	c.code.WriteByte(0x0B)
	c.emitLocalGet(res)
}

func (c *fnCompiler) emitStrEq(a, b ir.Expr) error {
	pa, la, err := c.unpackStr(a)
	if err != nil {
		return err
	}
	pb, lb, err := c.unpackStr(b)
	if err != nil {
		return err
	}
	c.emitLocalGet(la)
	c.emitLocalGet(lb)
	c.code.WriteByte(0x47) // i32.ne
	c.code.Write([]byte{0x04, valI32})
	c.pushLabel(lblOther)
	c.emitI32Const(0)
	c.code.WriteByte(0x05)
	c.emitBytesEqLoop(pa, pb, la)
	c.popLabel()
	c.code.WriteByte(0x0B)
	return nil
}

func (c *fnCompiler) emitStrStartsWith(s, prefix ir.Expr) error {
	ps, ls, err := c.unpackStr(s)
	if err != nil {
		return err
	}
	pp, lp, err := c.unpackStr(prefix)
	if err != nil {
		return err
	}
	c.emitLocalGet(lp)
	c.emitLocalGet(ls)
	c.code.WriteByte(0x4B) // i32.gt_u
	c.code.Write([]byte{0x04, valI32})
	c.pushLabel(lblOther)
	c.emitI32Const(0)
	c.code.WriteByte(0x05)
	c.emitBytesEqLoop(ps, pp, lp)
	c.popLabel()
	c.code.WriteByte(0x0B)
	return nil
}

func (c *fnCompiler) emitStrIndexOf(s, needle ir.Expr) error {
	ps, ls, err := c.unpackStr(s)
	if err != nil {
		return err
	}
	pn, ln, err := c.unpackStr(needle)
	if err != nil {
		return err
	}
	// Empty needle matches at index 0.
	c.emitLocalGet(ln)
	c.code.WriteByte(0x45) // i32.eqz
	c.code.Write([]byte{0x04, valI32})
	c.pushLabel(lblOther)
	c.emitI32Const(0)
	c.code.WriteByte(0x05)

	// needle longer than haystack -> -1
	c.emitLocalGet(ln)
	c.emitLocalGet(ls)
	c.code.WriteByte(0x4B) // i32.gt_u
	c.code.Write([]byte{0x04, valI32})
	c.pushLabel(lblOther)
	c.emitI32Const(-1)
	c.code.WriteByte(0x05)

	maxPos := c.allocTemp(valI32)
	iLoc := c.allocTemp(valI32)
	jLoc := c.allocTemp(valI32)
	resLoc := c.allocTemp(valI32)
	okLoc := c.allocTemp(valI32)

	c.emitLocalGet(ls)
	c.emitLocalGet(ln)
	c.code.WriteByte(0x6B) // i32.sub
	c.emitLocalSet(maxPos)
	c.emitI32Const(0)
	c.emitLocalSet(iLoc)
	c.emitI32Const(-1)
	c.emitLocalSet(resLoc)

	c.code.Write([]byte{0x02, valVoid}) // outer break
	outerB := c.pushLabel(lblOther)
	c.code.Write([]byte{0x03, valVoid}) // outer loop
	outerL := c.pushLabel(lblOther)

	c.emitLocalGet(iLoc)
	c.emitLocalGet(maxPos)
	c.code.WriteByte(0x4B) // i > maxPos (unsigned)
	c.code.WriteByte(0x0D)
	writeULEB(&c.code, uint64(c.depthTo(outerB)))

	c.emitI32Const(0)
	c.emitLocalSet(jLoc)
	c.emitI32Const(1)
	c.emitLocalSet(okLoc)

	c.code.Write([]byte{0x02, valVoid}) // inner break
	innerB := c.pushLabel(lblOther)
	c.code.Write([]byte{0x03, valVoid}) // inner loop
	innerL := c.pushLabel(lblOther)

	c.emitLocalGet(jLoc)
	c.emitLocalGet(ln)
	c.code.WriteByte(0x4F) // j >= ln
	c.code.WriteByte(0x0D)
	writeULEB(&c.code, uint64(c.depthTo(innerB)))

	// s[i + j] != n[j]
	c.emitLocalGet(ps)
	c.emitLocalGet(iLoc)
	c.code.WriteByte(0x6A)
	c.emitLocalGet(jLoc)
	c.code.WriteByte(0x6A)
	c.code.Write([]byte{0x2D, 0x00, 0x00})
	c.emitLocalGet(pn)
	c.emitLocalGet(jLoc)
	c.code.WriteByte(0x6A)
	c.code.Write([]byte{0x2D, 0x00, 0x00})
	c.code.WriteByte(0x47)
	c.code.Write([]byte{0x04, valVoid})
	c.pushLabel(lblOther)
	c.emitI32Const(0)
	c.emitLocalSet(okLoc)
	c.code.WriteByte(0x0C)
	writeULEB(&c.code, uint64(c.depthTo(innerB)))
	c.popLabel()
	c.code.WriteByte(0x0B)

	c.emitLocalGet(jLoc)
	c.emitI32Const(1)
	c.code.WriteByte(0x6A)
	c.emitLocalSet(jLoc)
	c.code.WriteByte(0x0C)
	writeULEB(&c.code, uint64(c.depthTo(innerL)))

	c.popLabel()
	c.code.WriteByte(0x0B)
	c.popLabel()
	c.code.WriteByte(0x0B)

	c.emitLocalGet(okLoc)
	c.code.Write([]byte{0x04, valVoid})
	c.pushLabel(lblOther)
	c.emitLocalGet(iLoc)
	c.emitLocalSet(resLoc)
	c.code.WriteByte(0x0C)
	writeULEB(&c.code, uint64(c.depthTo(outerB)))
	c.popLabel()
	c.code.WriteByte(0x0B)

	c.emitLocalGet(iLoc)
	c.emitI32Const(1)
	c.code.WriteByte(0x6A)
	c.emitLocalSet(iLoc)
	c.code.WriteByte(0x0C)
	writeULEB(&c.code, uint64(c.depthTo(outerL)))

	c.popLabel()
	c.code.WriteByte(0x0B)
	c.popLabel()
	c.code.WriteByte(0x0B)
	c.emitLocalGet(resLoc)

	c.popLabel()
	c.code.WriteByte(0x0B)
	c.popLabel()
	c.code.WriteByte(0x0B)
	return nil
}

// emitStrParseI64 parses strict ASCII signed decimal i64 into a freestanding ?i64
// (0 = None; non-zero 16-byte arena cell { has_val: i32=1 @ 0, val: i64 @ 8 } = Some).
func (c *fnCompiler) emitStrParseI64(s ir.Expr) error {
	ps, ls, err := c.unpackStr(s)
	if err != nil {
		return err
	}
	idx := c.allocTemp(valI32)
	neg := c.allocTemp(valI32)
	ch := c.allocTemp(valI32)
	acc := c.allocTemp(valI64)
	d := c.allocTemp(valI64)
	maxRem := c.allocTemp(valI64)
	out := c.allocTemp(valI32)

	c.emitI32Const(0)
	c.emitLocalSet(out)

	c.code.Write([]byte{0x02, valVoid}) // fail block -> leaves out=0
	failB := c.pushLabel(lblOther)

	// Empty string -> fail
	c.emitLocalGet(ls)
	c.code.WriteByte(0x45)
	c.code.WriteByte(0x0D)
	writeULEB(&c.code, uint64(c.depthTo(failB)))

	c.emitI32Const(0)
	c.emitLocalSet(idx)
	c.emitI32Const(0)
	c.emitLocalSet(neg)
	c.emitI64Const(7)
	c.emitLocalSet(maxRem)

	// Check leading '-' or '+'
	c.emitLocalGet(ps)
	c.code.Write([]byte{0x2D, 0x00, 0x00})
	c.emitLocalTee(ch)
	c.emitI32Const('-')
	c.code.WriteByte(0x46)
	c.code.Write([]byte{0x04, valVoid})
	c.pushLabel(lblOther)
	c.emitI32Const(1)
	c.emitLocalSet(neg)
	c.emitI32Const(1)
	c.emitLocalSet(idx)
	c.emitI64Const(8)
	c.emitLocalSet(maxRem)
	c.code.WriteByte(0x05)
	c.emitLocalGet(ch)
	c.emitI32Const('+')
	c.code.WriteByte(0x46)
	c.code.Write([]byte{0x04, valVoid})
	c.pushLabel(lblOther)
	c.emitI32Const(1)
	c.emitLocalSet(idx)
	c.popLabel()
	c.code.WriteByte(0x0B)
	c.popLabel()
	c.code.WriteByte(0x0B)

	// Reject lone sign
	c.emitLocalGet(idx)
	c.emitLocalGet(ls)
	c.code.WriteByte(0x4F) // i32.ge_u
	c.code.WriteByte(0x0D)
	writeULEB(&c.code, uint64(c.depthTo(failB)))

	c.emitI64Const(0)
	c.emitLocalSet(acc)

	c.code.Write([]byte{0x02, valVoid})
	doneB := c.pushLabel(lblOther)
	c.code.Write([]byte{0x03, valVoid})
	loopL := c.pushLabel(lblOther)

	c.emitLocalGet(idx)
	c.emitLocalGet(ls)
	c.code.WriteByte(0x4F)
	c.code.WriteByte(0x0D)
	writeULEB(&c.code, uint64(c.depthTo(doneB)))

	c.emitLocalGet(ps)
	c.emitLocalGet(idx)
	c.code.WriteByte(0x6A)
	c.code.Write([]byte{0x2D, 0x00, 0x00})
	c.emitI32Const('0')
	c.code.WriteByte(0x6B) // ch - '0'
	c.emitLocalTee(ch)
	c.emitI32Const(9)
	c.code.WriteByte(0x4B) // unsigned > 9 -> not ASCII digit
	c.code.WriteByte(0x0D)
	writeULEB(&c.code, uint64(c.depthTo(failB)))

	c.emitLocalGet(ch)
	c.code.WriteByte(0xAD) // i64.extend_i32_u
	c.emitLocalSet(d)

	// Overflow check: acc > 922337203685477580 || (acc == 922337203685477580 && d > maxRem)
	const maxDiv10 int64 = 922337203685477580
	c.emitLocalGet(acc)
	c.emitI64Const(maxDiv10)
	c.code.WriteByte(0x56) // i64.gt_u
	c.emitLocalGet(acc)
	c.emitI64Const(maxDiv10)
	c.code.WriteByte(0x51) // i64.eq
	c.emitLocalGet(d)
	c.emitLocalGet(maxRem)
	c.code.WriteByte(0x56) // i64.gt_u
	c.code.WriteByte(0x71) // i32.and
	c.code.WriteByte(0x72) // i32.or
	c.code.WriteByte(0x0D)
	writeULEB(&c.code, uint64(c.depthTo(failB)))

	c.emitLocalGet(acc)
	c.emitI64Const(10)
	c.code.WriteByte(0x7E) // i64.mul
	c.emitLocalGet(d)
	c.code.WriteByte(0x7C) // i64.add
	c.emitLocalSet(acc)

	c.emitLocalGet(idx)
	c.emitI32Const(1)
	c.code.WriteByte(0x6A)
	c.emitLocalSet(idx)
	c.code.WriteByte(0x0C)
	writeULEB(&c.code, uint64(c.depthTo(loopL)))

	c.popLabel()
	c.code.WriteByte(0x0B)
	c.popLabel()
	c.code.WriteByte(0x0B)

	// Apply sign (exact two's-complement even for INT64_MIN).
	c.emitLocalGet(neg)
	c.code.Write([]byte{0x04, valVoid})
	c.pushLabel(lblOther)
	c.emitI64Const(0)
	c.emitLocalGet(acc)
	c.code.WriteByte(0x7D) // i64.sub
	c.emitLocalSet(acc)
	c.popLabel()
	c.code.WriteByte(0x0B)

	// Allocate 16-byte arena cell { has_val: i32=1 @ 0, val: i64 @ 8 }.
	cell := c.emitArenaBumpConst(16)
	c.emitLocalGet(cell)
	c.emitI32Const(1)
	c.code.Write([]byte{0x36, 0x00, 0x00})
	c.emitLocalGet(cell)
	c.emitLocalGet(acc)
	c.code.Write([]byte{0x37, 0x00, 0x08})
	c.emitLocalGet(cell)
	c.emitLocalSet(out)

	c.popLabel()
	c.code.WriteByte(0x0B)
	c.emitLocalGet(out)
	return nil
}

// emitMoneyMulBps computes exact signed 128-bit (m * bps) / 10000 with half-away-from-zero
// rounding in pure WASM32 i64 arithmetic (zero overflow, zero host imports).
func (c *fnCompiler) emitMoneyMulBps(mExpr, bpsExpr ir.Expr) error {
	mLoc := c.allocTemp(valI64)
	bLoc := c.allocTemp(valI64)
	neg := c.allocTemp(valI32)
	um := c.allocTemp(valI64)
	ub := c.allocTemp(valI64)
	m0 := c.allocTemp(valI64)
	m1 := c.allocTemp(valI64)
	b0 := c.allocTemp(valI64)
	b1 := c.allocTemp(valI64)
	p00 := c.allocTemp(valI64)
	p01 := c.allocTemp(valI64)
	p10 := c.allocTemp(valI64)
	p11 := c.allocTemp(valI64)
	mid := c.allocTemp(valI64)
	lo := c.allocTemp(valI64)
	lo2 := c.allocTemp(valI64)
	hi := c.allocTemp(valI64)
	a2 := c.allocTemp(valI64)
	qMid := c.allocTemp(valI64)
	qLo := c.allocTemp(valI64)
	q := c.allocTemp(valI64)

	if err := c.emitExprCoerced(mExpr, ir.TyI64); err != nil {
		return err
	}
	c.emitLocalSet(mLoc)
	if err := c.emitExprCoerced(bpsExpr, ir.TyI64); err != nil {
		return err
	}
	c.emitLocalSet(bLoc)

	// neg = (m < 0) ^ (bps < 0)
	c.emitLocalGet(mLoc)
	c.emitI64Const(0)
	c.code.WriteByte(0x53) // i64.lt_s
	c.emitLocalGet(bLoc)
	c.emitI64Const(0)
	c.code.WriteByte(0x53) // i64.lt_s
	c.code.WriteByte(0x73) // i32.xor
	c.emitLocalSet(neg)

	// um = m < 0 ? 0 - m : m
	c.emitLocalGet(mLoc)
	c.emitI64Const(0)
	c.code.WriteByte(0x53)
	c.code.Write([]byte{0x04, valI64})
	c.emitI64Const(0)
	c.emitLocalGet(mLoc)
	c.code.WriteByte(0x7D)
	c.code.WriteByte(0x05)
	c.emitLocalGet(mLoc)
	c.code.WriteByte(0x0B)
	c.emitLocalSet(um)

	// ub = bps < 0 ? 0 - bps : bps
	c.emitLocalGet(bLoc)
	c.emitI64Const(0)
	c.code.WriteByte(0x53)
	c.code.Write([]byte{0x04, valI64})
	c.emitI64Const(0)
	c.emitLocalGet(bLoc)
	c.code.WriteByte(0x7D)
	c.code.WriteByte(0x05)
	c.emitLocalGet(bLoc)
	c.code.WriteByte(0x0B)
	c.emitLocalSet(ub)

	// Split into 32-bit limbs.
	const mask32 int64 = 0xFFFFFFFF
	c.emitLocalGet(um)
	c.emitI64Const(mask32)
	c.code.WriteByte(0x83)
	c.emitLocalSet(m0)
	c.emitLocalGet(um)
	c.emitI64Const(32)
	c.code.WriteByte(0x88)
	c.emitLocalSet(m1)

	c.emitLocalGet(ub)
	c.emitI64Const(mask32)
	c.code.WriteByte(0x83)
	c.emitLocalSet(b0)
	c.emitLocalGet(ub)
	c.emitI64Const(32)
	c.code.WriteByte(0x88)
	c.emitLocalSet(b1)

	// Partial products.
	mulInto := func(dst, x, y uint32) {
		c.emitLocalGet(x)
		c.emitLocalGet(y)
		c.code.WriteByte(0x7E)
		c.emitLocalSet(dst)
	}
	mulInto(p00, m0, b0)
	mulInto(p01, m0, b1)
	mulInto(p10, m1, b0)
	mulInto(p11, m1, b1)

	// mid = (p00 >> 32) + (p01 & mask32) + (p10 & mask32)
	c.emitLocalGet(p00)
	c.emitI64Const(32)
	c.code.WriteByte(0x88)
	c.emitLocalGet(p01)
	c.emitI64Const(mask32)
	c.code.WriteByte(0x83)
	c.code.WriteByte(0x7C)
	c.emitLocalGet(p10)
	c.emitI64Const(mask32)
	c.code.WriteByte(0x83)
	c.code.WriteByte(0x7C)
	c.emitLocalSet(mid)

	// lo = (p00 & mask32) | (mid << 32)
	c.emitLocalGet(p00)
	c.emitI64Const(mask32)
	c.code.WriteByte(0x83)
	c.emitLocalGet(mid)
	c.emitI64Const(32)
	c.code.WriteByte(0x86)
	c.code.WriteByte(0x84)
	c.emitLocalSet(lo)

	// hi = p11 + (p01 >> 32) + (p10 >> 32) + (mid >> 32)
	c.emitLocalGet(p11)
	c.emitLocalGet(p01)
	c.emitI64Const(32)
	c.code.WriteByte(0x88)
	c.code.WriteByte(0x7C)
	c.emitLocalGet(p10)
	c.emitI64Const(32)
	c.code.WriteByte(0x88)
	c.code.WriteByte(0x7C)
	c.emitLocalGet(mid)
	c.emitI64Const(32)
	c.code.WriteByte(0x88)
	c.code.WriteByte(0x7C)
	c.emitLocalSet(hi)

	// Half-away-from-zero rounding: (hi, lo) += 5000.
	c.emitLocalGet(lo)
	c.emitI64Const(5000)
	c.code.WriteByte(0x7C)
	c.emitLocalTee(lo2)
	c.emitLocalGet(lo)
	c.code.WriteByte(0x54) // i64.lt_u (carry)
	c.code.WriteByte(0xAD) // i64.extend_i32_u
	c.emitLocalGet(hi)
	c.code.WriteByte(0x7C)
	c.emitLocalSet(hi)
	c.emitLocalGet(lo2)
	c.emitLocalSet(lo)

	// Divide 128-bit (hi, lo) by 10000 keeping low 64 bits of quotient (exact for all non-overflowing results).
	c.emitLocalGet(hi)
	c.emitI64Const(10000)
	c.code.WriteByte(0x82) // i64.rem_u
	c.emitI64Const(32)
	c.code.WriteByte(0x86) // << 32
	c.emitLocalGet(lo)
	c.emitI64Const(32)
	c.code.WriteByte(0x88) // lo >> 32
	c.code.WriteByte(0x84) // |
	c.emitLocalTee(a2)
	c.emitI64Const(10000)
	c.code.WriteByte(0x80) // i64.div_u
	c.emitLocalSet(qMid)

	c.emitLocalGet(a2)
	c.emitI64Const(10000)
	c.code.WriteByte(0x82) // r2 = a2 % 10000
	c.emitI64Const(32)
	c.code.WriteByte(0x86)
	c.emitLocalGet(lo)
	c.emitI64Const(mask32)
	c.code.WriteByte(0x83)
	c.code.WriteByte(0x84)
	c.emitI64Const(10000)
	c.code.WriteByte(0x80) // qLo = a1 / 10000
	c.emitLocalSet(qLo)

	c.emitLocalGet(qMid)
	c.emitI64Const(32)
	c.code.WriteByte(0x86)
	c.emitLocalGet(qLo)
	c.code.WriteByte(0x84)
	c.emitLocalSet(q)

	// Apply sign.
	c.emitLocalGet(neg)
	c.code.Write([]byte{0x04, valI64})
	c.emitI64Const(0)
	c.emitLocalGet(q)
	c.code.WriteByte(0x7D)
	c.code.WriteByte(0x05)
	c.emitLocalGet(q)
	c.code.WriteByte(0x0B)
	return nil
}
