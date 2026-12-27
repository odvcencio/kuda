package lint

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/kdm"
)

// Watch-Out #1-#4 rules (KD7001-KD7004).

func checkKDArchWatchOuts(filename string, file *frontend.File) []Finding {
	var out []Finding
	// KD7004: minimal 7-verb cap schemas.
	for _, cd := range file.Caps {
		out = append(out, checkCapSchemaMinimal(filename, cd)...)
	}
	// KD7001 & KD7003 across all functions.
	for _, fn := range file.Funcs {
		if fn.Body == nil {
			continue
		}
		out = append(out, checkCoarseGPUBoundary(filename, fn.Name, fn.Body)...)
		out = append(out, checkNoMemfsInPureFn(filename, fn)...)
	}
	// KD7001 also applies inside test/verify blocks (loops hammering /gpu).
	for _, vd := range file.Verifies {
		if vd.Body == nil {
			continue
		}
		out = append(out, checkCoarseGPUBoundary(filename, vd.Name, vd.Body)...)
	}
	return out
}

func callName(expr frontend.Expr) string {
	switch c := expr.(type) {
	case *frontend.ScopedIdentExpr:
		return c.FullName()
	case *frontend.FieldExpr:
		base := callName(c.Target)
		if base == "" {
			return ""
		}
		return base + "." + c.Field
	case *frontend.IdentExpr:
		return c.Name
	default:
		return ""
	}
}

func stringLitVal(expr frontend.Expr) (string, bool) {
	for expr != nil {
		if p, ok := expr.(*frontend.ParenExpr); ok {
			expr = p.Inner
			continue
		}
		if s, ok := expr.(*frontend.StringLitExpr); ok {
			return s.Val, true
		}
		return "", false
	}
	return "", false
}

func isP9Prefix(name string) bool {
	return strings.HasPrefix(name, "p9.") || strings.HasPrefix(name, "plan9.") ||
		strings.HasPrefix(name, "p9::") || strings.HasPrefix(name, "plan9::")
}

func isP9Open(name string) bool {
	return name == "p9.open" || name == "plan9.open" ||
		name == "p9::open" || name == "plan9::open" ||
		strings.Contains(name, "GpuTree_open_")
}

func isGPUPath(path string) bool {
	return path == "/gpu" || strings.HasPrefix(path, "/gpu/")
}

func unwrapCallExpr(e frontend.Expr) *frontend.CallExpr {
	for e != nil {
		switch x := e.(type) {
		case *frontend.ParenExpr:
			e = x.Inner
		case *frontend.TryExpr:
			e = x.Operand
		case *frontend.CallExpr:
			return x
		default:
			return nil
		}
	}
	return nil
}

