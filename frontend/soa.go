package frontend

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/ir"
)

type soaFieldInfo struct {
	name    string
	typeRef *TypeRef
}

type soaStructInfo struct {
	name   string
	fields []soaFieldInfo
	byName map[string]soaFieldInfo
}

type soaArrayBinding struct {
	baseName   string
	structInfo *soaStructInfo
	arrLen     uint64
	arrLenExpr Expr
}

func soaColName(base, field string) string {
	return base + "__" + field
}

func hasSOAAttr(attrs []Attr) bool {
	for _, a := range attrs {
		if strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(a.Name), "@")) == "soa" {
			return true
		}
	}
	return false
}

func hasSOADecls(file *File) bool {
	if file == nil {
		return false
	}
	for _, st := range file.Structs {
		if hasSOAAttr(st.Attrs) {
			return true
		}
	}
	return false
}

func evalSimpleConstLen(e Expr, consts map[string]uint64) (uint64, bool) {
	switch x := e.(type) {
	case *IntLitExpr:
		return x.Val, true
	case *IdentExpr:
		v, ok := consts[x.Name]
		return v, ok
	case *ParenExpr:
		return evalSimpleConstLen(x.Inner, consts)
	default:
		return 0, false
	}
}

// desugarSOA expands `@soa struct` arrays (`var nodes: [N]Node;` at global or local scope)
// into parallel flat column arrays (`nodes__field: [N]FieldType;`), rewriting:
//   - `nodes[i].field` -> `nodes__field[i]` (read, write, compound assign)
//   - `nodes.field`    -> `nodes__field[0..N]` (flat column slice for SIMD/AVX2)
//   - `nodes.len` / `len(nodes)` -> `N`
//   - `nodes[i]` read  -> `Node.{ field: nodes__field[i], ... }`
//   - `nodes[i] = v`   -> per-column scatter writes with single-eval index/value
//   - `&nodes[i]`      -> KD3001 diagnostic (no AoS element address in SoA layout)
//
// Returns a shallow-cloned *File so the caller's parsed AST remains untouched for fmt/LSP.
func desugarSOA(file *File) (*File, []diag.Diagnostic) {
	if !hasSOADecls(file) {
		return file, nil
	}
	soaStructs := make(map[string]*soaStructInfo)
	for _, st := range file.Structs {
		if !hasSOAAttr(st.Attrs) {
			continue
		}
		info := &soaStructInfo{
			name:   st.Name,
			byName: make(map[string]soaFieldInfo, len(st.Fields)),
		}
		for _, fl := range st.Fields {
			sf := soaFieldInfo{name: fl.Name, typeRef: fl.TypeRef}
			info.fields = append(info.fields, sf)
			info.byName[fl.Name] = sf
		}
		soaStructs[st.Name] = info
	}

	constVals := make(map[string]uint64, len(file.Consts))
	for _, cd := range file.Consts {
		if v, ok := evalSimpleConstLen(cd.Value, constVals); ok {
			constVals[cd.Name] = v
		}
	}

	matchSOAType := func(tr *TypeRef) (*soaStructInfo, uint64, Expr, bool) {
		if tr == nil || tr.Kind != "array" || tr.Elem == nil || tr.Elem.Kind != "named" {
			return nil, 0, nil, false
		}
		si, ok := soaStructs[tr.Elem.Name]
		if !ok {
			return nil, 0, nil, false
		}
		var n uint64
		var lenExpr Expr
		if tr.ArrayLenConst != "" {
			if v, ok := constVals[tr.ArrayLenConst]; ok {
				n = v
				lenExpr = &IdentExpr{Pos: tr.Pos, Name: tr.ArrayLenConst}
			}
		} else if tr.ArrayLen > 0 {
			n = uint64(tr.ArrayLen)
			lenExpr = &IntLitExpr{Pos: tr.Pos, Raw: strconv.FormatUint(n, 10), Val: n}
		}
		return si, n, lenExpr, n > 0 && lenExpr != nil
	}

	clone := *file
	clone.Globals = nil
	clone.Funcs = make([]*FnDecl, len(file.Funcs))

	var diags []diag.Diagnostic
	addErr := func(pos ir.Pos, code, hint, msg string) {
		diags = append(diags, diag.Diagnostic{
			Code:     code,
			Severity: diag.SeverityError,
			Line:     pos.Line,
			Col:      pos.Col,
			Message:  msg,
			Hint:     hint,
		})
	}

	globalSOA := make(map[string]*soaArrayBinding)
	for _, gd := range file.Globals {
		if si, n, lenExpr, ok := matchSOAType(gd.TypeRef); ok && (gd.Value == nil || isNullLit(gd.Value)) {
			globalSOA[gd.Name] = &soaArrayBinding{
				baseName:   gd.Name,
				structInfo: si,
				arrLen:     n,
				arrLenExpr: lenExpr,
			}
			for _, fl := range si.fields {
				clone.Globals = append(clone.Globals, &GlobalDecl{
					Pos:     gd.Pos,
					EndPos:  gd.EndPos,
					Attrs:   gd.Attrs,
					Pub:     gd.Pub,
					Name:    soaColName(gd.Name, fl.name),
					TypeRef: &TypeRef{Pos: gd.TypeRef.Pos, Kind: "array", ArrayLen: gd.TypeRef.ArrayLen, ArrayLenConst: gd.TypeRef.ArrayLenConst, Elem: fl.typeRef},
					Value:   nil,
				})
			}
			continue
		}
		clone.Globals = append(clone.Globals, gd)
	}

	tmpSeq := 0
	freshTmp := func(prefix string) string {
		tmpSeq++
		return fmt.Sprintf("__soa_%s_%d", prefix, tmpSeq)
	}
	var pendingPre []Stmt
	allowHoist := true

	var rewriteBlock func(blk *Block, env map[string]*soaArrayBinding) *Block
	var rewriteStmt func(st Stmt, env map[string]*soaArrayBinding) []Stmt
	var rewriteExpr func(e Expr, env map[string]*soaArrayBinding) Expr
	var clearPatternBindings func(p MatchPattern, env map[string]*soaArrayBinding)
	clearPatternBindings = func(p MatchPattern, env map[string]*soaArrayBinding) {
		if p.Ident != "" {
			delete(env, p.Ident)
		}
		for _, b := range p.Bindings {
			delete(env, b)
		}
		for _, alt := range p.Alts {
			clearPatternBindings(alt, env)
		}
	}

	cloneEnv := func(env map[string]*soaArrayBinding) map[string]*soaArrayBinding {
		out := make(map[string]*soaArrayBinding, len(env))
		for k, v := range env {
			out[k] = v
		}
		return out
	}

	rewriteExpr = func(e Expr, env map[string]*soaArrayBinding) Expr {
		if e == nil {
			return nil
		}
		switch x := e.(type) {
		case *UnaryExpr:
			if x.Op == "&" || x.Op == "&mut" {
				if ix, ok := x.Operand.(*IndexExpr); ok {
					if id, ok := ix.Target.(*IdentExpr); ok {
						if _, isSOA := env[id.Name]; isSOA {
							addErr(x.Pos, "KD3001", "use `"+id.Name+".field` for column slices or `"+id.Name+"[i].field` for scalar fields",
								fmt.Sprintf("cannot take address of @soa element %s[i]", id.Name))
							return x
						}
					}
				}
			}
			cp := *x
			cp.Operand = rewriteExpr(x.Operand, env)
			return &cp

		case *FieldExpr:
			// `nodes[i].field` -> `nodes__field[i]`
			if ix, ok := x.Target.(*IndexExpr); ok {
				if id, ok := ix.Target.(*IdentExpr); ok {
					if b, isSOA := env[id.Name]; isSOA {
						if _, fok := b.structInfo.byName[x.Field]; fok {
							return &IndexExpr{
								Pos:    x.Pos,
								Target: &IdentExpr{Pos: id.Pos, Name: soaColName(b.baseName, x.Field)},
								Index:  rewriteExpr(ix.Index, env),
							}
						}
						addErr(x.Pos, "KD2030", "", fmt.Sprintf("@soa struct %s has no field %q", b.structInfo.name, x.Field))
						return x
					}
				}
			}
			// `nodes.field` -> `nodes__field[0..N]` (flat column slice)
			// `nodes.len`   -> `N`
			if id, ok := x.Target.(*IdentExpr); ok {
				if b, isSOA := env[id.Name]; isSOA {
					if x.Field == "len" {
						return &IntLitExpr{Pos: x.Pos, Raw: strconv.FormatUint(b.arrLen, 10), Val: b.arrLen, Suffix: "usize"}
					}
					if _, fok := b.structInfo.byName[x.Field]; fok {
						return &SliceExpr{
							Pos:    x.Pos,
							Target: &IdentExpr{Pos: id.Pos, Name: soaColName(b.baseName, x.Field)},
							Start:  &IntLitExpr{Pos: x.Pos, Raw: "0", Val: 0, Suffix: "usize"},
							End:    &IntLitExpr{Pos: x.Pos, Raw: strconv.FormatUint(b.arrLen, 10), Val: b.arrLen, Suffix: "usize"},
						}
					}
					addErr(x.Pos, "KD2030", "", fmt.Sprintf("@soa struct %s has no field %q", b.structInfo.name, x.Field))
					return x
				}
			}
			cp := *x
			cp.Target = rewriteExpr(x.Target, env)
			return &cp

		case *IndexExpr:
			// Whole-struct read `nodes[i]` -> `Node.{ f0: nodes__f0[i], f1: nodes__f1[i], ... }`
			if id, ok := x.Target.(*IdentExpr); ok {
				if b, isSOA := env[id.Name]; isSOA {
					idx := rewriteExpr(x.Index, env)
					if !isPureSOAIndex(idx) {
						if !allowHoist {
							addErr(x.Pos, "KD3001", "bind the index to a `let` variable before reading the whole @soa element",
								fmt.Sprintf("cannot hoist non-pure index expression for whole-struct @soa read %s[...]", id.Name))
							return x
						}
						idxName := freshTmp("idx")
						pendingPre = append(pendingPre, &LetStmt{Pos: x.Pos, Name: idxName, Value: idx})
						idx = &IdentExpr{Pos: x.Pos, Name: idxName}
					}
					fields := make([]FieldInit, len(b.structInfo.fields))
					for i, fl := range b.structInfo.fields {
						fields[i] = FieldInit{
							Pos:  x.Pos,
							Name: fl.name,
							Value: &IndexExpr{
								Pos:    x.Pos,
								Target: &IdentExpr{Pos: id.Pos, Name: soaColName(b.baseName, fl.name)},
								Index:  idx,
							},
						}
					}
					return &StructLitExpr{
						Pos:      x.Pos,
						TypeName: b.structInfo.name,
						Fields:   fields,
					}
				}
			}
			cp := *x
			cp.Target = rewriteExpr(x.Target, env)
			cp.Index = rewriteExpr(x.Index, env)
			return &cp

		case *CallExpr:
			// `len(nodes)` -> `N`
			if id, ok := x.Callee.(*IdentExpr); ok && id.Name == "len" && len(x.Args) == 1 {
				if aid, ok := x.Args[0].(*IdentExpr); ok {
					if b, isSOA := env[aid.Name]; isSOA {
						return &IntLitExpr{Pos: x.Pos, Raw: strconv.FormatUint(b.arrLen, 10), Val: b.arrLen, Suffix: "usize"}
					}
				}
			}
			cp := *x
			cp.Callee = rewriteExpr(x.Callee, env)
			cp.Args = make([]Expr, len(x.Args))
			for i, a := range x.Args {
				cp.Args[i] = rewriteExpr(a, env)
			}
			return &cp

		case *BinaryExpr:
			cp := *x
			cp.Left = rewriteExpr(x.Left, env)
			if x.Op == "&&" || x.Op == "||" {
				saved := allowHoist
				allowHoist = false
				cp.Right = rewriteExpr(x.Right, env)
				allowHoist = saved
			} else {
				cp.Right = rewriteExpr(x.Right, env)
			}
			return &cp
		case *ParenExpr:
			cp := *x
			cp.Inner = rewriteExpr(x.Inner, env)
			return &cp
		case *CastExpr:
			cp := *x
			cp.Value = rewriteExpr(x.Value, env)
			return &cp
		case *TryExpr:
			cp := *x
			cp.Operand = rewriteExpr(x.Operand, env)
			return &cp
		case *SliceExpr:
			cp := *x
			cp.Target = rewriteExpr(x.Target, env)
			cp.Start = rewriteExpr(x.Start, env)
			cp.End = rewriteExpr(x.End, env)
			return &cp
		case *StructLitExpr:
			cp := *x
			cp.Fields = make([]FieldInit, len(x.Fields))
			for i, fl := range x.Fields {
				cp.Fields[i] = FieldInit{Pos: fl.Pos, Name: fl.Name, Value: rewriteExpr(fl.Value, env)}
			}
			return &cp
		case *ArrayLitExpr:
			cp := *x
			cp.Elems = make([]Expr, len(x.Elems))
			for i, el := range x.Elems {
				cp.Elems[i] = rewriteExpr(el, env)
			}
			return &cp
		case *IfExpr:
			cp := *x
			cp.Cond = rewriteExpr(x.Cond, env)
			cp.Then = rewriteBlock(x.Then, cloneEnv(env))
			if x.Else != nil {
				if elBlk, ok := x.Else.(*Block); ok {
					cp.Else = rewriteBlock(elBlk, cloneEnv(env))
				} else if elIf, ok := x.Else.(*IfExpr); ok {
					if r, ok := rewriteExpr(elIf, cloneEnv(env)).(*IfExpr); ok {
						cp.Else = r
					}
				}
			}
			return &cp
		case *MatchExpr:
			cp := *x
			cp.Scrutinee = rewriteExpr(x.Scrutinee, env)
			cp.Arms = make([]MatchArm, len(x.Arms))
			for i, arm := range x.Arms {
				ac := arm
				armEnv := cloneEnv(env)
				clearPatternBindings(arm.Pattern, armEnv)
				saved := allowHoist
				allowHoist = false
				ac.Guard = rewriteExpr(arm.Guard, armEnv)
				ac.Expr = rewriteExpr(arm.Expr, armEnv)
				allowHoist = saved
				if arm.Block != nil {
					ac.Block = rewriteBlock(arm.Block, armEnv)
				}
				cp.Arms[i] = ac
			}
			return &cp
		case *ParExpr:
			cp := *x
			cp.Body = rewriteBlock(x.Body, cloneEnv(env))
			return &cp
		case *RecvExpr:
			cp := *x
			cp.Channel = rewriteExpr(x.Channel, env)
			return &cp
		case *ChanExpr:
			cp := *x
			cp.Capacity = rewriteExpr(x.Capacity, env)
			return &cp
		case *IntrinsicExpr:
			cp := *x
			cp.Arg = rewriteExpr(x.Arg, env)
			return &cp
		default:
			return e
		}
	}

	rewriteStmt = func(st Stmt, env map[string]*soaArrayBinding) []Stmt {
		outerPre := pendingPre
		pendingPre = nil
		emit := func(out ...Stmt) []Stmt {
			pre := pendingPre
			pendingPre = outerPre
			if len(pre) == 0 {
				return out
			}
			return append(pre, out...)
		}
		switch s := st.(type) {
		case *LetStmt:
			if si, n, lenExpr, ok := matchSOAType(s.TypeRef); ok && (s.Value == nil || isNullLit(s.Value)) {
				env[s.Name] = &soaArrayBinding{
					baseName:   s.Name,
					structInfo: si,
					arrLen:     n,
					arrLenExpr: lenExpr,
				}
				out := make([]Stmt, 0, len(si.fields))
				for _, fl := range si.fields {
					out = append(out, &LetStmt{
						Pos:     s.Pos,
						Mutable: true,
						IsVar:   s.IsVar,
						Name:    soaColName(s.Name, fl.name),
						TypeRef: &TypeRef{Pos: s.TypeRef.Pos, Kind: "array", ArrayLen: s.TypeRef.ArrayLen, ArrayLenConst: s.TypeRef.ArrayLenConst, Elem: fl.typeRef},
						Value:   nil,
					})
				}
				return emit(out...)
			}
			cp := *s
			cp.Value = rewriteExpr(s.Value, env)
			delete(env, s.Name)
			return emit(&cp)

		case *AssignStmt:
			// Whole-struct scatter write `nodes[i] = expr;`
			if ix, ok := s.Target.(*IndexExpr); ok && s.Op == "=" {
				if id, ok := ix.Target.(*IdentExpr); ok {
					if b, isSOA := env[id.Name]; isSOA {
						idxName := freshTmp("idx")
						valName := freshTmp("val")
						idxVal := rewriteExpr(ix.Index, env)
						preIdx := pendingPre
						pendingPre = nil
						valVal := rewriteExpr(s.Value, env)
						preVal := pendingPre
						pendingPre = nil
						out := make([]Stmt, 0, len(preIdx)+len(preVal)+2+len(b.structInfo.fields))
						out = append(out, preIdx...)
						out = append(out, &LetStmt{Pos: s.Pos, Name: idxName, Value: idxVal})
						out = append(out, preVal...)
						out = append(out, &LetStmt{Pos: s.Pos, Name: valName, TypeRef: &TypeRef{Pos: s.Pos, Kind: "named", Name: b.structInfo.name}, Value: valVal})
						for _, fl := range b.structInfo.fields {
							out = append(out, &AssignStmt{
								Pos: s.Pos,
								Target: &IndexExpr{
									Pos:    s.Pos,
									Target: &IdentExpr{Pos: s.Pos, Name: soaColName(b.baseName, fl.name)},
									Index:  &IdentExpr{Pos: s.Pos, Name: idxName},
								},
								Op: "=",
								Value: &FieldExpr{
									Pos:    s.Pos,
									Target: &IdentExpr{Pos: s.Pos, Name: valName},
									Field:  fl.name,
								},
							})
						}
						return emit(out...)
					}
				}
			}
			cp := *s
			cp.Target = rewriteExpr(s.Target, env)
			cp.Value = rewriteExpr(s.Value, env)
			return emit(&cp)

		case *ExprStmt:
			cp := *s
			cp.Expr = rewriteExpr(s.Expr, env)
			return emit(&cp)
		case *ReturnStmt:
			cp := *s
			cp.Value = rewriteExpr(s.Value, env)
			return emit(&cp)
		case *FailStmt:
			cp := *s
			cp.Value = rewriteExpr(s.Value, env)
			return emit(&cp)
		case *DeferStmt:
			cp := *s
			saved := allowHoist
			allowHoist = false
			cp.Expr = rewriteExpr(s.Expr, env)
			allowHoist = saved
			if s.Body != nil {
				cp.Body = rewriteBlock(s.Body, cloneEnv(env))
			}
			return emit(&cp)
		case *WhileStmt:
			cp := *s
			saved := allowHoist
			allowHoist = false
			cp.Cond = rewriteExpr(s.Cond, env)
			allowHoist = saved
			cp.Body = rewriteBlock(s.Body, cloneEnv(env))
			return emit(&cp)
		case *ForStmt:
			cp := *s
			cp.Start = rewriteExpr(s.Start, env)
			cp.End = rewriteExpr(s.End, env)
			cp.Iter = rewriteExpr(s.Iter, env)
			bodyEnv := cloneEnv(env)
			delete(bodyEnv, s.Item)
			if s.Index != "" {
				delete(bodyEnv, s.Index)
			}
			cp.Body = rewriteBlock(s.Body, bodyEnv)
			return emit(&cp)
		case *GuardStmt:
			cp := *s
			cp.Cond = rewriteExpr(s.Cond, env)
			cp.Else = rewriteBlock(s.Else, cloneEnv(env))
			return emit(&cp)
		case *ArenaStmt:
			cp := *s
			cp.Capacity = rewriteExpr(s.Capacity, env)
			cp.Body = rewriteBlock(s.Body, cloneEnv(env))
			return emit(&cp)
		case *RforkStmt:
			cp := *s
			cp.Flags = rewriteExpr(s.Flags, env)
			cp.Body = rewriteBlock(s.Body, cloneEnv(env))
			return emit(&cp)
		case *MountStmt:
			cp := *s
			cp.Source = rewriteExpr(s.Source, env)
			cp.Target = rewriteExpr(s.Target, env)
			cp.Flags = rewriteExpr(s.Flags, env)
			return emit(&cp)
		case *SendStmt:
			cp := *s
			cp.Channel = rewriteExpr(s.Channel, env)
			cp.Value = rewriteExpr(s.Value, env)
			return emit(&cp)
		case *AltStmt:
			cp := *s
			cp.Arms = make([]AltArm, len(s.Arms))
			for i, arm := range s.Arms {
				ac := arm
				ac.Channel = rewriteExpr(arm.Channel, env)
				ac.Value = rewriteExpr(arm.Value, env)
				ac.TimeoutDur = rewriteExpr(arm.TimeoutDur, env)
				ac.Body = rewriteBlock(arm.Body, cloneEnv(env))
				cp.Arms[i] = ac
			}
			return emit(&cp)
		case *Block:
			return emit(rewriteBlock(s, cloneEnv(env)))
		case *IfExpr:
			return emit(rewriteExpr(s, env).(*IfExpr))
		case *MatchExpr:
			return emit(rewriteExpr(s, env).(*MatchExpr))
		case *ParExpr:
			return emit(rewriteExpr(s, env).(*ParExpr))
		default:
			return emit(st)
		}
	}

	rewriteBlock = func(blk *Block, env map[string]*soaArrayBinding) *Block {
		if blk == nil {
			return nil
		}
		outerPre := pendingPre
		outerAllow := allowHoist
		pendingPre = nil
		allowHoist = true
		cp := &Block{Pos: blk.Pos}
		for _, st := range blk.Stmts {
			cp.Stmts = append(cp.Stmts, rewriteStmt(st, env)...)
		}
		if blk.Tail != nil {
			cp.Tail = rewriteExpr(blk.Tail, env)
			if len(pendingPre) > 0 {
				cp.Stmts = append(cp.Stmts, pendingPre...)
			}
		}
		pendingPre = outerPre
		allowHoist = outerAllow
		return cp
	}

	for i, fn := range file.Funcs {
		if fn.Body == nil {
			clone.Funcs[i] = fn
			continue
		}
		fnEnv := cloneEnv(globalSOA)
		if fn.Receiver != nil {
			delete(fnEnv, fn.Receiver.Name)
		}
		for _, p := range fn.Params {
			delete(fnEnv, p.Name)
		}
		fnCopy := *fn
		fnCopy.Body = rewriteBlock(fn.Body, fnEnv)
		clone.Funcs[i] = &fnCopy
	}
	return &clone, diags
}

