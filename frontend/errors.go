package frontend

import (
	"fmt"
	"sort"
	"strings"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/ir"
)

// ErrorVariantTag describes one canonical flattened error member inside an
// unboxed `T ! (A | B | ...)` error union. Tag 0 is always reserved for Ok.
type ErrorVariantTag struct {
	Name    string   `json:"name"`
	Tag     uint32   `json:"tag"`
	Size    uint32   `json:"size"`
	Align   uint32   `json:"align"`
	TypeRef *TypeRef `json:"-"`
	IRType  ir.Type  `json:"ir_type"`
}

// ErrorUnionLayout holds the canonical zero-heap tagged-union layout of a
// single `T ! E` or `T ! (A | B | ...)` type.
type ErrorUnionLayout struct {
	Key          string            `json:"key"`
	OkType       string            `json:"ok_type"`
	OkIRType     ir.Type           `json:"ok_ir_type"`
	Variants     []ErrorVariantTag `json:"variants"`
	TagType      string            `json:"tag_type"` // "uint8_t" (<=255) or "uint32_t"
	TagSize      uint32            `json:"tag_size"`
	PayloadSize  uint32            `json:"payload_size"`
	PayloadAlign uint32            `json:"payload_align"`
	TotalSize    uint32            `json:"total_size"`
	TotalAlign   uint32            `json:"total_align"`
	Pos          ir.Pos            `json:"pos,omitempty"`
}

// HasVariant reports whether name is present in this error union set.
func (l *ErrorUnionLayout) HasVariant(name string) bool {
	if l == nil {
		return false
	}
	for _, v := range l.Variants {
		if v.Name == name {
			return true
		}
	}
	return false
}

// VariantTag returns the canonical outer tag (1..N) for member name.
func (l *ErrorUnionLayout) VariantTag(name string) (uint32, bool) {
	if l == nil {
		return 0, false
	}
	for _, v := range l.Variants {
		if v.Name == name {
			return v.Tag, true
		}
	}
	return 0, false
}

// CanonicalKey returns the sorted pipe-joined key used as ir.TypeErrorSet.Name.
func (l *ErrorUnionLayout) CanonicalKey() string {
	if l == nil {
		return ""
	}
	return strings.Join(l.VariantNames(), "|")
}

// ToErrorSetDef converts this layout into an ir.ErrorSetDef for Typed MIR.
func (l *ErrorUnionLayout) ToErrorSetDef() *ir.ErrorSetDef {
	if l == nil {
		return nil
	}
	def := &ir.ErrorSetDef{
		Name:    l.CanonicalKey(),
		Members: make([]ir.Type, len(l.Variants)),
		Tags:    make([]uint32, len(l.Variants)),
	}
	for i, v := range l.Variants {
		def.Members[i] = v.IRType
		def.Tags[i] = v.Tag
	}
	return def
}

// VariantNames returns the canonically sorted variant names.
func (l *ErrorUnionLayout) VariantNames() []string {
	if l == nil {
		return nil
	}
	out := make([]string, len(l.Variants))
	for i, v := range l.Variants {
		out[i] = v.Name
	}
	return out
}

// ErrorWidening records one `?` propagation check from source error set to caller error set.
type ErrorWidening struct {
	Func  string   `json:"func"`
	From  []string `json:"from"`
	To    []string `json:"to"`
	Valid bool     `json:"valid"`
	Pos   ir.Pos   `json:"pos,omitempty"`
}

// ErrorUnionInfo holds all resolved unboxed error unions and widening checks for a File.
type ErrorUnionInfo struct {
	Unions         map[string]*ErrorUnionLayout `json:"unions"`
	FuncUnions     map[string]*ErrorUnionLayout `json:"func_unions"`
	WideningChecks []ErrorWidening              `json:"widening_checks,omitempty"`
}

// CheckErrorUnions resolves `T ! E` and `T ! (A | B | ...)` unboxed error unions
// into canonical sorted tag sets (tag 0 = Ok, tags 1..N = sorted deduplicated
// error members), verifies exhaustive error `match` (KD3201), structural subset
// widening on `?` (KD3202), and rejects discarded unhandled `T ! E` results (KD3203).
func CheckErrorUnions(file *File) (*ErrorUnionInfo, []diag.Diagnostic) {
	info := &ErrorUnionInfo{
		Unions:     make(map[string]*ErrorUnionLayout),
		FuncUnions: make(map[string]*ErrorUnionLayout),
	}
	if file == nil {
		return info, nil
	}

	ec := &errUnionChecker{
		file:    file,
		info:    info,
		aliases: make(map[string]*TypeRef),
		structs: make(map[string]*ir.StructDef),
		enums:   make(map[string]*ir.EnumDef),
	}
	ec.indexTypes()

	// Collect return error unions across top-level functions and impl methods.
	allFns := collectAllFileFuncs(file)
	for _, fn := range allFns {
		if fn.RetType != nil && fn.RetType.Kind == "err_union" && fn.RetType.ErrUnion != nil {
			layout := ec.resolveLayout(fn.RetType.ErrUnion)
			info.FuncUnions[fn.Name] = layout
			info.Unions[layout.Key] = layout
		}
	}
	ec.ensureErrorTraceStruct()

	// Check each function body.
	for _, fn := range allFns {
		ec.checkFunc(fn)
	}
	return info, ec.diags
}