// checkCoarseGPUBoundary enforces Watch-Out #1 (KD7001): no p9.*/plan9.* I/O
// targeting /gpu inside a for/while loop (following constant path and FID aliases).
func checkCoarseGPUBoundary(filename, fnName string, root *frontend.Block) []Finding {
	gpuFids := make(map[string]bool)
	constPaths := make(map[string]string)
	var out []Finding

	var walkBlock func(*frontend.Block, int)
	var walkStmt func(frontend.Stmt, int)
	var walkExpr func(frontend.Expr, int)

	exprIsGPU := func(e frontend.Expr) bool {
		if s, ok := stringLitVal(e); ok && isGPUPath(s) {
			return true
		}
		if id, ok := e.(*frontend.IdentExpr); ok {
			if gpuFids[id.Name] {
				return true
			}
			if p, okP := constPaths[id.Name]; okP && isGPUPath(p) {
				return true
			}
		}
		return false
	}

	trackBinding := func(name string, val frontend.Expr) {
		if name == "" {
			return
		}
		if s, ok := stringLitVal(val); ok {
			constPaths[name] = s
			delete(gpuFids, name)
			return
		}
		if id, ok := val.(*frontend.IdentExpr); ok {
			if p, okP := constPaths[id.Name]; okP {
				constPaths[name] = p
			} else {
				delete(constPaths, name)
			}
			if gpuFids[id.Name] {
				gpuFids[name] = true
			} else {
				delete(gpuFids, name)
			}
			return
		}
		delete(constPaths, name)
		if c := unwrapCallExpr(val); c != nil {
			nm := callName(c.Callee)
			if isP9Open(nm) {
				if strings.Contains(nm, "GpuTree_open_") || (len(c.Args) > 0 && exprIsGPU(c.Args[0])) {
					gpuFids[name] = true
					return
				}
			}
		}
		delete(gpuFids, name)
	}

	walkBlock = func(b *frontend.Block, loopDepth int) {
		if b == nil {
			return
		}
		for _, s := range b.Stmts {
			walkStmt(s, loopDepth)
		}
		walkExpr(b.Tail, loopDepth)
	}

	walkStmt = func(s frontend.Stmt, loopDepth int) {
		if s == nil {
			return
		}
		switch x := s.(type) {
		case *frontend.Block:
			walkBlock(x, loopDepth)
		case *frontend.LetStmt:
			trackBinding(x.Name, x.Value)
			walkExpr(x.Value, loopDepth)
		case *frontend.ReturnStmt:
			walkExpr(x.Value, loopDepth)
		case *frontend.FailStmt:
			walkExpr(x.Value, loopDepth)
		case *frontend.DeferStmt:
			walkBlock(x.Body, loopDepth)
			walkExpr(x.Expr, loopDepth)
		case *frontend.ArenaStmt:
			walkExpr(x.Capacity, loopDepth)
			walkBlock(x.Body, loopDepth)
		case *frontend.RforkStmt:
			walkExpr(x.Flags, loopDepth)
			walkBlock(x.Body, loopDepth)
		case *frontend.MountStmt:
			walkExpr(x.Source, loopDepth)
			walkExpr(x.Target, loopDepth)
			walkExpr(x.Flags, loopDepth)
		case *frontend.WhileStmt:
			walkExpr(x.Cond, loopDepth+1)
			walkBlock(x.Body, loopDepth+1)
		case *frontend.ForStmt:
			walkExpr(x.Start, loopDepth)
			walkExpr(x.End, loopDepth)
			walkExpr(x.Iter, loopDepth)
			walkBlock(x.Body, loopDepth+1)
		case *frontend.AssignStmt:
			if id, ok := x.Target.(*frontend.IdentExpr); ok && x.Op == "=" {
				trackBinding(id.Name, x.Value)
			}
			walkExpr(x.Target, loopDepth)
			walkExpr(x.Value, loopDepth)
		case *frontend.SendStmt:
			walkExpr(x.Channel, loopDepth)
			walkExpr(x.Value, loopDepth)
		case *frontend.AltStmt:
			for _, arm := range x.Arms {
				walkExpr(arm.Channel, loopDepth)
				walkExpr(arm.Value, loopDepth)
				walkBlock(arm.Body, loopDepth)
			}
		case *frontend.ExprStmt:
			walkExpr(x.Expr, loopDepth)
		case *frontend.IfExpr:
			walkExpr(x, loopDepth)
		case *frontend.ParExpr:
			walkBlock(x.Body, loopDepth)
		case *frontend.MatchExpr:
			walkExpr(x, loopDepth)
		}
	}

	walkExpr = func(e frontend.Expr, loopDepth int) {
		if e == nil {
			return
		}
		switch x := e.(type) {
		case *frontend.CallExpr:
			nm := callName(x.Callee)
			if loopDepth > 0 && isP9Prefix(nm) && len(x.Args) > 0 && exprIsGPU(x.Args[0]) {
				out = append(out, Finding{
					Code:     "KD7001",
					Rule:     "coarse-gpu-boundary",
					Severity: SeverityError,
					File:     filename,
					Line:     x.Pos.Line,
					Col:      x.Pos.Col,
					Message:  fmt.Sprintf("function %q calls %s targeting /gpu inside a loop", fnName, nm),
					Hint:     "Stage bulk buffers or a single FrameGraph/GPUCommandEncoder stream and submit once outside the loop.",
				})
			}
			walkExpr(x.Callee, loopDepth)
			for _, a := range x.Args {
				walkExpr(a, loopDepth)
			}
		case *frontend.UnaryExpr:
			walkExpr(x.Operand, loopDepth)
		case *frontend.BinaryExpr:
			walkExpr(x.Left, loopDepth)
			walkExpr(x.Right, loopDepth)
		case *frontend.CastExpr:
			walkExpr(x.Value, loopDepth)
		case *frontend.FieldExpr:
			walkExpr(x.Target, loopDepth)
		case *frontend.IndexExpr:
			walkExpr(x.Target, loopDepth)
			walkExpr(x.Index, loopDepth)
		case *frontend.SliceExpr:
			walkExpr(x.Target, loopDepth)
			walkExpr(x.Start, loopDepth)
			walkExpr(x.End, loopDepth)
		case *frontend.TryExpr:
			walkExpr(x.Operand, loopDepth)
		case *frontend.RecvExpr:
			walkExpr(x.Channel, loopDepth)
		case *frontend.ChanExpr:
			walkExpr(x.Capacity, loopDepth)
		case *frontend.StructLitExpr:
			for _, fi := range x.Fields {
				walkExpr(fi.Value, loopDepth)
			}
		case *frontend.ArrayLitExpr:
			for _, el := range x.Elems {
				walkExpr(el, loopDepth)
			}
		case *frontend.ParenExpr:
			walkExpr(x.Inner, loopDepth)
		case *frontend.IfExpr:
			walkExpr(x.Cond, loopDepth)
			walkBlock(x.Then, loopDepth)
			walkStmt(x.Else, loopDepth)
		case *frontend.ParExpr:
			walkBlock(x.Body, loopDepth)
		case *frontend.MatchExpr:
			walkExpr(x.Scrutinee, loopDepth)
			for _, arm := range x.Arms {
				walkExpr(arm.Guard, loopDepth)
				walkBlock(arm.Block, loopDepth)
				walkExpr(arm.Expr, loopDepth)
			}
		case *frontend.IntrinsicExpr:
			walkExpr(x.Arg, loopDepth)
		}
	}

	walkBlock(root, 0)
	return out
}

// checkNoMemfsInPureFn enforces Watch-Out #3 (KD7003) on pure .kd functions.
func checkNoMemfsInPureFn(filename string, fn *frontend.FnDecl) []Finding {
	isGrad := false
	for _, a := range fn.Attrs {
		if a.Name == "grad" {
			isGrad = true
		}
	}
	isPure := isGrad || (len(fn.Uses) == 0 && !strings.HasPrefix(fn.Name, "test_"))
	if !isPure {
		return nil
	}
	var out []Finding
	walkKDCalls(fn.Body, func(call *frontend.CallExpr, nm string, _ int) {
		if strings.HasPrefix(nm, "memfs.") || strings.HasPrefix(nm, "memfs::") || isP9Prefix(nm) {
			out = append(out, Finding{
				Code:     "KD7003",
				Rule:     "no-memfs-in-pure-algo",
				Severity: SeverityError,
				File:     filename,
				Line:     call.Pos.Line,
				Col:      call.Pos.Col,
				Message:  fmt.Sprintf("pure function %q calls %s (synthetic filesystem/9P I/O in pure logic)", fn.Name, nm),
				Hint:     "Keep pure algorithms and @grad functions in-memory; restrict memfs/p9 to testing, sandboxing, and rfork boundaries.",
			})
		}
	})
	walkKDMounts(fn.Body, func(m *frontend.MountStmt) {
		if src, ok := stringLitVal(m.Source); ok && strings.HasPrefix(src, "memfs:") {
			out = append(out, Finding{
				Code:     "KD7003",
				Rule:     "no-memfs-in-pure-algo",
				Severity: SeverityError,
				File:     filename,
				Line:     m.Pos.Line,
				Col:      m.Pos.Col,
				Message:  fmt.Sprintf("pure function %q mounts %q inside pure logic", fn.Name, src),
				Hint:     "Move memfs mounts into test/verify blocks or explicit rfork sandbox boundaries.",
			})
		}
	})
	return out
}

