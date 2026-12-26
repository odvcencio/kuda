package frontend

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// registerStructDeriveSigs registers the callable signatures of synthesized
// `@derive(Eq, Debug, Json, Wire)` helpers for struct def in c.cf.FnSigs so
// user code can call them with full static type checking.
// Synthesized helpers stay Pub=false so target DCE drops them unless called.
func (c *checker) registerStructDeriveSigs(s *ir.StructDef) {
	if s == nil || len(s.Derives) == 0 {
		return
	}
	stTy := ir.StructType(s.Name)
	for _, drv := range s.Derives {
		switch drv {
		case "Eq":
			name := s.Name + "_eq"
			if _, exists := c.cf.FnSigs[name]; !exists {
				c.cf.FnSigs[name] = &FnSig{
					Name:    name,
					Targets: ir.TargetAll,
					Params: []ir.Local{
						{ID: 0, Name: "a", RawName: "a", Type: stTy, IsParam: true},
						{ID: 1, Name: "b", RawName: "b", Type: stTy, IsParam: true},
					},
					Ret:    ir.TyBool,
					Attrs:  []string{"derive:Eq"},
					Pos:    s.Pos,
					EndPos: s.Pos,
				}
			}
		case "Wire":
			if szName := s.Name + "_wire_size"; !c.hasFnSig(szName) {
				c.cf.FnSigs[szName] = &FnSig{
					Name:    szName,
					Targets: ir.TargetAll,
					Ret:     ir.TyU32,
					Attrs:   []string{"derive:Wire"},
					Pos:     s.Pos,
					EndPos:  s.Pos,
				}
			}
			if alName := s.Name + "_wire_align"; !c.hasFnSig(alName) {
				c.cf.FnSigs[alName] = &FnSig{
					Name:    alName,
					Targets: ir.TargetAll,
					Ret:     ir.TyU32,
					Attrs:   []string{"derive:Wire"},
					Pos:     s.Pos,
					EndPos:  s.Pos,
				}
			}
			constName := strings.ToUpper(sanitizeIdent(s.Name)) + "_WIRE_SIZE"
			if _, exists := c.cf.Consts[constName]; !exists {
				cd := &ir.ConstDef{
					Name:   constName,
					Type:   ir.TyUsize,
					ValU64: uint64(s.Size),
					ValI64: int64(s.Size),
					Pos:    s.Pos,
				}
				c.cf.Consts[constName] = cd
				c.cf.ConstOrder = append(c.cf.ConstOrder, cd)
			}
		case "Debug":
			if dbgName := s.Name + "_debug"; !c.hasFnSig(dbgName) {
				c.cf.FnSigs[dbgName] = &FnSig{
					Name:    dbgName,
					Targets: ir.TargetAll,
					Ret:     ir.TyStr,
					Attrs:   []string{"derive:Debug"},
					Pos:     s.Pos,
					EndPos:  s.Pos,
				}
			}
			if dfName := s.Name + "_debug_fields"; !c.hasFnSig(dfName) {
				c.cf.FnSigs[dfName] = &FnSig{
					Name:    dfName,
					Targets: ir.TargetAll,
					Ret:     ir.TyUsize,
					Attrs:   []string{"derive:Debug"},
					Pos:     s.Pos,
					EndPos:  s.Pos,
				}
			}
		case "Json":
			if jsName := s.Name + "_to_json"; !c.hasFnSig(jsName) {
				c.cf.FnSigs[jsName] = &FnSig{
					Name:    jsName,
					Targets: ir.TargetAll,
					Params: []ir.Local{
						{ID: 0, Name: "v", RawName: "v", Type: stTy, IsParam: true},
						{ID: 1, Name: "out", RawName: "out", Type: ir.TySliceMutU8, IsParam: true, Mutable: true},
					},
					Ret:    ir.TyUsize,
					Attrs:  []string{"derive:Json"},
					Pos:    s.Pos,
					EndPos: s.Pos,
				}
			}
			if scName := s.Name + "_json_schema"; !c.hasFnSig(scName) {
				c.cf.FnSigs[scName] = &FnSig{
					Name:    scName,
					Targets: ir.TargetAll,
					Ret:     ir.TyStr,
					Attrs:   []string{"derive:Json"},
					Pos:     s.Pos,
					EndPos:  s.Pos,
				}
			}
		}
	}
}