type errUnionChecker struct {
	file        *File
	info        *ErrorUnionInfo
	diags       []diag.Diagnostic
	aliases     map[string]*TypeRef
	structs     map[string]*ir.StructDef
	enums       map[string]*ir.EnumDef
	traceParam  string
	isRealtime  bool
	isLegacyErr bool
}

func (ec *errUnionChecker) ensureErrorTraceStruct() {
	if _, ok := ec.structs["ErrorTrace"]; ok {
		return
	}
	sd := &ir.StructDef{
		Name: "ErrorTrace",
		Fields: []ir.FieldLayout{
			{Name: "bytes", Type: ir.SliceOf(ir.TyU8, true)},
			{Name: "used", Type: ir.TyU32},
			{Name: "truncated", Type: ir.TyBool},
		},
	}
	_ = sd.ComputeLayout(8, ec.structs, ec.enums)
	ec.structs["ErrorTrace"] = sd
}

func (ec *errUnionChecker) errf(pos ir.Pos, code, hint, format string, args ...any) {
	ec.diags = append(ec.diags, diag.Diagnostic{
		Code:     code,
		Severity: diag.SeverityError,
		Line:     pos.Line,
		Col:      pos.Col,
		Message:  fmt.Sprintf(format, args...),
		Hint:     hint,
	})
}

func (ec *errUnionChecker) indexTypes() {
	for _, al := range ec.file.Aliases {
		ec.aliases[al.Name] = al.TypeRef
	}
	for _, ed := range ec.file.Enums {
		repr := ir.TypeU8
		if ed.Repr != "" {
			if t := lookupPrimIRType(ed.Repr); t.Kind != ir.TypeInvalid {
				repr = t.Kind
			}
		}
		def := &ir.EnumDef{Name: ed.Name, Pub: ed.Pub, Repr: repr}
		var nextDisc int64
		for _, v := range ed.Variants {
			ev := ir.EnumVariant{Name: v.Name, Discriminant: nextDisc}
			if lit, ok := v.Discriminant.(*IntLitExpr); ok {
				ev.Discriminant = int64(lit.Val)
			}
			nextDisc = ev.Discriminant + 1
			for _, tt := range v.TupleTypes {
				def.HasPayload = true
				ev.PayloadTypes = append(ev.PayloadTypes, ec.approxIRType(tt))
			}
			for _, rf := range v.RecordFields {
				def.HasPayload = true
				ev.PayloadFields = append(ev.PayloadFields, ir.FieldLayout{Name: rf.Name, Type: ec.approxIRType(rf.TypeRef)})
			}
			def.Variants = append(def.Variants, ev)
		}
		ec.enums[ed.Name] = def
	}
	for _, sd := range ec.file.Structs {
		def := &ir.StructDef{Name: sd.Name, Pub: sd.Pub}
		for _, f := range sd.Fields {
			def.Fields = append(def.Fields, ir.FieldLayout{
				Name: f.Name,
				Type: ec.approxIRType(f.TypeRef),
			})
		}
		ec.structs[sd.Name] = def
	}
	for _, e := range ec.enums {
		_ = e.ComputeLayout(8, ec.structs, ec.enums)
	}
	for pass := 0; pass < 2; pass++ {
		for _, s := range ec.structs {
			_ = s.ComputeLayout(8, ec.structs, ec.enums)
		}
		for _, e := range ec.enums {
			if e.HasPayload {
				_ = e.ComputeLayout(8, ec.structs, ec.enums)
			}
		}
	}
}

