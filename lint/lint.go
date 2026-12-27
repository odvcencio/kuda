// Package lint implements Kuda's AST- and IR-backed code-quality linter and
// mechanical architectural Watch-Out guardrails (KD7001-KD7004, KD7010-KD7014).
package lint

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/kdm"
)

// Severity classifies a lint or architectural guardrail finding.
type Severity string

const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
	SeverityInfo    Severity = "info"
)

// Finding describes one diagnostic emitted by package lint.
type Finding struct {
	Code     string   `json:"code"`
	Rule     string   `json:"rule"`
	Severity Severity `json:"severity"`
	File     string   `json:"file"`
	Line     int      `json:"line"`
	Col      int      `json:"col"`
	Message  string   `json:"message"`
	Hint     string   `json:"hint,omitempty"`
}

func (f Finding) String() string {
	loc := f.File
	if f.Line > 0 {
		loc = fmt.Sprintf("%s:%d:%d", f.File, f.Line, f.Col)
	}
	return fmt.Sprintf("%s: %s [%s/%s]: %s", loc, f.Severity, f.Code, f.Rule, f.Message)
}

// Options configures lint execution.
type Options struct {
	// Strict fails Report.Passed when warnings are present in addition to errors.
	Strict bool
	// CheckArchInvariants enables repository-level Go/selfhost Watch-Out checks
	// when LintPath is invoked on a repository root directory.
	CheckArchInvariants bool
}

// Report summarizes all lint findings across checked files.
type Report struct {
	FilesChecked int       `json:"files_checked"`
	Findings     []Finding `json:"findings,omitempty"`
	Errors       int       `json:"errors"`
	Warnings     int       `json:"warnings"`
	Passed       bool      `json:"passed"`
}

func newReport() *Report {
	return &Report{Passed: true}
}

func (r *Report) add(f Finding, strict bool) {
	r.Findings = append(r.Findings, f)
	switch f.Severity {
	case SeverityError:
		r.Errors++
	case SeverityWarning:
		r.Warnings++
	}
	r.Passed = r.Errors == 0 && (!strict || r.Warnings == 0)
}

func (r *Report) merge(other *Report, strict bool) {
	if other == nil {
		return
	}
	r.FilesChecked += other.FilesChecked
	for _, f := range other.Findings {
		r.add(f, strict)
	}
}

// LintPath lints a single `.kd` / `.kdm` file or recursively walks a directory.
// When opts.CheckArchInvariants is set and path contains go.mod, repository-level
// Watch-Out #3 checks on pure Go packages and selfhost/ are also executed.
func LintPath(path string, opts Options) (*Report, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		src, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".kdm":
			return LintKDMSource(path, src, opts)
		case ".kd":
			return LintKDSource(path, src, opts)
		default:
			return nil, fmt.Errorf("lint: unsupported file extension %q (expected .kd or .kdm)", path)
		}
	}

	rep := newReport()
	err = filepath.WalkDir(path, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".kuda", "node_modules", "vendor":
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(p))
		if ext != ".kd" && ext != ".kdm" {
			return nil
		}
		src, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		var sub *Report
		if ext == ".kdm" {
			sub, rerr = LintKDMSource(p, src, opts)
		} else {
			sub, rerr = LintKDSource(p, src, opts)
		}
		if rerr != nil {
			return rerr
		}
		rep.merge(sub, opts.Strict)
		return nil
	})
	if err != nil {
		return nil, err
	}

	if opts.CheckArchInvariants {
		if _, statErr := os.Stat(filepath.Join(path, "go.mod")); statErr == nil {
			goRep, gerr := auditGoAndSelfhostNoMemfs(path)
			if gerr != nil {
				return nil, gerr
			}
			rep.merge(goRep, opts.Strict)
			gpuRep, uerr := auditGoGPUBoundary(path)
			if uerr != nil {
				return nil, uerr
			}
			rep.merge(gpuRep, opts.Strict)
		}
	}
	return rep, nil
}

