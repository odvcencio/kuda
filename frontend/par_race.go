package frontend

import (
	"fmt"
	"sort"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/ir"
)

type parAccess struct {
	plainRead   bool
	plainWrite  bool
	atomicTouch bool
}

// CheckParBlockRaces runs pairwise `par { ... }` block data-race checking
// over a parsed AST (used by `check` / `kuda lsp` for parity with `frontend.Compile`).
func CheckParBlockRaces(file *File) []diag.Diagnostic {
	if file == nil {
		return nil
	}
	file = desugarDotScopes(file)
	globals := make(map[string]ir.Type, len(file.Globals))
	for _, g := range file.Globals {
		globals[g.Name] = ir.TyInvalid
	}
	var out []diag.Diagnostic
	var checkBlock func(*Block, map[string]ir.Type)
	var checkStmt func(Stmt, map[string]ir.Type)
	var checkExpr func(Expr, map[string]ir.Type)
	checkExpr = func(e Expr, outer map[string]ir.Type) {
		if e == nil {
			return
		}
		switch x := e.(type) {
		case *ParExpr:
			if x.Body != nil && len(x.Body.Stmts) >= 2 {
				branches := x.Body.Stmts
				accesses := make([]map[string]*parAccess, len(branches))
				for i, br := range branches {
					acc := make(map[string]*parAccess)
					shadow := make(map[string]bool)
					collectParStmtAccess(br, outer, shadow, acc)
					accesses[i] = acc
				}
				reported := make(map[string]bool)
				for i := 0; i < len(accesses); i++ {
					for j := i + 1; j < len(accesses); j++ {
						var names []string
						for name := range accesses[i] {
							if _, ok := accesses[j][name]; ok {
								names = append(names, name)
							}
						}
						sort.Strings(names)
						for _, name := range names {
							a, b := accesses[i][name], accesses[j][name]
							conflict := ""
							switch {
							case a.plainWrite && b.plainWrite:
								conflict = "write-write"
							case (a.plainWrite && b.plainRead) || (a.plainRead && b.plainWrite):
								conflict = "read-write"
							case (a.atomicTouch && (b.plainRead || b.plainWrite)) || (b.atomicTouch && (a.plainRead || a.plainWrite)):
								conflict = "mixed atomic/non-atomic"
							}
							if conflict == "" || reported[name] {
								continue
							}
							reported[name] = true
							pos := branches[j].StmtPos()
							out = append(out, diag.Diagnostic{
								Code:     "KD3007",
								Severity: diag.SeverityError,
								Line:     pos.Line,
								Col:      pos.Col,
								Message:  fmt.Sprintf("data race in par block: %s conflict on shared variable %q between branch %d and branch %d", conflict, name, i+1, j+1),
								Hint:     "use disjoint branch-local variables, communicate over chan<T>, or synchronize with atomic::*",
							})
						}
					}
				}
				for _, br := range branches {
					checkStmt(br, outer)
				}
			}
		case *IfExpr:
			checkExpr(x.Cond, outer)
			checkBlock(x.Then, outer)
			checkStmt(x.Else, outer)
		case *ParenExpr:
			checkExpr(x.Inner, outer)
		case *UnaryExpr:
			checkExpr(x.Operand, outer)
		case *BinaryExpr:
			checkExpr(x.Left, outer)
			checkExpr(x.Right, outer)
		case *CallExpr:
			checkExpr(x.Callee, outer)
			for _, a := range x.Args {
				checkExpr(a, outer)
			}
		}
	}
	checkStmt = func(st Stmt, scope map[string]ir.Type) {
		if st == nil {
			return
		}
		switch s := st.(type) {
		case *LetStmt:
			checkExpr(s.Value, scope)
			scope[s.Name] = ir.TyInvalid
		case *AssignStmt:
			checkExpr(s.Target, scope)
			checkExpr(s.Value, scope)
		case *ExprStmt:
			checkExpr(s.Expr, scope)
		case *ParExpr:
			checkExpr(s, scope)
		case *ReturnStmt:
			checkExpr(s.Value, scope)
		case *WhileStmt:
			checkExpr(s.Cond, scope)
			checkBlock(s.Body, scope)
		case *ForStmt:
			checkExpr(s.Start, scope)
			checkExpr(s.End, scope)
			checkExpr(s.Iter, scope)
			loopScope := make(map[string]ir.Type, len(scope)+2)
			for k, v := range scope {
				loopScope[k] = v
			}
			if s.Index != "" {
				loopScope[s.Index] = ir.TyInvalid
			}
			if s.Item != "" {
				loopScope[s.Item] = ir.TyInvalid
			}
			checkBlock(s.Body, loopScope)
		case *Block:
			checkBlock(s, scope)
		case *DeferStmt:
			checkBlock(s.Body, scope)
		case *ArenaStmt:
			checkExpr(s.Capacity, scope)
			checkBlock(s.Body, scope)
		case *RforkStmt:
			checkExpr(s.Flags, scope)
			checkBlock(s.Body, scope)
		}
	}
	checkBlock = func(b *Block, parent map[string]ir.Type) {
		if b == nil {
			return
		}
		scope := make(map[string]ir.Type, len(parent)+len(b.Stmts))
		for k, v := range parent {
			scope[k] = v
		}
		for _, st := range b.Stmts {
			checkStmt(st, scope)
		}
		checkExpr(b.Tail, scope)
	}
	for _, fn := range file.Funcs {
		if fn.Body == nil {
			continue
		}
		scope := make(map[string]ir.Type, len(globals)+len(fn.Params))
		for k, v := range globals {
			scope[k] = v
		}
		for _, p := range fn.Params {
			scope[p.Name] = ir.TyInvalid
		}
		checkBlock(fn.Body, scope)
	}
	return out
}