func (ec *errUnionChecker) resolveLayout(eu *ErrorUnionType) *ErrorUnionLayout {
	okIR := ec.approxIRType(eu.OkType)
	okSize, okAlign, okKnown := ir.TypeSizeAlign(okIR, 8, ec.structs, ec.enums)
	if !okKnown || okAlign == 0 {
		okSize, okAlign = 8, 8
	}

	// Flatten nested error unions and deduplicate by canonical type name.
	seen := make(map[string]*TypeRef)
	var flatten func(tr *TypeRef)
	flatten = func(tr *TypeRef) {
		if tr == nil {
			return
		}
		if tr.Kind == "err_union" && tr.ErrUnion != nil {
			for _, sub := range tr.ErrUnion.ErrTypes {
				flatten(sub)
			}
			return
		}
		if tr.Kind == "named" {
			if al, ok := ec.aliases[tr.Name]; ok && al != nil {
				if al.Kind == "err_union" && al.ErrUnion != nil {
					for _, sub := range al.ErrUnion.ErrTypes {
						flatten(sub)
					}
					return
				}
			}
		}
		name := tr.String()
		if _, exists := seen[name]; !exists {
			seen[name] = tr
		}
	}
	for _, et := range eu.ErrTypes {
		flatten(et)
	}

	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)

	paySize := okSize
	payAlign := okAlign
	variants := make([]ErrorVariantTag, 0, len(names))
	for i, name := range names {
		tr := seen[name]
		it := ec.approxIRType(tr)
		sz, al, known := ir.TypeSizeAlign(it, 8, ec.structs, ec.enums)
		if !known {
			sz, al = 0, 1
			if ed := ec.enums[name]; ed != nil {
				sz, al = ed.Size, ed.Align
			} else if sd := ec.structs[name]; sd != nil {
				sz, al = sd.Size, sd.Align
			}
		}
		if al == 0 {
			al = 1
		}
		if sz > paySize {
			paySize = sz
		}
		if al > payAlign {
			payAlign = al
		}
		variants = append(variants, ErrorVariantTag{
			Name:    name,
			Tag:     uint32(i + 1),
			Size:    sz,
			Align:   al,
			TypeRef: tr,
			IRType:  it,
		})
	}

	tagType := "uint8_t"
	tagSize := uint32(1)
	if len(variants) > 255 {
		tagType = "uint32_t"
		tagSize = 4
	}
	totalAlign := payAlign
	if tagSize > totalAlign {
		totalAlign = tagSize
	}
	payOff := ir.AlignUp(tagSize, payAlign)
	totalSize := ir.AlignUp(payOff+paySize, totalAlign)

	okName := eu.OkType.String()
	key := okName + " ! (" + strings.Join(names, " | ") + ")"
	if len(names) == 1 {
		key = okName + " ! " + names[0]
	}

	return &ErrorUnionLayout{
		Key:          key,
		OkType:       okName,
		OkIRType:     okIR,
		Variants:     variants,
		TagType:      tagType,
		TagSize:      tagSize,
		PayloadSize:  paySize,
		PayloadAlign: payAlign,
		TotalSize:    totalSize,
		TotalAlign:   totalAlign,
		Pos:          eu.Pos,
	}
}

func (ec *errUnionChecker) approxIRType(tr *TypeRef) ir.Type {
	if tr == nil {
		return ir.TyVoid
	}
	switch tr.Kind {
	case "prim", "named":
		if t := lookupPrimIRType(tr.Name); t.Kind != ir.TypeInvalid {
			return t
		}
		if _, ok := ec.enums[tr.Name]; ok {
			return ir.EnumType(tr.Name, ir.TypeU8)
		}
		if _, ok := ec.structs[tr.Name]; ok {
			return ir.StructType(tr.Name)
		}
		if al, ok := ec.aliases[tr.Name]; ok && al != nil {
			return ec.approxIRType(al)
		}
		return ir.StructType(tr.Name)
	case "slice":
		return ir.SliceOf(ec.approxIRType(tr.Elem), tr.Mutable)
	case "array":
		return ir.ArrayOf(ec.approxIRType(tr.Elem), tr.ArrayLen)
	case "ptr":
		return ir.PtrOf(ec.approxIRType(tr.Elem), tr.Mutable)
	case "ref":
		return ir.RefOf(ec.approxIRType(tr.Elem), tr.Mutable)
	case "opt":
		return ir.OptionalOf(ec.approxIRType(tr.Elem))
	default:
		return ir.TyI64
	}
}

func (ec *errUnionChecker) checkFunc(fn *FnDecl) {
	if fn.Body == nil {
		return
	}
	prevTrace, prevRT, prevLegacy := ec.traceParam, ec.isRealtime, ec.isLegacyErr
	ec.traceParam, ec.isRealtime, ec.isLegacyErr = "", false, false
	defer func() {
		ec.traceParam, ec.isRealtime, ec.isLegacyErr = prevTrace, prevRT, prevLegacy
	}()
	for _, a := range fn.Attrs {
		if a.Name == "realtime" {
			ec.isRealtime = true
		}
		if a.Name == "trace" && len(a.Args) == 1 && a.Args[0].Value != "" {
			ec.traceParam = a.Args[0].Value
		}
	}
	if fn.RetType != nil && fn.RetType.Kind == "err" {
		ec.isLegacyErr = true
	}
	if ec.traceParam != "" {
		foundParam := false
		for _, p := range fn.Params {
			if p.Name == ec.traceParam && p.TypeRef != nil && p.TypeRef.Kind == "ref" && p.TypeRef.Mutable && p.TypeRef.Elem != nil && p.TypeRef.Elem.Name == "ErrorTrace" {
				foundParam = true
				break
			}
		}
		if !foundParam {
			ec.errf(fn.Pos, "KD3207",
				fmt.Sprintf("add parameter `%s: &mut ErrorTrace` to `%s`", ec.traceParam, fn.Name),
				"@trace(%s) on `%s` requires a matching `&mut ErrorTrace` parameter", ec.traceParam, fn.Name)
		}
	}
	callerUnion := ec.info.FuncUnions[fn.Name]
	varTypes := make(map[string]*ErrorUnionLayout)
	for _, p := range fn.Params {
		if p.TypeRef != nil && p.TypeRef.Kind == "err_union" && p.TypeRef.ErrUnion != nil {
			l := ec.resolveLayout(p.TypeRef.ErrUnion)
			ec.info.Unions[l.Key] = l
			varTypes[p.Name] = l
		}
	}
	ec.walkBlock(fn.Name, callerUnion, varTypes, fn.Body)
}