// LintKDSource parses and lints a single Kuda (`.kd`) source file for
// Watch-Outs KD7001/KD7003/KD7004 and quality rules KD7010-KD7012, KD7014.
func LintKDSource(filename string, src []byte, opts Options) (*Report, error) {
	rep := newReport()
	rep.FilesChecked = 1
	file, _, err := frontend.Parse(filename, src)
	if err != nil || file == nil {
		// Parse errors are owned by frontend/kuda check; return clean lint report.
		return rep, nil
	}
	for _, f := range checkKDArchWatchOuts(filename, file) {
		rep.add(f, opts.Strict)
	}
	for _, f := range checkKDQuality(filename, file) {
		rep.add(f, opts.Strict)
	}
	return rep, nil
}

// LintKDMSource parses and lints a single Kuda Markup (`.kdm`) source file for
// Watch-Out KD7002 (coarse batched GSXM DOM patches) and KD7013 (unverified islands).
func LintKDMSource(filename string, src []byte, opts Options) (*Report, error) {
	rep := newReport()
	rep.FilesChecked = 1
	file, _ := kdm.Parse(filename, src)
	if file == nil {
		return rep, nil
	}
	// KD7013: @island component with signal(s) but zero @invariant / @eventually.
	for _, comp := range file.Components {
		if !comp.Island {
			continue
		}
		hasSignal := false
		hasSpec := false
		for _, decl := range comp.Decls {
			switch decl.(type) {
			case *kdm.SignalDecl:
				hasSignal = true
			case *kdm.InvariantDecl, *kdm.EventuallyDecl:
				hasSpec = true
			}
		}
		if hasSignal && !hasSpec {
			rep.add(Finding{
				Code:     "KD7013",
				Rule:     "unverified-kdm-island",
				Severity: SeverityWarning,
				File:     filename,
				Line:     comp.Span.Line,
				Col:      comp.Span.Col,
				Message:  fmt.Sprintf("@island %q declares reactive signal(s) with no @invariant or @eventually specification", comp.Name),
				Hint:     "Add at least one @invariant(...) or @eventually(...) spec so kuda kdm verify can prove UI safety and liveness.",
			}, opts.Strict)
		}
	}

	// KD7002: compile @island modules (with generous byte cap so oversized test
	// islands are still inspected) and verify <= 1 GSXM p9_write per dispatch.
	prog, _, cerr := kdm.Compile(filename, src)
	if cerr == nil && prog != nil && len(prog.Islands) > 0 {
		bundle, berr := kdm.CompileBundle(prog, kdm.BundleOptions{MaxIslandBytes: 1 << 20})
		if berr == nil && bundle != nil {
			for _, isl := range bundle.Islands {
				for _, f := range CheckIslandModuleDOMPatches(filename, isl) {
					rep.add(f, opts.Strict)
				}
			}
		}
	}
	return rep, nil
}

// ── Quality Rules KD7010-KD7012, KD7014 ───────────────────────────────────────

func checkKDQuality(filename string, file *frontend.File) []Finding {
	var out []Finding
	out = append(out, checkUnusedImports(filename, file)...)
	for _, fn := range file.Funcs {
		if fn.Body == nil {
			continue
		}
		out = append(out, checkDeadBranchesBlock(filename, fn.Body)...)
		out = append(out, checkUnusedLocalsBlock(filename, fn.Body)...)
		if fn.Pub {
			out = append(out, checkUnbudgetedDiskWrite(filename, fn)...)
		}
	}
	for _, vd := range file.Verifies {
		if vd.Body == nil {
			continue
		}
		out = append(out, checkDeadBranchesBlock(filename, vd.Body)...)
		out = append(out, checkUnusedLocalsBlock(filename, vd.Body)...)
	}
	return out
}