func (c *checker) registerEnumDeriveSigs(e *ir.EnumDef) {
	if e == nil || len(e.Derives) == 0 {
		return
	}
	enTy := ir.EnumType(e.Name, e.Repr)
	for _, drv := range e.Derives {
		switch drv {
		case "Eq":
			name := e.Name + "_eq"
			if !c.hasFnSig(name) {
				c.cf.FnSigs[name] = &FnSig{
					Name:    name,
					Targets: ir.TargetAll,
					Params: []ir.Local{
						{ID: 0, Name: "a", RawName: "a", Type: enTy, IsParam: true},
						{ID: 1, Name: "b", RawName: "b", Type: enTy, IsParam: true},
					},
					Ret:    ir.TyBool,
					Attrs:  []string{"derive:Eq"},
					Pos:    e.Pos,
					EndPos: e.Pos,
				}
			}
		case "Debug":
			if dbgName := e.Name + "_debug"; !c.hasFnSig(dbgName) {
				c.cf.FnSigs[dbgName] = &FnSig{
					Name:    dbgName,
					Targets: ir.TargetAll,
					Params: []ir.Local{
						{ID: 0, Name: "v", RawName: "v", Type: enTy, IsParam: true},
					},
					Ret:    ir.TyStr,
					Attrs:  []string{"derive:Debug"},
					Pos:    e.Pos,
					EndPos: e.Pos,
				}
			}
			if dfName := e.Name + "_debug_fields"; !c.hasFnSig(dfName) {
				c.cf.FnSigs[dfName] = &FnSig{
					Name:    dfName,
					Targets: ir.TargetAll,
					Ret:     ir.TyUsize,
					Attrs:   []string{"derive:Debug"},
					Pos:     e.Pos,
					EndPos:  e.Pos,
				}
			}
		case "Json":
			if jsName := e.Name + "_to_json"; !c.hasFnSig(jsName) {
				c.cf.FnSigs[jsName] = &FnSig{
					Name:    jsName,
					Targets: ir.TargetAll,
					Params: []ir.Local{
						{ID: 0, Name: "v", RawName: "v", Type: enTy, IsParam: true},
						{ID: 1, Name: "out", RawName: "out", Type: ir.TySliceMutU8, IsParam: true, Mutable: true},
					},
					Ret:    ir.TyUsize,
					Attrs:  []string{"derive:Json"},
					Pos:    e.Pos,
					EndPos: e.Pos,
				}
			}
		}
	}
}

func (c *checker) hasFnSig(name string) bool {
	_, ok := c.cf.FnSigs[name]
	return ok
}