// checkCapSchemaMinimal enforces Watch-Out #4 (KD7004): minimal 7-verb cap schemas.
func checkCapSchemaMinimal(filename string, cd *frontend.CapDecl) []Finding {
	var out []Finding
	if len(cd.Entries) > 16 {
		out = append(out, Finding{
			Code:     "KD7004",
			Rule:     "minimal-cap-schema",
			Severity: SeverityError,
			File:     filename,
			Line:     cd.Pos.Line,
			Col:      cd.Pos.Col,
			Message:  fmt.Sprintf("cap %q declares %d entries (maximum 16)", cd.Name, len(cd.Entries)),
			Hint:     "Collapse bespoke entries into a minimal 7-verb Plan 9 capability tree.",
		})
	}
	mountSegs := countPathSegments(cd.MountPath)
	if mountSegs > 3 {
		out = append(out, Finding{
			Code:     "KD7004",
			Rule:     "minimal-cap-schema",
			Severity: SeverityError,
			File:     filename,
			Line:     cd.Pos.Line,
			Col:      cd.Pos.Col,
			Message:  fmt.Sprintf("cap %q mount path %q has depth %d (maximum 3 segments)", cd.Name, cd.MountPath, mountSegs),
			Hint:     "Keep capability mount trees shallow (<= 3 path segments).",
		})
	}
	ctlCount := 0
	for _, entry := range cd.Entries {
		entrySegs := countPathSegments(entry.Name)
		if entrySegs > 3 || mountSegs+entrySegs > 3 {
			out = append(out, Finding{
				Code:     "KD7004",
				Rule:     "minimal-cap-schema",
				Severity: SeverityError,
				File:     filename,
				Line:     entry.Pos.Line,
				Col:      entry.Pos.Col,
				Message:  fmt.Sprintf("cap %q entry %q exceeds shallow combined path depth limit 3 (mount=%d, entry=%d)", cd.Name, entry.Name, mountSegs, entrySegs),
				Hint:     "Keep combined mount + entry capability paths <= 3 segments deep.",
			})
		}
		mode := strings.ToLower(strings.TrimSpace(entry.Mode))
		switch mode {
		case "", "ro", "wo", "rw", "ctl", "stat":
		default:
			out = append(out, Finding{
				Code:     "KD7004",
				Rule:     "minimal-cap-schema",
				Severity: SeverityError,
				File:     filename,
				Line:     entry.Pos.Line,
				Col:      entry.Pos.Col,
				Message:  fmt.Sprintf("cap %q entry %q uses non-standard capability mode %q", cd.Name, entry.Name, entry.Mode),
				Hint:     "Use only canonical 7-verb Plan 9 capability modes: ro, wo, rw, ctl, or stat.",
			})
		}
		if mode == "ctl" {
			ctlCount++
		}
	}
	if ctlCount > 1 {
		out = append(out, Finding{
			Code:     "KD7004",
			Rule:     "minimal-cap-schema",
			Severity: SeverityError,
			File:     filename,
			Line:     cd.Pos.Line,
			Col:      cd.Pos.Col,
			Message:  fmt.Sprintf("cap %q declares %d ctl entries (proliferating custom control endpoints)", cd.Name, ctlCount),
			Hint:     "Expose at most one canonical `ctl` file per Plan 9 capability tree.",
		})
	}
	return out
}

func countPathSegments(p string) int {
	trimmed := strings.Trim(p, "/")
	if trimmed == "" {
		return 0
	}
	n := 0
	for _, seg := range strings.Split(trimmed, "/") {
		if seg != "" {
			n++
		}
	}
	return n
}

