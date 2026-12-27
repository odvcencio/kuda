package frontend

import (
	"fmt"
	"strings"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/ir"
)

// knownDotBuiltinScopes lists Kuda's canonical dotted module/namespace prefixes
// lowered internally to `ScopedIdentExpr` (`Scope: "a::b"`, `Name: "c"`).
var knownDotBuiltinScopes = map[string]bool{
	"os": true, "fs": true, "io": true, "clock": true, "rand": true,
	"atomic": true, "mem": true, "disk": true, "cancel": true, "arena": true,
	"p9": true, "plan9": true, "str": true, "math": true, "simd": true,
	"std": true, "sys": true, "par": true, "money": true, "wire": true,
	"fmt": true, "opt": true, "raw": true, "ffi": true, "mmio": true,
	"asm": true, "gpu": true, "dom": true, "net": true, "proc": true, "crypto": true,
	"http": true, "json": true, "csv": true, "sql": true, "sync": true,
	"time": true, "log": true, "bits": true, "codec": true, "hex": true,
	"base64": true, "url": true, "utf8": true, "path": true, "buf": true,
	"slice": true, "vec": true, "map": true, "set": true, "pqc": true,
	"OpenMode": true, "MountFlags": true, "SeekWhence": true, "RforkFlags": true,
	"memfs": true, "simclock": true, "verify": true,
}

func dotChainParts(e Expr) ([]string, bool) {
	var rev []string
	cur := e
	for {
		switch x := cur.(type) {
		case *FieldExpr:
			rev = append(rev, x.Field)
			cur = x.Target
		case *IdentExpr:
			rev = append(rev, x.Name)
			for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
				rev[i], rev[j] = rev[j], rev[i]
			}
			return rev, len(rev) >= 2
		default:
			return nil, false
		}
	}
}