func checkDeadBranchesBlock(filename string, blk *frontend.Block) []Finding {
	if blk == nil {
		return nil
	}
	var out []Finding
	var walkStmt func(frontend.Stmt)
	var walkBlock func(*frontend.Block)
	var walkExpr func(frontend.Expr)

	unwrapBool := func(e frontend.Expr) (bool, bool) {
		for e != nil {
			if p, ok := e.(*frontend.ParenExpr); ok {
				e = p.Inner
				continue
			}
			if b, ok := e.(*frontend.BoolLitExpr); ok {
				return b.Val, true
			}
			return false, false
		}
		return false, false
	}

	walkBlock = func(b *frontend.Block) {
		if b == nil {
			return
		}
		for _, s := range b.Stmts {
			walkStmt(s)
		}
		walkExpr(b.Tail)
	}

	walkStmt = func(s frontend.Stmt) {
		if s == nil {
			return
		}
		switch x := s.(type) {
		case *frontend.Block:
			walkBlock(x)
		case *frontend.LetStmt:
			walkExpr(x.Value)
		case *frontend.ReturnStmt:
			walkExpr(x.Value)
		case *frontend.FailStmt:
			walkExpr(x.Value)
		case *frontend.DeferStmt:
			walkBlock(x.Body)
			walkExpr(x.Expr)
		case *frontend.ArenaStmt:
			walkExpr(x.Capacity)
			walkBlock(x.Body)
		case *frontend.RforkStmt:
			walkExpr(x.Flags)
			walkBlock(x.Body)
		case *frontend.MountStmt:
			walkExpr(x.Source)
			walkExpr(x.Target)
			walkExpr(x.Flags)
		case *frontend.WhileStmt:
			if v, ok := unwrapBool(x.Cond); ok && !v {
				out = append(out, Finding{
					Code:     "KD7011",
					Rule:     "dead-branch",
					Severity: SeverityWarning,
					File:     filename,
					Line:     x.Pos.Line,
					Col:      x.Pos.Col,
					Message:  "while false loop body is unreachable dead code",
					Hint:     "Remove the unreachable loop or replace the constant false condition.",
				})
			}
			walkExpr(x.Cond)
			walkBlock(x.Body)
		case *frontend.ForStmt:
			walkExpr(x.Start)
			walkExpr(x.End)
			walkExpr(x.Iter)
			walkBlock(x.Body)
		case *frontend.AssignStmt:
			walkExpr(x.Target)
			walkExpr(x.Value)
		case *frontend.SendStmt:
			walkExpr(x.Channel)
			walkExpr(x.Value)
		case *frontend.AltStmt:
			for _, arm := range x.Arms {
				walkExpr(arm.Channel)
				walkExpr(arm.Value)
				walkBlock(arm.Body)
			}
		case *frontend.ExprStmt:
			walkExpr(x.Expr)
		case *frontend.IfExpr:
			walkExpr(x)
		case *frontend.ParExpr:
			walkBlock(x.Body)
		case *frontend.MatchExpr:
			walkExpr(x)
		}
	}

	walkExpr = func(e frontend.Expr) {
		if e == nil {
			return
		}
		switch x := e.(type) {
		case *frontend.IfExpr:
			if v, ok := unwrapBool(x.Cond); ok {
				out = append(out, Finding{
					Code:     "KD7011",
					Rule:     "dead-branch",
					Severity: SeverityWarning,
					File:     filename,
					Line:     x.Pos.Line,
					Col:      x.Pos.Col,
					Message:  fmt.Sprintf("constant branch condition `if %t` leaves one branch unreachable", v),
					Hint:     "Simplify the conditional to keep only the reachable branch.",
				})
			}
			walkExpr(x.Cond)
			walkBlock(x.Then)
			walkStmt(x.Else)
		case *frontend.UnaryExpr:
			walkExpr(x.Operand)
		case *frontend.BinaryExpr:
			walkExpr(x.Left)
			walkExpr(x.Right)
		case *frontend.CastExpr:
			walkExpr(x.Value)
		case *frontend.CallExpr:
			walkExpr(x.Callee)
			for _, a := range x.Args {
				walkExpr(a)
			}
		case *frontend.FieldExpr:
			walkExpr(x.Target)
		case *frontend.IndexExpr:
			walkExpr(x.Target)
			walkExpr(x.Index)
		case *frontend.SliceExpr:
			walkExpr(x.Target)
			walkExpr(x.Start)
			walkExpr(x.End)
		case *frontend.TryExpr:
			walkExpr(x.Operand)
		case *frontend.RecvExpr:
			walkExpr(x.Channel)
		case *frontend.ChanExpr:
			walkExpr(x.Capacity)
		case *frontend.StructLitExpr:
			for _, fi := range x.Fields {
				walkExpr(fi.Value)
			}
		case *frontend.ArrayLitExpr:
			for _, el := range x.Elems {
				walkExpr(el)
			}
		case *frontend.ParenExpr:
			walkExpr(x.Inner)
		case *frontend.ParExpr:
			walkBlock(x.Body)
		case *frontend.MatchExpr:
			walkExpr(x.Scrutinee)
			for _, arm := range x.Arms {
				walkExpr(arm.Guard)
				walkBlock(arm.Block)
				walkExpr(arm.Expr)
			}
		case *frontend.IntrinsicExpr:
			walkExpr(x.Arg)
		}
	}

	walkBlock(blk)
	return out
}