// CheckIslandModuleDOMPatches enforces Watch-Out #2 (KD7002) on a compiled
// .kdm @island IslandArtifact: every exported handler must emit at most ONE
// fused GSXM p9_write per dispatch (transitively through local helpers, and
// never inside a loop).
func CheckIslandModuleDOMPatches(filename string, art *kdm.IslandArtifact) []Finding {
	if art == nil || art.Module == nil {
		return nil
	}
	if !strings.HasPrefix(art.PatchPath, "/dom/") {
		return nil
	}
	fnByName := make(map[string]*ir.Func, len(art.Module.Funcs))
	for _, fn := range art.Module.Funcs {
		fnByName[fn.Name] = fn
	}

	const unbounded = 9999
	memo := make(map[string]int, len(art.Module.Funcs))
	visiting := make(map[string]bool, len(art.Module.Funcs))

	isDOMWriteCall := func(name string) bool {
		switch name {
		case "p9_write", "p9.write", "p9::write", "plan9::write":
			return true
		}
		return false
	}

	// Fixed-point reachability to identify functions that can transitively emit
	// a DOM p9_write, so recursive cycles involving non-DOM helpers do not false-positive.
	mayWrite := make(map[string]bool, len(art.Module.Funcs))
	for _, fn := range art.Module.Funcs {
		walkIRCalls(fn.Body, 0, func(c *ir.Call, _ int) {
			if isDOMWriteCall(c.FuncName) {
				mayWrite[fn.Name] = true
			}
		})
	}
	changed := true
	for changed {
		changed = false
		for _, fn := range art.Module.Funcs {
			if mayWrite[fn.Name] {
				continue
			}
			walkIRCalls(fn.Body, 0, func(c *ir.Call, _ int) {
				if !c.IsExtern && mayWrite[c.FuncName] {
					mayWrite[fn.Name] = true
					changed = true
				}
			})
		}
	}

	var countWrites func(name string) int
	var countStmts func(stmts []ir.Stmt, loopDepth int) int
	countExpr := func(e ir.Expr, loopDepth int) int {
		if e == nil {
			return 0
		}
		total := 0
		walkIRExprCalls(e, loopDepth, func(c *ir.Call, ld int) {
			if isDOMWriteCall(c.FuncName) {
				if ld > 0 {
					total = unbounded
				} else {
					total++
				}
				return
			}
			if !c.IsExtern && mayWrite[c.FuncName] {
				sub := countWrites(c.FuncName)
				if sub > 0 && ld > 0 {
					total = unbounded
				} else {
					total += sub
				}
			}
		})
		return total
	}
	countStmts = func(stmts []ir.Stmt, loopDepth int) int {
		total := 0
		for _, s := range stmts {
			if total >= unbounded {
				return unbounded
			}
			switch x := s.(type) {
			case *ir.If:
				total += countExpr(x.Cond, loopDepth)
				tW := countStmts(x.Then, loopDepth)
				eW := countStmts(x.Else, loopDepth)
				if eW > tW {
					tW = eW
				}
				total += tW
			case *ir.Switch:
				total += countExpr(x.Scrutinee, loopDepth)
				maxArm := countStmts(x.Default, loopDepth)
				for _, c := range x.Cases {
					if cw := countStmts(c.Body, loopDepth); cw > maxArm {
						maxArm = cw
					}
				}
				total += maxArm
			case *ir.While:
				total += countExpr(x.Cond, loopDepth+1)
				total += countStmts(x.Body, loopDepth+1)
			case *ir.ForRange:
				total += countExpr(x.Start, loopDepth)
				total += countExpr(x.End, loopDepth)
				total += countStmts(x.Body, loopDepth+1)
			case *ir.Defer:
				total += countStmts(x.Body, loopDepth)
			case *ir.ArenaBlock:
				total += countExpr(x.Capacity, loopDepth)
				total += countStmts(x.Body, loopDepth)
			case *ir.RforkBlock:
				total += countExpr(x.Flags, loopDepth)
				total += countStmts(x.Body, loopDepth)
			case *ir.ParBlock:
				for _, br := range x.Branches {
					total += countStmts(br, loopDepth)
				}
			case *ir.AltBlock:
				maxArm := 0
				for _, arm := range x.Arms {
					aw := countExpr(arm.Channel, loopDepth) + countExpr(arm.SendVal, loopDepth) + countStmts(arm.Body, loopDepth)
					if aw > maxArm {
						maxArm = aw
					}
				}
				total += maxArm
			default:
				walkIRCalls([]ir.Stmt{s}, loopDepth, func(c *ir.Call, ld int) {
					if isDOMWriteCall(c.FuncName) {
						if ld > 0 {
							total = unbounded
						} else {
							total++
						}
						return
					}
					if !c.IsExtern && mayWrite[c.FuncName] {
						sub := countWrites(c.FuncName)
						if sub > 0 && ld > 0 {
							total = unbounded
						} else {
							total += sub
						}
					}
				})
			}
		}
		if total > unbounded {
			return unbounded
		}
		return total
	}
	countWrites = func(name string) int {
		if v, ok := memo[name]; ok {
			return v
		}
		if visiting[name] {
			if mayWrite[name] {
				return unbounded
			}
			return 0
		}
		fn := fnByName[name]
		if fn == nil {
			return 0
		}
		visiting[name] = true
		total := countStmts(fn.Body, 0)
		delete(visiting, name)
		memo[name] = total
		return total
	}

	var out []Finding
	for _, fn := range art.Module.Funcs {
		if fn.ExportName == "" && !fn.Pub {
			continue
		}
		n := countWrites(fn.Name)
		if n > 1 {
			msg := fmt.Sprintf("@island %q handler %q emits %d p9_write calls per dispatch (must be <= 1 fused GSXM batch)", art.Name, fn.Name, n)
			if n >= unbounded {
				msg = fmt.Sprintf("@island %q handler %q emits p9_write inside a loop (must be <= 1 fused GSXM batch per dispatch)", art.Name, fn.Name)
			}
			out = append(out, Finding{
				Code:     "KD7002",
				Rule:     "coarse-kdm-dom-patches",
				Severity: SeverityError,
				File:     filename,
				Line:     fn.Pos.Line,
				Col:      fn.Pos.Col,
				Message:  msg,
				Hint:     "Compute signal/derived/FSM updates in WASM locals/globals and flush one fused 24-byte GSXM diff to /dom/<island>/patches.",
			})
		}
	}
	return out
}