// synthesizeDeriveFuncs builds real executable ir.Func implementations for all
// `@derive(Eq, Debug, Json, Wire)` annotations on structs and enums (including
// monomorphized generic instantiations).
func (l *lowerer) synthesizeDeriveFuncs() {
	existing := make(map[string]bool, len(l.mod.Funcs))
	for _, fn := range l.mod.Funcs {
		existing[fn.Name] = true
	}
	addFn := func(fn *ir.Func) {
		if fn == nil || existing[fn.Name] {
			return
		}
		existing[fn.Name] = true
		fn.SigDigest = computeFuncSigDigest(fn)
		fn.BodyDigest = computeFuncBodyDigest(fn)
		l.mod.Funcs = append(l.mod.Funcs, fn)
	}

	for _, s := range l.cf.StructOrder {
		if len(s.Derives) == 0 {
			continue
		}
		for _, drv := range s.Derives {
			switch drv {
			case "Eq":
				addFn(l.synthStructEq(s))
			case "Wire":
				addFn(l.synthConstU32Fn(s.Name+"_wire_size", s.Size, s.Pos, "derive:Wire"))
				addFn(l.synthConstU32Fn(s.Name+"_wire_align", s.Align, s.Pos, "derive:Wire"))
			case "Debug":
				addFn(l.synthConstStrFn(s.Name+"_debug", structDebugSummary(s), s.Pos, "derive:Debug"))
				addFn(l.synthConstUsizeFn(s.Name+"_debug_fields", uint64(len(s.Fields)), s.Pos, "derive:Debug"))
			case "Json":
				addFn(l.synthStructToJSON(s))
				addFn(l.synthConstStrFn(s.Name+"_json_schema", structJSONSchema(s), s.Pos, "derive:Json"))
			}
		}
	}

	for _, e := range l.cf.EnumOrder {
		if len(e.Derives) == 0 {
			continue
		}
		for _, drv := range e.Derives {
			switch drv {
			case "Eq":
				addFn(l.synthEnumEq(e))
			case "Debug":
				addFn(l.synthEnumDebug(e))
				addFn(l.synthConstUsizeFn(e.Name+"_debug_fields", uint64(len(e.Variants)), e.Pos, "derive:Debug"))
			case "Json":
				addFn(l.synthEnumToJSON(e))
			}
		}
	}
}

func (l *lowerer) synthConstU32Fn(name string, val uint32, pos ir.Pos, attr string) *ir.Func {
	return &ir.Func{
		Name:    name,
		Targets: ir.TargetAll,
		Pos:     pos,
		EndPos:  pos,
		Ret:     ir.TyU32,
		Attrs:   []string{attr},
		Body: []ir.Stmt{
			&ir.Return{Pos: pos, Val: &ir.ConstInt{Ty: ir.TyU32, Val: uint64(val)}},
		},
	}
}

func (l *lowerer) synthConstUsizeFn(name string, val uint64, pos ir.Pos, attr string) *ir.Func {
	return &ir.Func{
		Name:    name,
		Targets: ir.TargetAll,
		Pos:     pos,
		EndPos:  pos,
		Ret:     ir.TyUsize,
		Attrs:   []string{attr},
		Body: []ir.Stmt{
			&ir.Return{Pos: pos, Val: &ir.ConstInt{Ty: ir.TyUsize, Val: val}},
		},
	}
}

func (l *lowerer) synthConstStrFn(name, text string, pos ir.Pos, attr string) *ir.Func {
	off := l.mod.AddData([]byte(text))
	return &ir.Func{
		Name:    name,
		Targets: ir.TargetAll,
		Pos:     pos,
		EndPos:  pos,
		Ret:     ir.TyStr,
		Attrs:   []string{attr},
		Body: []ir.Stmt{
			&ir.Return{Pos: pos, Val: &ir.ConstStr{Val: text, DataOff: off}},
		},
	}
}

func (l *lowerer) synthStructEq(s *ir.StructDef) *ir.Func {
	stTy := ir.StructType(s.Name)
	a := &ir.LocalGet{LocalID: 0, Ty: stTy}
	b := &ir.LocalGet{LocalID: 1, Ty: stTy}

	var expr ir.Expr
	for _, f := range s.Fields {
		fa := &ir.FieldGet{Base: a, Field: f.Name, Offset: f.Offset, Ty: f.Type}
		fb := &ir.FieldGet{Base: b, Field: f.Name, Offset: f.Offset, Ty: f.Type}
		cmp := l.buildEqExpr(fa, fb, f.Type, 0)
		if expr == nil {
			expr = cmp
		} else {
			expr = &ir.Binary{Op: "&&", Left: expr, Right: cmp, Ty: ir.TyBool}
		}
	}
	if expr == nil {
		expr = &ir.ConstBool{Val: true}
	}
	return &ir.Func{
		Name:    s.Name + "_eq",
		Targets: ir.TargetAll,
		Pos:     s.Pos,
		EndPos:  s.Pos,
		Params: []ir.Local{
			{ID: 0, Name: "a", RawName: "a", Type: stTy, IsParam: true},
			{ID: 1, Name: "b", RawName: "b", Type: stTy, IsParam: true},
		},
		Ret:   ir.TyBool,
		Attrs: []string{"derive:Eq"},
		Body: []ir.Stmt{
			&ir.Return{Pos: s.Pos, Val: expr},
		},
	}
}