func (ec *errUnionChecker) exprErrorUnion(e Expr, varTypes map[string]*ErrorUnionLayout) *ErrorUnionLayout {
	switch x := e.(type) {
	case *IdentExpr:
		return varTypes[x.Name]
	case *ParenExpr:
		return ec.exprErrorUnion(x.Inner, varTypes)
	case *CallExpr:
		if fe, ok := x.Callee.(*FieldExpr); ok && fe.Field == "context" {
			return ec.exprErrorUnion(fe.Target, varTypes)
		}
		name := callExprName(x.Callee)
		return ec.info.FuncUnions[name]
	}
	return nil
}

func (ec *errUnionChecker) isLegacyErrExpr(e Expr) bool {
	switch x := e.(type) {
	case *ParenExpr:
		return ec.isLegacyErrExpr(x.Inner)
	case *CallExpr:
		if fe, ok := x.Callee.(*FieldExpr); ok && fe.Field == "context" {
			return ec.isLegacyErrExpr(fe.Target)
		}
		name := callExprName(x.Callee)
		for _, fn := range collectAllFileFuncs(ec.file) {
			if fn.Name == name && fn.RetType != nil && fn.RetType.Kind == "err" {
				return true
			}
		}
	}
	return false
}

func (ec *errUnionChecker) checkFailStmt(fnName string, callerUnion *ErrorUnionLayout, s *FailStmt) {
	if callerUnion == nil || s.Value == nil {
		return
	}
	switch v := s.Value.(type) {
	case *IntLitExpr:
		if !callerUnion.HasVariant("Errno") {
			ec.errf(s.Pos, "KD3210",
				fmt.Sprintf("add `Errno` to `%s`'s return error set or fail with a declared error variant", fnName),
				"numeric `fail` requires `Errno` in `%s`'s error set `%s`", fnName, callerUnion.Key)
		}
	case *StructLitExpr:
		enumName, variantName, ok := splitEnumVariantName(v.TypeName)
		if !ok {
			if !callerUnion.HasVariant(v.TypeName) {
				ec.errf(s.Pos, "KD3210",
					fmt.Sprintf("declare `%s` in `%s`'s return error set", v.TypeName, fnName),
					"undeclared error member `%s` in `fail` inside `%s` (error set `%s`)", v.TypeName, fnName, callerUnion.Key)
			}
			return
		}
		if !callerUnion.HasVariant(enumName) {
			ec.errf(s.Pos, "KD3210",
				fmt.Sprintf("add `%s` to `%s`'s return error set", enumName, fnName),
				"error type `%s` is not declared in `%s`'s error set `%s`", enumName, fnName, callerUnion.Key)
			return
		}
		ed := ec.enums[enumName]
		if ed == nil {
			return
		}
		ev, vok := ed.ByName[variantName]
		if !vok {
			ec.errf(s.Pos, "KD3210",
				fmt.Sprintf("use a valid variant of enum `%s`", enumName),
				"unknown error variant `%s.%s`", enumName, variantName)
			return
		}
		provided := make(map[string]bool, len(v.Fields))
		for _, fi := range v.Fields {
			if provided[fi.Name] {
				ec.errf(fi.Pos, "KD3210",
					fmt.Sprintf("remove duplicate field `%s`", fi.Name),
					"duplicate field `%s` in `%s.%s` payload", fi.Name, enumName, variantName)
			}
			provided[fi.Name] = true
			found := false
			for _, pf := range ev.PayloadFields {
				if pf.Name == fi.Name {
					found = true
					break
				}
			}
			if !found {
				ec.errf(fi.Pos, "KD3210",
					fmt.Sprintf("check field names on `%s.%s`", enumName, variantName),
					"unknown payload field `%s` on `%s.%s`", fi.Name, enumName, variantName)
			}
		}
		for _, pf := range ev.PayloadFields {
			if !provided[pf.Name] {
				ec.errf(s.Pos, "KD3210",
					fmt.Sprintf("supply field `%s` in `%s.%s.{...}`", pf.Name, enumName, variantName),
					"missing required payload field `%s` on `%s.%s`", pf.Name, enumName, variantName)
			}
		}
	case *FieldExpr:
		enumName := callExprName(v.Target)
		if enumName != "" {
			if !callerUnion.HasVariant(enumName) {
				ec.errf(s.Pos, "KD3210",
					fmt.Sprintf("add `%s` to `%s`'s return error set", enumName, fnName),
					"error type `%s` is not declared in `%s`'s error set `%s`", enumName, fnName, callerUnion.Key)
				return
			}
			if ed := ec.enums[enumName]; ed != nil {
				ev, vok := ed.ByName[v.Field]
				if !vok {
					ec.errf(s.Pos, "KD3210",
						fmt.Sprintf("use a valid variant of enum `%s`", enumName),
						"unknown error variant `%s.%s`", enumName, v.Field)
				} else if len(ev.PayloadFields) > 0 || len(ev.PayloadTypes) > 0 {
					ec.errf(s.Pos, "KD3210",
						fmt.Sprintf("construct `%s.%s` with its payload fields", enumName, v.Field),
						"error variant `%s.%s` requires payload fields", enumName, v.Field)
				}
			}
		}
	case *ScopedIdentExpr:
		enumName := strings.ReplaceAll(v.Scope, "::", ".")
		if !callerUnion.HasVariant(enumName) {
			ec.errf(s.Pos, "KD3210",
				fmt.Sprintf("add `%s` to `%s`'s return error set", enumName, fnName),
				"error type `%s` is not declared in `%s`'s error set `%s`", enumName, fnName, callerUnion.Key)
			return
		}
		if ed := ec.enums[enumName]; ed != nil {
			ev, vok := ed.ByName[v.Name]
			if !vok {
				ec.errf(s.Pos, "KD3210",
					fmt.Sprintf("use a valid variant of enum `%s`", enumName),
					"unknown error variant `%s.%s`", enumName, v.Name)
			} else if len(ev.PayloadFields) > 0 || len(ev.PayloadTypes) > 0 {
				ec.errf(s.Pos, "KD3210",
					fmt.Sprintf("construct `%s.%s` with its payload fields", enumName, v.Name),
					"error variant `%s.%s` requires payload fields", enumName, v.Name)
			}
		}
	case *CallExpr:
		if sc, ok := v.Callee.(*ScopedIdentExpr); ok {
			enumName := strings.ReplaceAll(sc.Scope, "::", ".")
			if !callerUnion.HasVariant(enumName) {
				ec.errf(s.Pos, "KD3210",
					fmt.Sprintf("add `%s` to `%s`'s return error set", enumName, fnName),
					"error type `%s` is not declared in `%s`'s error set `%s`", enumName, fnName, callerUnion.Key)
				return
			}
			if ed := ec.enums[enumName]; ed != nil {
				ev, vok := ed.ByName[sc.Name]
				if !vok {
					ec.errf(s.Pos, "KD3210",
						fmt.Sprintf("use a valid variant of enum `%s`", enumName),
						"unknown error variant `%s.%s`", enumName, sc.Name)
				} else if len(v.Args) != len(ev.PayloadTypes) && len(v.Args) != len(ev.PayloadFields) {
					ec.errf(s.Pos, "KD3210",
						fmt.Sprintf("pass the expected payload arguments for `%s.%s`", enumName, sc.Name),
						"malformed payload for `%s.%s`: got %d argument(s)", enumName, sc.Name, len(v.Args))
				}
			}
		}
	}
}