// AuditRepoArchitecture mechanically audits a Kuda repository root against all
// 4 architectural Watch-Outs (KD7001-KD7004).
func AuditRepoArchitecture(repoRoot string) (*Report, error) {
	rep := newReport()

	// 1. Audit examples/, stdlib/, and x/ (.kd files for KD7001/KD7003/KD7004;
	//    .kdm files for KD7002).
	for _, sub := range []string{"examples", "stdlib", "x"} {
		dir := filepath.Join(repoRoot, sub)
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, werr error) error {
			if werr != nil {
				return werr
			}
			if d.IsDir() {
				if d.Name() == ".git" || d.Name() == "node_modules" || d.Name() == ".kuda" {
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
			rep.FilesChecked++
			if ext == ".kd" {
				file, _, perr := frontend.Parse(p, src)
				if perr == nil && file != nil {
					for _, f := range checkKDArchWatchOuts(p, file) {
						rep.add(f, true)
					}
				}
			} else {
				prog, _, cerr := kdm.Compile(p, src)
				if cerr == nil && prog != nil && len(prog.Islands) > 0 {
					bundle, berr := kdm.CompileBundle(prog, kdm.BundleOptions{MaxIslandBytes: 1 << 20})
					if berr == nil && bundle != nil {
						for _, isl := range bundle.Islands {
							for _, f := range CheckIslandModuleDOMPatches(p, isl) {
								rep.add(f, true)
							}
						}
					}
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	// 2. Watch-Out #3: pure Go packages & selfhost/ must not use memfs.
	goRep, err := auditGoAndSelfhostNoMemfs(repoRoot)
	if err != nil {
		return nil, err
	}
	rep.merge(goRep, true)

	// 3. Watch-Out #1: std/gfx3d/ & std/sci/gpu_ml.go must keep /gpu streams coarse.
	gpuRep, err := auditGoGPUBoundary(repoRoot)
	if err != nil {
		return nil, err
	}
	rep.merge(gpuRep, true)

	// 4. Supply-chain invariant: flag any stray build.rs or postinstall.sh hook scripts.
	hookRep, err := auditNoBuildHookScripts(repoRoot)
	if err != nil {
		return nil, err
	}
	rep.merge(hookRep, true)

	return rep, nil
}

func auditNoBuildHookScripts(repoRoot string) (*Report, error) {
	rep := newReport()
	err := filepath.WalkDir(repoRoot, func(p string, d fs.DirEntry, werr error) error {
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
		switch strings.ToLower(d.Name()) {
		case "build.rs", "postinstall.sh":
			rep.FilesChecked++
			rep.add(Finding{
				Code:     "KD4306",
				Rule:     "no-build-hook-scripts",
				Severity: SeverityError,
				File:     p,
				Message:  fmt.Sprintf("disallowed build/install hook script %q found in repository", d.Name()),
				Hint:     "Remove arbitrary host build/install scripts; express code generation via pure comptime/@derive or Go generators.",
			}, true)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return rep, nil
}

func auditGoAndSelfhostNoMemfs(repoRoot string) (*Report, error) {
	rep := newReport()
	pureGoDirs := []string{"ir", "frontend", "emit/abi", "std/sci", "std/turboquant"}
	pureGoFiles := []string{
		"std/netplay/step.go",
		"std/netplay/rollback.go",
		"std/netplay/packet.go",
	}
	fset := token.NewFileSet()
	scanGoFile := func(relDir, fullPath, baseName string) error {
		af, perr := parser.ParseFile(fset, fullPath, nil, 0)
		if perr != nil {
			return perr
		}
		rep.FilesChecked++
		// Documentation prose and BadExample strings in diag_catalog.go describe
		// KD7003 itself; keep scanning its imports and identifiers.
		isDiagCatalog := relDir == "frontend" && baseName == "diag_catalog.go"
		ast.Inspect(af, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.ImportSpec:
				if x.Path != nil && strings.Contains(strings.ToLower(x.Path.Value), "memfs") {
					pos := fset.Position(x.Pos())
					rep.add(Finding{
						Code:     "KD7003",
						Rule:     "no-memfs-in-pure-algo",
						Severity: SeverityError,
						File:     fullPath,
						Line:     pos.Line,
						Col:      pos.Column,
						Message:  fmt.Sprintf("pure package %s imports memfs (%s)", relDir, x.Path.Value),
						Hint:     "Keep memfs strictly for testing, sandboxing, and genuine rfork boundary substitution.",
					}, true)
				}
			case *ast.BasicLit:
				if !isDiagCatalog && x.Kind == token.STRING && strings.Contains(strings.ToLower(x.Value), "memfs:") {
					pos := fset.Position(x.Pos())
					rep.add(Finding{
						Code:     "KD7003",
						Rule:     "no-memfs-in-pure-algo",
						Severity: SeverityError,
						File:     fullPath,
						Line:     pos.Line,
						Col:      pos.Column,
						Message:  fmt.Sprintf("pure package %s references synthetic memfs URI %s", relDir, x.Value),
						Hint:     "Keep internal compiler passes and math libraries purely in-memory without memfs.",
					}, true)
				}
			case *ast.Ident:
				if x.Name == "memfs" {
					pos := fset.Position(x.Pos())
					rep.add(Finding{
						Code:     "KD7003",
						Rule:     "no-memfs-in-pure-algo",
						Severity: SeverityError,
						File:     fullPath,
						Line:     pos.Line,
						Col:      pos.Column,
						Message:  fmt.Sprintf("pure package %s references memfs identifier", relDir),
						Hint:     "Keep internal compiler passes and math libraries purely in-memory without memfs.",
					}, true)
				}
			}
			return true
		})
		return nil
	}
	for _, rel := range pureGoDirs {
		dir := filepath.Join(repoRoot, rel)
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".go") || strings.HasSuffix(ent.Name(), "_test.go") {
				continue
			}
			if err := scanGoFile(rel, filepath.Join(dir, ent.Name()), ent.Name()); err != nil {
				return nil, err
			}
		}
	}
	for _, relFile := range pureGoFiles {
		full := filepath.Join(repoRoot, relFile)
		if _, err := os.Stat(full); err != nil {
			continue
		}
		if err := scanGoFile(filepath.Dir(relFile), full, filepath.Base(relFile)); err != nil {
			return nil, err
		}
	}

	for _, relKDDir := range []string{"selfhost", "kudac"} {
		kdDir := filepath.Join(repoRoot, relKDDir)
		if _, err := os.Stat(kdDir); err != nil {
			continue
		}
		entries, err := os.ReadDir(kdDir)
		if err != nil {
			return nil, err
		}
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".kd") || strings.HasSuffix(ent.Name(), "_test.kd") {
				continue
			}
			p := filepath.Join(kdDir, ent.Name())
			src, rerr := os.ReadFile(p)
			if rerr != nil {
				return nil, rerr
			}
			rep.FilesChecked++
			if file, _, perr := frontend.Parse(p, src); perr == nil && file != nil {
				for _, fn := range file.Funcs {
					if fn.Body == nil {
						continue
					}
					walkKDCalls(fn.Body, func(c *frontend.CallExpr, nm string, _ int) {
						if strings.HasPrefix(nm, "memfs.") || strings.HasPrefix(nm, "memfs::") {
							rep.add(Finding{
								Code:     "KD7003",
								Rule:     "no-memfs-in-pure-algo",
								Severity: SeverityError,
								File:     p,
								Line:     c.Pos.Line,
								Col:      c.Pos.Col,
								Message:  fmt.Sprintf("%s compiler function %q calls %s", relKDDir, fn.Name, nm),
								Hint:     "Keep compiler passes purely in-memory using lexical arenas.",
							}, true)
						}
					})
					walkKDMounts(fn.Body, func(m *frontend.MountStmt) {
						if srcURI, ok := stringLitVal(m.Source); ok && strings.HasPrefix(srcURI, "memfs:") {
							rep.add(Finding{
								Code:     "KD7003",
								Rule:     "no-memfs-in-pure-algo",
								Severity: SeverityError,
								File:     p,
								Line:     m.Pos.Line,
								Col:      m.Pos.Col,
								Message:  fmt.Sprintf("%s compiler function %q mounts %q", relKDDir, fn.Name, srcURI),
								Hint:     "Keep compiler passes purely in-memory using lexical arenas.",
							}, true)
						}
					})
				}
			}
		}
	}
	return rep, nil
}

func auditGoGPUBoundary(repoRoot string) (*Report, error) {
	rep := newReport()
	fset := token.NewFileSet()
	targets := []string{
		filepath.Join(repoRoot, "std/gfx3d"),
		filepath.Join(repoRoot, "std/sci/gpu_ml.go"),
		filepath.Join(repoRoot, "scene3d"),
	}
	var files []string
	for _, t := range targets {
		info, err := os.Stat(t)
		if err != nil {
			continue
		}
		if !info.IsDir() {
			files = append(files, t)
			continue
		}
		entries, err := os.ReadDir(t)
		if err != nil {
			return nil, err
		}
		for _, ent := range entries {
			if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".go") && !strings.HasSuffix(ent.Name(), "_test.go") {
				files = append(files, filepath.Join(t, ent.Name()))
			}
		}
	}
	for _, p := range files {
		af, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			return nil, err
		}
		rep.FilesChecked++
		var walk func(ast.Node, int)
		walk = func(n ast.Node, loopDepth int) {
			if n == nil {
				return
			}
			switch x := n.(type) {
			case *ast.ForStmt:
				walk(x.Init, loopDepth)
				walk(x.Cond, loopDepth+1)
				walk(x.Post, loopDepth+1)
				walk(x.Body, loopDepth+1)
				return
			case *ast.RangeStmt:
				walk(x.X, loopDepth)
				walk(x.Body, loopDepth+1)
				return
			case *ast.CallExpr:
				if loopDepth > 0 && isGoP9GPUCall(x) {
					pos := fset.Position(x.Pos())
					rep.add(Finding{
						Code:     "KD7001",
						Rule:     "coarse-gpu-boundary",
						Severity: SeverityError,
						File:     p,
						Line:     pos.Line,
						Col:      pos.Column,
						Message:  "Go GPU library performs 9P I/O targeting /gpu inside a loop",
						Hint:     "Batch commands into GPUCommandEncoder/FrameGraph and submit once outside the loop.",
					}, true)
				}
			}
			ast.Inspect(n, func(child ast.Node) bool {
				if child == n || child == nil {
					return true
				}
				walk(child, loopDepth)
				return false
			})
		}
		walk(af, 0)
	}
	return rep, nil
}