type localBinding struct {
	name string
	pos  findingPos
	used bool
}

type findingPos struct {
	line int
	col  int
}

func checkUnusedLocalsBlock(filename string, root *frontend.Block) []Finding {
	var scopes [][]localBinding
	var allBindings []localBinding

	pushScope := func() {
		scopes = append(scopes, nil)
	}
	popScope := func() {
		n := len(scopes) - 1
		allBindings = append(allBindings, scopes[n]...)
		scopes = scopes[:n]
	}
	declare := func(name string, line, col int) {
		if name == "" || strings.HasPrefix(name, "_") {
			return
		}
		scopes[len(scopes)-1] = append(scopes[len(scopes)-1], localBinding{
			name: name,
			pos:  findingPos{line: line, col: col},
		})
	}
	markUsed := func(name string) {
		for i := len(scopes) - 1; i >= 0; i-- {
			for j := len(scopes[i]) - 1; j >= 0; j-- {
				if scopes[i][j].name == name {
					scopes[i][j].used = true
					return
				}
			}
		}
	}

	var walkBlock func(*frontend.Block)
	var walkStmt func(frontend.Stmt)
	var walkExpr func(frontend.Expr)

	walkBlock = func(b *frontend.Block) {
		if b == nil {
			return
		}
		pushScope()
		for _, s := range b.Stmts {
			walkStmt(s)
		}
		walkExpr(b.Tail)
		popScope()
	}

	walkStmt = func(s frontend.Stmt) {
		if s == nil {
			return
		}
		switch x := s.(type) {
		case *frontend.Block:
			walkBlock(x)
		case *frontend.LetStmt:
			walkExpr(x.Value)
			declare(x.Name, x.Pos.Line, x.Pos.Col)
		case *frontend.ReturnStmt:
			walkExpr(x.Value)
		case *frontend.FailStmt:
			walkExpr(x.Value)
		case *frontend.DeferStmt:
			walkBlock(x.Body)
			walkExpr(x.Expr)
		case *frontend.ArenaStmt:
			walkExpr(x.Capacity)
			pushScope()
			declare(x.Name, x.Pos.Line, x.Pos.Col)
			walkBlock(x.Body)
			popScope()
		case *frontend.RforkStmt:
			walkExpr(x.Flags)
			walkBlock(x.Body)
		case *frontend.MountStmt:
			walkExpr(x.Source)
			walkExpr(x.Target)
			walkExpr(x.Flags)
		case *frontend.WhileStmt:
			walkExpr(x.Cond)
			walkBlock(x.Body)
		case *frontend.ForStmt:
			walkExpr(x.Start)
			walkExpr(x.End)
			walkExpr(x.Iter)
			walkBlock(x.Body)
		case *frontend.AssignStmt:
			// Simple assignment `x = expr` does not read x, whereas `x += expr` or
			// `arr[x] = expr` / `s.f = expr` does.
			if id, ok := x.Target.(*frontend.IdentExpr); ok {
				if x.Op != "=" {
					markUsed(id.Name)
				}
			} else {
				walkExpr(x.Target)
			}
			walkExpr(x.Value)
		case *frontend.SendStmt:
			walkExpr(x.Channel)
			walkExpr(x.Value)
		case *frontend.AltStmt:
			for _, arm := range x.Arms {
				walkExpr(arm.Channel)
				walkExpr(arm.Value)
				walkBlock(arm.Body)
			}
		case *frontend.ExprStmt:
			walkExpr(x.Expr)
		case *frontend.IfExpr:
			walkExpr(x)
		case *frontend.ParExpr:
			walkBlock(x.Body)
		case *frontend.MatchExpr:
			walkExpr(x)
		}
	}

	walkExpr = func(e frontend.Expr) {
		if e == nil {
			return
		}
		switch x := e.(type) {
		case *frontend.IdentExpr:
			markUsed(x.Name)
		case *frontend.UnaryExpr:
			walkExpr(x.Operand)
		case *frontend.BinaryExpr:
			walkExpr(x.Left)
			walkExpr(x.Right)
		case *frontend.CastExpr:
			walkExpr(x.Value)
		case *frontend.CallExpr:
			walkExpr(x.Callee)
			for _, a := range x.Args {
				walkExpr(a)
			}
		case *frontend.FieldExpr:
			walkExpr(x.Target)
		case *frontend.IndexExpr:
			walkExpr(x.Target)
			walkExpr(x.Index)
		case *frontend.SliceExpr:
			walkExpr(x.Target)
			walkExpr(x.Start)
			walkExpr(x.End)
		case *frontend.TryExpr:
			walkExpr(x.Operand)
		case *frontend.RecvExpr:
			walkExpr(x.Channel)
		case *frontend.ChanExpr:
			walkExpr(x.Capacity)
		case *frontend.StructLitExpr:
			for _, fi := range x.Fields {
				walkExpr(fi.Value)
			}
		case *frontend.ArrayLitExpr:
			for _, el := range x.Elems {
				walkExpr(el)
			}
		case *frontend.ParenExpr:
			walkExpr(x.Inner)
		case *frontend.IfExpr:
			walkExpr(x.Cond)
			walkBlock(x.Then)
			walkStmt(x.Else)
		case *frontend.ParExpr:
			walkBlock(x.Body)
		case *frontend.MatchExpr:
			walkExpr(x.Scrutinee)
			for _, arm := range x.Arms {
				walkExpr(arm.Guard)
				walkBlock(arm.Block)
				walkExpr(arm.Expr)
			}
		case *frontend.IntrinsicExpr:
			walkExpr(x.Arg)
		}
	}

	walkBlock(root)

	var out []Finding
	for _, b := range allBindings {
		if !b.used {
			out = append(out, Finding{
				Code:     "KD7010",
				Rule:     "unused-local",
				Severity: SeverityWarning,
				File:     filename,
				Line:     b.pos.line,
				Col:      b.pos.col,
				Message:  fmt.Sprintf("local variable %q is never read", b.name),
				Hint:     "Remove the unused binding or prefix its name with '_' if intentional.",
			})
		}
	}
	return out
}