func isPureSOAIndex(e Expr) bool {
	switch x := e.(type) {
	case *IntLitExpr, *IdentExpr, *BoolLitExpr:
		return true
	case *ParenExpr:
		return isPureSOAIndex(x.Inner)
	case *CastExpr:
		return isPureSOAIndex(x.Value)
	}
	return false
}

func isNullLit(e Expr) bool {
	_, ok := e.(*NullLitExpr)
	return ok
}

// checkParForRaces rejects non-atomic writes to outer scalar bindings inside `par for`.
// Writes to `arr[loop_var]` (disjoint per iteration) and local bindings declared inside
// the loop body are permitted.
func (c *checker) checkParForRaces(fs *ForStmt, ctx *fnCheckCtx) {
	if fs == nil || fs.Body == nil || ctx == nil {
		return
	}
	outer := make(map[string]ir.Type)
	for cur := ctx.scope; cur != nil; cur = cur.parent {
		for name, b := range cur.vars {
			if _, exists := outer[name]; !exists {
				outer[name] = b.ty
			}
		}
	}
	for name, g := range c.cf.Globals {
		if _, exists := outer[name]; !exists {
			outer[name] = g.Type
		}
	}
	idxVar := fs.Item
	if fs.Index != "" {
		idxVar = fs.Index
	}
	local := map[string]bool{fs.Item: true}
	if fs.Index != "" {
		local[fs.Index] = true
	}
	var walk func(st Stmt)
	walk = func(st Stmt) {
		switch s := st.(type) {
		case *LetStmt:
			local[s.Name] = true
		case *AssignStmt:
			tgt := s.Target
			for {
				fe, ok := tgt.(*FieldExpr)
				if !ok {
					break
				}
				tgt = fe.Target
			}
			if id, ok := tgt.(*IdentExpr); ok {
				if _, isOuter := outer[id.Name]; isOuter && !local[id.Name] {
					c.errf(s.Pos, "KD3007", "use atomic::* or write to an index keyed by the loop variable",
						"data race in `par for`: plain write to captured outer variable %q", id.Name)
				}
			} else if ix, ok := tgt.(*IndexExpr); ok {
				if id, ok := ix.Target.(*IdentExpr); ok {
					if _, isOuter := outer[id.Name]; isOuter && !local[id.Name] {
						if iid, ok := ix.Index.(*IdentExpr); !ok || iid.Name != idxVar {
							c.errf(s.Pos, "KD3007", "index outer arrays strictly by loop index `"+idxVar+"` inside `par for`",
								"data race in `par for`: non-loop-keyed write to outer array %q", id.Name)
						}
					}
				}
			}
		case *Block:
			for _, sub := range s.Stmts {
				walk(sub)
			}
		case *IfExpr:
			if s.Then != nil {
				walk(s.Then)
			}
			if s.Else != nil {
				walk(s.Else)
			}
		case *MatchExpr:
			for _, arm := range s.Arms {
				if arm.Block != nil {
					walk(arm.Block)
				}
			}
		case *ParExpr:
			if s.Body != nil {
				walk(s.Body)
			}
		case *ExprStmt:
			switch ex := s.Expr.(type) {
			case *IfExpr:
				walk(ex)
			case *MatchExpr:
				walk(ex)
			case *ParExpr:
				walk(ex)
			}
		case *WhileStmt:
			if s.Body != nil {
				walk(s.Body)
			}
		case *ForStmt:
			if s.Body != nil {
				walk(s.Body)
			}
		case *GuardStmt:
			if s.Else != nil {
				walk(s.Else)
			}
		case *ArenaStmt:
			if s.Body != nil {
				walk(s.Body)
			}
		case *RforkStmt:
			if s.Body != nil {
				walk(s.Body)
			}
		case *DeferStmt:
			if s.Body != nil {
				walk(s.Body)
			}
		case *AltStmt:
			for _, arm := range s.Arms {
				if arm.Body != nil {
					walk(arm.Body)
				}
			}
		}
	}
	for _, st := range fs.Body.Stmts {
		walk(st)
	}
}