// desugarDotScopes shallow-clones `file` and rewrites unshadowed dotted module,
// enum, and builtin namespace accesses (`os.argv`, `Status.Ready`, `sys.plan9.open`)
// into `*ScopedIdentExpr` (with `::` internal scope separator so every backend and
// verifier pass keeps working with zero churn). The caller's parsed AST remains
// untouched for `frontend.Format` / LSP.
func desugarDotScopes(file *File) *File {
	if file == nil {
		return nil
	}
	enums := make(map[string]bool, len(file.Enums))
	for _, ed := range file.Enums {
		enums[ed.Name] = true
	}
	globalVars := make(map[string]bool, len(file.Globals)+len(file.Consts))
	for _, gd := range file.Globals {
		globalVars[gd.Name] = true
	}
	for _, cd := range file.Consts {
		globalVars[cd.Name] = true
	}
	importRoots := make(map[string]bool, len(file.Imports))
	for _, imp := range file.Imports {
		if imp.Alias != "" && imp.Alias != "_" {
			importRoots[imp.Alias] = true
		} else if !imp.IsStr {
			p := strings.ReplaceAll(imp.Path, "::", ".")
			if idx := strings.LastIndexByte(p, '.'); idx >= 0 {
				importRoots[p[idx+1:]] = true
			} else if p != "" {
				importRoots[p] = true
			}
		}
	}

	isScopeRoot := func(root string, shadowed map[string]bool) bool {
		if shadowed[root] || globalVars[root] {
			return false
		}
		return enums[root] || knownDotBuiltinScopes[root] || importRoots[root]
	}

	cloneShadow := func(s map[string]bool) map[string]bool {
		out := make(map[string]bool, len(s)+4)
		for k, v := range s {
			out[k] = v
		}
		return out
	}
	var addPatBindings func(p MatchPattern, s map[string]bool)
	addPatBindings = func(p MatchPattern, s map[string]bool) {
		if p.Ident != "" {
			s[p.Ident] = true
		}
		for _, b := range p.Bindings {
			if b != "_" && b != "" {
				s[b] = true
			}
		}
		for _, alt := range p.Alts {
			addPatBindings(alt, s)
		}
	}

	var rwExpr func(e Expr, sh map[string]bool) Expr
	var rwStmt func(st Stmt, sh map[string]bool) Stmt
	var rwBlock func(b *Block, sh map[string]bool) *Block

	rwExpr = func(e Expr, sh map[string]bool) Expr {
		if e == nil {
			return nil
		}
		switch x := e.(type) {
		case *FieldExpr:
			if parts, ok := dotChainParts(x); ok && isScopeRoot(parts[0], sh) {
				// Leave `x.len` / `x.ptr` only when shadowed; enum/module roots never have `.len` fields.
				return &ScopedIdentExpr{
					Pos:   x.Pos,
					Scope: strings.Join(parts[:len(parts)-1], "::"),
					Name:  parts[len(parts)-1],
				}
			}
			cp := *x
			cp.Target = rwExpr(x.Target, sh)
			return &cp
		case *UnaryExpr:
			cp := *x
			cp.Operand = rwExpr(x.Operand, sh)
			return &cp
		case *BinaryExpr:
			cp := *x
			cp.Left = rwExpr(x.Left, sh)
			cp.Right = rwExpr(x.Right, sh)
			return &cp
		case *ParenExpr:
			cp := *x
			cp.Inner = rwExpr(x.Inner, sh)
			return &cp
		case *CastExpr:
			cp := *x
			cp.Value = rwExpr(x.Value, sh)
			return &cp
		case *TryExpr:
			cp := *x
			cp.Operand = rwExpr(x.Operand, sh)
			return &cp
		case *RecvExpr:
			cp := *x
			cp.Channel = rwExpr(x.Channel, sh)
			return &cp
		case *ChanExpr:
			cp := *x
			cp.Capacity = rwExpr(x.Capacity, sh)
			return &cp
		case *IndexExpr:
			cp := *x
			cp.Target = rwExpr(x.Target, sh)
			cp.Index = rwExpr(x.Index, sh)
			return &cp
		case *SliceExpr:
			cp := *x
			cp.Target = rwExpr(x.Target, sh)
			cp.Start = rwExpr(x.Start, sh)
			cp.End = rwExpr(x.End, sh)
			return &cp
		case *CallExpr:
			cp := *x
			cp.Callee = rwExpr(x.Callee, sh)
			cp.Args = make([]Expr, len(x.Args))
			for i, a := range x.Args {
				cp.Args[i] = rwExpr(a, sh)
			}
			return &cp
		case *StructLitExpr:
			cp := *x
			cp.Fields = make([]FieldInit, len(x.Fields))
			for i, fi := range x.Fields {
				cp.Fields[i] = FieldInit{Pos: fi.Pos, Name: fi.Name, Value: rwExpr(fi.Value, sh)}
			}
			return &cp
		case *ArrayLitExpr:
			cp := *x
			cp.Elems = make([]Expr, len(x.Elems))
			for i, el := range x.Elems {
				cp.Elems[i] = rwExpr(el, sh)
			}
			return &cp
		case *IfExpr:
			cp := *x
			cp.Cond = rwExpr(x.Cond, sh)
			cp.Then = rwBlock(x.Then, cloneShadow(sh))
			if x.Else != nil {
				cp.Else = rwStmt(x.Else, cloneShadow(sh))
			}
			return &cp
		case *MatchExpr:
			cp := *x
			cp.Scrutinee = rwExpr(x.Scrutinee, sh)
			cp.Arms = make([]MatchArm, len(x.Arms))
			for i, arm := range x.Arms {
				ac := arm
				armSh := cloneShadow(sh)
				addPatBindings(arm.Pattern, armSh)
				ac.Guard = rwExpr(arm.Guard, armSh)
				ac.Expr = rwExpr(arm.Expr, armSh)
				if arm.Block != nil {
					ac.Block = rwBlock(arm.Block, armSh)
				}
				cp.Arms[i] = ac
			}
			return &cp
		case *ParExpr:
			cp := *x
			cp.Body = rwBlock(x.Body, cloneShadow(sh))
			return &cp
		case *IntrinsicExpr:
			cp := *x
			cp.Arg = rwExpr(x.Arg, sh)
			return &cp
		default:
			return e
		}
	}

	rwStmt = func(st Stmt, sh map[string]bool) Stmt {
		if st == nil {
			return nil
		}
		switch s := st.(type) {
		case *LetStmt:
			cp := *s
			cp.Value = rwExpr(s.Value, sh)
			sh[s.Name] = true
			return &cp
		case *AssignStmt:
			cp := *s
			cp.Target = rwExpr(s.Target, sh)
			cp.Value = rwExpr(s.Value, sh)
			return &cp
		case *ExprStmt:
			cp := *s
			cp.Expr = rwExpr(s.Expr, sh)
			return &cp
		case *ReturnStmt:
			cp := *s
			cp.Value = rwExpr(s.Value, sh)
			return &cp
		case *FailStmt:
			cp := *s
			cp.Value = rwExpr(s.Value, sh)
			return &cp
		case *DeferStmt:
			cp := *s
			cp.Expr = rwExpr(s.Expr, sh)
			cp.Body = rwBlock(s.Body, cloneShadow(sh))
			return &cp
		case *ArenaStmt:
			cp := *s
			cp.Capacity = rwExpr(s.Capacity, sh)
			aSh := cloneShadow(sh)
			aSh[s.Name] = true
			cp.Body = rwBlock(s.Body, aSh)
			return &cp
		case *RforkStmt:
			cp := *s
			cp.Flags = rwExpr(s.Flags, sh)
			cp.Body = rwBlock(s.Body, cloneShadow(sh))
			return &cp
		case *MountStmt:
			cp := *s
			cp.Source = rwExpr(s.Source, sh)
			cp.Target = rwExpr(s.Target, sh)
			cp.Flags = rwExpr(s.Flags, sh)
			return &cp
		case *WhileStmt:
			cp := *s
			cp.Cond = rwExpr(s.Cond, sh)
			cp.Body = rwBlock(s.Body, cloneShadow(sh))
			return &cp
		case *ForStmt:
			cp := *s
			cp.Start = rwExpr(s.Start, sh)
			cp.End = rwExpr(s.End, sh)
			cp.Iter = rwExpr(s.Iter, sh)
			fSh := cloneShadow(sh)
			fSh[s.Item] = true
			if s.Index != "" {
				fSh[s.Index] = true
			}
			cp.Body = rwBlock(s.Body, fSh)
			return &cp
		case *GuardStmt:
			cp := *s
			cp.Cond = rwExpr(s.Cond, sh)
			cp.Else = rwBlock(s.Else, cloneShadow(sh))
			return &cp
		case *SendStmt:
			cp := *s
			cp.Channel = rwExpr(s.Channel, sh)
			cp.Value = rwExpr(s.Value, sh)
			return &cp
		case *AltStmt:
			cp := *s
			cp.Arms = make([]AltArm, len(s.Arms))
			for i, arm := range s.Arms {
				ac := arm
				ac.Channel = rwExpr(arm.Channel, sh)
				ac.Value = rwExpr(arm.Value, sh)
				ac.TimeoutDur = rwExpr(arm.TimeoutDur, sh)
				aSh := cloneShadow(sh)
				if arm.Binding != "" {
					aSh[arm.Binding] = true
				}
				ac.Body = rwBlock(arm.Body, aSh)
				cp.Arms[i] = ac
			}
			return &cp
		case *Block:
			return rwBlock(s, cloneShadow(sh))
		case *IfExpr:
			return rwExpr(s, sh).(*IfExpr)
		case *MatchExpr:
			return rwExpr(s, sh).(*MatchExpr)
		case *ParExpr:
			return rwExpr(s, sh).(*ParExpr)
		default:
			return st
		}
	}

	rwBlock = func(b *Block, sh map[string]bool) *Block {
		if b == nil {
			return nil
		}
		cp := &Block{Pos: b.Pos}
		if len(b.Stmts) > 0 {
			cp.Stmts = make([]Stmt, len(b.Stmts))
			for i, st := range b.Stmts {
				cp.Stmts[i] = rwStmt(st, sh)
			}
		}
		cp.Tail = rwExpr(b.Tail, sh)
		return cp
	}

	clone := *file
	if len(file.Consts) > 0 {
		clone.Consts = make([]*ConstDecl, len(file.Consts))
		for i, cd := range file.Consts {
			cp := *cd
			cp.Value = rwExpr(cd.Value, map[string]bool{})
			clone.Consts[i] = &cp
		}
	}
	if len(file.Globals) > 0 {
		clone.Globals = make([]*GlobalDecl, len(file.Globals))
		for i, gd := range file.Globals {
			cp := *gd
			cp.Value = rwExpr(gd.Value, map[string]bool{})
			clone.Globals[i] = &cp
		}
	}
	if len(file.Funcs) > 0 {
		clone.Funcs = make([]*FnDecl, len(file.Funcs))
		for i, fn := range file.Funcs {
			if fn.Body == nil {
				clone.Funcs[i] = fn
				continue
			}
			sh := make(map[string]bool, len(fn.Params)+1)
			if fn.Receiver != nil {
				sh[fn.Receiver.Name] = true
			}
			for _, p := range fn.Params {
				sh[p.Name] = true
			}
			cp := *fn
			cp.Body = rwBlock(fn.Body, sh)
			clone.Funcs[i] = &cp
		}
	}
	if len(file.Impls) > 0 {
		clone.Impls = make([]*ImplDecl, len(file.Impls))
		for i, im := range file.Impls {
			ic := *im
			ic.Methods = make([]*FnDecl, len(im.Methods))
			for j, fn := range im.Methods {
				if fn.Body == nil {
					ic.Methods[j] = fn
					continue
				}
				sh := make(map[string]bool, len(fn.Params)+1)
				if fn.Receiver != nil {
					sh[fn.Receiver.Name] = true
				}
				for _, p := range fn.Params {
					sh[p.Name] = true
				}
				cp := *fn
				cp.Body = rwBlock(fn.Body, sh)
				ic.Methods[j] = &cp
			}
			clone.Impls[i] = &ic
		}
	}
	if len(file.Verifies) > 0 {
		clone.Verifies = make([]*VerifyDecl, len(file.Verifies))
		for i, vd := range file.Verifies {
			sh := make(map[string]bool, len(vd.Params))
			for _, p := range vd.Params {
				sh[p.Name] = true
			}
			cp := *vd
			cp.Body = rwBlock(vd.Body, sh)
			clone.Verifies[i] = &cp
		}
	}
	return &clone
}

