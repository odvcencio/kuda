package gopkg

import (
	"fmt"
	"sort"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

type optTypeSpec struct {
	goName string
	elemGo string
}

type resTypeSpec struct {
	goName   string
	elemGo   string
	isVoid   bool
	errSet   *ir.ErrorSetDef
	tagGo    string
	members  []string // Go types for Members[0..N-1]
	tags     []uint32
}

func resTypeGoName(t ir.Type, ctx *emitContext) string {
	base := "ResVoid"
	if t.Elem != nil && t.Elem.Kind != ir.TypeVoid {
		base = "Res" + strings.TrimPrefix(optTypeGoName(*t.Elem, ctx), "Opt")
	}
	if ir.IsTypedErrorResult(t) {
		key := strings.NewReplacer("|", "_", ".", "_", ":", "_", "-", "_", " ", "").Replace(t.ErrType.Name)
		return base + "Err" + ExportGoName(key)
	}
	return base
}

func collectResTypes(ctx *emitContext) []resTypeSpec {
	seen := make(map[string]resTypeSpec)
	errSetMap := make(map[string]*ir.ErrorSetDef, len(ctx.mod.ErrorSets))
	for _, es := range ctx.mod.ErrorSets {
		errSetMap[es.Name] = es
	}
	var visitType func(t ir.Type)
	visitType = func(t ir.Type) {
		if t.Kind == ir.TypeResult {
			if ir.IsTypedErrorResult(t) {
				isVoid := t.Elem == nil || t.Elem.Kind == ir.TypeVoid
				var elemGo string
				if !isVoid {
					visitType(*t.Elem)
					elemGo = goTypeString(*t.Elem, ctx)
				}
				es := errSetMap[t.ErrType.Name]
				name := resTypeGoName(t, ctx)
				spec := resTypeSpec{goName: name, elemGo: elemGo, isVoid: isVoid, errSet: es, tagGo: "uint8"}
				if es != nil {
					if len(es.Members) > 255 {
						spec.tagGo = "uint32"
					}
					for i, m := range es.Members {
						visitType(m)
						spec.members = append(spec.members, goTypeString(m, ctx))
						spec.tags = append(spec.tags, es.Tags[i])
					}
				}
				seen[name] = spec
				return
			}
			if t.Elem == nil || t.Elem.Kind == ir.TypeVoid {
				seen["ResVoid"] = resTypeSpec{goName: "ResVoid", isVoid: true}
				return
			}
			visitType(*t.Elem)
			name := resTypeGoName(t, ctx)
			seen[name] = resTypeSpec{goName: name, elemGo: goTypeString(*t.Elem, ctx)}
			return
		}
		if t.Elem != nil {
			visitType(*t.Elem)
		}
	}
	for _, s := range ctx.mod.Structs {
		for _, f := range s.Fields {
			visitType(f.Type)
		}
	}
	for _, g := range ctx.mod.Globals {
		visitType(g.Type)
	}
	for _, fn := range ctx.mod.Funcs {
		visitType(fn.Ret)
		for _, p := range fn.Params {
			visitType(p.Type)
		}
		for _, l := range fn.Locals {
			visitType(l.Type)
		}
		walkFuncExprs(fn.Body, func(e ir.Expr) {
			visitType(e.Type())
		})
	}
	out := make([]resTypeSpec, 0, len(seen))
	for _, spec := range seen {
		out = append(out, spec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].goName < out[j].goName })
	return out
}

func optTypeGoName(elem ir.Type, ctx *emitContext) string {
	elemGo := goTypeString(elem, ctx)
	var suffix string
	if elem.Kind == ir.TypeEnum || elem.Kind == ir.TypeStruct {
		suffix = ExportGoName(strings.NewReplacer("*", "Ptr", "[", "Arr", "]", "", " ", "").Replace(elemGo))
		return "Opt" + suffix
	}
	switch elem.EffectiveKind() {
	case ir.TypeBool:
		suffix = "Bool"
	case ir.TypeU8:
		suffix = "U8"
	case ir.TypeI8:
		suffix = "I8"
	case ir.TypeU16:
		suffix = "U16"
	case ir.TypeI16:
		suffix = "I16"
	case ir.TypeU32, ir.TypeFid, ir.TypeIdx:
		suffix = "U32"
	case ir.TypeI32:
		suffix = "I32"
	case ir.TypeU64, ir.TypeBytes:
		suffix = "U64"
	case ir.TypeI64, ir.TypeDuration, ir.TypeMoney:
		suffix = "I64"
	case ir.TypeUsize:
		suffix = "Usize"
	case ir.TypeIsize:
		suffix = "Isize"
	case ir.TypeF32:
		suffix = "F32"
	case ir.TypeF64:
		suffix = "F64"
	case ir.TypeStr:
		suffix = "Str"
	default:
		suffix = ExportGoName(strings.NewReplacer("*", "Ptr", "[", "Arr", "]", "", " ", "").Replace(elemGo))
	}
	return "Opt" + suffix
}