func checkUnbudgetedDiskWrite(filename string, fn *frontend.FnDecl) []Finding {
	hasBudget := false
	for _, attr := range fn.Attrs {
		if attr.Name == "budget" {
			for _, arg := range attr.Args {
				if arg.Key == "disk_write" {
					hasBudget = true
				}
			}
		}
	}
	if hasBudget {
		return nil
	}
	hasSetBudget := false
	var writePos *frontend.CallExpr
	walkKDCalls(fn.Body, func(call *frontend.CallExpr, calleeName string, _ int) {
		switch calleeName {
		case "disk.set_write_budget", "disk::set_write_budget":
			hasSetBudget = true
		case "fs.write_file", "fs.create_executable", "fs::write_file", "fs::create_executable", "fs.pwrite", "fs::pwrite", "fs.append", "fs::append":
			if writePos == nil {
				writePos = call
			}
		}
	})
	if writePos != nil && !hasSetBudget {
		return []Finding{{
			Code:     "KD7012",
			Rule:     "unbudgeted-disk-write",
			Severity: SeverityWarning,
			File:     filename,
			Line:     writePos.Pos.Line,
			Col:      writePos.Pos.Col,
			Message:  fmt.Sprintf("exported func %q calls fs.write_file without @budget(disk_write=...) or disk.set_write_budget", fn.Name),
			Hint:     "Add @budget(disk_write = <size>) on the function or call disk.set_write_budget(<size>) before writing.",
		}}
	}
	return nil
}