// InterpCallInfo stores the desugared format string and embedded expression ASTs
// for a single-string `println("hello {name}")` call while keeping the parsed AST intact.
type InterpCallInfo struct {
	Format string
	Args   []Expr
}

// parseInterpolatedString extracts `{expr}` / `{expr:spec}` placeholders (ignoring `{{` and `}}`)
// from a format literal string and parses each embedded expression via `Parse`.
func parseInterpolatedString(pos ir.Pos, val string) (string, []Expr, bool, []diag.Diagnostic) {
	if strings.IndexByte(val, '{') < 0 {
		return "", nil, false, nil
	}
	var fmtBuf strings.Builder
	var args []Expr
	var diags []diag.Diagnostic
	found := false

	for i := 0; i < len(val); i++ {
		ch := val[i]
		if ch == '{' {
			if i+1 < len(val) && val[i+1] == '{' {
				fmtBuf.WriteString("{{")
				i++
				continue
			}
			// Find matching `}` honoring nested `{...}` and quotes.
			depth := 1
			j := i + 1
			inStr := false
			for j < len(val) && depth > 0 {
				c := val[j]
				if inStr {
					if c == '\\' && j+1 < len(val) {
						j += 2
						continue
					}
					if c == '"' {
						inStr = false
					}
					j++
					continue
				}
				switch c {
				case '"':
					inStr = true
				case '{':
					depth++
				case '}':
					depth--
				}
				if depth > 0 {
					j++
				}
			}
			if depth != 0 {
				return "", nil, false, nil
			}
			inner := strings.TrimSpace(val[i+1 : j])
			// Empty `{}` or positional spec like `{:x}` is NOT inline interpolation.
			if inner == "" || strings.HasPrefix(inner, ":") {
				fmtBuf.WriteString(val[i : j+1])
				i = j
				continue
			}
			exprSrc := inner
			spec := ""
			if colon := findFormatSpecColon(inner); colon >= 0 {
				exprSrc = strings.TrimSpace(inner[:colon])
				spec = strings.TrimSpace(inner[colon+1:])
			}
			if exprSrc == "" {
				fmtBuf.WriteString(val[i : j+1])
				i = j
				continue
			}
			wrap := "pkg interp_tmp\nfunc interp_expr() {\n    let _v = " + exprSrc + "\n}\n"
			wf, wdiags, werr := Parse(pos.File, []byte(wrap))
			if werr != nil || len(wdiags) > 0 || wf == nil || len(wf.Funcs) == 0 || wf.Funcs[0].Body == nil || len(wf.Funcs[0].Body.Stmts) == 0 {
				diags = append(diags, diag.Diagnostic{
					Code:     "KD1001",
					Severity: diag.SeverityError,
					Line:     pos.Line,
					Col:      pos.Col,
					Message:  fmt.Sprintf("invalid interpolated expression %q", exprSrc),
					Hint:     "use a valid Kuda expression inside `{...}` or escape braces with `{{` / `}}`",
				})
				i = j
				continue
			}
			ls, ok := wf.Funcs[0].Body.Stmts[0].(*LetStmt)
			if !ok || ls.Value == nil {
				i = j
				continue
			}
			found = true
			args = append(args, ls.Value)
			if spec != "" {
				fmtBuf.WriteString("{:")
				fmtBuf.WriteString(spec)
				fmtBuf.WriteByte('}')
			} else {
				fmtBuf.WriteString("{}")
			}
			i = j
			continue
		}
		if ch == '}' && i+1 < len(val) && val[i+1] == '}' {
			fmtBuf.WriteString("}}")
			i++
			continue
		}
		fmtBuf.WriteByte(ch)
	}
	if !found && len(diags) == 0 {
		return "", nil, false, nil
	}
	return fmtBuf.String(), args, true, diags
}