func collectOptTypes(ctx *emitContext) []optTypeSpec {
	seen := make(map[string]optTypeSpec)
	var visitType func(t ir.Type)
	visitType = func(t ir.Type) {
		if t.Kind == ir.TypeOptional {
			if t.Elem == nil {
				seen["OptAny"] = optTypeSpec{goName: "OptAny", elemGo: "any"}
				return
			}
			visitType(*t.Elem)
			name := optTypeGoName(*t.Elem, ctx)
			seen[name] = optTypeSpec{goName: name, elemGo: goTypeString(*t.Elem, ctx)}
			return
		}
		if t.Elem != nil {
			visitType(*t.Elem)
		}
	}
	for _, s := range ctx.mod.Structs {
		for _, f := range s.Fields {
			visitType(f.Type)
		}
	}
	for _, g := range ctx.mod.Globals {
		visitType(g.Type)
	}
	for _, fn := range ctx.mod.Funcs {
		visitType(fn.Ret)
		for _, p := range fn.Params {
			visitType(p.Type)
		}
		for _, l := range fn.Locals {
			visitType(l.Type)
		}
		walkFuncExprs(fn.Body, func(e ir.Expr) {
			visitType(e.Type())
			if c, ok := e.(*ir.Call); ok && normalizeGoIntrinsic(c.FuncName) == "str::parse_i64" {
				name := optTypeGoName(ir.TyI64, ctx)
				seen[name] = optTypeSpec{goName: name, elemGo: "int64"}
			}
		})
	}
	out := make([]optTypeSpec, 0, len(seen))
	for _, spec := range seen {
		out = append(out, spec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].goName < out[j].goName })
	return out
}