func splitEnumVariantName(full string) (enumName, variantName string, ok bool) {
	norm := strings.ReplaceAll(full, "::", ".")
	idx := strings.LastIndex(norm, ".")
	if idx <= 0 || idx >= len(norm)-1 {
		return "", "", false
	}
	return norm[:idx], norm[idx+1:], true
}

func (ec *errUnionChecker) exprRefsTraceParam(e Expr) bool {
	if ec.traceParam == "" || e == nil {
		return false
	}
	switch x := e.(type) {
	case *IdentExpr:
		return x.Name == ec.traceParam
	case *UnaryExpr:
		return ec.exprRefsTraceParam(x.Operand)
	case *ParenExpr:
		return ec.exprRefsTraceParam(x.Inner)
	}
	return false
}

func (ec *errUnionChecker) walkBlock(fnName string, callerUnion *ErrorUnionLayout, varTypes map[string]*ErrorUnionLayout, b *Block) {
	if b == nil {
		return
	}
	for _, st := range b.Stmts {
		ec.walkStmt(fnName, callerUnion, varTypes, st)
	}
	if b.Tail != nil {
		ec.walkExpr(fnName, callerUnion, varTypes, b.Tail)
	}
}

func (ec *errUnionChecker) walkStmt(fnName string, callerUnion *ErrorUnionLayout, varTypes map[string]*ErrorUnionLayout, st Stmt) {
	switch s := st.(type) {
	case *LetStmt:
		if s.TypeRef != nil && s.TypeRef.Kind == "err_union" && s.TypeRef.ErrUnion != nil {
			l := ec.resolveLayout(s.TypeRef.ErrUnion)
			ec.info.Unions[l.Key] = l
			varTypes[s.Name] = l
		} else if l := ec.exprErrorUnion(s.Value, varTypes); l != nil {
			varTypes[s.Name] = l
		}
		ec.walkExpr(fnName, callerUnion, varTypes, s.Value)
	case *ReturnStmt:
		if ec.exprRefsTraceParam(s.Value) {
			ec.errf(s.Pos, "KD3207",
				"do not return the caller-borrowed trace buffer",
				"context buffer `%s` escapes via return", ec.traceParam)
		}
		ec.walkExpr(fnName, callerUnion, varTypes, s.Value)
	case *FailStmt:
		ec.checkFailStmt(fnName, callerUnion, s)
		ec.walkExpr(fnName, callerUnion, varTypes, s.Value)
	case *AssignStmt:
		ec.walkExpr(fnName, callerUnion, varTypes, s.Target)
		ec.walkExpr(fnName, callerUnion, varTypes, s.Value)
	case *DeferStmt:
		ec.walkBlock(fnName, callerUnion, varTypes, s.Body)
		ec.walkExpr(fnName, callerUnion, varTypes, s.Expr)
	case *ArenaStmt:
		ec.walkBlock(fnName, callerUnion, varTypes, s.Body)
	case *RforkStmt:
		ec.walkBlock(fnName, callerUnion, varTypes, s.Body)
	case *WhileStmt:
		ec.walkExpr(fnName, callerUnion, varTypes, s.Cond)
		ec.walkBlock(fnName, callerUnion, varTypes, s.Body)
	case *ForStmt:
		ec.walkExpr(fnName, callerUnion, varTypes, s.Start)
		ec.walkExpr(fnName, callerUnion, varTypes, s.End)
		ec.walkExpr(fnName, callerUnion, varTypes, s.Iter)
		ec.walkBlock(fnName, callerUnion, varTypes, s.Body)
	case *IfExpr:
		ec.walkExpr(fnName, callerUnion, varTypes, s.Cond)
		ec.walkBlock(fnName, callerUnion, varTypes, s.Then)
		if s.Else != nil {
			ec.walkStmt(fnName, callerUnion, varTypes, s.Else)
		}
	case *MatchExpr:
		ec.checkMatch(fnName, callerUnion, varTypes, s)
	case *ParExpr:
		ec.walkBlock(fnName, callerUnion, varTypes, s.Body)
	case *AltStmt:
		for _, arm := range s.Arms {
			ec.walkBlock(fnName, callerUnion, varTypes, arm.Body)
		}
	case *SendStmt:
		ec.walkExpr(fnName, callerUnion, varTypes, s.Channel)
		ec.walkExpr(fnName, callerUnion, varTypes, s.Value)
	case *Block:
		ec.walkBlock(fnName, callerUnion, varTypes, s)
	case *ExprStmt:
		// KD3203: flag discarded unhandled T ! E call result statements.
		if call, ok := s.Expr.(*CallExpr); ok {
			if l := ec.exprErrorUnion(call, varTypes); l != nil {
				name := callExprName(call.Callee)
				if fe, fok := call.Callee.(*FieldExpr); fok && fe.Field == "context" {
					name = "context"
				}
				ec.errf(call.Pos, "KD3203",
					"propagate with `?`, handle with `match`, or bind explicitly with `let _ = ...;`",
					"discarded unhandled error union result `%s` from call to `%s`",
					l.Key, name)
			}
		}
		ec.walkExpr(fnName, callerUnion, varTypes, s.Expr)
	}
}