// checkParDataRaces statically verifies that no two branches of a `par` block
// race on a captured non-channel outer variable (or module global). Independent
// disjoint locals, read-read sharing, synchronized `chan<T>` ops, and all-atomic
// `atomic::*` accesses pass; write-write, read-write, and mixed atomic/plain
// conflicts emit KD3007.
func (c *checker) checkParDataRaces(pe *ParExpr, ctx *fnCheckCtx) {
	if pe == nil || pe.Body == nil || ctx == nil || len(pe.Body.Stmts) < 2 {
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

	branches := pe.Body.Stmts
	accesses := make([]map[string]*parAccess, len(branches))
	for i, br := range branches {
		acc := make(map[string]*parAccess)
		shadow := make(map[string]bool)
		collectParStmtAccess(br, outer, shadow, acc)
		accesses[i] = acc
	}

	// Deterministic pairwise conflict detection.
	reported := make(map[string]bool)
	for i := 0; i < len(accesses); i++ {
		for j := i + 1; j < len(accesses); j++ {
			var names []string
			for name := range accesses[i] {
				if _, ok := accesses[j][name]; ok {
					names = append(names, name)
				}
			}
			sort.Strings(names)
			for _, name := range names {
				a, b := accesses[i][name], accesses[j][name]
				conflict := ""
				switch {
				case a.plainWrite && b.plainWrite:
					conflict = "write-write"
				case (a.plainWrite && b.plainRead) || (a.plainRead && b.plainWrite):
					conflict = "read-write"
				case (a.atomicTouch && (b.plainRead || b.plainWrite)) || (b.atomicTouch && (a.plainRead || a.plainWrite)):
					conflict = "mixed atomic/non-atomic"
				}
				if conflict == "" {
					continue
				}
				if reported[name] {
					continue
				}
				reported[name] = true
				c.errf(branches[j].StmtPos(), "KD3007",
					"use disjoint branch-local variables, communicate over chan<T>, or synchronize with atomic::*",
					"data race in par block: %s conflict on shared variable %q between branch %d and branch %d",
					conflict, name, i+1, j+1)
			}
		}
	}
}

func markParAccess(name string, outer map[string]ir.Type, shadow map[string]bool, acc map[string]*parAccess, kind string) {
	if name == "" || shadow[name] {
		return
	}
	ty, isOuter := outer[name]
	if !isOuter || ty.Kind == ir.TypeChan {
		return
	}
	a, ok := acc[name]
	if !ok {
		a = &parAccess{}
		acc[name] = a
	}
	switch kind {
	case "write":
		a.plainWrite = true
	case "read":
		a.plainRead = true
	case "atomic":
		a.atomicTouch = true
	}
}

func collectParBlockAccess(b *Block, outer map[string]ir.Type, shadow map[string]bool, acc map[string]*parAccess) {
	if b == nil {
		return
	}
	inner := make(map[string]bool, len(shadow)+4)
	for k, v := range shadow {
		inner[k] = v
	}
	for _, st := range b.Stmts {
		collectParStmtAccess(st, outer, inner, acc)
	}
	if b.Tail != nil {
		collectParExprAccess(b.Tail, outer, inner, acc)
	}
}

func collectParStmtAccess(st Stmt, outer map[string]ir.Type, shadow map[string]bool, acc map[string]*parAccess) {
	if st == nil {
		return
	}
	switch s := st.(type) {
	case *Block:
		collectParBlockAccess(s, outer, shadow, acc)
	case *LetStmt:
		collectParExprAccess(s.Value, outer, shadow, acc)
		shadow[s.Name] = true
	case *AssignStmt:
		if root := rootIdent(s.Target); root != "" {
			markParAccess(root, outer, shadow, acc, "write")
			if s.Op != "=" {
				markParAccess(root, outer, shadow, acc, "read")
			}
		}
		collectParTargetSubExprs(s.Target, outer, shadow, acc)
		collectParExprAccess(s.Value, outer, shadow, acc)
	case *ReturnStmt:
		collectParExprAccess(s.Value, outer, shadow, acc)
	case *FailStmt:
		collectParExprAccess(s.Value, outer, shadow, acc)
	case *DeferStmt:
		collectParBlockAccess(s.Body, outer, shadow, acc)
		collectParExprAccess(s.Expr, outer, shadow, acc)
	case *ArenaStmt:
		collectParExprAccess(s.Capacity, outer, shadow, acc)
		inner := copyBoolMap(shadow)
		inner[s.Name] = true
		collectParBlockAccess(s.Body, outer, inner, acc)
	case *RforkStmt:
		collectParExprAccess(s.Flags, outer, shadow, acc)
		collectParBlockAccess(s.Body, outer, shadow, acc)
	case *MountStmt:
		collectParExprAccess(s.Source, outer, shadow, acc)
		collectParExprAccess(s.Target, outer, shadow, acc)
		collectParExprAccess(s.Flags, outer, shadow, acc)
	case *WhileStmt:
		collectParExprAccess(s.Cond, outer, shadow, acc)
		collectParBlockAccess(s.Body, outer, shadow, acc)
	case *ForStmt:
		collectParExprAccess(s.Start, outer, shadow, acc)
		collectParExprAccess(s.End, outer, shadow, acc)
		collectParExprAccess(s.Iter, outer, shadow, acc)
		inner := copyBoolMap(shadow)
		inner[s.Item] = true
		collectParBlockAccess(s.Body, outer, inner, acc)
	case *IfExpr:
		collectParExprAccess(s.Cond, outer, shadow, acc)
		collectParBlockAccess(s.Then, outer, shadow, acc)
		if s.Else != nil {
			collectParStmtAccess(s.Else, outer, shadow, acc)
		}
	case *MatchExpr:
		collectParExprAccess(s.Scrutinee, outer, shadow, acc)
		for _, arm := range s.Arms {
			inner := copyBoolMap(shadow)
			for _, b := range arm.Pattern.Bindings {
				if b != "_" {
					inner[b] = true
				}
			}
			if arm.Pattern.Ident != "" && arm.Pattern.Ident != "_" {
				inner[arm.Pattern.Ident] = true
			}
			collectParExprAccess(arm.Guard, outer, inner, acc)
			collectParBlockAccess(arm.Block, outer, inner, acc)
			collectParExprAccess(arm.Expr, outer, inner, acc)
		}
	case *ParExpr:
		collectParBlockAccess(s.Body, outer, shadow, acc)
	case *AltStmt:
		for _, arm := range s.Arms {
			inner := copyBoolMap(shadow)
			if arm.IsRecv && arm.Binding != "" && arm.Binding != "_" {
				inner[arm.Binding] = true
			}
			collectParExprAccess(arm.Value, outer, inner, acc)
			collectParBlockAccess(arm.Body, outer, inner, acc)
		}
	case *SendStmt:
		// Channel itself is synchronized; inspect only sent payload.
		collectParExprAccess(s.Value, outer, shadow, acc)
	case *ExprStmt:
		collectParExprAccess(s.Expr, outer, shadow, acc)
	}
}

func collectParTargetSubExprs(tgt Expr, outer map[string]ir.Type, shadow map[string]bool, acc map[string]*parAccess) {
	switch x := tgt.(type) {
	case *IndexExpr:
		collectParTargetSubExprs(x.Target, outer, shadow, acc)
		collectParExprAccess(x.Index, outer, shadow, acc)
	case *FieldExpr:
		collectParTargetSubExprs(x.Target, outer, shadow, acc)
	case *UnaryExpr:
		collectParTargetSubExprs(x.Operand, outer, shadow, acc)
	}
}

func collectParExprAccess(e Expr, outer map[string]ir.Type, shadow map[string]bool, acc map[string]*parAccess) {
	if e == nil {
		return
	}
	switch x := e.(type) {
	case *IdentExpr:
		markParAccess(x.Name, outer, shadow, acc, "read")
	case *ParenExpr:
		collectParExprAccess(x.Inner, outer, shadow, acc)
	case *UnaryExpr:
		if x.Op == "&mut" {
			if root := rootIdent(x.Operand); root != "" {
				markParAccess(root, outer, shadow, acc, "write")
			}
			collectParTargetSubExprs(x.Operand, outer, shadow, acc)
			return
		}
		collectParExprAccess(x.Operand, outer, shadow, acc)
	case *BinaryExpr:
		collectParExprAccess(x.Left, outer, shadow, acc)
		collectParExprAccess(x.Right, outer, shadow, acc)
	case *CastExpr:
		collectParExprAccess(x.Value, outer, shadow, acc)
	case *FieldExpr:
		collectParExprAccess(x.Target, outer, shadow, acc)
	case *IndexExpr:
		collectParExprAccess(x.Target, outer, shadow, acc)
		collectParExprAccess(x.Index, outer, shadow, acc)
	case *SliceExpr:
		collectParExprAccess(x.Target, outer, shadow, acc)
		collectParExprAccess(x.Start, outer, shadow, acc)
		collectParExprAccess(x.End, outer, shadow, acc)
	case *TryExpr:
		collectParExprAccess(x.Operand, outer, shadow, acc)
	case *RecvExpr:
		// Receiving from chan<T> is synchronized.
	case *ChanExpr:
		collectParExprAccess(x.Capacity, outer, shadow, acc)
	case *StructLitExpr:
		for _, f := range x.Fields {
			collectParExprAccess(f.Value, outer, shadow, acc)
		}
	case *ArrayLitExpr:
		for _, el := range x.Elems {
			collectParExprAccess(el, outer, shadow, acc)
		}
	case *IfExpr:
		collectParExprAccess(x.Cond, outer, shadow, acc)
		collectParBlockAccess(x.Then, outer, shadow, acc)
		if x.Else != nil {
			collectParStmtAccess(x.Else, outer, shadow, acc)
		}
	case *MatchExpr:
		collectParExprAccess(x.Scrutinee, outer, shadow, acc)
		for _, arm := range x.Arms {
			inner := copyBoolMap(shadow)
			for _, b := range arm.Pattern.Bindings {
				if b != "_" {
					inner[b] = true
				}
			}
			collectParExprAccess(arm.Guard, outer, inner, acc)
			collectParBlockAccess(arm.Block, outer, inner, acc)
			collectParExprAccess(arm.Expr, outer, inner, acc)
		}
	case *ParExpr:
		collectParBlockAccess(x.Body, outer, shadow, acc)
	case *IntrinsicExpr:
		collectParExprAccess(x.Arg, outer, shadow, acc)
	case *CallExpr:
		if sc, ok := x.Callee.(*ScopedIdentExpr); ok && (sc.Scope == "atomic" || sc.Scope == "sys::atomic") {
			if len(x.Args) > 0 {
				if ue, ok := x.Args[0].(*UnaryExpr); ok && (ue.Op == "&" || ue.Op == "&mut") {
					if root := rootIdent(ue.Operand); root != "" {
						markParAccess(root, outer, shadow, acc, "atomic")
					}
					collectParTargetSubExprs(ue.Operand, outer, shadow, acc)
				} else {
					collectParExprAccess(x.Args[0], outer, shadow, acc)
				}
				for i := 1; i < len(x.Args); i++ {
					collectParExprAccess(x.Args[i], outer, shadow, acc)
				}
			}
			return
		}
		collectParExprAccess(x.Callee, outer, shadow, acc)
		for _, a := range x.Args {
			if id, ok := a.(*IdentExpr); ok {
				if ty, isOuter := outer[id.Name]; isOuter && ty.Kind == ir.TypeSlice && ty.Mutable {
					markParAccess(id.Name, outer, shadow, acc, "write")
					continue
				}
			}
			collectParExprAccess(a, outer, shadow, acc)
		}
	}
}

func copyBoolMap(m map[string]bool) map[string]bool {
	out := make(map[string]bool, len(m)+4)
	for k, v := range m {
		out[k] = v
	}
	return out
}

// ParallelLoop tracks the binding that gives each worker a unique position.
// The element of a collection can repeat. Only its ordinal or a range counter
// can prove two iterations write different cells.
type ParallelLoop struct {
	parent *ParallelLoop
	level  int
	key    *borrowRoot
}

func NewParallelLoop(parent *ParallelLoop, level int, key *BorrowBinding) *ParallelLoop {
	p := &ParallelLoop{parent: parent, level: level}
	if key != nil {
		p.key = key.bound.symbol
	}
	return p
}

// ParallelIndex represents one dimension of the array or slice being written.
type ParallelIndex struct {
	Base, Index BorrowValue
}

// CheckStore checks actual storage and binding identity, not source spellings.
// A key that shadows a loop index has a different root. A fresh descriptor
// inside the loop can shift a shared slice so that even v[i] aliases v[j].
func (p *ParallelLoop) CheckStore(target BorrowValue, indices []ParallelIndex) string {
	for ; p != nil; p = p.parent {
		for _, dst := range target.places {
			if dst.root.level < p.level && !p.disjoint(indices) {
				return "parallel iterations may write the same location in " + dst.root.name
			}
		}
	}
	return ""
}

func (p *ParallelLoop) disjoint(indices []ParallelIndex) bool {
	if p.key == nil || p.key.addressTaken {
		return false
	}
	for _, proj := range indices {
		if proj.Index.bound.symbol != p.key || len(proj.Base.places) != 1 {
			continue
		}
		if proj.Base.places[0].root.level < p.level {
			return true
		}
	}
	return false
}

const ParallelStoreHint = "write to a local, use atomic operations, or index shared storage by the range counter or explicit iteration index"

func (c *checker) checkParallelStore(ctx *fnCheckCtx, s *AssignStmt) {
	var indices []ParallelIndex
	e := s.Target
path:
	for {
		switch x := unwrapParens(e).(type) {
		case *FieldExpr:
			if c.cf.ExprTypes[x.Target].Kind == ir.TypeRef {
				break path
			}
			e = x.Target
		case *IndexExpr:
			indices = append(indices, ParallelIndex{Base: ctx.borrows[x.Target], Index: ctx.borrows[x.Index]})
			// Following a view changes storage. An index into an array of
			// slice descriptors proves nothing about their backing buffers.
			if c.cf.ExprTypes[x.Target].Kind == ir.TypeSlice {
				break path
			}
			e = x.Target
		default:
			break path
		}
	}
	if msg := ctx.parallel.CheckStore(ctx.borrows[s.Target], indices); msg != "" {
		c.errf(s.Pos, "KD3007", ParallelStoreHint, "%s", msg)
	}
}