func walkFuncExprs(stmts []ir.Stmt, visit func(ir.Expr)) {
	var walkExpr func(ir.Expr)
	walkExpr = func(e ir.Expr) {
		if e == nil {
			return
		}
		visit(e)
		switch ex := e.(type) {
		case *ir.Unary:
			walkExpr(ex.Operand)
		case *ir.Binary:
			walkExpr(ex.Left)
			walkExpr(ex.Right)
		case *ir.Cast:
			walkExpr(ex.Src)
		case *ir.FieldGet:
			walkExpr(ex.Base)
		case *ir.IndexGet:
			walkExpr(ex.Base)
			walkExpr(ex.Index)
		case *ir.StructLit:
			for _, f := range ex.Fields {
				walkExpr(f.Val)
			}
		case *ir.ArrayLit:
			for _, el := range ex.Elems {
				walkExpr(el)
			}
		case *ir.TupleLit:
			for _, el := range ex.Elems {
				walkExpr(el)
			}
		case *ir.TupleGet:
			walkExpr(ex.Base)
		case *ir.CapAcquire:
		case *ir.CapInvoke:
			walkExpr(ex.Grant)
			for _, a := range ex.Args {
				walkExpr(a)
			}
		case *ir.CapDelegate:
			walkExpr(ex.Grant)
		case *ir.TagOf:
			walkExpr(ex.Val)
		case *ir.MemLoad:
			walkExpr(ex.Addr)
		case *ir.MemEq:
			walkExpr(ex.A)
			walkExpr(ex.B)
			walkExpr(ex.Len)
		case *ir.SliceLen:
			walkExpr(ex.Slice)
		case *ir.SlicePtr:
			walkExpr(ex.Slice)
		case *ir.SliceSub:
			walkExpr(ex.Slice)
			walkExpr(ex.Start)
			walkExpr(ex.End)
		case *ir.SimdOp:
			for _, a := range ex.Args {
				walkExpr(a)
			}
		case *ir.MathUnary:
			walkExpr(ex.Arg)
		case *ir.MathBinary:
			walkExpr(ex.A)
			walkExpr(ex.B)
		case *ir.ChanMake:
			walkExpr(ex.Cap)
		case *ir.RecvExpr:
			walkExpr(ex.Channel)
		case *ir.Call:
			for _, a := range ex.Args {
				walkExpr(a)
			}
		}
	}
	var walkStmts func([]ir.Stmt)
	walkStmts = func(ss []ir.Stmt) {
		for _, st := range ss {
			switch s := st.(type) {
			case *ir.LocalSet:
				walkExpr(s.Val)
			case *ir.GlobalSet:
				walkExpr(s.Val)
			case *ir.FieldSet:
				walkExpr(s.Base)
				walkExpr(s.Val)
			case *ir.IndexSet:
				walkExpr(s.Base)
				walkExpr(s.Index)
				walkExpr(s.Val)
			case *ir.MemStore:
				walkExpr(s.Addr)
				walkExpr(s.Val)
			case *ir.MemCopy:
				walkExpr(s.Dst)
				walkExpr(s.Src)
				walkExpr(s.Len)
			case *ir.MemZero:
				walkExpr(s.Dst)
				walkExpr(s.Len)
			case *ir.If:
				walkExpr(s.Cond)
				walkStmts(s.Then)
				walkStmts(s.Else)
			case *ir.While:
				walkExpr(s.Cond)
				walkStmts(s.Body)
			case *ir.ForRange:
				walkExpr(s.Start)
				walkExpr(s.End)
				walkStmts(s.Body)
			case *ir.Switch:
				walkExpr(s.Scrutinee)
				for _, c := range s.Cases {
					walkStmts(c.Body)
				}
				walkStmts(s.Default)
			case *ir.Return:
				walkExpr(s.Val)
			case *ir.Defer:
				walkStmts(s.Body)
			case *ir.ArenaBlock:
				walkExpr(s.Capacity)
				walkStmts(s.Body)
			case *ir.RforkBlock:
				walkStmts(s.Body)
			case *ir.SendStmt:
				walkExpr(s.Channel)
				walkExpr(s.Val)
			case *ir.ParBlock:
				for _, br := range s.Branches {
					walkStmts(br)
				}
			case *ir.AltBlock:
				for _, arm := range s.Arms {
					walkExpr(arm.Channel)
					walkExpr(arm.SendVal)
					walkStmts(arm.Body)
				}
			case *ir.Eval:
				walkExpr(s.Expr)
			}
		}
	}
	walkStmts(stmts)
}

func moduleUsesVec4i(ctx *emitContext) bool {
	for _, s := range ctx.mod.Structs {
		for _, f := range s.Fields {
			if f.Type.Kind == ir.TypeVec4i {
				return true
			}
		}
	}
	for _, fn := range ctx.mod.Funcs {
		if fn.Ret.Kind == ir.TypeVec4i {
			return true
		}
		for _, p := range fn.Params {
			if p.Type.Kind == ir.TypeVec4i {
				return true
			}
		}
		for _, l := range fn.Locals {
			if l.Type.Kind == ir.TypeVec4i {
				return true
			}
		}
		found := false
		walkFuncExprs(fn.Body, func(e ir.Expr) {
			if e.Type().Kind == ir.TypeVec4i {
				found = true
			}
		})
		if found {
			return true
		}
	}
	return false
}

func moduleUsesAnyCall(ctx *emitContext, match func(name string) bool) bool {
	for _, fn := range ctx.mod.Funcs {
		found := false
		walkFuncExprs(fn.Body, func(e ir.Expr) {
			if c, ok := e.(*ir.Call); ok && match(normalizeGoIntrinsic(c.FuncName)) {
				found = true
			}
		})
		if found {
			return true
		}
	}
	return false
}

func moduleUsesStrPkg(ctx *emitContext) bool {
	return moduleUsesAnyCall(ctx, func(n string) bool {
		return n == "str::starts_with" || n == "str::contains" || n == "str::index_of"
	})
}