func checkUnusedImports(filename string, file *frontend.File) []Finding {
	if len(file.Imports) == 0 {
		return nil
	}
	used := collectUsedSymbols(file)
	var out []Finding
	for _, imp := range file.Imports {
		if len(imp.Items) > 0 {
			for _, item := range imp.Items {
				if !used[item] {
					out = append(out, Finding{
						Code:     "KD7014",
						Rule:     "unused-import",
						Severity: SeverityWarning,
						File:     filename,
						Line:     imp.Pos.Line,
						Col:      imp.Pos.Col,
						Message:  fmt.Sprintf("imported item %q from %q is never referenced", item, imp.Path),
						Hint:     "Remove the unused import item.",
					})
				}
			}
			continue
		}
		qual := imp.Alias
		if qual == "" {
			p := strings.TrimSuffix(imp.Path, ".kd")
			if idx := strings.LastIndex(p, "::"); idx >= 0 {
				qual = p[idx+2:]
			} else if idx := strings.LastIndexByte(p, '.'); idx >= 0 {
				qual = p[idx+1:]
			} else if idx := strings.LastIndex(p, "/"); idx >= 0 {
				qual = p[idx+1:]
			} else {
				qual = p
			}
		}
		if qual == "" || used[qual] || used[imp.Path] {
			continue
		}
		out = append(out, Finding{
			Code:     "KD7014",
			Rule:     "unused-import",
			Severity: SeverityWarning,
			File:     filename,
			Line:     imp.Pos.Line,
			Col:      imp.Pos.Col,
			Message:  fmt.Sprintf("import %q is never referenced", imp.Path),
			Hint:     "Remove the unused import declaration.",
		})
	}
	return out
}