func isGoP9GPUCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok || (id.Name != "p9" && id.Name != "plan9") {
		return false
	}
	if len(call.Args) == 0 {
		return false
	}
	lit, ok := call.Args[0].(*ast.BasicLit)
	return ok && lit.Kind == token.STRING && strings.HasPrefix(strings.Trim(lit.Value, `"`), "/gpu")
}

// ── Shared AST / IR Traversal Helpers ─────────────────────────────────────────

func walkKDCalls(root *frontend.Block, fn func(call *frontend.CallExpr, calleeName string, loopDepth int)) {
	var walkBlock func(*frontend.Block, int)
	var walkStmt func(frontend.Stmt, int)
	var walkExpr func(frontend.Expr, int)

	walkBlock = func(b *frontend.Block, loopDepth int) {
		if b == nil {
			return
		}
		for _, s := range b.Stmts {
			walkStmt(s, loopDepth)
		}
		walkExpr(b.Tail, loopDepth)
	}
	walkStmt = func(s frontend.Stmt, loopDepth int) {
		if s == nil {
			return
		}
		switch x := s.(type) {
		case *frontend.Block:
			walkBlock(x, loopDepth)
		case *frontend.LetStmt:
			walkExpr(x.Value, loopDepth)
		case *frontend.ReturnStmt:
			walkExpr(x.Value, loopDepth)
		case *frontend.FailStmt:
			walkExpr(x.Value, loopDepth)
		case *frontend.DeferStmt:
			walkBlock(x.Body, loopDepth)
			walkExpr(x.Expr, loopDepth)
		case *frontend.ArenaStmt:
			walkExpr(x.Capacity, loopDepth)
			walkBlock(x.Body, loopDepth)
		case *frontend.RforkStmt:
			walkExpr(x.Flags, loopDepth)
			walkBlock(x.Body, loopDepth)
		case *frontend.MountStmt:
			walkExpr(x.Source, loopDepth)
			walkExpr(x.Target, loopDepth)
			walkExpr(x.Flags, loopDepth)
		case *frontend.WhileStmt:
			walkExpr(x.Cond, loopDepth+1)
			walkBlock(x.Body, loopDepth+1)
		case *frontend.ForStmt:
			walkExpr(x.Start, loopDepth)
			walkExpr(x.End, loopDepth)
			walkExpr(x.Iter, loopDepth)
			walkBlock(x.Body, loopDepth+1)
		case *frontend.AssignStmt:
			walkExpr(x.Target, loopDepth)
			walkExpr(x.Value, loopDepth)
		case *frontend.SendStmt:
			walkExpr(x.Channel, loopDepth)
			walkExpr(x.Value, loopDepth)
		case *frontend.AltStmt:
			for _, arm := range x.Arms {
				walkExpr(arm.Channel, loopDepth)
				walkExpr(arm.Value, loopDepth)
				walkBlock(arm.Body, loopDepth)
			}
		case *frontend.ExprStmt:
			walkExpr(x.Expr, loopDepth)
		case *frontend.IfExpr:
			walkExpr(x, loopDepth)
		case *frontend.ParExpr:
			walkBlock(x.Body, loopDepth)
		case *frontend.MatchExpr:
			walkExpr(x, loopDepth)
		}
	}
	walkExpr = func(e frontend.Expr, loopDepth int) {
		if e == nil {
			return
		}
		switch x := e.(type) {
		case *frontend.CallExpr:
			fn(x, callName(x.Callee), loopDepth)
			walkExpr(x.Callee, loopDepth)
			for _, a := range x.Args {
				walkExpr(a, loopDepth)
			}
		case *frontend.UnaryExpr:
			walkExpr(x.Operand, loopDepth)
		case *frontend.BinaryExpr:
			walkExpr(x.Left, loopDepth)
			walkExpr(x.Right, loopDepth)
		case *frontend.CastExpr:
			walkExpr(x.Value, loopDepth)
		case *frontend.FieldExpr:
			walkExpr(x.Target, loopDepth)
		case *frontend.IndexExpr:
			walkExpr(x.Target, loopDepth)
			walkExpr(x.Index, loopDepth)
		case *frontend.SliceExpr:
			walkExpr(x.Target, loopDepth)
			walkExpr(x.Start, loopDepth)
			walkExpr(x.End, loopDepth)
		case *frontend.TryExpr:
			walkExpr(x.Operand, loopDepth)
		case *frontend.RecvExpr:
			walkExpr(x.Channel, loopDepth)
		case *frontend.ChanExpr:
			walkExpr(x.Capacity, loopDepth)
		case *frontend.StructLitExpr:
			for _, fi := range x.Fields {
				walkExpr(fi.Value, loopDepth)
			}
		case *frontend.ArrayLitExpr:
			for _, el := range x.Elems {
				walkExpr(el, loopDepth)
			}
		case *frontend.ParenExpr:
			walkExpr(x.Inner, loopDepth)
		case *frontend.IfExpr:
			walkExpr(x.Cond, loopDepth)
			walkBlock(x.Then, loopDepth)
			walkStmt(x.Else, loopDepth)
		case *frontend.ParExpr:
			walkBlock(x.Body, loopDepth)
		case *frontend.MatchExpr:
			walkExpr(x.Scrutinee, loopDepth)
			for _, arm := range x.Arms {
				walkExpr(arm.Guard, loopDepth)
				walkBlock(arm.Block, loopDepth)
				walkExpr(arm.Expr, loopDepth)
			}
		case *frontend.IntrinsicExpr:
			walkExpr(x.Arg, loopDepth)
		}
	}
	walkBlock(root, 0)
}