func moduleUsesStrParseI64(ctx *emitContext) bool {
	return moduleUsesAnyCall(ctx, func(n string) bool { return n == "str::parse_i64" })
}

func moduleUsesMoneyOps(ctx *emitContext) bool {
	return moduleUsesAnyCall(ctx, func(n string) bool { return n == "money_mul_bps" || n == "money::mul_bps" })
}

func moduleUsesArenaOps(ctx *emitContext) bool {
	return moduleUsesAnyCall(ctx, func(n string) bool { return n == "arena::alloc_bytes" || n == "arena::remaining" })
}

func moduleUsesAtomicPkg(ctx *emitContext) bool {
	return moduleUsesAnyCall(ctx, func(n string) bool {
		return strings.HasPrefix(n, "atomic::") || strings.HasPrefix(n, "cancel::") || strings.HasPrefix(n, "disk::")
	})
}

func moduleUsesAtomicFence(ctx *emitContext) bool {
	return moduleUsesAnyCall(ctx, func(n string) bool { return n == "atomic::fence" })
}

func moduleUsesCancelOps(ctx *emitContext) bool {
	return moduleUsesAnyCall(ctx, func(n string) bool { return strings.HasPrefix(n, "cancel::") })
}

func moduleUsesDiskOps(ctx *emitContext) bool {
	return moduleUsesAnyCall(ctx, func(n string) bool { return strings.HasPrefix(n, "disk::") })
}

func moduleUsesRuntimePkg(ctx *emitContext) bool {
	return moduleUsesAnyCall(ctx, func(n string) bool {
		return n == "os::cpu_count" || n == "sys::cpu_count" || n == "par::cpu_count" || n == "mem::rss_bytes"
	})
}

func moduleUsesTimePkg(ctx *emitContext) bool {
	var scan func([]ir.Stmt) bool
	scan = func(ss []ir.Stmt) bool {
		for _, st := range ss {
			switch s := st.(type) {
			case *ir.AltBlock:
				for _, arm := range s.Arms {
					if _, ok := timeoutArmDuration(arm); ok {
						return true
					}
					if scan(arm.Body) {
						return true
					}
				}
			case *ir.ParBlock:
				for _, br := range s.Branches {
					if scan(br) {
						return true
					}
				}
			case *ir.If:
				if scan(s.Then) || scan(s.Else) {
					return true
				}
			case *ir.While:
				if scan(s.Body) {
					return true
				}
			case *ir.ForRange:
				if scan(s.Body) {
					return true
				}
			case *ir.Switch:
				for _, c := range s.Cases {
					if scan(c.Body) {
						return true
					}
				}
				if scan(s.Default) {
					return true
				}
			case *ir.ArenaBlock:
				if scan(s.Body) {
					return true
				}
			case *ir.Defer:
				if scan(s.Body) {
					return true
				}
			case *ir.RforkBlock:
				if scan(s.Body) {
					return true
				}
			}
		}
		return false
	}
	for _, fn := range ctx.mod.Funcs {
		if scan(fn.Body) {
			return true
		}
	}
	return false
}

func timeoutArmDuration(arm ir.AltArm) (ir.Expr, bool) {
	c, ok := arm.Channel.(*ir.Call)
	if !ok || normalizeGoIntrinsic(c.FuncName) != "timeout" || len(c.Args) != 1 {
		return nil, false
	}
	return c.Args[0], true
}

func renderGoAtomicPtr(arg ir.Expr, sc *goFuncScope) string {
	if u, ok := arg.(*ir.Unary); ok && (u.Op == "&mut" || u.Op == "&") {
		return renderGoExpr(arg, sc)
	}
	if arg.Type().Kind == ir.TypePtr || arg.Type().Kind == ir.TypeRef {
		return renderGoExpr(arg, sc)
	}
	return fmt.Sprintf("(&%s)", renderGoExpr(arg, sc))
}

func normalizeGoIntrinsic(name string) string {
	n := normalizeIntrinsicName(name)
	for _, pfx := range []string{"std::str::", "std::opt::", "std::arena::", "std::money::", "std::atomic::", "std::cancel::", "std::os::", "std::mem::", "std::disk::"} {
		if strings.HasPrefix(n, pfx) {
			return strings.TrimPrefix(n, "std::")
		}
	}
	return n
}