func (l *lowerer) buildEqExpr(fa, fb ir.Expr, ty ir.Type, depth int) ir.Expr {
	if ty.Kind == ir.TypeStruct && depth < 8 {
		if sub, ok := l.cf.Structs[ty.Name]; ok {
			// If nested struct has its own @derive(Eq), delegate directly.
			for _, d := range sub.Derives {
				if d == "Eq" {
					return &ir.Call{FuncName: sub.Name + "_eq", Args: []ir.Expr{fa, fb}, Ty: ir.TyBool}
				}
			}
			// Otherwise compare fields inline.
			var combined ir.Expr
			for _, sf := range sub.Fields {
				subCmp := l.buildEqExpr(
					&ir.FieldGet{Base: fa, Field: sf.Name, Offset: sf.Offset, Ty: sf.Type},
					&ir.FieldGet{Base: fb, Field: sf.Name, Offset: sf.Offset, Ty: sf.Type},
					sf.Type,
					depth+1,
				)
				if combined == nil {
					combined = subCmp
				} else {
					combined = &ir.Binary{Op: "&&", Left: combined, Right: subCmp, Ty: ir.TyBool}
				}
			}
			if combined != nil {
				return combined
			}
			return &ir.ConstBool{Val: true}
		}
	}
	if ty.Kind == ir.TypeEnum {
		if ed, ok := l.cf.Enums[ty.Name]; ok && ed.HasPayload {
			tagTy := ir.Type{Kind: ed.Repr}
			return &ir.Binary{
				Op:    "==",
				Left:  &ir.TagOf{Val: fa, Ty: tagTy},
				Right: &ir.TagOf{Val: fb, Ty: tagTy},
				Ty:    ir.TyBool,
			}
		}
	}
	return &ir.Binary{Op: "==", Left: fa, Right: fb, Ty: ir.TyBool}
}

func (l *lowerer) synthEnumEq(e *ir.EnumDef) *ir.Func {
	enTy := ir.EnumType(e.Name, e.Repr)
	a := &ir.LocalGet{LocalID: 0, Ty: enTy}
	b := &ir.LocalGet{LocalID: 1, Ty: enTy}
	var cond ir.Expr
	if e.HasPayload {
		tagTy := ir.Type{Kind: e.Repr}
		cond = &ir.Binary{
			Op:    "==",
			Left:  &ir.TagOf{Val: a, Ty: tagTy},
			Right: &ir.TagOf{Val: b, Ty: tagTy},
			Ty:    ir.TyBool,
		}
	} else {
		reprTy := ir.Type{Kind: e.Repr}
		cond = &ir.Binary{
			Op:    "==",
			Left:  &ir.Cast{Src: a, DstTy: reprTy},
			Right: &ir.Cast{Src: b, DstTy: reprTy},
			Ty:    ir.TyBool,
		}
	}
	return &ir.Func{
		Name:    e.Name + "_eq",
		Targets: ir.TargetAll,
		Pos:     e.Pos,
		EndPos:  e.Pos,
		Params: []ir.Local{
			{ID: 0, Name: "a", RawName: "a", Type: enTy, IsParam: true},
			{ID: 1, Name: "b", RawName: "b", Type: enTy, IsParam: true},
		},
		Ret:   ir.TyBool,
		Attrs: []string{"derive:Eq"},
		Body: []ir.Stmt{
			&ir.Return{Pos: e.Pos, Val: cond},
		},
	}
}