func findFormatSpecColon(s string) int {
	depth := 0
	inStr := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inStr {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		case ':':
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// checkUnusedImports emits KD2050 for any imported alias, named item, or bare
// package import that is never referenced anywhere in the file.
// Blank imports (`import ... as _`) suppress the diagnostic.
func (c *checker) checkUnusedImports() {
	if c.cf == nil || c.cf.File == nil || len(c.cf.File.Imports) == 0 {
		return
	}
	usedIdents := make(map[string]bool)
	usedScopes := make(map[string]bool)
	hasExternalRef := false

	localDecls := make(map[string]bool)
	for _, fn := range c.cf.File.Funcs {
		localDecls[fn.Name] = true
	}
	for _, st := range c.cf.File.Structs {
		localDecls[st.Name] = true
	}
	for _, ed := range c.cf.File.Enums {
		localDecls[ed.Name] = true
	}
	for _, cd := range c.cf.File.Consts {
		localDecls[cd.Name] = true
	}
	for _, gd := range c.cf.File.Globals {
		localDecls[gd.Name] = true
	}
	for _, ex := range c.cf.File.Externs {
		localDecls[ex.Name] = true
	}
	for _, td := range c.cf.File.Aliases {
		localDecls[td.Name] = true
	}

	var markType func(tr *TypeRef)
	markType = func(tr *TypeRef) {
		if tr == nil {
			return
		}
		if tr.Name != "" {
			if idx := strings.IndexByte(tr.Name, '.'); idx > 0 {
				usedScopes[tr.Name[:idx]] = true
			} else {
				usedIdents[tr.Name] = true
				if !localDecls[tr.Name] && !isKnownTypeName(tr.Name) {
					hasExternalRef = true
				}
			}
		}
		markType(tr.Elem)
		if tr.ErrUnion != nil {
			markType(tr.ErrUnion.OkType)
			for _, et := range tr.ErrUnion.ErrTypes {
				markType(et)
			}
		}
		for _, a := range tr.Args {
			markType(a)
		}
	}

	var markExpr func(e Expr)
	var markStmt func(st Stmt)
	var markBlock func(b *Block)

	markExpr = func(e Expr) {
		if e == nil {
			return
		}
		switch x := e.(type) {
		case *IdentExpr:
			usedIdents[x.Name] = true
		case *ScopedIdentExpr:
			for _, seg := range strings.Split(x.Scope, "::") {
				usedScopes[seg] = true
				usedIdents[seg] = true
			}
			usedIdents[x.Name] = true
		case *FieldExpr:
			if parts, ok := dotChainParts(x); ok {
				for _, seg := range parts[:len(parts)-1] {
					usedScopes[seg] = true
				}
			}
			markExpr(x.Target)
		case *CallExpr:
			if id, ok := x.Callee.(*IdentExpr); ok {
				usedIdents[id.Name] = true
				if !localDecls[id.Name] && !isKnownBuiltinCall(id.Name) {
					hasExternalRef = true
				}
			} else {
				markExpr(x.Callee)
			}
			for _, a := range x.Args {
				markExpr(a)
			}
		case *UnaryExpr:
			markExpr(x.Operand)
		case *BinaryExpr:
			markExpr(x.Left)
			markExpr(x.Right)
		case *ParenExpr:
			markExpr(x.Inner)
		case *CastExpr:
			markExpr(x.Value)
			markType(x.TypeRef)
		case *TryExpr:
			markExpr(x.Operand)
		case *RecvExpr:
			markExpr(x.Channel)
		case *ChanExpr:
			markType(x.ElemType)
			markExpr(x.Capacity)
		case *IndexExpr:
			markExpr(x.Target)
			markExpr(x.Index)
		case *SliceExpr:
			markExpr(x.Target)
			markExpr(x.Start)
			markExpr(x.End)
		case *StructLitExpr:
			if idx := strings.IndexByte(x.TypeName, '.'); idx > 0 {
				usedScopes[x.TypeName[:idx]] = true
			} else {
				usedIdents[x.TypeName] = true
				if !localDecls[x.TypeName] {
					hasExternalRef = true
				}
			}
			for _, fi := range x.Fields {
				markExpr(fi.Value)
			}
		case *ArrayLitExpr:
			for _, el := range x.Elems {
				markExpr(el)
			}
		case *IfExpr:
			markExpr(x.Cond)
			markBlock(x.Then)
			if x.Else != nil {
				markStmt(x.Else)
			}
		case *MatchExpr:
			markExpr(x.Scrutinee)
			for _, arm := range x.Arms {
				if arm.Pattern.EnumName != "" {
					for _, seg := range strings.Split(strings.ReplaceAll(arm.Pattern.EnumName, "::", "."), ".") {
						usedScopes[seg] = true
					}
				}
				markExpr(arm.Guard)
				markExpr(arm.Expr)
				markBlock(arm.Block)
			}
		case *ParExpr:
			markBlock(x.Body)
		case *IntrinsicExpr:
			markType(x.TypeRef)
			markExpr(x.Arg)
		}
	}

	markStmt = func(st Stmt) {
		if st == nil {
			return
		}
		switch s := st.(type) {
		case *LetStmt:
			markType(s.TypeRef)
			markExpr(s.Value)
		case *AssignStmt:
			markExpr(s.Target)
			markExpr(s.Value)
		case *ExprStmt:
			markExpr(s.Expr)
		case *ReturnStmt:
			markExpr(s.Value)
		case *FailStmt:
			markExpr(s.Value)
		case *DeferStmt:
			markExpr(s.Expr)
			markBlock(s.Body)
		case *ArenaStmt:
			markExpr(s.Capacity)
			markBlock(s.Body)
		case *RforkStmt:
			markExpr(s.Flags)
			markBlock(s.Body)
		case *MountStmt:
			markExpr(s.Source)
			markExpr(s.Target)
			markExpr(s.Flags)
		case *WhileStmt:
			markExpr(s.Cond)
			markBlock(s.Body)
		case *ForStmt:
			markExpr(s.Start)
			markExpr(s.End)
			markExpr(s.Iter)
			markBlock(s.Body)
		case *GuardStmt:
			markExpr(s.Cond)
			markBlock(s.Else)
		case *SendStmt:
			markExpr(s.Channel)
			markExpr(s.Value)
		case *AltStmt:
			for _, arm := range s.Arms {
				markExpr(arm.Channel)
				markExpr(arm.Value)
				markExpr(arm.TimeoutDur)
				markBlock(arm.Body)
			}
		case *Block:
			markBlock(s)
		case *IfExpr:
			markExpr(s)
		case *MatchExpr:
			markExpr(s)
		case *ParExpr:
			markExpr(s)
		}
	}
	markBlock = func(b *Block) {
		if b == nil {
			return
		}
		for _, st := range b.Stmts {
			markStmt(st)
		}
		markExpr(b.Tail)
	}

	// Scan original parsed AST so interpolated expressions inside `println("{x}")` count too.
	for _, cd := range c.cf.File.Consts {
		markType(cd.TypeRef)
		markExpr(cd.Value)
	}
	for _, gd := range c.cf.File.Globals {
		markType(gd.TypeRef)
		markExpr(gd.Value)
	}
	for _, st := range c.cf.File.Structs {
		for _, fl := range st.Fields {
			markType(fl.TypeRef)
			markExpr(fl.Default)
		}
	}
	for _, ed := range c.cf.File.Enums {
		for _, v := range ed.Variants {
			for _, tt := range v.TupleTypes {
				markType(tt)
			}
			for _, rf := range v.RecordFields {
				markType(rf.TypeRef)
			}
		}
	}
	for _, fn := range c.cf.File.Funcs {
		if fn.Receiver != nil {
			markType(fn.Receiver.TypeRef)
		}
		for _, p := range fn.Params {
			markType(p.TypeRef)
		}
		markType(fn.RetType)
		markBlock(fn.Body)
	}
	for _, im := range c.cf.File.Impls {
		markType(im.Trait)
		markType(im.Target)
		for _, fn := range im.Methods {
			if fn.Receiver != nil {
				markType(fn.Receiver.TypeRef)
			}
			for _, p := range fn.Params {
				markType(p.TypeRef)
			}
			markType(fn.RetType)
			markBlock(fn.Body)
		}
	}
	for _, vd := range c.cf.File.Verifies {
		for _, p := range vd.Params {
			markType(p.TypeRef)
		}
		markBlock(vd.Body)
	}
	for _, ic := range c.cf.InterpCalls {
		for _, a := range ic.Args {
			markExpr(a)
		}
	}

	for _, imp := range c.cf.File.Imports {
		if imp.Alias == "_" {
			continue
		}
		if imp.Alias != "" {
			if !usedScopes[imp.Alias] && !usedIdents[imp.Alias] {
				c.errf(imp.Pos, "KD2050", "remove the unused import or prefix it with `as _`",
					"imported alias %q from %q is not used", imp.Alias, imp.Path)
			}
			continue
		}
		if len(imp.Items) > 0 {
			for _, item := range imp.Items {
				if !usedIdents[item] && !usedScopes[item] {
					c.errf(imp.Pos, "KD2050", "remove unused imported symbol `"+item+"`",
						"imported symbol %q from %q is not used", item, imp.Path)
				}
			}
			continue
		}
		p := strings.ReplaceAll(imp.Path, "::", ".")
		last := p
		if idx := strings.LastIndexByte(p, '.'); idx >= 0 {
			last = p[idx+1:]
		}
		if !usedScopes[last] && !usedIdents[last] && !hasExternalRef {
			c.errf(imp.Pos, "KD2050", "remove the unused import or use `import "+p+" as _`",
				"imported package %q is not used", imp.Path)
		}
	}
}

func isKnownTypeName(name string) bool {
	if _, ok := ir.LookupPrimitive(name); ok {
		return true
	}
	switch name {
	case "Arena", "Fid", "Idx", "Duration", "Bytes", "Money", "Self", "void", "bool", "str":
		return true
	}
	return false
}

func isKnownBuiltinCall(name string) bool {
	switch name {
	case "print", "println", "eprint", "eprintln", "assert", "panic", "trap",
		"some", "is_some", "is_none", "unwrap_or", "len", "sizeof", "clunk",
		"vec4f", "vec4i", "vec16u8", "money_mul_bps", "timeout", "mount", "bind",
		"exp", "log", "sin", "cos", "sqrt", "tanh", "relu", "abs", "min", "max", "floor", "ceil":
		return true
	}
	return false
}