func renderGoVecBinary(kind ir.TypeKind, op, a, b string) string {
	if kind == ir.TypeVec4i {
		return fmt.Sprintf("func() Vec4i { _a, _b := %s, %s; return Vec4i{X: int32(_a.X %s _b.X), Y: int32(_a.Y %s _b.Y), Z: int32(_a.Z %s _b.Z), W: int32(_a.W %s _b.W)} }()",
			a, b, op, op, op, op)
	}
	return fmt.Sprintf("func() Vec4f { _a, _b := %s, %s; return Vec4f{X: float32(_a.X %s _b.X), Y: float32(_a.Y %s _b.Y), Z: float32(_a.Z %s _b.Z), W: float32(_a.W %s _b.W)} }()",
		a, b, op, op, op, op)
}

func renderGoSimdOp(ex *ir.SimdOp, sc *goFuncScope) string {
	if isPortableGoPkgSimd(ex) {
		return renderGoPortableSimdOp(ex, sc)
	}
	isInt := ex.Ty.Kind == ir.TypeVec4i
	if !isInt && len(ex.Args) > 0 && ex.Args[0].Type().Kind == ir.TypeVec4i {
		isInt = true
	}
	op := strings.TrimPrefix(ex.Op, "simd::")

	switch op {
	case "make":
		if len(ex.Args) == 4 {
			if isInt {
				return fmt.Sprintf("Vec4i{X: %s, Y: %s, Z: %s, W: %s}",
					coerceGoExpr(ex.Args[0], ir.TyI32, sc), coerceGoExpr(ex.Args[1], ir.TyI32, sc),
					coerceGoExpr(ex.Args[2], ir.TyI32, sc), coerceGoExpr(ex.Args[3], ir.TyI32, sc))
			}
			return fmt.Sprintf("Vec4f{X: %s, Y: %s, Z: %s, W: %s}",
				coerceGoExpr(ex.Args[0], ir.TyF32, sc), coerceGoExpr(ex.Args[1], ir.TyF32, sc),
				coerceGoExpr(ex.Args[2], ir.TyF32, sc), coerceGoExpr(ex.Args[3], ir.TyF32, sc))
		}
	case "splat":
		if len(ex.Args) >= 1 {
			if isInt {
				v := coerceGoExpr(ex.Args[0], ir.TyI32, sc)
				return fmt.Sprintf("func() Vec4i { _v := %s; return Vec4i{X: _v, Y: _v, Z: _v, W: _v} }()", v)
			}
			v := coerceGoExpr(ex.Args[0], ir.TyF32, sc)
			return fmt.Sprintf("func() Vec4f { _v := %s; return Vec4f{X: _v, Y: _v, Z: _v, W: _v} }()", v)
		}
	case "add", "sub", "mul", "div":
		if len(ex.Args) == 2 {
			sym := map[string]string{"add": "+", "sub": "-", "mul": "*", "div": "/"}[op]
			kind := ir.TypeVec4f
			if isInt {
				kind = ir.TypeVec4i
			}
			return renderGoVecBinary(kind, sym, renderGoExpr(ex.Args[0], sc), renderGoExpr(ex.Args[1], sc))
		}
	case "fma":
		if len(ex.Args) == 3 {
			a, b, c := renderGoExpr(ex.Args[0], sc), renderGoExpr(ex.Args[1], sc), renderGoExpr(ex.Args[2], sc)
			if isInt {
				return fmt.Sprintf("func() Vec4i { _a, _b, _c := %s, %s, %s; return Vec4i{X: _a.X*_b.X+_c.X, Y: _a.Y*_b.Y+_c.Y, Z: _a.Z*_b.Z+_c.Z, W: _a.W*_b.W+_c.W} }()", a, b, c)
			}
			return fmt.Sprintf("func() Vec4f { _a, _b, _c := %s, %s, %s; return Vec4f{X: float32(float32(_a.X*_b.X)+_c.X), Y: float32(float32(_a.Y*_b.Y)+_c.Y), Z: float32(float32(_a.Z*_b.Z)+_c.Z), W: float32(float32(_a.W*_b.W)+_c.W)} }()", a, b, c)
		}
	case "dot", "dot_f32", "dot32_tree_f32":
		if len(ex.Args) == 2 {
			if ex.Args[0].Type().Kind == ir.TypeSlice {
				return fmt.Sprintf("lcPureSimdDot32TreeF32(%s, %s)", renderGoExpr(ex.Args[0], sc), renderGoExpr(ex.Args[1], sc))
			}
			a, b := renderGoExpr(ex.Args[0], sc), renderGoExpr(ex.Args[1], sc)
			if isInt {
				return fmt.Sprintf("func() int32 { _a, _b := %s, %s; return _a.X*_b.X + _a.Y*_b.Y + _a.Z*_b.Z + _a.W*_b.W }()", a, b)
			}
			return fmt.Sprintf("func() float32 { _a, _b := %s, %s; return float32(float32(float32(_a.X*_b.X)+float32(_a.Y*_b.Y))+float32(float32(_a.Z*_b.Z)+float32(_a.W*_b.W))) }()", a, b)
		}
	case "min", "min_f32":
		if len(ex.Args) == 2 {
			a, b := renderGoExpr(ex.Args[0], sc), renderGoExpr(ex.Args[1], sc)
			if ex.Ty.Kind == ir.TypeVec4i {
				return fmt.Sprintf("func() Vec4i { _a, _b := %s, %s; return Vec4i{X: min(_a.X, _b.X), Y: min(_a.Y, _b.Y), Z: min(_a.Z, _b.Z), W: min(_a.W, _b.W)} }()", a, b)
			}
			if ex.Ty.Kind == ir.TypeVec4f {
				return fmt.Sprintf("func() Vec4f { _a, _b := %s, %s; return Vec4f{X: min(_a.X, _b.X), Y: min(_a.Y, _b.Y), Z: min(_a.Z, _b.Z), W: min(_a.W, _b.W)} }()", a, b)
			}
			return fmt.Sprintf("func() float32 { x, y := float32(%s), float32(%s); if x < y { return x }; return y }()", a, b)
		}
	case "max", "max_f32":
		if len(ex.Args) == 2 {
			a, b := renderGoExpr(ex.Args[0], sc), renderGoExpr(ex.Args[1], sc)
			if ex.Ty.Kind == ir.TypeVec4i {
				return fmt.Sprintf("func() Vec4i { _a, _b := %s, %s; return Vec4i{X: max(_a.X, _b.X), Y: max(_a.Y, _b.Y), Z: max(_a.Z, _b.Z), W: max(_a.W, _b.W)} }()", a, b)
			}
			if ex.Ty.Kind == ir.TypeVec4f {
				return fmt.Sprintf("func() Vec4f { _a, _b := %s, %s; return Vec4f{X: max(_a.X, _b.X), Y: max(_a.Y, _b.Y), Z: max(_a.Z, _b.Z), W: max(_a.W, _b.W)} }()", a, b)
			}
			return fmt.Sprintf("func() float32 { x, y := float32(%s), float32(%s); if x > y { return x }; return y }()", a, b)
		}
	case "clamp":
		if len(ex.Args) == 3 {
			x, lo, hi := renderGoExpr(ex.Args[0], sc), renderGoExpr(ex.Args[1], sc), renderGoExpr(ex.Args[2], sc)
			if isInt {
				return fmt.Sprintf("func() Vec4i { _x, _lo, _hi := %s, %s, %s; return Vec4i{X: min(max(_x.X, _lo.X), _hi.X), Y: min(max(_x.Y, _lo.Y), _hi.Y), Z: min(max(_x.Z, _lo.Z), _hi.Z), W: min(max(_x.W, _lo.W), _hi.W)} }()", x, lo, hi)
			}
			return fmt.Sprintf("func() Vec4f { _x, _lo, _hi := %s, %s, %s; return Vec4f{X: min(max(_x.X, _lo.X), _hi.X), Y: min(max(_x.Y, _lo.Y), _hi.Y), Z: min(max(_x.Z, _lo.Z), _hi.Z), W: min(max(_x.W, _lo.W), _hi.W)} }()", x, lo, hi)
		}
	case "hsum":
		if len(ex.Args) == 1 {
			v := renderGoExpr(ex.Args[0], sc)
			if isInt {
				return fmt.Sprintf("func() int32 { _v := %s; return (_v.X + _v.Y) + (_v.Z + _v.W) }()", v)
			}
			return fmt.Sprintf("func() float32 { _v := %s; return float32(float32(_v.X+_v.Y)+float32(_v.Z+_v.W)) }()", v)
		}
	case "lane0":
		if len(ex.Args) == 1 {
			return fmt.Sprintf("(%s).X", renderGoExpr(ex.Args[0], sc))
		}
	case "lane1":
		if len(ex.Args) == 1 {
			return fmt.Sprintf("(%s).Y", renderGoExpr(ex.Args[0], sc))
		}
	case "lane2":
		if len(ex.Args) == 1 {
			return fmt.Sprintf("(%s).Z", renderGoExpr(ex.Args[0], sc))
		}
	case "lane3":
		if len(ex.Args) == 1 {
			return fmt.Sprintf("(%s).W", renderGoExpr(ex.Args[0], sc))
		}
	case "abs_f32":
		return fmt.Sprintf("math.Float32frombits(math.Float32bits(float32(%s)) & 0x7fffffff)", renderGoExpr(ex.Args[0], sc))
	case "sqrt_f32":
		return fmt.Sprintf("float32(math.Sqrt(float64(%s)))", renderGoExpr(ex.Args[0], sc))
	}
	return ""
}

