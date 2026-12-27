package gopkg

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

const maxNosplitFrameBytes = 256

type extractedKernel struct {
	cSymbol     string
	blob        []byte // .text (+ 16B-aligned in-symbol .rodata if referenced)
	textBytes   int
	rodataBytes int
	disasmLines []string
	fact        ir.FtlcFact
	usesYMM     bool
	hasVZeroUp  bool
}

func canLowerStmtListToC23(stmts []ir.Stmt, ctx *emitContext) bool {
	return canLowerStmtListToC23Visited(stmts, ctx, make(map[string]bool))
}

func canLowerStmtListToC23Visited(stmts []ir.Stmt, ctx *emitContext, visiting map[string]bool) bool {
	for _, st := range stmts {
		switch s := st.(type) {
		case *ir.LocalSet:
			if !canLowerExprToC23Visited(s.Val, ctx, visiting) || s.Val.Type().Kind == ir.TypeVec4i || s.Val.Type().Kind == ir.TypeOptional {
				return false
			}
		case *ir.FieldSet:
			if !canLowerExprToC23Visited(s.Base, ctx, visiting) || !canLowerExprToC23Visited(s.Val, ctx, visiting) {
				return false
			}
		case *ir.IndexSet:
			if !canLowerExprToC23Visited(s.Base, ctx, visiting) || !canLowerExprToC23Visited(s.Index, ctx, visiting) || !canLowerExprToC23Visited(s.Val, ctx, visiting) {
				return false
			}
		case *ir.SimdStore:
			return false
		case *ir.MemStore:
			if !canLowerExprToC23Visited(s.Addr, ctx, visiting) || !canLowerExprToC23Visited(s.Val, ctx, visiting) {
				return false
			}
		case *ir.MemCopy:
			if !canLowerExprToC23Visited(s.Dst, ctx, visiting) || !canLowerExprToC23Visited(s.Src, ctx, visiting) || !canLowerExprToC23Visited(s.Len, ctx, visiting) {
				return false
			}
		case *ir.MemZero:
			if !canLowerExprToC23Visited(s.Dst, ctx, visiting) || !canLowerExprToC23Visited(s.Len, ctx, visiting) {
				return false
			}
		case *ir.If:
			if !canLowerExprToC23Visited(s.Cond, ctx, visiting) || !canLowerStmtListToC23Visited(s.Then, ctx, visiting) || !canLowerStmtListToC23Visited(s.Else, ctx, visiting) {
				return false
			}
		case *ir.While:
			if !canLowerExprToC23Visited(s.Cond, ctx, visiting) || !canLowerStmtListToC23Visited(s.Body, ctx, visiting) {
				return false
			}
		case *ir.ForRange:
			// Parallel loops need the Go scheduler, even on amd64.
			if s.Parallel || !canLowerExprToC23Visited(s.Start, ctx, visiting) || !canLowerExprToC23Visited(s.End, ctx, visiting) || !canLowerStmtListToC23Visited(s.Body, ctx, visiting) {
				return false
			}
		case *ir.Switch:
			if !canLowerExprToC23Visited(s.Scrutinee, ctx, visiting) || !canLowerStmtListToC23Visited(s.Default, ctx, visiting) {
				return false
			}
			for _, c := range s.Cases {
				if !canLowerStmtListToC23Visited(c.Body, ctx, visiting) {
					return false
				}
			}
		case *ir.Break, *ir.Continue:
		case *ir.Return:
			if s.Val != nil && !canLowerExprToC23Visited(s.Val, ctx, visiting) {
				return false
			}
		case *ir.Eval:
			if !canLowerExprToC23Visited(s.Expr, ctx, visiting) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func canLowerExprToC23(e ir.Expr, ctx *emitContext) bool {
	return canLowerExprToC23Visited(e, ctx, make(map[string]bool))
}

func canLowerExprToC23Visited(e ir.Expr, ctx *emitContext, visiting map[string]bool) bool {
	if e == nil {
		return true
	}
	switch ex := e.(type) {
	case *ir.ConstInt, *ir.ConstFloat, *ir.ConstBool, *ir.LocalGet:
		return true
	case *ir.Unary:
		return canLowerExprToC23Visited(ex.Operand, ctx, visiting)
	case *ir.Binary:
		if ex.Ty.Kind == ir.TypeVec4f || ex.Ty.Kind == ir.TypeVec4i || ex.Left.Type().Kind == ir.TypeVec4f || ex.Left.Type().Kind == ir.TypeVec4i {
			return false
		}
		return canLowerExprToC23Visited(ex.Left, ctx, visiting) && canLowerExprToC23Visited(ex.Right, ctx, visiting)
	case *ir.Cast:
		return canLowerExprToC23Visited(ex.Src, ctx, visiting)
	case *ir.FieldGet:
		if ex.Base.Type().Kind == ir.TypeVec4i || ex.Base.Type().Kind == ir.TypeOptional {
			return false
		}
		return canLowerExprToC23Visited(ex.Base, ctx, visiting)
	case *ir.IndexGet:
		return canLowerExprToC23Visited(ex.Base, ctx, visiting) && canLowerExprToC23Visited(ex.Index, ctx, visiting)
	case *ir.TupleLit, *ir.TupleGet, *ir.CapAcquire, *ir.CapInvoke, *ir.CapDelegate:
		return false
	case *ir.StructLit:
		if ex.Ty.Kind == ir.TypeVec4f {
			for _, f := range ex.Fields {
				if !canLowerExprToC23Visited(f.Val, ctx, visiting) {
					return false
				}
			}
			return true
		}
		sp := ctx.structMap[ex.StructName]
		if sp == nil || !sp.naturalGoLayout {
			return false
		}
		for _, f := range ex.Fields {
			if !canLowerExprToC23Visited(f.Val, ctx, visiting) {
				return false
			}
		}
		return true
	case *ir.MakeEnum:
		if ed, ok := ctx.enums[ex.EnumName]; ok && !ed.HasPayload && len(ex.Payload) == 0 {
			return true
		}
		return false
	case *ir.TagOf:
		return canLowerExprToC23Visited(ex.Val, ctx, visiting)
	case *ir.MemLoad:
		return canLowerExprToC23Visited(ex.Addr, ctx, visiting)
	case *ir.MemEq:
		return canLowerExprToC23Visited(ex.A, ctx, visiting) && canLowerExprToC23Visited(ex.B, ctx, visiting) && canLowerExprToC23Visited(ex.Len, ctx, visiting)
	case *ir.SliceLen:
		return canLowerExprToC23Visited(ex.Slice, ctx, visiting)
	case *ir.SlicePtr:
		return canLowerExprToC23Visited(ex.Slice, ctx, visiting)
	case *ir.SliceSub:
		// The leaf ABI splits a slice into two independent expressions.
		// A computed bound with effects must be evaluated just once.
		_, local := ex.Slice.(*ir.LocalGet)
		return local && ex.Slice.Type().Kind == ir.TypeSlice && repeatableBound(ex.Start) &&
			(ex.UsesBaseLength() || repeatableBound(ex.End))
	case *ir.SimdOp:
		switch ex.Op {
		case "dot", "dot_f32", "dot32_tree_f32", "abs_f32", "sqrt_f32", "min_f32", "max_f32", "splat":
		default:
			return false
		}
		if ex.Ty.Kind == ir.TypeVec4i || ex.Ty.IsVector() || ex.Ty.IsMask() {
			return false
		}
		for _, a := range ex.Args {
			if a.Type().Kind == ir.TypeVec4i || a.Type().IsVector() || a.Type().IsMask() || !canLowerExprToC23Visited(a, ctx, visiting) {
				return false
			}
		}
		return true
	case *ir.MathUnary:
		return canLowerExprToC23Visited(ex.Arg, ctx, visiting)
	case *ir.MathBinary:
		return canLowerExprToC23Visited(ex.A, ctx, visiting) && canLowerExprToC23Visited(ex.B, ctx, visiting)
	case *ir.ConstInt128, *ir.MulHigh:
		return false
	case *ir.Call:
		if isBuiltinC23Intrinsic(ex.FuncName) {
			for _, a := range ex.Args {
				if !canLowerExprToC23Visited(a, ctx, visiting) {
					return false
				}
			}
			return true
		}
		if ex.IsExtern {
			return false
		}
		callee := ctx.mod.FuncByName(ex.FuncName)
		if callee == nil || !callee.IsPure() {
			return false
		}
		if visiting[callee.Name] {
			return false
		}
		for _, a := range ex.Args {
			if !canLowerExprToC23Visited(a, ctx, visiting) {
				return false
			}
		}
		visiting[callee.Name] = true
		ok := canLowerStmtListToC23Visited(callee.Body, ctx, visiting)
		delete(visiting, callee.Name)
		return ok
	default:
		return false
	}
}

func repeatableBound(e ir.Expr) bool {
	switch x := e.(type) {
	case *ir.LocalGet, *ir.ConstInt:
		return true
	case *ir.SliceLen:
		_, local := x.Slice.(*ir.LocalGet)
		return local && x.Slice.Type().Kind == ir.TypeSlice
	case *ir.Cast:
		return repeatableBound(x.Src)
	}
	return false
}

func isBuiltinC23Intrinsic(name string) bool {
	switch normalizeIntrinsicName(name) {
	case "u16le", "u32le", "u64le", "i16le", "i32le", "i64le",
		"u16be", "u32be", "u64be", "i16be", "i32be", "i64be",
		"put_u16le", "put_u32le", "put_u64le", "put_u16be", "put_u32be", "put_u64be",
		"abs_f32", "sqrt_f32", "min_f32", "max_f32", "abs_f64", "sqrt_f64", "min_f64", "max_f64",
		"dot_f32", "dot32_tree_f32":
		return true
	default:
		return false
	}
}

func normalizeIntrinsicName(name string) string {
	name = strings.TrimSpace(name)
	for _, pfx := range []string{"std::wire::", "wire::", "std::simd::", "simd::", "std::math::", "math::"} {
		if strings.HasPrefix(name, pfx) {
			return strings.TrimPrefix(name, pfx)
		}
	}
	return name
}

// ── C23 Code Emission for `ftlc -std=gnu23 -g -O3` ────────────────────────────

func renderC23Module(ctx *emitContext) string {
	var b strings.Builder
	b.WriteString("// Code generated by Kuda `--target=gopkg` for `ftlc -std=gnu23 -O3`; DO NOT EDIT.\n")
	b.WriteString("#include <stdint.h>\n#include <stddef.h>\n#include <stdbool.h>\n\n")
	b.WriteString("typedef float kd_v8f __attribute__((vector_size(32), aligned(4)));\n")
	b.WriteString("typedef struct { float x, y, z, w; } kd_vec4f_t;\n")
	b.WriteString("typedef struct { const void *ptr; size_t len; } kd_slice_t;\n\n")
	b.WriteString(`static inline size_t __kd_view_offset(size_t n, uint64_t i) {
    return i < n ? (size_t)i : n;
}
static inline size_t __kd_view_length(size_t n, uint64_t start, uint64_t end) {
    size_t hi = __kd_view_offset(n, end);
    return start < hi ? hi - (size_t)start : 0;
}
`)

	// Freestanding unaligned endian load/store & AVX2 32-lane tree-reduced dot-product helpers:
	b.WriteString(`static inline uint16_t __kd_rd_u16le(const uint8_t *p) { uint16_t v; __builtin_memcpy(&v, p, 2); return v; }
static inline uint32_t __kd_rd_u32le(const uint8_t *p) { uint32_t v; __builtin_memcpy(&v, p, 4); return v; }
static inline uint64_t __kd_rd_u64le(const uint8_t *p) { uint64_t v; __builtin_memcpy(&v, p, 8); return v; }
static inline uint16_t __kd_rd_u16be(const uint8_t *p) { return __builtin_bswap16(__kd_rd_u16le(p)); }
static inline uint32_t __kd_rd_u32be(const uint8_t *p) { return __builtin_bswap32(__kd_rd_u32le(p)); }
static inline uint64_t __kd_rd_u64be(const uint8_t *p) { return __builtin_bswap64(__kd_rd_u64le(p)); }
static inline void __kd_wr_u16le(uint8_t *p, uint16_t v) { __builtin_memcpy(p, &v, 2); }
static inline void __kd_wr_u32le(uint8_t *p, uint32_t v) { __builtin_memcpy(p, &v, 4); }
static inline void __kd_wr_u64le(uint8_t *p, uint64_t v) { __builtin_memcpy(p, &v, 8); }
static inline void __kd_wr_u16be(uint8_t *p, uint16_t v) { uint16_t x = __builtin_bswap16(v); __builtin_memcpy(p, &x, 2); }
static inline void __kd_wr_u32be(uint8_t *p, uint32_t v) { uint32_t x = __builtin_bswap32(v); __builtin_memcpy(p, &x, 4); }
static inline void __kd_wr_u64be(uint8_t *p, uint64_t v) { uint64_t x = __builtin_bswap64(v); __builtin_memcpy(p, &x, 8); }

static inline bool __kd_memeq(const uint8_t *a, const uint8_t *b, size_t n) {
    for (size_t i = 0; i < n; i++) {
        if (a[i] != b[i]) return false;
    }
    return true;
}

static inline float __kd_abs_f32(float x) {
    uint32_t u; __builtin_memcpy(&u, &x, 4); u &= 0x7fffffffu; __builtin_memcpy(&x, &u, 4); return x;
}
static inline double __kd_abs_f64(double x) {
    uint64_t u; __builtin_memcpy(&u, &x, 8); u &= 0x7fffffffffffffffULL; __builtin_memcpy(&x, &u, 8); return x;
}
static inline uint64_t __kd_f64_bits(double v) { uint64_t u; __builtin_memcpy(&u,&v,8); return u; }
static inline double __kd_f64_from_bits(uint64_t u) { double v; __builtin_memcpy(&v,&u,8); return v; }
static inline uint32_t __kd_f32_bits(float x) { uint32_t u; __builtin_memcpy(&u, &x, 4); return u; }
static inline float __kd_f32_from_bits(uint32_t u) { float x; __builtin_memcpy(&x, &u, 4); return x; }

static inline float __kd_dot32_tree_f32(const float * restrict a, size_t alen, const float * restrict b, size_t blen) {
    size_t n = alen < blen ? alen : blen;
    kd_v8f acc0 = {0}, acc1 = {0}, acc2 = {0}, acc3 = {0};
    size_t i = 0;
    size_t n32 = n & ~(size_t)31;
    for (; i < n32; i += 32) {
        acc0 += *(const kd_v8f *)(a + i)      * *(const kd_v8f *)(b + i);
        acc1 += *(const kd_v8f *)(a + i + 8)  * *(const kd_v8f *)(b + i + 8);
        acc2 += *(const kd_v8f *)(a + i + 16) * *(const kd_v8f *)(b + i + 16);
        acc3 += *(const kd_v8f *)(a + i + 24) * *(const kd_v8f *)(b + i + 24);
    }
    kd_v8f acc = (acc0 + acc1) + (acc2 + acc3);
    float sum = ((acc[0] + acc[1]) + (acc[2] + acc[3]))
              + ((acc[4] + acc[5]) + (acc[6] + acc[7]));
    for (; i < n; i++) {
        sum += a[i] * b[i];
    }
    return sum;
}

`)

	// Emit natural-layout structs with compile-time _Static_assert proofs:
	for _, sp := range ctx.structs {
		if !sp.naturalGoLayout {
			continue
		}
		b.WriteString("typedef struct {\n")
		var cur uint32
		padIdx := 0
		for _, f := range sp.def.Fields {
			if f.Offset > cur {
				fmt.Fprintf(&b, "    uint8_t __pad%d[%d];\n", padIdx, f.Offset-cur)
				padIdx++
				cur = f.Offset
			}
			fmt.Fprintf(&b, "    %s;\n", cStructFieldDecl(f.Type, "f_"+sanitizeCIdent(f.Name), ctx))
			cur += f.Size
		}
		if sp.def.Size > cur {
			fmt.Fprintf(&b, "    uint8_t __pad%d[%d];\n", padIdx, sp.def.Size-cur)
		}
		fmt.Fprintf(&b, "} %s;\n", sp.cName)
		fmt.Fprintf(&b, "_Static_assert(sizeof(%s) == %d, \"%s size\");\n", sp.cName, sp.def.Size, sp.goName)
		for _, f := range sp.def.Fields {
			cFld := "f_" + sanitizeCIdent(f.Name)
			fmt.Fprintf(&b, "_Static_assert(offsetof(%s, %s) == %d, \"%s.%s offset\");\n",
				sp.cName, cFld, f.Offset, sp.goName, f.Name)
		}
		b.WriteString("\n")
	}

	// Collect intra-module pure helpers including any exported functions invoked internally
	// so ftlc inlines `kd_hlp_<name>` and keeps callers as 0-call leaf Plan 9 .s kernels.
	calledFuncs := collectCalledC23Funcs(ctx)
	emittedHelpers := make(map[string]bool)

	// Forward declarations for private (and internally-called exported) pure helpers:
	for _, fp := range ctx.funcs {
		if (fp.isExported && !calledFuncs[fp.fn.Name]) || !fp.fn.IsPure() || !canLowerStmtListToC23(fp.fn.Body, ctx) {
			continue
		}
		emittedHelpers[fp.fn.Name] = true
		fmt.Fprintf(&b, "static inline %s;\n", cHelperSignature(fp.fn, ctx))
	}
	b.WriteString("\n")

	for _, fp := range ctx.funcs {
		if !emittedHelpers[fp.fn.Name] {
			continue
		}
		renderCHelperFunc(&b, fp.fn, ctx)
	}

	// Emit ABI-eligible exported root kernels:
	for _, fp := range ctx.asmEligibleFuncs() {
		renderCExportedKernel(&b, fp, ctx)
	}

	// Emit main() referencing every exported kernel with runtime argv/argc inputs so FTLC's
	// whole-program optimizer emits generic unspecialized machine code for every symbol:
	b.WriteString("int main(int argc, char **argv) {\n")
	b.WriteString("    if (argc > 100000) {\n")
	b.WriteString("        volatile int sink = 0;\n")
	for idx, fp := range ctx.asmEligibleFuncs() {
		if fp.passViaFrame {
			frameType := fp.cSymbol + "_frame_t"
			fmt.Fprintf(&b, "        %s fr_%d = {0};\n", frameType, idx)
			for sIdx, sl := range fp.abiSlots {
				if strings.Contains(sl.cType, "*") {
					baseType := strings.TrimSpace(strings.TrimSuffix(sl.cType, "restrict"))
					fmt.Fprintf(&b, "        fr_%d.%s = (%s)argv[%d];\n", idx, sl.cFieldName, baseType, sIdx%2)
				} else if sl.isFloatReg || sl.goType == "float32" {
					fmt.Fprintf(&b, "        fr_%d.%s = (float)argc;\n", idx, sl.cFieldName)
				} else {
					fmt.Fprintf(&b, "        fr_%d.%s = (%s)argc;\n", idx, sl.cFieldName, sl.cType)
				}
			}
			if fp.abiRetSize == 0 {
				fmt.Fprintf(&b, "        %s(&fr_%d);\n", fp.cSymbol, idx)
			} else {
				fmt.Fprintf(&b, "        sink += (int)%s(&fr_%d);\n", fp.cSymbol, idx)
			}
		} else {
			var args []string
			for sIdx, sl := range fp.abiSlots {
				if strings.Contains(sl.cType, "*") {
					baseType := strings.TrimSpace(strings.TrimSuffix(sl.cType, "restrict"))
					args = append(args, fmt.Sprintf("(%s)argv[%d]", baseType, sIdx%2))
				} else {
					args = append(args, fmt.Sprintf("(%s)argc", sl.cType))
				}
			}
			callStr := fmt.Sprintf("%s(%s)", fp.cSymbol, strings.Join(args, ", "))
			if fp.abiRetSize == 0 {
				fmt.Fprintf(&b, "        %s;\n", callStr)
			} else {
				fmt.Fprintf(&b, "        sink += (int)%s;\n", callStr)
			}
		}
	}
	b.WriteString("        return sink;\n")
	b.WriteString("    }\n    return 0;\n}\n")
	return b.String()
}

func cStructFieldDecl(t ir.Type, name string, ctx *emitContext) string {
	if t.Kind == ir.TypeArray && t.Elem != nil {
		elemDecl := cScalarTypeName(*t.Elem, ctx)
		return fmt.Sprintf("%s %s[%d]", elemDecl, name, t.ArrayLen)
	}
	return fmt.Sprintf("%s %s", cScalarTypeName(t, ctx), name)
}

func cScalarTypeName(t ir.Type, ctx *emitContext) string {
	if t.Kind == ir.TypeStruct {
		if sp, ok := ctx.structMap[t.Name]; ok {
			return sp.cName
		}
	}
	if t.Kind == ir.TypeVec4f {
		return "kd_vec4f_t"
	}
	switch t.EffectiveKind() {
	case ir.TypeBool:
		return "bool"
	case ir.TypeU8:
		return "uint8_t"
	case ir.TypeI8:
		return "int8_t"
	case ir.TypeU16:
		return "uint16_t"
	case ir.TypeI16:
		return "int16_t"
	case ir.TypeU32:
		return "uint32_t"
	case ir.TypeI32:
		return "int32_t"
	case ir.TypeU64:
		return "uint64_t"
	case ir.TypeI64:
		return "int64_t"
	case ir.TypeUsize:
		return "size_t"
	case ir.TypeIsize:
		return "ptrdiff_t"
	case ir.TypeF32:
		return "float"
	case ir.TypeF64:
		return "double"
	default:
		return "uintptr_t"
	}
}

type cFuncScope struct {
	ctx       *emitContext
	fn        *ir.Func
	sliceVars map[int][2]string // localID -> [ptrExpr, lenExpr]
	localVars map[int]string    // localID -> cVarName
}

func (sc *cFuncScope) slicePtrLen(e ir.Expr) (ptrExpr, lenExpr string, ok bool) {
	switch ex := e.(type) {
	case *ir.LocalGet:
		if pair, found := sc.sliceVars[ex.LocalID]; found {
			return pair[0], pair[1], true
		}
	case *ir.SliceSub:
		p, n, pok := sc.slicePtrLen(ex.Slice)
		if !pok {
			return "", "", false
		}
		st := renderCExpr(ex.Start, sc)
		en := n
		if !ex.UsesBaseLength() {
			en = renderCExpr(ex.End, sc)
		}
		return fmt.Sprintf("(%s ? %s + __kd_view_offset(%s, %s) : %s)", n, p, n, st, p),
			fmt.Sprintf("__kd_view_length(%s, %s, %s)", n, st, en), true
	}
	return "", "", false
}

func cHelperSignature(fn *ir.Func, ctx *emitContext) string {
	retC := "void"
	if fn.Ret.Kind != ir.TypeVoid {
		retC = cScalarTypeName(fn.Ret, ctx)
	}
	var params []string
	for _, p := range fn.Params {
		cName := "l_" + sanitizeCIdent(p.Name)
		switch p.Type.Kind {
		case ir.TypeSlice:
			elemC := cScalarTypeName(*p.Type.Elem, ctx)
			qual := "const " + elemC + " *"
			if p.Type.Mutable {
				qual = elemC + " *"
			}
			params = append(params, qual+" "+cName+"_ptr", "size_t "+cName+"_len")
		case ir.TypePtr, ir.TypeRef:
			elemC := cScalarTypeName(*p.Type.Elem, ctx)
			qual := "const " + elemC + " *"
			if p.Type.Mutable {
				qual = elemC + " *"
			}
			params = append(params, qual+" "+cName)
		default:
			params = append(params, cScalarTypeName(p.Type, ctx)+" "+cName)
		}
	}
	if len(params) == 0 {
		params = []string{"void"}
	}
	return fmt.Sprintf("%s kd_hlp_%s(%s)", retC, sanitizeCIdent(fn.Name), strings.Join(params, ", "))
}

func renderCHelperFunc(b *strings.Builder, fn *ir.Func, ctx *emitContext) {
	sc := &cFuncScope{
		ctx:       ctx,
		fn:        fn,
		sliceVars: make(map[int][2]string),
		localVars: make(map[int]string),
	}
	for _, p := range fn.Params {
		cName := "l_" + sanitizeCIdent(p.Name)
		if p.Type.Kind == ir.TypeSlice {
			sc.sliceVars[p.ID] = [2]string{cName + "_ptr", cName + "_len"}
		} else {
			sc.localVars[p.ID] = cName
		}
	}
	fmt.Fprintf(b, "static inline %s {\n", cHelperSignature(fn, ctx))
	declareCLocals(b, fn, sc)
	renderCStmts(b, fn.Body, sc, 1)
	b.WriteString("}\n\n")
}

func renderCExportedKernel(b *strings.Builder, fp *funcPlan, ctx *emitContext) {
	sc := &cFuncScope{
		ctx:       ctx,
		fn:        fp.fn,
		sliceVars: make(map[int][2]string),
		localVars: make(map[int]string),
	}

	if fp.passViaFrame {
		frameType := fp.cSymbol + "_frame_t"
		b.WriteString("typedef struct {\n")
		cur := 0
		padIdx := 0
		for _, sl := range fp.abiSlots {
			if sl.offset > cur {
				fmt.Fprintf(b, "    uint8_t __pad%d[%d];\n", padIdx, sl.offset-cur)
				padIdx++
				cur = sl.offset
			}
			// Inside a struct typedef, drop `restrict` qualifier on member declaration and unpack into `restrict` local below:
			fieldType := strings.TrimSpace(strings.TrimSuffix(sl.cType, "restrict"))
			fmt.Fprintf(b, "    %s %s;\n", fieldType, sl.cFieldName)
			cur += sl.size
		}
		fmt.Fprintf(b, "} %s;\n", frameType)
		for _, sl := range fp.abiSlots {
			fmt.Fprintf(b, "_Static_assert(offsetof(%s, %s) == %d, \"%s.%s ABI0 offset\");\n",
				frameType, sl.cFieldName, sl.offset, frameType, sl.cFieldName)
		}
		fmt.Fprintf(b, "__attribute__((noinline))\n%s %s(const %s * restrict __fr) {\n",
			fp.abiRetCType, fp.cSymbol, frameType)
		for _, sl := range fp.abiSlots {
			fmt.Fprintf(b, "    %s %s = __fr->%s;\n", sl.cType, sl.cFieldName, sl.cFieldName)
		}
	} else {
		var cParams []string
		for _, sl := range fp.abiSlots {
			cParams = append(cParams, sl.cType+" "+sl.cFieldName)
		}
		if len(cParams) == 0 {
			cParams = []string{"void"}
		}
		fmt.Fprintf(b, "__attribute__((noinline))\n%s %s(%s) {\n",
			fp.abiRetCType, fp.cSymbol, strings.Join(cParams, ", "))
	}

	// Bind MIR parameter IDs to unpacked C variables:
	for idx, p := range fp.fn.Params {
		switch p.Type.Kind {
		case ir.TypeSlice, ir.TypeStr:
			var ptrV, lenV string
			for _, sl := range fp.abiSlots {
				if sl.fromParam == idx && sl.slicePart == "ptr" {
					ptrV = sl.cFieldName
				} else if sl.fromParam == idx && sl.slicePart == "len" {
					lenV = sl.cFieldName
				}
			}
			sc.sliceVars[p.ID] = [2]string{ptrV, lenV}
		case ir.TypeVec4f:
			cVar := "v_" + sanitizeCIdent(p.Name)
			var vx, vy, vz, vw string
			for _, sl := range fp.abiSlots {
				if sl.fromParam == idx {
					switch sl.slicePart {
					case "vec4_x":
						vx = sl.cFieldName
					case "vec4_y":
						vy = sl.cFieldName
					case "vec4_z":
						vz = sl.cFieldName
					case "vec4_w":
						vw = sl.cFieldName
					}
				}
			}
			fmt.Fprintf(b, "    kd_vec4f_t %s = { %s, %s, %s, %s };\n", cVar, vx, vy, vz, vw)
			sc.localVars[p.ID] = cVar
		default:
			for _, sl := range fp.abiSlots {
				if sl.fromParam == idx {
					sc.localVars[p.ID] = sl.cFieldName
					break
				}
			}
		}
	}

	declareCLocals(b, fp.fn, sc)
	renderCStmts(b, fp.fn.Body, sc, 1)
	b.WriteString("}\n\n")
}

func declareCLocals(b *strings.Builder, fn *ir.Func, sc *cFuncScope) {
	for _, loc := range fn.Locals {
		cName := fmt.Sprintf("loc_%d_%s", loc.ID, sanitizeCIdent(loc.Name))
		if loc.Type.Kind == ir.TypeSlice && loc.Type.Elem != nil {
			elemC := cScalarTypeName(*loc.Type.Elem, sc.ctx)
			qual := "const " + elemC + " *"
			if loc.Type.Mutable {
				qual = elemC + " *"
			}
			fmt.Fprintf(b, "    %s %s_ptr = 0; size_t %s_len = 0;\n", qual, cName, cName)
			sc.sliceVars[loc.ID] = [2]string{cName + "_ptr", cName + "_len"}
		} else {
			sc.localVars[loc.ID] = cName
			fmt.Fprintf(b, "    %s %s = {0};\n", cScalarTypeName(loc.Type, sc.ctx), cName)
		}
	}
}

func renderCStmts(b *strings.Builder, stmts []ir.Stmt, sc *cFuncScope, indent int) {
	pad := strings.Repeat("    ", indent)
	for _, st := range stmts {
		switch s := st.(type) {
		case *ir.LocalSet:
			if pair, isSl := sc.sliceVars[s.LocalID]; isSl {
				pExpr, lExpr, ok := sc.slicePtrLen(s.Val)
				if ok {
					fmt.Fprintf(b, "%s%s = %s; %s = %s;\n", pad, pair[0], pExpr, pair[1], lExpr)
				}
			} else {
				fmt.Fprintf(b, "%s%s = %s;\n", pad, sc.localVars[s.LocalID], renderCExpr(s.Val, sc))
			}

		case *ir.FieldSet:
			fld := resolveCFieldAccess(s.Base, s.Field, sc)
			fmt.Fprintf(b, "%s%s = %s;\n", pad, fld, renderCExpr(s.Val, sc))

		case *ir.IndexSet:
			if pExpr, _, ok := sc.slicePtrLen(s.Base); ok {
				fmt.Fprintf(b, "%s%s[%s] = %s;\n", pad, pExpr, renderCExpr(s.Index, sc), renderCExpr(s.Val, sc))
			} else {
				fmt.Fprintf(b, "%s%s[%s] = %s;\n", pad, renderCExpr(s.Base, sc), renderCExpr(s.Index, sc), renderCExpr(s.Val, sc))
			}

		case *ir.MemStore:
			addr := renderCBytePtr(s.Addr, s.Offset, false, sc)
			val := renderCExpr(s.Val, sc)
			fmt.Fprintf(b, "%s%s;\n", pad, renderCMemStore(s.Kind, addr, val))

		case *ir.MemCopy:
			dst := renderCBytePtr(s.Dst, 0, false, sc)
			src := renderCBytePtr(s.Src, 0, true, sc)
			fmt.Fprintf(b, "%s__builtin_memcpy(%s, %s, (size_t)(%s));\n", pad, dst, src, renderCExpr(s.Len, sc))

		case *ir.MemZero:
			dst := renderCBytePtr(s.Dst, 0, false, sc)
			fmt.Fprintf(b, "%s__builtin_memset(%s, 0, (size_t)(%s));\n", pad, dst, renderCExpr(s.Len, sc))

		case *ir.If:
			fmt.Fprintf(b, "%sif (%s) {\n", pad, renderCExpr(s.Cond, sc))
			renderCStmts(b, s.Then, sc, indent+1)
			if len(s.Else) > 0 {
				fmt.Fprintf(b, "%s} else {\n", pad)
				renderCStmts(b, s.Else, sc, indent+1)
			}
			fmt.Fprintf(b, "%s}\n", pad)

		case *ir.While:
			fmt.Fprintf(b, "%swhile (%s) {\n", pad, renderCExpr(s.Cond, sc))
			renderCStmts(b, s.Body, sc, indent+1)
			fmt.Fprintf(b, "%s}\n", pad)

		case *ir.ForRange:
			iv := sc.localVars[s.ItemID]
			cmp := "<"
			if s.Inclusive {
				cmp = "<="
			}
			// Canonical C23 counted loop (`size_t` / integer step 1) recognized by ftlc's AVX2 vectorizer!
			fmt.Fprintf(b, "%sfor (%s = %s; %s %s %s; %s++) {\n",
				pad, iv, renderCExpr(s.Start, sc), iv, cmp, renderCExpr(s.End, sc), iv)
			renderCStmts(b, s.Body, sc, indent+1)
			fmt.Fprintf(b, "%s}\n", pad)

		case *ir.Switch:
			// Emit if/else-if instead of C switch so ftlc never emits non-PIC absolute jump tables inside .text.
			swType := cScalarTypeName(s.Scrutinee.Type(), sc.ctx)
			fmt.Fprintf(b, "%s{\n%s    %s __kd_sw = %s;\n", pad, pad, swType, renderCExpr(s.Scrutinee, sc))
			for ci, cs := range s.Cases {
				var conds []string
				for _, tv := range cs.TagValues {
					conds = append(conds, fmt.Sprintf("__kd_sw == %d", tv))
				}
				kw := "if"
				if ci > 0 {
					kw = "else if"
				}
				fmt.Fprintf(b, "%s    %s (%s) {\n", pad, kw, strings.Join(conds, " || "))
				renderCStmts(b, cs.Body, sc, indent+2)
				fmt.Fprintf(b, "%s    }\n", pad)
			}
			if len(s.Default) > 0 {
				if len(s.Cases) > 0 {
					fmt.Fprintf(b, "%s    else {\n", pad)
					renderCStmts(b, s.Default, sc, indent+2)
					fmt.Fprintf(b, "%s    }\n", pad)
				} else {
					renderCStmts(b, s.Default, sc, indent+1)
				}
			}
			fmt.Fprintf(b, "%s}\n", pad)

		case *ir.Break:
			fmt.Fprintf(b, "%sbreak;\n", pad)
		case *ir.Continue:
			fmt.Fprintf(b, "%scontinue;\n", pad)
		case *ir.Return:
			if s.Val == nil {
				fmt.Fprintf(b, "%sreturn;\n", pad)
			} else {
				fmt.Fprintf(b, "%sreturn %s;\n", pad, renderCExpr(s.Val, sc))
			}
		case *ir.Eval:
			fmt.Fprintf(b, "%s(void)(%s);\n", pad, renderCExpr(s.Expr, sc))
		}
	}
}

func resolveCFieldAccess(base ir.Expr, field string, sc *cFuncScope) string {
	bTy := base.Type()
	isPtr := bTy.Kind == ir.TypePtr || bTy.Kind == ir.TypeRef
	var innerTy ir.Type
	if isPtr && bTy.Elem != nil {
		innerTy = *bTy.Elem
	} else {
		innerTy = bTy
	}
	cField := "f_" + sanitizeCIdent(field)
	if innerTy.Kind == ir.TypeVec4f {
		cField = strings.ToLower(field)
	}
	// `*ptr` deref on base -> `ptr->field`
	if u, ok := base.(*ir.Unary); ok && u.Op == "*" {
		return fmt.Sprintf("(%s)->%s", renderCExpr(u.Operand, sc), cField)
	}
	if isPtr {
		return fmt.Sprintf("(%s)->%s", renderCExpr(base, sc), cField)
	}
	return fmt.Sprintf("(%s).%s", renderCExpr(base, sc), cField)
}

func renderCBytePtr(addr ir.Expr, off uint32, readOnly bool, sc *cFuncScope) string {
	cast := "(uint8_t *)"
	if readOnly {
		cast = "(const uint8_t *)"
	}
	var baseStr string
	if pExpr, _, ok := sc.slicePtrLen(addr); ok {
		baseStr = fmt.Sprintf("(%s(%s))", cast, pExpr)
	} else {
		baseStr = fmt.Sprintf("(%s(%s))", cast, renderCExpr(addr, sc))
	}
	if off == 0 {
		return baseStr
	}
	return fmt.Sprintf("(%s + %du)", baseStr, off)
}

func renderCMemStore(kind ir.TypeKind, ptrExpr, valExpr string) string {
	switch kind {
	case ir.TypeU8, ir.TypeI8, ir.TypeBool:
		return fmt.Sprintf("*(%s) = (uint8_t)(%s)", ptrExpr, valExpr)
	case ir.TypeU16, ir.TypeU16LE, ir.TypeI16, ir.TypeI16LE:
		return fmt.Sprintf("__kd_wr_u16le(%s, (uint16_t)(%s))", ptrExpr, valExpr)
	case ir.TypeU32, ir.TypeU32LE, ir.TypeI32, ir.TypeI32LE:
		return fmt.Sprintf("__kd_wr_u32le(%s, (uint32_t)(%s))", ptrExpr, valExpr)
	case ir.TypeU64, ir.TypeU64LE, ir.TypeI64, ir.TypeI64LE:
		return fmt.Sprintf("__kd_wr_u64le(%s, (uint64_t)(%s))", ptrExpr, valExpr)
	case ir.TypeU16BE, ir.TypeI16BE:
		return fmt.Sprintf("__kd_wr_u16be(%s, (uint16_t)(%s))", ptrExpr, valExpr)
	case ir.TypeU32BE, ir.TypeI32BE:
		return fmt.Sprintf("__kd_wr_u32be(%s, (uint32_t)(%s))", ptrExpr, valExpr)
	case ir.TypeU64BE, ir.TypeI64BE:
		return fmt.Sprintf("__kd_wr_u64be(%s, (uint64_t)(%s))", ptrExpr, valExpr)
	case ir.TypeF32:
		return fmt.Sprintf("__kd_wr_u32le(%s, __kd_f32_bits((float)(%s)))", ptrExpr, valExpr)
	default:
		return fmt.Sprintf("__kd_wr_u64le(%s, (uint64_t)(%s))", ptrExpr, valExpr)
	}
}

func renderCExpr(e ir.Expr, sc *cFuncScope) string {
	if e == nil {
		return "0"
	}
	switch ex := e.(type) {
	case *ir.ConstInt:
		if ex.Ty.IsSigned() {
			iv := signedConstValue(ex.Ty, ex.Val)
			if iv == math.MinInt64 {
				return "(-9223372036854775807LL - 1LL)"
			}
			return fmt.Sprintf("((%s)%dLL)", cScalarTypeName(ex.Ty, sc.ctx), iv)
		}
		return fmt.Sprintf("((%s)0x%xULL)", cScalarTypeName(ex.Ty, sc.ctx), ex.Val)

	case *ir.ConstFloat:
		if ex.Ty.Kind == ir.TypeF32 {
			f32 := float32(ex.Val)
			if f32 == 0 && !math.Signbit(ex.Val) {
				return "0.0f"
			}
			return strconv.FormatFloat(float64(f32), 'e', 9, 32) + "f"
		}
		if ex.Val == 0 && !math.Signbit(ex.Val) {
			return "0.0"
		}
		return strconv.FormatFloat(ex.Val, 'g', 17, 64)

	case *ir.ConstBool:
		if ex.Val {
			return "true"
		}
		return "false"

	case *ir.LocalGet:
		if v, ok := sc.localVars[ex.LocalID]; ok {
			return v
		}
		return "0"

	case *ir.Unary:
		if ex.Op == "&mut" {
			return fmt.Sprintf("(&(%s))", renderCExpr(ex.Operand, sc))
		}
		return fmt.Sprintf("(%s(%s))", ex.Op, renderCExpr(ex.Operand, sc))

	case *ir.Binary:
		return fmt.Sprintf("(%s %s %s)", renderCExpr(ex.Left, sc), ex.Op, renderCExpr(ex.Right, sc))

	case *ir.Cast:
		return fmt.Sprintf("((%s)(%s))", cScalarTypeName(ex.DstTy, sc.ctx), renderCExpr(ex.Src, sc))

	case *ir.FieldGet:
		return resolveCFieldAccess(ex.Base, ex.Field, sc)

	case *ir.IndexGet:
		if pExpr, _, ok := sc.slicePtrLen(ex.Base); ok {
			return fmt.Sprintf("(%s[%s])", pExpr, renderCExpr(ex.Index, sc))
		}
		return fmt.Sprintf("(%s[%s])", renderCExpr(ex.Base, sc), renderCExpr(ex.Index, sc))

	case *ir.StructLit:
		if ex.Ty.Kind == ir.TypeVec4f {
			vals := map[string]string{"x": "0.0f", "y": "0.0f", "z": "0.0f", "w": "0.0f"}
			for _, f := range ex.Fields {
				vals[strings.ToLower(f.Name)] = renderCExpr(f.Val, sc)
			}
			return fmt.Sprintf("((kd_vec4f_t){ .x = %s, .y = %s, .z = %s, .w = %s })",
				vals["x"], vals["y"], vals["z"], vals["w"])
		}
		sp := sc.ctx.structMap[ex.StructName]
		var inits []string
		for _, f := range ex.Fields {
			inits = append(inits, fmt.Sprintf(".f_%s = %s", sanitizeCIdent(f.Name), renderCExpr(f.Val, sc)))
		}
		return fmt.Sprintf("((%s){ %s })", sp.cName, strings.Join(inits, ", "))

	case *ir.MakeEnum:
		return fmt.Sprintf("((%s)%dLL)", cScalarTypeName(ex.Ty, sc.ctx), ex.Tag)

	case *ir.TagOf:
		return renderCExpr(ex.Val, sc)

	case *ir.MemLoad:
		ptr := renderCBytePtr(ex.Addr, ex.Offset, true, sc)
		return renderCMemLoad(ex.Kind, ex.Ty, ptr, sc)

	case *ir.MemEq:
		pa := renderCBytePtr(ex.A, 0, true, sc)
		pb := renderCBytePtr(ex.B, 0, true, sc)
		return fmt.Sprintf("__kd_memeq(%s, %s, (size_t)(%s))", pa, pb, renderCExpr(ex.Len, sc))

	case *ir.SliceLen:
		if _, lExpr, ok := sc.slicePtrLen(ex.Slice); ok {
			return lExpr
		}
		return "0"

	case *ir.SlicePtr:
		if pExpr, _, ok := sc.slicePtrLen(ex.Slice); ok {
			return fmt.Sprintf("((uintptr_t)(%s))", pExpr)
		}
		return "0"

	case *ir.SimdOp:
		switch ex.Op {
		case "dot", "dot_f32", "dot32_tree_f32":
			if len(ex.Args) == 2 {
				pa, la, okA := sc.slicePtrLen(ex.Args[0])
				pb, lb, okB := sc.slicePtrLen(ex.Args[1])
				if okA && okB {
					return fmt.Sprintf("__kd_dot32_tree_f32(%s, %s, %s, %s)", pa, la, pb, lb)
				}
				a, b := renderCExpr(ex.Args[0], sc), renderCExpr(ex.Args[1], sc)
				return fmt.Sprintf("(((%s).x*(%s).x + (%s).y*(%s).y) + ((%s).z*(%s).z + (%s).w*(%s).w))",
					a, b, a, b, a, b, a, b)
			}
		case "abs_f32":
			return fmt.Sprintf("__kd_abs_f32(%s)", renderCExpr(ex.Args[0], sc))
		case "sqrt_f32":
			return fmt.Sprintf("__builtin_sqrtf(%s)", renderCExpr(ex.Args[0], sc))
		case "min_f32":
			a, b := renderCExpr(ex.Args[0], sc), renderCExpr(ex.Args[1], sc)
			return fmt.Sprintf("((%s) < (%s) ? (%s) : (%s))", a, b, a, b)
		case "max_f32":
			a, b := renderCExpr(ex.Args[0], sc), renderCExpr(ex.Args[1], sc)
			return fmt.Sprintf("((%s) > (%s) ? (%s) : (%s))", a, b, a, b)
		case "splat":
			v := renderCExpr(ex.Args[0], sc)
			return fmt.Sprintf("((kd_vec4f_t){ %s, %s, %s, %s })", v, v, v, v)
		}
		return "0"

	case *ir.MathUnary:
		a := renderCExpr(ex.Arg, sc)
		switch ex.Op {
		case "f32_abs":
			return fmt.Sprintf("__kd_abs_f32(%s)", a)
		case "f64_abs":
			return fmt.Sprintf("__kd_abs_f64(%s)", a)
		case "f32_sqrt":
			return fmt.Sprintf("__builtin_sqrtf(%s)", a)
		case "f64_sqrt":
			return fmt.Sprintf("__builtin_sqrt(%s)", a)
		case "f64_bits", "f64_from_bits":
			return fmt.Sprintf("__kd_%s(%s)", ex.Op, a)
		case "f32_bits":
			return fmt.Sprintf("__kd_f32_bits(%s)", a)
		case "f32_from_bits":
			return fmt.Sprintf("__kd_f32_from_bits(%s)", a)
		}

	case *ir.MathBinary:
		a, b := renderCExpr(ex.A, sc), renderCExpr(ex.B, sc)
		switch ex.Op {
		case "f32_min", "f64_min":
			return fmt.Sprintf("((%s) < (%s) ? (%s) : (%s))", a, b, a, b)
		case "f32_max", "f64_max":
			return fmt.Sprintf("((%s) > (%s) ? (%s) : (%s))", a, b, a, b)
		}

	case *ir.Call:
		return renderCCall(ex, sc)
	}
	return "0"
}

func renderCMemLoad(kind ir.TypeKind, ty ir.Type, ptr string, sc *cFuncScope) string {
	switch kind {
	case ir.TypeU8, ir.TypeBool:
		return fmt.Sprintf("((%s)*(%s))", cScalarTypeName(ty, sc.ctx), ptr)
	case ir.TypeI8:
		return fmt.Sprintf("((int8_t)*(%s))", ptr)
	case ir.TypeU16, ir.TypeU16LE:
		return fmt.Sprintf("__kd_rd_u16le(%s)", ptr)
	case ir.TypeI16, ir.TypeI16LE:
		return fmt.Sprintf("((int16_t)__kd_rd_u16le(%s))", ptr)
	case ir.TypeU32, ir.TypeU32LE:
		return fmt.Sprintf("__kd_rd_u32le(%s)", ptr)
	case ir.TypeI32, ir.TypeI32LE:
		return fmt.Sprintf("((int32_t)__kd_rd_u32le(%s))", ptr)
	case ir.TypeU64, ir.TypeU64LE:
		return fmt.Sprintf("__kd_rd_u64le(%s)", ptr)
	case ir.TypeI64, ir.TypeI64LE:
		return fmt.Sprintf("((int64_t)__kd_rd_u64le(%s))", ptr)
	case ir.TypeU16BE:
		return fmt.Sprintf("__kd_rd_u16be(%s)", ptr)
	case ir.TypeI16BE:
		return fmt.Sprintf("((int16_t)__kd_rd_u16be(%s))", ptr)
	case ir.TypeU32BE:
		return fmt.Sprintf("__kd_rd_u32be(%s)", ptr)
	case ir.TypeI32BE:
		return fmt.Sprintf("((int32_t)__kd_rd_u32be(%s))", ptr)
	case ir.TypeU64BE:
		return fmt.Sprintf("__kd_rd_u64be(%s)", ptr)
	case ir.TypeI64BE:
		return fmt.Sprintf("((int64_t)__kd_rd_u64be(%s))", ptr)
	case ir.TypeF32:
		return fmt.Sprintf("__kd_f32_from_bits(__kd_rd_u32le(%s))", ptr)
	default:
		return fmt.Sprintf("((%s)__kd_rd_u64le(%s))", cScalarTypeName(ty, sc.ctx), ptr)
	}
}

func renderCCall(ex *ir.Call, sc *cFuncScope) string {
	switch normalizeIntrinsicName(ex.FuncName) {
	case "u16le":
		return renderCMemLoad(ir.TypeU16LE, ir.TyU16, renderCBytePtr(ex.Args[0], 0, true, sc), sc)
	case "u32le":
		return renderCMemLoad(ir.TypeU32LE, ir.TyU32, renderCBytePtr(ex.Args[0], 0, true, sc), sc)
	case "u64le":
		return renderCMemLoad(ir.TypeU64LE, ir.TyU64, renderCBytePtr(ex.Args[0], 0, true, sc), sc)
	case "i16le":
		return renderCMemLoad(ir.TypeI16LE, ir.TyI16, renderCBytePtr(ex.Args[0], 0, true, sc), sc)
	case "i32le":
		return renderCMemLoad(ir.TypeI32LE, ir.TyI32, renderCBytePtr(ex.Args[0], 0, true, sc), sc)
	case "i64le":
		return renderCMemLoad(ir.TypeI64LE, ir.TyI64, renderCBytePtr(ex.Args[0], 0, true, sc), sc)
	case "u16be":
		return renderCMemLoad(ir.TypeU16BE, ir.TyU16, renderCBytePtr(ex.Args[0], 0, true, sc), sc)
	case "u32be":
		return renderCMemLoad(ir.TypeU32BE, ir.TyU32, renderCBytePtr(ex.Args[0], 0, true, sc), sc)
	case "u64be":
		return renderCMemLoad(ir.TypeU64BE, ir.TyU64, renderCBytePtr(ex.Args[0], 0, true, sc), sc)
	case "put_u16le":
		return fmt.Sprintf("(__kd_wr_u16le(%s, (uint16_t)(%s)), 0)", renderCBytePtr(ex.Args[0], 0, false, sc), renderCExpr(ex.Args[1], sc))
	case "put_u32le":
		return fmt.Sprintf("(__kd_wr_u32le(%s, (uint32_t)(%s)), 0)", renderCBytePtr(ex.Args[0], 0, false, sc), renderCExpr(ex.Args[1], sc))
	case "put_u64le":
		return fmt.Sprintf("(__kd_wr_u64le(%s, (uint64_t)(%s)), 0)", renderCBytePtr(ex.Args[0], 0, false, sc), renderCExpr(ex.Args[1], sc))
	case "abs_f32":
		return fmt.Sprintf("__kd_abs_f32(%s)", renderCExpr(ex.Args[0], sc))
	case "sqrt_f32":
		return fmt.Sprintf("__builtin_sqrtf(%s)", renderCExpr(ex.Args[0], sc))
	case "min_f32":
		a, b := renderCExpr(ex.Args[0], sc), renderCExpr(ex.Args[1], sc)
		return fmt.Sprintf("((%s) < (%s) ? (%s) : (%s))", a, b, a, b)
	case "max_f32":
		a, b := renderCExpr(ex.Args[0], sc), renderCExpr(ex.Args[1], sc)
		return fmt.Sprintf("((%s) > (%s) ? (%s) : (%s))", a, b, a, b)
	case "dot_f32", "dot32_tree_f32":
		pa, la, _ := sc.slicePtrLen(ex.Args[0])
		pb, lb, _ := sc.slicePtrLen(ex.Args[1])
		return fmt.Sprintf("__kd_dot32_tree_f32(%s, %s, %s, %s)", pa, la, pb, lb)
	}

	// Intra-module helper call (`static inline kd_hlp_<name>`):
	callee := sc.ctx.mod.FuncByName(ex.FuncName)
	var args []string
	for i, a := range ex.Args {
		if callee != nil && i < len(callee.Params) && callee.Params[i].Type.Kind == ir.TypeSlice {
			pa, la, _ := sc.slicePtrLen(a)
			args = append(args, pa, la)
		} else {
			args = append(args, renderCExpr(a, sc))
		}
	}
	return fmt.Sprintf("kd_hlp_%s(%s)", sanitizeCIdent(ex.FuncName), strings.Join(args, ", "))
}

func collectCalledC23Funcs(ctx *emitContext) map[string]bool {
	called := make(map[string]bool)
	visited := make(map[string]bool)
	var walkFn func(fn *ir.Func)
	walkFn = func(fn *ir.Func) {
		if fn == nil || visited[fn.Name] || !fn.IsPure() || !canLowerStmtListToC23(fn.Body, ctx) {
			return
		}
		visited[fn.Name] = true
		walkFuncExprs(fn.Body, func(e ir.Expr) {
			c, ok := e.(*ir.Call)
			if !ok || c.IsExtern || isBuiltinC23Intrinsic(c.FuncName) {
				return
			}
			called[c.FuncName] = true
			if callee := ctx.mod.FuncByName(c.FuncName); callee != nil {
				walkFn(callee)
			}
		})
	}
	for _, fp := range ctx.asmEligibleFuncs() {
		walkFn(fp.fn)
	}
	for _, fp := range ctx.funcs {
		if !fp.isExported {
			walkFn(fp.fn)
		}
	}
	return called
}

// ── FTLC Compilation, ELF `.text` + `.rodata` Extraction, and 5 Go ABI Gates ─

var (
	// Strictly forbidden inside Go NOSPLIT machine code:
	//  - R14 (`g` current goroutine pointer on amd64)
	//  - RBP (`BP` Go caller frame pointer used by SIGPROF / execution tracer stack unwinder)
	//  - CALL / SYSCALL (must be a 100% self-contained leaf text block)
	hardForbiddenAsmRe = regexp.MustCompile(`\b(r14|r14d|r14w|r14b|rbp|ebp|bp|bpl|call|syscall)\b`)
	calleeSavedRegRe   = regexp.MustCompile(`\b(rbx|ebx|r12|r12d|r13|r13d|r15|r15d)\b`)
	ripTargetCommentRe = regexp.MustCompile(`#\s*([0-9a-fA-F]+)`)
)

var (
	errNonPICJumpTable = errors.New("non-PIC indirect jump table")
	errABIGate4Demote  = errors.New("ABI gate 4 demote to mir-purego")
)

func compileAndExtractFTLC(ftlcPath, march string, ctx *emitContext) (map[string]*extractedKernel, []ir.FtlcFact, string, error) {
	tmpDir, err := os.MkdirTemp("", "kuda-emit-gopkg-*")
	if err != nil {
		return nil, nil, "", err
	}
	defer os.RemoveAll(tmpDir)

	verOut, err := exec.Command(ftlcPath, "--version").CombinedOutput()
	if err != nil {
		return nil, nil, "", fmt.Errorf("gopkg: ftlc --version failed: %w (%s)", err, string(verOut))
	}
	ftlcVer := strings.TrimSpace(strings.Split(string(verOut), "\n")[0])

	cSrc := renderC23Module(ctx)
	cPath := filepath.Join(tmpDir, "module.c")
	elfPath := filepath.Join(tmpDir, "module.elf")
	factsPath := filepath.Join(tmpDir, "facts.json")

	if err := os.WriteFile(cPath, []byte(cSrc), 0o600); err != nil {
		return nil, nil, "", err
	}

	cmd := exec.Command(ftlcPath,
		"-std=gnu23", "-g", "-O3", "-ffp-contract=off",
		"-march="+march,
		"--cache=off",
		"--facts="+factsPath,
		cPath, "-o", elfPath,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, nil, "", fmt.Errorf("gopkg: ftlc compile failed: %w\n%s\n--- C23 ---\n%s", err, string(out), cSrc)
	}

	factsRaw, err := os.ReadFile(factsPath)
	if err != nil {
		return nil, nil, "", fmt.Errorf("gopkg: read ftlc facts: %w", err)
	}
	allFacts, err := ir.ParseFtlcFacts(factsRaw)
	if err != nil {
		return nil, nil, "", err
	}
	factByName := make(map[string]ir.FtlcFact, len(allFacts))
	for _, f := range allFacts {
		factByName[f.Name] = f
	}

	ef, err := elf.Open(elfPath)
	if err != nil {
		return nil, nil, "", fmt.Errorf("gopkg: open ftlc ELF: %w", err)
	}
	defer ef.Close()

	textSec := ef.Section(".text")
	if textSec == nil {
		return nil, nil, "", fmt.Errorf("gopkg: ftlc ELF missing .text section")
	}
	textData, err := textSec.Data()
	if err != nil {
		return nil, nil, "", err
	}

	var roAddr uint64
	var roData []byte
	if roSec := ef.Section(".rodata"); roSec != nil && roSec.Size > 0 {
		roAddr = roSec.Addr
		roData, err = roSec.Data()
		if err != nil {
			return nil, nil, "", err
		}
	}

	syms, err := ef.Symbols()
	if err != nil {
		return nil, nil, "", fmt.Errorf("gopkg: read ELF symtab: %w", err)
	}
	symByName := make(map[string]elf.Symbol, len(syms))
	for _, s := range syms {
		symByName[s.Name] = s
	}

	out := make(map[string]*extractedKernel)
	var kernelFacts []ir.FtlcFact

	for _, fp := range ctx.asmEligibleFuncs() {
		fact, ok := factByName[fp.cSymbol]
		if !ok {
			return nil, nil, "", fmt.Errorf("gopkg: kernel %s (%s) missing from ftlc --facts", fp.goName, fp.cSymbol)
		}
		// Gate 1: Zero heap allocations & zero syscalls
		if fact.Allocates != nil {
			return nil, nil, "", fmt.Errorf("gopkg ABI gate 1 failed (%s): function allocates via %s", fp.goName, fact.Allocates.Callee)
		}
		if symStr := strings.TrimSpace(string(fact.Syscall)); symStr != "" && symStr != "null" && symStr != "false" {
			return nil, nil, "", fmt.Errorf("gopkg ABI gate 1 failed (%s): function invokes syscall %s", fp.goName, symStr)
		}
		// Gate 3: Bounded Go NOSPLIT stack redzone
		if fact.FrameBytes > maxNosplitFrameBytes {
			return nil, nil, "", fmt.Errorf("gopkg ABI gate 3 failed (%s): frame_bytes=%d exceeds %d B NOSPLIT budget",
				fp.goName, fact.FrameBytes, maxNosplitFrameBytes)
		}

		sym, ok := symByName[fp.cSymbol]
		if !ok {
			return nil, nil, "", fmt.Errorf("gopkg: kernel %s missing from ELF .symtab", fp.cSymbol)
		}
		if sym.Value < textSec.Addr || sym.Value+uint64(fact.CodeBytes) > textSec.Addr+uint64(len(textData)) {
			return nil, nil, "", fmt.Errorf("gopkg: kernel %s .text slice out of bounds", fp.cSymbol)
		}
		startOff := int(sym.Value - textSec.Addr)
		rawCode := append([]byte(nil), textData[startOff:startOff+fact.CodeBytes]...)

		disCmd := exec.Command("objdump", "-d", "-w", "--insn-width=16", "-Mintel",
			fmt.Sprintf("--start-address=0x%x", sym.Value),
			fmt.Sprintf("--stop-address=0x%x", sym.Value+uint64(fact.CodeBytes)),
			elfPath,
		)
		disOut, err := disCmd.CombinedOutput()
		if err != nil {
			return nil, nil, "", fmt.Errorf("gopkg: objdump %s failed: %w\n%s", fp.cSymbol, err, string(disOut))
		}

		ext, err := verifyDisasmAndPatchRodata(fp.goName, fp.cSymbol, sym.Value, rawCode, string(disOut), roAddr, roData)
		if err != nil {
			if errors.Is(err, errNonPICJumpTable) || errors.Is(err, errABIGate4Demote) {
				fp.asmEligible = false
				fp.ineligibleWhy = err.Error()
				continue
			}
			return nil, nil, "", err
		}
		ext.fact = normalizeFactPaths(fact)
		out[fp.cSymbol] = ext

		// Tag fact with original MIR function name so Receipt.MergeFtlcFacts binds directly:
		namedFact := ext.fact
		namedFact.Name = fp.fn.Name
		kernelFacts = append(kernelFacts, namedFact)
	}

	return out, kernelFacts, ftlcVer, nil
}

// normalizeFactPaths strips ephemeral temp-directory prefixes from ftlc --facts loop
// locations so emitted .kdreceipt.json files remain byte-for-byte reproducible across builds.
func normalizeFactPaths(f ir.FtlcFact) ir.FtlcFact {
	if len(f.Loops) == 0 {
		return f
	}
	loops := make([]ir.LoopFact, len(f.Loops))
	copy(loops, f.Loops)
	for i := range loops {
		loops[i].At = normalizeFactLocation(loops[i].At)
	}
	f.Loops = loops
	return f
}

func normalizeFactLocation(at string) string {
	at = strings.TrimSpace(at)
	if at == "" {
		return ""
	}
	// Preserve trailing :line or :line:col suffixes while stripping directory prefixes.
	pathPart := at
	suffix := ""
	for i := len(at) - 1; i >= 0; i-- {
		c := at[i]
		if c >= '0' && c <= '9' {
			continue
		}
		if c == ':' && i+1 < len(at) {
			suffix = at[i:] + suffix
			pathPart = at[:i]
			at = pathPart
			continue
		}
		break
	}
	pathPart = strings.ReplaceAll(pathPart, "\\", "/")
	if idx := strings.LastIndex(pathPart, "/"); idx >= 0 {
		pathPart = pathPart[idx+1:]
	}
	return pathPart + suffix
}

// verifyDisasmAndPatchRodata enforces Go ABI gates 2, 4, and 5 on disassembled x86-64 instructions
// and relocates any `.rodata` `[rip+disp32]` constant loads into an in-symbol 16B-aligned trailer.
func verifyDisasmAndPatchRodata(
	goName, cSymbol string,
	fnAddr uint64,
	rawCode []byte,
	disasm string,
	roAddr uint64,
	roData []byte,
) (*extractedKernel, error) {
	if len(rawCode) == 0 {
		return nil, fmt.Errorf("gopkg: empty machine code for %s", goName)
	}

	code := append([]byte(nil), rawCode...)
	textLen := len(code)
	// Align trailer to 16 bytes with 0xcc (INT3 trap) after final instruction so execution never falls into constants:
	roBase := (textLen + 15) &^ 15

	type ripPatch struct {
		dispOffset  int
		nextInstOff int
		roOffset    int
	}
	var patches []ripPatch
	maxRoEnd := 0

	var disLines []string
	usesYMM := false
	hasVZeroUp := false
	hasRet := false
	pushes := make(map[string]int)
	pops := make(map[string]int)

	for _, line := range strings.Split(disasm, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "Disassembly of") || strings.Contains(trim, "file format ") || strings.HasSuffix(trim, ">:") {
			continue
		}
		parts := strings.SplitN(trim, "\t", 3)
		if len(parts) < 3 {
			continue
		}
		addrStr := strings.TrimSuffix(strings.TrimSpace(parts[0]), ":")
		instAddr, err := strconv.ParseUint(addrStr, 16, 64)
		if err != nil {
			continue
		}
		hexFields := strings.Fields(parts[1])
		instBytes, err := decodeHexFields(hexFields)
		if err != nil || len(instBytes) == 0 {
			continue
		}
		fullInst := strings.TrimSpace(parts[2])
		instNoComment := fullInst
		if idx := strings.Index(instNoComment, "#"); idx >= 0 {
			instNoComment = strings.TrimSpace(instNoComment[:idx])
		}
		lowInst := strings.ToLower(instNoComment)

		disLines = append(disLines, fmt.Sprintf("%04x: %-28s %s", instAddr-fnAddr, strings.Join(hexFields, " "), instNoComment))

		// Gate 2 & Gate 4: Forbid R14 (`g`), RBP (`BP`), CALL, SYSCALL, and non-PIC indirect jump tables:
		if strings.HasPrefix(lowInst, "jmp") && strings.Contains(lowInst, "qword ptr") {
			return nil, fmt.Errorf("gopkg ABI gate 2 (%s / %s): %w %q", goName, cSymbol, errNonPICJumpTable, instNoComment)
		}
		if bad := hardForbiddenAsmRe.FindString(lowInst); bad != "" {
			if bad == "syscall" {
				return nil, fmt.Errorf("gopkg ABI gate failed (%s / %s): instruction %q touches forbidden register/op %q (R14=g, RBP=frame, CALL/SYSCALL)",
					goName, cSymbol, instNoComment, bad)
			}
			return nil, fmt.Errorf("gopkg ABI gate 4 failed (%s / %s): %w: instruction %q touches forbidden register/op %q (R14=g, RBP=frame, CALL/SYSCALL)",
				goName, cSymbol, errABIGate4Demote, instNoComment, bad)
		}

		// Track balanced callee-saved register pushes/pops if ftlc spilled into rbx/r12/r13/r15:
		if strings.HasPrefix(lowInst, "push ") {
			reg := strings.TrimSpace(strings.TrimPrefix(lowInst, "push "))
			pushes[reg]++
		} else if strings.HasPrefix(lowInst, "pop ") {
			reg := strings.TrimSpace(strings.TrimPrefix(lowInst, "pop "))
			pops[reg]++
		} else if cs := calleeSavedRegRe.FindString(lowInst); cs != "" {
			canon := canonicalCalleeSaved64(cs)
			if pushes[canon] == 0 {
				return nil, fmt.Errorf("gopkg ABI gate 4 failed (%s): %w: clobbers callee-saved register %q without push in %q",
					goName, errABIGate4Demote, cs, instNoComment)
			}
		}

		if strings.Contains(lowInst, "ymm") {
			usesYMM = true
		}
		if strings.HasPrefix(lowInst, "vzeroupper") {
			hasVZeroUp = true
		}
		if lowInst == "ret" || lowInst == "retq" {
			hasRet = true
		}

		// Relocate `[rip+...]` references:
		if strings.Contains(lowInst, "rip") {
			m := ripTargetCommentRe.FindStringSubmatch(fullInst)
			if len(m) < 2 {
				return nil, fmt.Errorf("gopkg PIC gate failed (%s): unresolved RIP-relative instruction %q", goName, fullInst)
			}
			targetAddr, err := strconv.ParseUint(m[1], 16, 64)
			if err != nil {
				return nil, fmt.Errorf("gopkg PIC gate failed (%s): bad RIP target %q", goName, m[1])
			}
			// Internal RIP reference within the function's own .text needs no relocation:
			if targetAddr >= fnAddr && targetAddr < fnAddr+uint64(textLen) {
				continue
			}
			if len(roData) == 0 || targetAddr < roAddr || targetAddr >= roAddr+uint64(len(roData)) {
				return nil, fmt.Errorf("gopkg PIC gate failed (%s): external RIP-relative reference to 0x%x outside .rodata", goName, targetAddr)
			}

			instOff := int(instAddr - fnAddr)
			nextInstAddr := instAddr + uint64(len(instBytes))
			nextInstOff := instOff + len(instBytes)
			oldDisp := int32(int64(targetAddr) - int64(nextInstAddr))

			dispPos := findDisp32InInst(code[instOff:nextInstOff], oldDisp)
			if dispPos < 0 {
				return nil, fmt.Errorf("gopkg PIC gate failed (%s): could not locate disp32 0x%x in instruction %q", goName, oldDisp, fullInst)
			}
			roOff := int(targetAddr - roAddr)
			// Conservatively include up to 32 bytes (YMM width) from roOff, clamped to len(roData):
			needEnd := roOff + 32
			if needEnd > len(roData) {
				needEnd = len(roData)
			}
			if needEnd > maxRoEnd {
				maxRoEnd = needEnd
			}
			patches = append(patches, ripPatch{
				dispOffset:  instOff + dispPos,
				nextInstOff: nextInstOff,
				roOffset:    roOff,
			})
		}
	}

	if !hasRet {
		return nil, fmt.Errorf("gopkg ABI gate failed (%s): kernel has no RET instruction", goName)
	}
	for reg, pushCnt := range pushes {
		if pops[reg] < pushCnt {
			return nil, fmt.Errorf("gopkg ABI gate 4 failed (%s): %w: unbalanced push/pop on callee-saved %s (push=%d pop=%d)",
				goName, errABIGate4Demote, reg, pushCnt, pops[reg])
		}
	}
	// Gate 5: VZEROUPPER mandatory whenever 256-bit YMM registers are touched!
	if usesYMM && !hasVZeroUp {
		return nil, fmt.Errorf("gopkg ABI gate 5 failed (%s): uses 256-bit YMM AVX2 registers without VZEROUPPER before RET (causes AVX-SSE stall on Go's XORPS X15, X15)", goName)
	}
	if hasVZeroUp && !bytes.Contains(code, []byte{0xc5, 0xf8, 0x77}) {
		return nil, fmt.Errorf("gopkg ABI gate 5 failed (%s): vzeroupper opcode c5 f8 77 missing from extracted bytes", goName)
	}

	roAppended := 0
	if len(patches) > 0 {
		for len(code) < roBase {
			code = append(code, 0xcc) // INT3 guard padding
		}
		code = append(code, roData[:maxRoEnd]...)
		roAppended = maxRoEnd
		for _, p := range patches {
			newTargetOff := roBase + p.roOffset
			newDisp := int32(newTargetOff - p.nextInstOff)
			binary.LittleEndian.PutUint32(code[p.dispOffset:p.dispOffset+4], uint32(newDisp))
		}
	}

	return &extractedKernel{
		cSymbol:     cSymbol,
		blob:        code,
		textBytes:   textLen,
		rodataBytes: roAppended,
		disasmLines: disLines,
		usesYMM:     usesYMM,
		hasVZeroUp:  hasVZeroUp,
	}, nil
}

func findDisp32InInst(inst []byte, want int32) int {
	// On x86-64, RIP-relative ModR/M disp32 sits at the end of the instruction, or immediately
	// before an imm8/imm16/imm32 suffix (never overlapping the opcode prefix bytes 0..1).
	for pos := len(inst) - 4; pos >= 2; pos-- {
		got := int32(binary.LittleEndian.Uint32(inst[pos : pos+4]))
		if got == want {
			return pos
		}
	}
	return -1
}

func decodeHexFields(fields []string) ([]byte, error) {
	out := make([]byte, 0, len(fields))
	for _, f := range fields {
		if len(f) != 2 {
			return nil, fmt.Errorf("not a hex byte: %q", f)
		}
		b, err := hex.DecodeString(f)
		if err != nil {
			return nil, err
		}
		out = append(out, b[0])
	}
	return out, nil
}

func signedConstValue(ty ir.Type, raw uint64) int64 {
	switch ty.EffectiveKind() {
	case ir.TypeI8:
		return int64(int8(uint8(raw)))
	case ir.TypeI16:
		return int64(int16(uint16(raw)))
	case ir.TypeI32:
		return int64(int32(uint32(raw)))
	default:
		return int64(raw)
	}
}

func canonicalCalleeSaved64(reg string) string {
	switch reg {
	case "ebx", "rbx":
		return "rbx"
	case "r12d", "r12":
		return "r12"
	case "r13d", "r13":
		return "r13"
	case "r15d", "r15":
		return "r15"
	default:
		return reg
	}
}