func collectUsedSymbols(file *frontend.File) map[string]bool {
	used := make(map[string]bool)
	var walkType func(*frontend.TypeRef)
	walkType = func(tr *frontend.TypeRef) {
		if tr == nil {
			return
		}
		if tr.Name != "" {
			used[tr.Name] = true
			if idx := strings.Index(tr.Name, "::"); idx >= 0 {
				used[tr.Name[:idx]] = true
			} else if idx := strings.IndexByte(tr.Name, '.'); idx >= 0 {
				used[tr.Name[:idx]] = true
			}
		}
		walkType(tr.Elem)
		for _, a := range tr.Args {
			walkType(a)
		}
	}
	var walkBlock func(*frontend.Block)
	var walkStmt func(frontend.Stmt)
	var walkExpr func(frontend.Expr)
	var walkPattern func(frontend.MatchPattern)

	walkPattern = func(p frontend.MatchPattern) {
		if p.EnumName != "" {
			used[p.EnumName] = true
			if idx := strings.Index(p.EnumName, "::"); idx >= 0 {
				used[p.EnumName[:idx]] = true
			} else if idx := strings.IndexByte(p.EnumName, '.'); idx >= 0 {
				used[p.EnumName[:idx]] = true
			}
		}
		walkExpr(p.Lit)
		for _, alt := range p.Alts {
			walkPattern(alt)
		}
	}
	walkBlock = func(b *frontend.Block) {
		if b == nil {
			return
		}
		for _, s := range b.Stmts {
			walkStmt(s)
		}
		walkExpr(b.Tail)
	}
	walkStmt = func(s frontend.Stmt) {
		if s == nil {
			return
		}
		switch x := s.(type) {
		case *frontend.Block:
			walkBlock(x)
		case *frontend.LetStmt:
			walkType(x.TypeRef)
			walkExpr(x.Value)
		case *frontend.ReturnStmt:
			walkExpr(x.Value)
		case *frontend.FailStmt:
			walkExpr(x.Value)
		case *frontend.DeferStmt:
			walkBlock(x.Body)
			walkExpr(x.Expr)
		case *frontend.ArenaStmt:
			walkExpr(x.Capacity)
			walkBlock(x.Body)
		case *frontend.RforkStmt:
			walkExpr(x.Flags)
			walkBlock(x.Body)
		case *frontend.MountStmt:
			walkExpr(x.Source)
			walkExpr(x.Target)
			walkExpr(x.Flags)
		case *frontend.WhileStmt:
			walkExpr(x.Cond)
			walkBlock(x.Body)
		case *frontend.ForStmt:
			walkExpr(x.Start)
			walkExpr(x.End)
			walkExpr(x.Iter)
			walkBlock(x.Body)
		case *frontend.AssignStmt:
			walkExpr(x.Target)
			walkExpr(x.Value)
		case *frontend.SendStmt:
			walkExpr(x.Channel)
			walkExpr(x.Value)
		case *frontend.AltStmt:
			for _, arm := range x.Arms {
				walkExpr(arm.Channel)
				walkExpr(arm.Value)
				walkBlock(arm.Body)
			}
		case *frontend.ExprStmt:
			walkExpr(x.Expr)
		case *frontend.IfExpr:
			walkExpr(x)
		case *frontend.ParExpr:
			walkBlock(x.Body)
		case *frontend.MatchExpr:
			walkExpr(x)
		}
	}
	walkExpr = func(e frontend.Expr) {
		if e == nil {
			return
		}
		switch x := e.(type) {
		case *frontend.IdentExpr:
			used[x.Name] = true
		case *frontend.ScopedIdentExpr:
			used[x.Scope] = true
			used[x.FullName()] = true
			if idx := strings.Index(x.Scope, "::"); idx >= 0 {
				used[x.Scope[:idx]] = true
			} else if idx := strings.IndexByte(x.Scope, '.'); idx >= 0 {
				used[x.Scope[:idx]] = true
			}
			if idx := strings.LastIndex(x.Scope, "::"); idx >= 0 {
				used[x.Scope[idx+2:]] = true
			} else if idx := strings.LastIndexByte(x.Scope, '.'); idx >= 0 {
				used[x.Scope[idx+1:]] = true
			}
		case *frontend.UnaryExpr:
			walkExpr(x.Operand)
		case *frontend.BinaryExpr:
			walkExpr(x.Left)
			walkExpr(x.Right)
		case *frontend.CastExpr:
			walkExpr(x.Value)
			walkType(x.TypeRef)
		case *frontend.CallExpr:
			walkExpr(x.Callee)
			for _, a := range x.Args {
				walkExpr(a)
			}
		case *frontend.FieldExpr:
			walkExpr(x.Target)
		case *frontend.IndexExpr:
			walkExpr(x.Target)
			walkExpr(x.Index)
		case *frontend.SliceExpr:
			walkExpr(x.Target)
			walkExpr(x.Start)
			walkExpr(x.End)
		case *frontend.TryExpr:
			walkExpr(x.Operand)
		case *frontend.RecvExpr:
			walkExpr(x.Channel)
		case *frontend.ChanExpr:
			walkType(x.ElemType)
			walkExpr(x.Capacity)
		case *frontend.StructLitExpr:
			used[x.TypeName] = true
			for _, fi := range x.Fields {
				walkExpr(fi.Value)
			}
		case *frontend.ArrayLitExpr:
			for _, el := range x.Elems {
				walkExpr(el)
			}
		case *frontend.ParenExpr:
			walkExpr(x.Inner)
		case *frontend.IfExpr:
			walkExpr(x.Cond)
			walkBlock(x.Then)
			walkStmt(x.Else)
		case *frontend.ParExpr:
			walkBlock(x.Body)
		case *frontend.MatchExpr:
			walkExpr(x.Scrutinee)
			for _, arm := range x.Arms {
				walkPattern(arm.Pattern)
				walkExpr(arm.Guard)
				walkBlock(arm.Block)
				walkExpr(arm.Expr)
			}
		case *frontend.IntrinsicExpr:
			walkType(x.TypeRef)
			walkExpr(x.Arg)
		}
	}

	for _, c := range file.Consts {
		walkType(c.TypeRef)
		walkExpr(c.Value)
	}
	for _, g := range file.Globals {
		walkType(g.TypeRef)
		walkExpr(g.Value)
	}
	for _, ta := range file.Aliases {
		walkType(ta.TypeRef)
	}
	for _, sd := range file.Structs {
		for _, f := range sd.Fields {
			walkType(f.TypeRef)
			walkExpr(f.Default)
		}
	}
	for _, ed := range file.Enums {
		for _, v := range ed.Variants {
			walkExpr(v.Discriminant)
			for _, tt := range v.TupleTypes {
				walkType(tt)
			}
			for _, rf := range v.RecordFields {
				walkType(rf.TypeRef)
				walkExpr(rf.Default)
			}
		}
	}
	for _, fn := range file.Funcs {
		for _, p := range fn.Params {
			walkType(p.TypeRef)
		}
		walkType(fn.RetType)
		walkBlock(fn.Body)
	}
	for _, vd := range file.Verifies {
		for _, p := range vd.Params {
			walkType(p.TypeRef)
		}
		walkBlock(vd.Body)
	}
	return used
}