func (ec *errUnionChecker) walkExpr(fnName string, callerUnion *ErrorUnionLayout, varTypes map[string]*ErrorUnionLayout, e Expr) {
	if e == nil {
		return
	}
	switch x := e.(type) {
	case *TryExpr:
		ec.walkExpr(fnName, callerUnion, varTypes, x.Operand)
		src := ec.exprErrorUnion(x.Operand, varTypes)
		if src == nil {
			if ec.isLegacyErrExpr(x.Operand) && callerUnion != nil && !callerUnion.HasVariant("Errno") {
				ec.errf(x.Pos, "KD3202",
					fmt.Sprintf("add `Errno` to `%s`'s return error union or handle the errno result", fnName),
					"cannot propagate legacy `!T` errno result into `%s`'s error union `%s` without an `Errno` member",
					fnName, callerUnion.Key)
			}
			return
		}
		var toNames []string
		if callerUnion != nil {
			toNames = callerUnion.VariantNames()
		}
		fromNames := src.VariantNames()
		var missing []string
		for _, v := range fromNames {
			if callerUnion == nil || !callerUnion.HasVariant(v) {
				missing = append(missing, v)
			}
		}
		ec.info.WideningChecks = append(ec.info.WideningChecks, ErrorWidening{
			Func:  fnName,
			From:  fromNames,
			To:    toNames,
			Valid: len(missing) == 0,
			Pos:   x.Pos,
		})
		if len(missing) > 0 {
			if callerUnion == nil {
				ec.errf(x.Pos, "KD3202",
					fmt.Sprintf("change `%s` return type to include `! (%s)` or handle the error with `match`", fnName, strings.Join(fromNames, " | ")),
					"cannot propagate error union `%s` via `?` from `%s` which does not return an error union",
					src.Key, fnName)
			} else {
				ec.errf(x.Pos, "KD3202",
					fmt.Sprintf("widen `%s` return error union to include %s, or handle it via `match`", fnName, strings.Join(missing, ", ")),
					"cannot widen `?` error %s into `%s`'s return error union `%s`",
					strings.Join(missing, ", "), fnName, callerUnion.Key)
			}
		}
	case *MatchExpr:
		ec.checkMatch(fnName, callerUnion, varTypes, x)
	case *IfExpr:
		ec.walkExpr(fnName, callerUnion, varTypes, x.Cond)
		ec.walkBlock(fnName, callerUnion, varTypes, x.Then)
		if x.Else != nil {
			ec.walkStmt(fnName, callerUnion, varTypes, x.Else)
		}
	case *CallExpr:
		if fe, ok := x.Callee.(*FieldExpr); ok && fe.Field == "context" && (ec.exprErrorUnion(fe.Target, varTypes) != nil || ec.isLegacyErrExpr(fe.Target)) {
			if len(x.Args) != 1 {
				ec.errf(x.Pos, "KD3208",
					"pass exactly one static UTF-8 string literal to `.context(...)`",
					"`.context(...)` expects 1 literal argument, got %d", len(x.Args))
			} else if lit, ok := x.Args[0].(*StringLitExpr); !ok {
				ec.errf(x.Args[0].ExprPos(), "KD3208",
					"replace with a static UTF-8 string literal of at most 65,535 bytes",
					"`.context(...)` requires a static UTF-8 string literal")
			} else if len(lit.Val) > 65535 {
				ec.errf(lit.Pos, "KD3208",
					"shorten the context literal to at most 65,535 bytes",
					"`.context(...)` literal length %d exceeds 65,535 bytes", len(lit.Val))
			}
			if !ec.isRealtime && ec.traceParam == "" {
				ec.errf(x.Pos, "KD3207",
					"add `@trace(trace)` and `trace: &mut ErrorTrace` to the enclosing function",
					"`.context(...)` requires an explicit `@trace(buf)` buffer binding in `%s`", fnName)
			}
		} else if ec.traceParam != "" {
			traceCount := 0
			for _, a := range x.Args {
				if ec.exprRefsTraceParam(a) {
					traceCount++
				}
			}
			if traceCount > 1 {
				ec.errf(x.Pos, "KD3207",
					"pass the trace buffer at most once per call",
					"aliased context buffer `%s` passed multiple times", ec.traceParam)
			}
		}
		ec.walkExpr(fnName, callerUnion, varTypes, x.Callee)
		for _, a := range x.Args {
			ec.walkExpr(fnName, callerUnion, varTypes, a)
		}
	case *UnaryExpr:
		ec.walkExpr(fnName, callerUnion, varTypes, x.Operand)
	case *BinaryExpr:
		ec.walkExpr(fnName, callerUnion, varTypes, x.Left)
		ec.walkExpr(fnName, callerUnion, varTypes, x.Right)
	case *CastExpr:
		ec.walkExpr(fnName, callerUnion, varTypes, x.Value)
	case *FieldExpr:
		ec.walkExpr(fnName, callerUnion, varTypes, x.Target)
	case *IndexExpr:
		ec.walkExpr(fnName, callerUnion, varTypes, x.Target)
		ec.walkExpr(fnName, callerUnion, varTypes, x.Index)
	case *SliceExpr:
		ec.walkExpr(fnName, callerUnion, varTypes, x.Target)
		ec.walkExpr(fnName, callerUnion, varTypes, x.Start)
		ec.walkExpr(fnName, callerUnion, varTypes, x.End)
	case *ParenExpr:
		ec.walkExpr(fnName, callerUnion, varTypes, x.Inner)
	case *StructLitExpr:
		for _, fi := range x.Fields {
			ec.walkExpr(fnName, callerUnion, varTypes, fi.Value)
		}
	case *ArrayLitExpr:
		for _, el := range x.Elems {
			ec.walkExpr(fnName, callerUnion, varTypes, el)
		}
	case *RecvExpr:
		ec.walkExpr(fnName, callerUnion, varTypes, x.Channel)
	case *ParExpr:
		ec.walkBlock(fnName, callerUnion, varTypes, x.Body)
	}
}