func walkKDMounts(root *frontend.Block, fn func(*frontend.MountStmt)) {
	var walkBlock func(*frontend.Block)
	var walkStmt func(frontend.Stmt)
	var walkExpr func(frontend.Expr)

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
		case *frontend.MountStmt:
			fn(x)
		case *frontend.DeferStmt:
			walkBlock(x.Body)
		case *frontend.ArenaStmt:
			walkBlock(x.Body)
		case *frontend.RforkStmt:
			walkBlock(x.Body)
		case *frontend.WhileStmt:
			walkBlock(x.Body)
		case *frontend.ForStmt:
			walkBlock(x.Body)
		case *frontend.AltStmt:
			for _, arm := range x.Arms {
				walkBlock(arm.Body)
			}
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
			walkBlock(x.Then)
			walkStmt(x.Else)
		case *frontend.ParExpr:
			walkBlock(x.Body)
		case *frontend.MatchExpr:
			for _, arm := range x.Arms {
				walkBlock(arm.Block)
				walkExpr(arm.Expr)
			}
		}
	}
	walkBlock(root)
}

func walkIRExprCalls(e ir.Expr, loopDepth int, fn func(c *ir.Call, loopDepth int)) {
	walkIRCalls([]ir.Stmt{&ir.Eval{Expr: e}}, loopDepth, fn)
}