func (l *lowerer) synthEnumDebug(e *ir.EnumDef) *ir.Func {
	enTy := ir.EnumType(e.Name, e.Repr)
	var scrut ir.Expr = &ir.LocalGet{LocalID: 0, Ty: enTy}
	if e.HasPayload {
		scrut = &ir.TagOf{Val: scrut, Ty: ir.Type{Kind: e.Repr}}
	}
	sw := &ir.Switch{Pos: e.Pos, Scrutinee: scrut}
	for _, v := range e.Variants {
		label := e.Name + "::" + v.Name
		off := l.mod.AddData([]byte(label))
		sw.Cases = append(sw.Cases, ir.SwitchCase{
			TagValues: []int64{v.Discriminant},
			Body:      []ir.Stmt{&ir.Return{Pos: e.Pos, Val: &ir.ConstStr{Val: label, DataOff: off}}},
		})
	}
	fallback := e.Name + "::unknown"
	off := l.mod.AddData([]byte(fallback))
	sw.Default = []ir.Stmt{&ir.Return{Pos: e.Pos, Val: &ir.ConstStr{Val: fallback, DataOff: off}}}

	return &ir.Func{
		Name:    e.Name + "_debug",
		Targets: ir.TargetAll,
		Pos:     e.Pos,
		EndPos:  e.Pos,
		Params:  []ir.Local{{ID: 0, Name: "v", RawName: "v", Type: enTy, IsParam: true}},
		Ret:     ir.TyStr,
		Attrs:   []string{"derive:Debug"},
		Body:    []ir.Stmt{sw},
	}
}

func (l *lowerer) synthEnumToJSON(e *ir.EnumDef) *ir.Func {
	enTy := ir.EnumType(e.Name, e.Repr)
	fn := &ir.Func{
		Name:    e.Name + "_to_json",
		Targets: ir.TargetAll,
		Pos:     e.Pos,
		EndPos:  e.Pos,
		Params: []ir.Local{
			{ID: 0, Name: "v", RawName: "v", Type: enTy, IsParam: true},
			{ID: 1, Name: "out", RawName: "out", Type: ir.TySliceMutU8, IsParam: true, Mutable: true},
		},
		Ret:   ir.TyUsize,
		Attrs: []string{"derive:Json"},
	}
	outRef := &ir.LocalGet{LocalID: 1, Ty: ir.TySliceMutU8}
	posID := 2
	fn.Locals = append(fn.Locals, ir.Local{ID: posID, Name: "pos_2", RawName: "pos", Type: ir.TyUsize, Mutable: true})
	posRef := &ir.LocalGet{LocalID: posID, Ty: ir.TyUsize}

	var scrut ir.Expr = &ir.LocalGet{LocalID: 0, Ty: enTy}
	if e.HasPayload {
		scrut = &ir.TagOf{Val: scrut, Ty: ir.Type{Kind: e.Repr}}
	}
	sw := &ir.Switch{Pos: e.Pos, Scrutinee: scrut}
	for _, v := range e.Variants {
		lit := `"` + v.Name + `"`
		sw.Cases = append(sw.Cases, ir.SwitchCase{
			TagValues: []int64{v.Discriminant},
			Body:      emitAppendLiteral(e.Pos, outRef, posID, posRef, lit),
		})
	}
	sw.Default = emitAppendLiteral(e.Pos, outRef, posID, posRef, `"unknown"`)

	fn.Body = append(fn.Body, &ir.LocalSet{Pos: e.Pos, LocalID: posID, Val: &ir.ConstInt{Ty: ir.TyUsize, Val: 0}})
	fn.Body = append(fn.Body, sw)
	fn.Body = append(fn.Body, &ir.Return{Pos: e.Pos, Val: posRef})
	return fn
}