func (ec *errUnionChecker) checkMatch(fnName string, callerUnion *ErrorUnionLayout, varTypes map[string]*ErrorUnionLayout, m *MatchExpr) {
	ec.walkExpr(fnName, callerUnion, varTypes, m.Scrutinee)
	eu := ec.exprErrorUnion(m.Scrutinee, varTypes)
	if eu != nil {
		okCovered := false
		memberCovered := make(map[string]bool, len(eu.Variants))
		variantCovered := make(map[string]map[string]bool, len(eu.Variants))
		hasWildcard := false

		checkAndMark := func(pat MatchPattern, pos ir.Pos) {
			if hasWildcard {
				ec.errf(pos, "KD3206",
					"remove the unreachable arm or place it before the wildcard arm",
					"unreachable match arm in error union `%s` after wildcard", eu.Key)
				return
			}
			switch pat.Kind {
			case "wildcard":
				hasWildcard = true
			case "or":
				for _, alt := range pat.Alts {
					ec.checkOrMarkErrorPattern(alt, pos, eu, &okCovered, memberCovered, variantCovered, &hasWildcard)
				}
			default:
				ec.checkOrMarkErrorPattern(pat, pos, eu, &okCovered, memberCovered, variantCovered, &hasWildcard)
			}
		}

		for _, arm := range m.Arms {
			if arm.Guard != nil {
				continue
			}
			checkAndMark(arm.Pattern, arm.Pos)
		}
		if !hasWildcard {
			var missing []string
			if !okCovered {
				// Preserve legacy compatibility only if NO Result.Ok arm was written AND every error variant was covered?
				// Blueprint Section 4B explicitly mandates covering success AND every variant of every error member.
				missing = append(missing, "Result.Ok")
			}
			for _, v := range eu.Variants {
				if memberCovered[v.Name] {
					continue
				}
				if ed := ec.enums[v.Name]; ed != nil && len(ed.Variants) > 0 {
					vm := variantCovered[v.Name]
					for _, ev := range ed.Variants {
						if vm == nil || !vm[ev.Name] {
							missing = append(missing, v.Name+"."+ev.Name)
						}
					}
				} else {
					missing = append(missing, v.Name)
				}
			}
			if len(missing) > 0 {
				ec.errf(m.Pos, "KD3201",
					fmt.Sprintf("add match arm(s) for %s or a wildcard `_ => ...` arm", strings.Join(missing, ", ")),
					"non-exhaustive match over error union `%s`: missing variant(s) %s",
					eu.Key, strings.Join(missing, ", "))
			}
		}
	}
	for _, arm := range m.Arms {
		ec.walkExpr(fnName, callerUnion, varTypes, arm.Guard)
		ec.walkBlock(fnName, callerUnion, varTypes, arm.Block)
		ec.walkExpr(fnName, callerUnion, varTypes, arm.Expr)
	}
}