const pureGoStrParseI64Helper = `func kdPureStrParseI64(s string) OptI64 {
	if len(s) == 0 {
		return OptI64{}
	}
	i := 0
	neg := false
	if s[0] == '-' {
		neg = true
		i = 1
	} else if s[0] == '+' {
		i = 1
	}
	if i >= len(s) {
		return OptI64{}
	}
	var limit uint64 = 9223372036854775807
	if neg {
		limit = 9223372036854775808
	}
	var acc uint64
	for ; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return OptI64{}
		}
		d := uint64(c - '0')
		if acc > (limit-d)/10 {
			return OptI64{}
		}
		acc = acc*10 + d
	}
	if neg {
		if acc == 9223372036854775808 {
			return OptI64{Val: -9223372036854775808, Valid: true}
		}
		return OptI64{Val: -int64(acc), Valid: true}
	}
	return OptI64{Val: int64(acc), Valid: true}
}

`

const pureGoMoneyMulBpsHelper = `func kdPureMoneyMulBps(m, bps int64) int64 {
	neg := (m < 0) != (bps < 0)
	var um, ub uint64
	if m < 0 {
		um = uint64(^m) + 1
	} else {
		um = uint64(m)
	}
	if bps < 0 {
		ub = uint64(^bps) + 1
	} else {
		ub = uint64(bps)
	}
	hi, lo := bits.Mul64(um, ub)
	lo, carry := bits.Add64(lo, 5000, 0)
	hi += carry
	qHi, rem := bits.Div64(0, hi, 10000)
	qLo, _ := bits.Div64(rem, lo, 10000)
	if qHi != 0 {
		panic("kuda: money_mul_bps overflow")
	}
	if neg {
		return -int64(qLo)
	}
	return int64(qLo)
}

`

const pureGoArenaAllocHelper = `func kdPureArenaAlloc(buf []byte, pos *uintptr, n uintptr) []byte {
	off := (*pos + 15) &^ 15
	if off > uintptr(len(buf)) || n > uintptr(len(buf))-off {
		panic("kuda: arena capacity exhausted")
	}
	end := off + n
	*pos = end
	return buf[off:end:end]
}

`

const pureGoCancelHelper = `var (
	kdCancelSeq   atomic.Uint64
	kdCancelSlots [4096]atomic.Bool
)

func kdCancelToken() uint64 {
	tok := kdCancelSeq.Add(1)
	slot := (tok - 1) & 4095
	kdCancelSlots[slot].Store(false)
	return tok
}

func kdCancelTrigger(tok uint64) {
	if tok == 0 {
		return
	}
	kdCancelSlots[(tok-1)&4095].Store(true)
}

func kdCancelIsCancelled(tok uint64) bool {
	if tok == 0 {
		return false
	}
	return kdCancelSlots[(tok-1)&4095].Load()
}

`

const pureGoDiskBudgetHelper = `var (
	kdDiskWriteLimit   atomic.Uint64
	kdDiskBytesWritten atomic.Uint64
)

`