func walkIRCalls(stmts []ir.Stmt, loopDepth int, fn func(c *ir.Call, loopDepth int)) {
	var walkExpr func(ir.Expr, int)
	walkExpr = func(e ir.Expr, ld int) {
		if e == nil {
			return
		}
		switch x := e.(type) {
		case *ir.Call:
			fn(x, ld)
			for _, a := range x.Args {
				walkExpr(a, ld)
			}
		case *ir.Unary:
			walkExpr(x.Operand, ld)
		case *ir.Binary:
			walkExpr(x.Left, ld)
			walkExpr(x.Right, ld)
		case *ir.Cast:
			walkExpr(x.Src, ld)
		case *ir.FieldGet:
			walkExpr(x.Base, ld)
		case *ir.IndexGet:
			walkExpr(x.Base, ld)
			walkExpr(x.Index, ld)
		case *ir.StructLit:
			for _, f := range x.Fields {
				walkExpr(f.Val, ld)
			}
		case *ir.ArrayLit:
			for _, el := range x.Elems {
				walkExpr(el, ld)
			}
		case *ir.TupleLit:
			for _, el := range x.Elems {
				walkExpr(el, ld)
			}
		case *ir.TupleGet:
			walkExpr(x.Base, ld)
		case *ir.CapAcquire:
		case *ir.CapInvoke:
			walkExpr(x.Grant, ld)
			for _, a := range x.Args {
				walkExpr(a, ld)
			}
		case *ir.CapDelegate:
			walkExpr(x.Grant, ld)
		case *ir.MakeEnum:
			for _, p := range x.Payload {
				walkExpr(p, ld)
			}
		case *ir.TagOf:
			walkExpr(x.Val, ld)
		case *ir.MemLoad:
			walkExpr(x.Addr, ld)
		case *ir.MemEq:
			walkExpr(x.A, ld)
			walkExpr(x.B, ld)
			walkExpr(x.Len, ld)
		case *ir.SliceMake:
			walkExpr(x.Ptr, ld)
			walkExpr(x.Len, ld)
		case *ir.SlicePtr:
			walkExpr(x.Slice, ld)
		case *ir.SliceLen:
			walkExpr(x.Slice, ld)
		case *ir.SliceSub:
			walkExpr(x.Slice, ld)
			walkExpr(x.Start, ld)
			walkExpr(x.End, ld)
		case *ir.SimdOp:
			for _, a := range x.Args {
				walkExpr(a, ld)
			}
		case *ir.MathUnary:
			walkExpr(x.Arg, ld)
		case *ir.MathBinary:
			walkExpr(x.A, ld)
			walkExpr(x.B, ld)
		case *ir.ChanMake:
			walkExpr(x.Cap, ld)
		case *ir.RecvExpr:
			walkExpr(x.Channel, ld)
		case *ir.TryExpr:
			walkExpr(x.Operand, ld)
		case *ir.HostGetProp:
			walkExpr(x.Obj, ld)
		case *ir.HostGetIndex:
			walkExpr(x.Obj, ld)
			walkExpr(x.Index, ld)
		case *ir.HostCallMethod:
			walkExpr(x.Obj, ld)
			for _, a := range x.Args {
				walkExpr(a, ld)
			}
		case *ir.HostCallValue:
			walkExpr(x.Callee, ld)
			for _, a := range x.Args {
				walkExpr(a, ld)
			}
		case *ir.JSIntrinsic:
			for _, a := range x.Args {
				walkExpr(a, ld)
			}
		}
	}
	for _, s := range stmts {
		switch x := s.(type) {
		case *ir.LocalSet:
			walkExpr(x.Val, loopDepth)
		case *ir.GlobalSet:
			walkExpr(x.Val, loopDepth)
		case *ir.FieldSet:
			walkExpr(x.Base, loopDepth)
			walkExpr(x.Val, loopDepth)
		case *ir.IndexSet:
			walkExpr(x.Base, loopDepth)
			walkExpr(x.Index, loopDepth)
			walkExpr(x.Val, loopDepth)
		case *ir.MemStore:
			walkExpr(x.Addr, loopDepth)
			walkExpr(x.Val, loopDepth)
		case *ir.MemCopy:
			walkExpr(x.Dst, loopDepth)
			walkExpr(x.Src, loopDepth)
			walkExpr(x.Len, loopDepth)
		case *ir.MemZero:
			walkExpr(x.Dst, loopDepth)
			walkExpr(x.Len, loopDepth)
		case *ir.HostSetProp:
			walkExpr(x.Val, loopDepth)
		case *ir.HostSetIndex:
			walkExpr(x.Index, loopDepth)
			walkExpr(x.Val, loopDepth)
		case *ir.If:
			walkExpr(x.Cond, loopDepth)
			walkIRCalls(x.Then, loopDepth, fn)
			walkIRCalls(x.Else, loopDepth, fn)
		case *ir.While:
			walkExpr(x.Cond, loopDepth+1)
			walkIRCalls(x.Body, loopDepth+1, fn)
		case *ir.ForRange:
			walkExpr(x.Start, loopDepth)
			walkExpr(x.End, loopDepth)
			walkIRCalls(x.Body, loopDepth+1, fn)
		case *ir.Switch:
			walkExpr(x.Scrutinee, loopDepth)
			for _, c := range x.Cases {
				walkIRCalls(c.Body, loopDepth, fn)
			}
			walkIRCalls(x.Default, loopDepth, fn)
		case *ir.Return:
			walkExpr(x.Val, loopDepth)
		case *ir.Fail:
			walkExpr(x.Val, loopDepth)
		case *ir.Defer:
			walkIRCalls(x.Body, loopDepth, fn)
		case *ir.ArenaBlock:
			walkExpr(x.Capacity, loopDepth)
			walkIRCalls(x.Body, loopDepth, fn)
		case *ir.RforkBlock:
			walkExpr(x.Flags, loopDepth)
			walkIRCalls(x.Body, loopDepth, fn)
		case *ir.MountStmt:
			walkExpr(x.Source, loopDepth)
			walkExpr(x.Target, loopDepth)
			walkExpr(x.Flags, loopDepth)
		case *ir.BindStmt:
			walkExpr(x.Source, loopDepth)
			walkExpr(x.Target, loopDepth)
			walkExpr(x.Flags, loopDepth)
		case *ir.ParBlock:
			for _, br := range x.Branches {
				walkIRCalls(br, loopDepth, fn)
			}
		case *ir.AltBlock:
			for _, arm := range x.Arms {
				walkExpr(arm.Channel, loopDepth)
				walkExpr(arm.SendVal, loopDepth)
				walkIRCalls(arm.Body, loopDepth, fn)
			}
		case *ir.SendStmt:
			walkExpr(x.Channel, loopDepth)
			walkExpr(x.Val, loopDepth)
		case *ir.Eval:
			walkExpr(x.Expr, loopDepth)
		}
	}
}