func (ec *errUnionChecker) checkOrMarkErrorPattern(
	pat MatchPattern,
	pos ir.Pos,
	eu *ErrorUnionLayout,
	okCovered *bool,
	memberCovered map[string]bool,
	variantCovered map[string]map[string]bool,
	hasWildcard *bool,
) {
	dupErr := func(label string) {
		ec.errf(pos, "KD3206",
			fmt.Sprintf("remove duplicate match arm for `%s`", label),
			"duplicate or unreachable error pattern `%s` in match over `%s`", label, eu.Key)
	}
	switch pat.Kind {
	case "wildcard":
		*hasWildcard = true
	case "variant":
		if (pat.EnumName == "Result" && pat.Variant == "Ok") || (pat.EnumName == "" && pat.Variant == "Ok") {
			if *okCovered {
				dupErr("Result.Ok")
				return
			}
			*okCovered = true
			return
		}
		if pat.Variant == "Err" || pat.EnumName == "Err" {
			if len(pat.Bindings) == 1 && eu.HasVariant(pat.Bindings[0]) {
				if memberCovered[pat.Bindings[0]] {
					dupErr(pat.Bindings[0])
					return
				}
				memberCovered[pat.Bindings[0]] = true
				return
			}
			allAlready := true
			for _, v := range eu.Variants {
				if !memberCovered[v.Name] {
					allAlready = false
				}
				memberCovered[v.Name] = true
			}
			if allAlready && len(eu.Variants) > 0 {
				dupErr("Err")
			}
			return
		}
		enumName := strings.ReplaceAll(pat.EnumName, "::", ".")
		if eu.HasVariant(enumName) {
			if memberCovered[enumName] {
				dupErr(enumName + "." + pat.Variant)
				return
			}
			vm := variantCovered[enumName]
			if vm == nil {
				vm = make(map[string]bool)
				variantCovered[enumName] = vm
			}
			if vm[pat.Variant] {
				dupErr(enumName + "." + pat.Variant)
				return
			}
			vm[pat.Variant] = true
			return
		}
		if eu.HasVariant(pat.Variant) {
			if memberCovered[pat.Variant] {
				dupErr(pat.Variant)
				return
			}
			memberCovered[pat.Variant] = true
		}
	case "ident":
		if pat.Ident == "_" {
			*hasWildcard = true
			return
		}
		if eu.HasVariant(pat.Ident) {
			if memberCovered[pat.Ident] {
				dupErr(pat.Ident)
				return
			}
			memberCovered[pat.Ident] = true
		}
	}
}

func collectAllFileFuncs(file *File) []*FnDecl {
	out := make([]*FnDecl, 0, len(file.Funcs))
	out = append(out, file.Funcs...)
	for _, im := range file.Impls {
		out = append(out, im.Methods...)
	}
	return out
}

func callExprName(callee Expr) string {
	switch x := callee.(type) {
	case *IdentExpr:
		return x.Name
	case *ScopedIdentExpr:
		return x.FullName()
	default:
		return ""
	}
}

func lookupPrimIRType(name string) ir.Type {
	switch name {
	case "void":
		return ir.TyVoid
	case "bool":
		return ir.TyBool
	case "u8":
		return ir.TyU8
	case "u16":
		return ir.TyU16
	case "u32":
		return ir.TyU32
	case "u64":
		return ir.TyU64
	case "usize":
		return ir.TyUsize
	case "i8":
		return ir.TyI8
	case "i16":
		return ir.TyI16
	case "i32":
		return ir.TyI32
	case "i64":
		return ir.TyI64
	case "isize":
		return ir.TyIsize
	case "f32":
		return ir.TyF32
	case "f64":
		return ir.TyF64
	case "u16le":
		return ir.TyU16LE
	case "u32le":
		return ir.TyU32LE
	case "u64le":
		return ir.TyU64LE
	case "i16le":
		return ir.TyI16LE
	case "i32le":
		return ir.TyI32LE
	case "i64le":
		return ir.TyI64LE
	case "u16be":
		return ir.TyU16BE
	case "u32be":
		return ir.TyU32BE
	case "u64be":
		return ir.TyU64BE
	case "i16be":
		return ir.TyI16BE
	case "i32be":
		return ir.TyI32BE
	case "i64be":
		return ir.TyI64BE
	case "str":
		return ir.TyStr
	case "Duration":
		return ir.TyDuration
	case "Bytes":
		return ir.TyBytes
	case "Money":
		return ir.TyMoney
	case "Errno":
		return ir.TyI32
	default:
		return ir.TyInvalid
	}
}