// synthStructToJSON synthesizes a zero-alloc, bounds-checked pure-MIR JSON
// serializer: `fn <Struct>_to_json(v: <Struct>, out: []mut u8) -> usize`.
func (l *lowerer) synthStructToJSON(s *ir.StructDef) *ir.Func {
	stTy := ir.StructType(s.Name)
	fn := &ir.Func{
		Name:    s.Name + "_to_json",
		Targets: ir.TargetAll,
		Pos:     s.Pos,
		EndPos:  s.Pos,
		Params: []ir.Local{
			{ID: 0, Name: "v", RawName: "v", Type: stTy, IsParam: true},
			{ID: 1, Name: "out", RawName: "out", Type: ir.TySliceMutU8, IsParam: true, Mutable: true},
		},
		Ret:   ir.TyUsize,
		Attrs: []string{"derive:Json"},
	}

	nextID := 2
	allocLoc := func(name string, ty ir.Type) (int, *ir.LocalGet) {
		id := nextID
		nextID++
		fn.Locals = append(fn.Locals, ir.Local{ID: id, Name: fmt.Sprintf("%s_%d", name, id), RawName: name, Type: ty, Mutable: true})
		return id, &ir.LocalGet{LocalID: id, Ty: ty}
	}

	vRef := &ir.LocalGet{LocalID: 0, Ty: stTy}
	outRef := &ir.LocalGet{LocalID: 1, Ty: ir.TySliceMutU8}
	posID, posRef := allocLoc("pos", ir.TyUsize)
	uvID, uvRef := allocLoc("uv", ir.TyU64)
	tmpID, tmpRef := allocLoc("tmp", ir.TyU64)
	lenID, lenRef := allocLoc("dlen", ir.TyUsize)
	iID, iRef := allocLoc("idx", ir.TyUsize)
	digitsID, digitsRef := allocLoc("digits", ir.ArrayOf(ir.TyU8, 24))
	sIdxID, sIdxRef := allocLoc("si", ir.TyUsize)
	sLenID, sLenRef := allocLoc("slen", ir.TyUsize)

	var body []ir.Stmt
	body = append(body, &ir.LocalSet{Pos: s.Pos, LocalID: posID, Val: &ir.ConstInt{Ty: ir.TyUsize, Val: 0}})
	body = append(body, emitAppendLiteral(s.Pos, outRef, posID, posRef, "{")...)

	for fi, f := range s.Fields {
		prefix := `"` + f.Name + `":`
		if fi > 0 {
			prefix = `,` + prefix
		}
		body = append(body, emitAppendLiteral(s.Pos, outRef, posID, posRef, prefix)...)
		fv := &ir.FieldGet{Base: vRef, Field: f.Name, Offset: f.Offset, Ty: f.Type}

		switch {
		case f.Type.Kind == ir.TypeBool:
			body = append(body, &ir.If{
				Pos:  s.Pos,
				Cond: fv,
				Then: emitAppendLiteral(s.Pos, outRef, posID, posRef, "true"),
				Else: emitAppendLiteral(s.Pos, outRef, posID, posRef, "false"),
			})
		case f.Type.Kind == ir.TypeStr:
			body = append(body, emitAppendLiteral(s.Pos, outRef, posID, posRef, `"`)...)
			body = append(body, &ir.LocalSet{Pos: s.Pos, LocalID: sLenID, Val: &ir.SliceLen{Slice: fv}})
			body = append(body, &ir.LocalSet{Pos: s.Pos, LocalID: sIdxID, Val: &ir.ConstInt{Ty: ir.TyUsize, Val: 0}})
			body = append(body, &ir.While{
				Pos:  s.Pos,
				Cond: &ir.Binary{Op: "<", Left: sIdxRef, Right: sLenRef, Ty: ir.TyBool},
				Body: []ir.Stmt{
					&ir.If{
						Pos:  s.Pos,
						Cond: &ir.Binary{Op: "<", Left: posRef, Right: &ir.SliceLen{Slice: outRef}, Ty: ir.TyBool},
						Then: []ir.Stmt{
							&ir.IndexSet{Pos: s.Pos, Base: outRef, Index: posRef, Val: &ir.IndexGet{Base: fv, Index: sIdxRef, Ty: ir.TyU8}},
							&ir.LocalSet{Pos: s.Pos, LocalID: posID, Val: &ir.Binary{Op: "+", Left: posRef, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 1}, Ty: ir.TyUsize}},
						},
					},
					&ir.LocalSet{Pos: s.Pos, LocalID: sIdxID, Val: &ir.Binary{Op: "+", Left: sIdxRef, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 1}, Ty: ir.TyUsize}},
				},
			})
			body = append(body, emitAppendLiteral(s.Pos, outRef, posID, posRef, `"`)...)
		case f.Type.IsInteger():
			if f.Type.IsSigned() {
				body = append(body, &ir.If{
					Pos:  s.Pos,
					Cond: &ir.Binary{Op: "<", Left: &ir.Cast{Src: fv, DstTy: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 0}, Ty: ir.TyBool},
					Then: append(
						emitAppendLiteral(s.Pos, outRef, posID, posRef, "-"),
						&ir.LocalSet{Pos: s.Pos, LocalID: uvID, Val: &ir.Binary{
							Op:    "-",
							Left:  &ir.ConstInt{Ty: ir.TyU64, Val: 0},
							Right: &ir.Cast{Src: &ir.Cast{Src: fv, DstTy: ir.TyI64}, DstTy: ir.TyU64},
							Ty:    ir.TyU64,
						}},
					),
					Else: []ir.Stmt{
						&ir.LocalSet{Pos: s.Pos, LocalID: uvID, Val: &ir.Cast{Src: fv, DstTy: ir.TyU64}},
					},
				})
			} else {
				body = append(body, &ir.LocalSet{Pos: s.Pos, LocalID: uvID, Val: &ir.Cast{Src: fv, DstTy: ir.TyU64}})
			}
			body = append(body, emitFormatU64(s.Pos, outRef, posID, posRef, uvRef, tmpID, tmpRef, lenID, lenRef, iID, iRef, digitsID, digitsRef)...)
		default:
			body = append(body, emitAppendLiteral(s.Pos, outRef, posID, posRef, "null")...)
		}
	}

	body = append(body, emitAppendLiteral(s.Pos, outRef, posID, posRef, "}")...)
	body = append(body, &ir.Return{Pos: s.Pos, Val: posRef})
	fn.Body = body
	return fn
}

func emitAppendLiteral(pos ir.Pos, outRef *ir.LocalGet, posID int, posRef *ir.LocalGet, lit string) []ir.Stmt {
	stmts := make([]ir.Stmt, 0, len(lit))
	for i := 0; i < len(lit); i++ {
		stmts = append(stmts, &ir.If{
			Pos:  pos,
			Cond: &ir.Binary{Op: "<", Left: posRef, Right: &ir.SliceLen{Slice: outRef}, Ty: ir.TyBool},
			Then: []ir.Stmt{
				&ir.IndexSet{Pos: pos, Base: outRef, Index: posRef, Val: &ir.ConstInt{Ty: ir.TyU8, Val: uint64(lit[i])}},
				&ir.LocalSet{Pos: pos, LocalID: posID, Val: &ir.Binary{Op: "+", Left: posRef, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 1}, Ty: ir.TyUsize}},
			},
		})
	}
	return stmts
}

func emitFormatU64(
	pos ir.Pos, outRef *ir.LocalGet, posID int, posRef *ir.LocalGet,
	uvRef *ir.LocalGet, tmpID int, tmpRef *ir.LocalGet,
	lenID int, lenRef *ir.LocalGet, iID int, iRef *ir.LocalGet,
	_ int, digitsRef *ir.LocalGet,
) []ir.Stmt {
	ten := &ir.ConstInt{Ty: ir.TyU64, Val: 10}
	zeroU64 := &ir.ConstInt{Ty: ir.TyU64, Val: 0}
	zeroSz := &ir.ConstInt{Ty: ir.TyUsize, Val: 0}
	oneSz := &ir.ConstInt{Ty: ir.TyUsize, Val: 1}
	return []ir.Stmt{
		&ir.If{
			Pos:  pos,
			Cond: &ir.Binary{Op: "==", Left: uvRef, Right: zeroU64, Ty: ir.TyBool},
			Then: emitAppendLiteral(pos, outRef, posID, posRef, "0"),
			Else: []ir.Stmt{
				&ir.LocalSet{Pos: pos, LocalID: tmpID, Val: uvRef},
				&ir.LocalSet{Pos: pos, LocalID: lenID, Val: zeroSz},
				&ir.While{
					Pos:  pos,
					Cond: &ir.Binary{Op: ">", Left: tmpRef, Right: zeroU64, Ty: ir.TyBool},
					Body: []ir.Stmt{
						&ir.IndexSet{
							Pos:   pos,
							Base:  digitsRef,
							Index: lenRef,
							Val: &ir.Cast{
								Src:   &ir.Binary{Op: "+", Left: &ir.ConstInt{Ty: ir.TyU64, Val: '0'}, Right: &ir.Binary{Op: "%", Left: tmpRef, Right: ten, Ty: ir.TyU64}, Ty: ir.TyU64},
								DstTy: ir.TyU8,
							},
						},
						&ir.LocalSet{Pos: pos, LocalID: tmpID, Val: &ir.Binary{Op: "/", Left: tmpRef, Right: ten, Ty: ir.TyU64}},
						&ir.LocalSet{Pos: pos, LocalID: lenID, Val: &ir.Binary{Op: "+", Left: lenRef, Right: oneSz, Ty: ir.TyUsize}},
					},
				},
				&ir.LocalSet{Pos: pos, LocalID: iID, Val: lenRef},
				&ir.While{
					Pos:  pos,
					Cond: &ir.Binary{Op: ">", Left: iRef, Right: zeroSz, Ty: ir.TyBool},
					Body: []ir.Stmt{
						&ir.LocalSet{Pos: pos, LocalID: iID, Val: &ir.Binary{Op: "-", Left: iRef, Right: oneSz, Ty: ir.TyUsize}},
						&ir.If{
							Pos:  pos,
							Cond: &ir.Binary{Op: "<", Left: posRef, Right: &ir.SliceLen{Slice: outRef}, Ty: ir.TyBool},
							Then: []ir.Stmt{
								&ir.IndexSet{Pos: pos, Base: outRef, Index: posRef, Val: &ir.IndexGet{Base: digitsRef, Index: iRef, Ty: ir.TyU8}},
								&ir.LocalSet{Pos: pos, LocalID: posID, Val: &ir.Binary{Op: "+", Left: posRef, Right: oneSz, Ty: ir.TyUsize}},
							},
						},
					},
				},
			},
		},
	}
}

func structDebugSummary(s *ir.StructDef) string {
	var b strings.Builder
	b.WriteString(s.Name)
	b.WriteString(" { ")
	for i, f := range s.Fields {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%s: %s", f.Name, f.Type)
	}
	b.WriteString(" }")
	return b.String()
}

func structJSONSchema(s *ir.StructDef) string {
	var b strings.Builder
	fmt.Fprintf(&b, `{"type":%q,"size":%d,"align":%d,"fields":[`, s.Name, s.Size, s.Align)
	for i, f := range s.Fields {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"name":%q,"type":%q,"offset":%d,"size":%d}`, f.Name, f.Type.String(), f.Offset, f.Size)
	}
	b.WriteString(`]}`)
	return b.String()
}
