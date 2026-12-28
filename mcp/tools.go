package mcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/odvcencio/gotreesitter/overlay"
	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/dsl/arbiter"
	"github.com/odvcencio/kuda/dsl/eos"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/gopkg"
	emitjs "github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/internal/apidoc"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/kdm"
	"github.com/odvcencio/kuda/legacy"
	"github.com/odvcencio/kuda/lint"
	"github.com/odvcencio/kuda/pkg"
	"github.com/odvcencio/kuda/verify"
)

func (s *Server) addTool(name, desc, schema string, fn toolHandler) {
	s.tools = append(s.tools, ToolDef{
		Name:        name,
		Description: desc,
		InputSchema: json.RawMessage(schema),
	})
	s.handlers[name] = fn
}

func (s *Server) registerTools() {
	if s.opts.AllowBenchmarks {
		s.addTool("kuda_benchmark", "Run one named native benchmark from a trusted workspace file and return timings and optional source hotspots.",
			`{"type":"object","required":["path","name"],"properties":{"path":{"type":"string"},"name":{"type":"string"},"profile":{"type":"string"}}}`, s.toolBenchmark)
	}
	s.addTool("kuda_check",
		"Type-check, layout-verify (@wire/@repr), and Plan 9 capability-check a .kd file, kuda.toml project/directory, or inline source.",
		`{"type":"object","properties":{"path":{"type":"string","description":"Path to a .kd file, directory, or kuda.toml"},"source":{"type":"string","description":"Inline Kuda (.kd) source code"},"filename":{"type":"string","description":"Virtual filename for inline source (default main.kd)"}}}`,
		s.toolCheck,
	)
	s.addTool("kuda_build",
		"Compile a .kd file or kuda.toml project to c23, gopkg, wasm32, or js with byte sizes, SHA-256 digests, and .kdreceipt.json summary.",
		`{"type":"object","required":["target"],"properties":{"path":{"type":"string"},"source":{"type":"string"},"filename":{"type":"string"},"target":{"type":"string","enum":["bin","gopkg","wasm32","js"]},"out_dir":{"type":"string","description":"Output directory (uses temporary dir if omitted)"},"minify":{"type":"boolean"},"wasm_bridge":{"type":"boolean"},"nav_loader":{"type":"boolean"}}}`,
		s.toolBuild,
	)
	s.addTool("kuda_test",
		"Compile and execute Kuda test blocks hermetically via the Typed MIR verify runner.",
		`{"type":"object","properties":{"path":{"type":"string"},"source":{"type":"string"},"filename":{"type":"string"},"filter":{"type":"string"},"seed":{"type":"integer"},"trials":{"type":"integer"}}}`,
		s.toolTest,
	)
	s.addTool("kuda_explain",
		"Explain @wire byte layouts, @derive synthesized helpers, monomorphized generics, and Plan 9 uses capability rows for a .kd file or inline source.",
		`{"type":"object","properties":{"path":{"type":"string"},"source":{"type":"string"},"filename":{"type":"string"},"line":{"type":"integer","description":"Optional 1-indexed line focus"}}}`,
		s.toolExplain,
	)
	s.addTool("kuda_acid_inspect",
		"Sub-millisecond Plan 9 acid query returning inferred signature, Merkle digests, active uses capabilities, callers, callees, and affected tests.",
		`{"type":"object","required":["line"],"properties":{"path":{"type":"string"},"source":{"type":"string"},"filename":{"type":"string"},"line":{"type":"integer","minimum":1}}}`,
		s.toolAcidInspect,
	)
	s.addTool("kuda_verify",
		"Run deterministic PBT, Plan 9 memfs.faulty + simclock crash-recovery tests, TLA+ liveness/export, and Lean 4 theorem export.",
		`{"type":"object","properties":{"path":{"type":"string"},"source":{"type":"string"},"filename":{"type":"string"},"include_tests":{"type":"boolean"},"filter":{"type":"string"},"seed":{"type":"integer"},"trials":{"type":"integer"},"replay_token":{"type":"string"},"emit_tla_dir":{"type":"string"},"emit_lean_dir":{"type":"string"}}}`,
		s.toolVerify,
	)
	s.addTool("kuda_fmt",
		"Format Kuda (.kd) or Kuda Markup (.kdm) source canonically using frontend.Format or kdm.FormatKDM.",
		`{"type":"object","properties":{"path":{"type":"string"},"filename":{"type":"string"},"source":{"type":"string"},"check_only":{"type":"boolean"}}}`,
		s.toolFmt,
	)
	s.addTool("kuda_kdm_check",
		"Parse and check a Kuda Markup (.kdm) file or inline source for KD6000-KD6008 XSS, A11y, CSS, capability, DAG, and formal verification diagnostics.",
		`{"type":"object","properties":{"path":{"type":"string","description":"Path to a .kdm file"},"source":{"type":"string","description":"Inline .kdm source code"},"filename":{"type":"string","description":"Virtual filename for inline source (default page.kdm)"}}}`,
		s.toolKDMCheck,
	)
	s.addTool("kuda_kdm_build",
		"Compile a Kuda Markup (.kdm) file or inline source into zero-VDOM SSR HTML, scoped CSS, Nonce CSP header, and freestanding WASM32 @island bundles (0 B client JS/WASM on static pages).",
		`{"type":"object","properties":{"path":{"type":"string"},"source":{"type":"string"},"filename":{"type":"string"},"component":{"type":"string","description":"Root component to render via RenderPage (defaults to first exported/declared component)"},"title":{"type":"string"},"out_dir":{"type":"string","description":"Optional directory to write index.html, scoped.css, and island .wasm artifacts"}}}`,
		s.toolKDMBuild,
	)
	s.addTool("kuda_kdm_verify",
		"Formally verify @island components in a Kuda Markup (.kdm) file or inline source (reactive DAG acyclicity KD6007, exhaustive BFS safety invariants, @requires/@ensures(old(...)), Tarjan-SCC FairnessWeak liveness KD6008, TLA+ .tla/.cfg, Lean 4 CST validation, and optional .wasm-bound .kdmproof.json receipt).",
		`{"type":"object","properties":{"path":{"type":"string"},"source":{"type":"string"},"filename":{"type":"string"},"max_states":{"type":"integer","minimum":1},"include_artifacts":{"type":"boolean","description":"Include full TLA+, TLC .cfg, Lean 4 source, and canonical .kdmproof.json text"},"bind_wasm":{"type":"boolean","description":"Compile freestanding .wasm and bind WasmSHA256 + WasmSRI into each proof receipt"}}}`,
		s.toolKDMVerify,
	)
	s.addTool("kuda_arb_verify",
		"Verify an Arbiter (.arb) policy for TLA+ expert-session quiescence/safety and Lean 4 contradiction-freedom.",
		`{"type":"object","properties":{"path":{"type":"string"},"source":{"type":"string"},"filename":{"type":"string"},"emit_tla_dir":{"type":"string"},"emit_lean_dir":{"type":"string"}}}`,
		s.toolArbVerify,
	)
	s.addTool("kuda_arb_compile",
		"Compile an Arbiter (.arb) policy to native C23 (ftlc), CGO_ENABLED=0 GoPkg, and freestanding wasm32 (< 4 KiB).",
		`{"type":"object","properties":{"path":{"type":"string"},"source":{"type":"string"},"filename":{"type":"string"},"out_dir":{"type":"string"},"skip_c23_binary":{"type":"boolean"},"pure_go_only":{"type":"boolean"}}}`,
		s.toolArbCompile,
	)
	s.addTool("kuda_eos_verify",
		"Parse, statically verify (shapes, quantization alignment, MoE top_k, VRAM/KV budgets), validate Lean 4 proofs, and optionally 6-target compile an Eos (.eos) pipeline.",
		`{"type":"object","properties":{"path":{"type":"string","description":"Path to an .eos file"},"source":{"type":"string","description":"Inline Eos (.eos) pipeline source"},"filename":{"type":"string","description":"Virtual filename for inline source (default pipeline.eos)"},"vram_budget_bytes":{"type":"integer","minimum":1,"description":"Optional VRAM budget override in bytes"},"compile_all":{"type":"boolean","description":"Also run eos.CompileAll and return 6-target byte sizes and MLL receipt"},"include_lean":{"type":"boolean","description":"Include generated Lean 4 theorem source text"}}}`,
		s.toolEOSVerify,
	)
	s.addTool("kuda_lint",
		"Run Kuda AST/IR lint checks and architectural Watch-Out guards (KD7001-KD7004, KD7010-KD7014) on .kd source, .kdm source, a file/directory path, or the repository root.",
		`{"type":"object","required":["mode"],"properties":{"mode":{"type":"string","enum":["kd","kdm","path","arch"],"description":"Lint mode: kd source, kdm source, file/directory path, or repo Watch-Out audit (arch)"},"filename":{"type":"string","description":"Virtual filename for kd/kdm mode (default input.kd or input.kdm)"},"source":{"type":"string","description":"Inline .kd or .kdm source for kd/kdm mode"},"path":{"type":"string","description":"File or directory path for path mode, or repo root for arch mode"},"strict":{"type":"boolean","description":"Fail passed when warnings are present"},"check_arch":{"type":"boolean","description":"Enable repository-level Watch-Out checks in path mode (default true)"}}}`,
		s.toolLint,
	)
	s.addTool("kuda_audit",
		"Run capability-diff supply-chain firewall (pkg.AuditCapabilities and pkg.CheckDependencyCeilings) against kuda.lock.",
		`{"type":"object","properties":{"path":{"type":"string","description":"Project directory or kuda.toml path (defaults to workspace dir)"},"lockfile":{"type":"string","description":"Optional path to kuda.lock (defaults to <project>/kuda.lock)"},"check_ceilings":{"type":"boolean","description":"Also verify dependency capability ceilings (default true)"}}}`,
		s.toolAudit,
	)
	s.addTool("kuda_miri",
		"Strictly interpret a compiled Kuda function under verify.EvalMIRI checking provenance, aliasing (KD8002), uninit reads, overflow, OOB, and enum discriminants (KD8001).",
		`{"type":"object","required":["func"],"properties":{"path":{"type":"string"},"source":{"type":"string"},"filename":{"type":"string"},"func":{"type":"string","description":"Function name to interpret"},"args":{"type":"array","description":"Scalar arguments (int, float, bool, or string)"},"max_steps":{"type":"integer","minimum":1}}}`,
		s.toolMIRI,
	)
	s.addTool("kuda_abi",
		"Emit deterministic zero-build.rs polyglot ABI headers/stubs (.h, .d.ts, .pyi, .lean) from a Kuda module via emit/abi.Emit.",
		`{"type":"object","properties":{"path":{"type":"string"},"source":{"type":"string"},"filename":{"type":"string"},"targets":{"type":"array","items":{"type":"string","enum":["c","ts","py","lean"]},"description":"ABI targets to emit (defaults to all 4)"}}}`,
		s.toolABI,
	)
	s.addTool("kuda_fix",
		"Check and lint Kuda (.kd) source and return structured machine-applicable AutoFix diagnostics via frontend.LookupDiag.",
		`{"type":"object","properties":{"path":{"type":"string"},"source":{"type":"string"},"filename":{"type":"string"},"verify":{"type":"boolean","description":"Set verified=true only when 0 errors and 0 warnings remain"}}}`,
		s.toolFix,
	)
	s.addTool("kuda_k8s_emit",
		"Derive deterministic least-privilege Kubernetes or CellPool YAML manifests from Kuda (.kd) source, its IR receipt, and an optional kuda.lock envelope (fails closed with KD4306 on /unsafe/* unless allow_unsafe is true).",
		`{"type":"object","required":["source"],"properties":{"source":{"type":"string","description":"Kuda (.kd) source code"},"filename":{"type":"string","description":"Virtual filename for diagnostics (default main.kd)"},"name":{"type":"string","description":"Optional Kubernetes resource base name"},"namespace":{"type":"string","description":"Optional Kubernetes namespace (default default)"},"image":{"type":"string","description":"Optional container image reference"},"runtime_class":{"type":"string","description":"Optional Kubernetes runtimeClassName (e.g. cells)"},"replicas":{"type":"integer","minimum":1,"description":"Desired replica count (default 1)"},"emit_cell_pool":{"type":"boolean","description":"Emit a CellPool CRD instead of a Deployment"},"expose_port":{"type":"integer","minimum":1,"maximum":65535,"description":"Optional TCP Service port to expose"},"allow_unsafe":{"type":"boolean","description":"Allow /unsafe/* capabilities (otherwise fails closed with KD4306)"},"lock_toml":{"type":"string","description":"Optional kuda.lock TOML content for supply-chain provenance"}}}`,
		s.toolK8sEmit,
	)
	s.addTool("kuda_port_legacy",
		"Port COBOL or Fortran source to Kuda (.kd) + zero-alloc C23 with optional differential oracle verification and Lean 4 .port-receipt.json.",
		`{"type":"object","required":["language"],"properties":{"language":{"type":"string","enum":["cobol","fortran"]},"path":{"type":"string"},"source":{"type":"string"},"filename":{"type":"string"},"verify":{"type":"boolean"},"num_cases":{"type":"integer"}}}`,
		s.toolPortLegacy,
	)
	s.addTool("kuda_explain_error",
		"Look up documentation, examples, and remediation steps for a Kuda diagnostic code (e.g. KD3003, KD4201).",
		`{"type":"object","required":["code"],"properties":{"code":{"type":"string"}}}`,
		s.toolExplainError,
	)
	s.addTool("kuda_doctor",
		"Report toolchain availability (go, ftlc, node, naga, glslangValidator, spirv-val) and server environment readiness.",
		`{"type":"object","properties":{}}`,
		s.toolDoctor,
	)
	s.addTool("kuda_api",
		"Query the offline embedded Kuda API & language reference (topics, all 16 std.* and 7 x.* modules, builtins, attributes, KDxxxx diagnostics, and ranked search).",
		`{"type":"object","properties":{"topic":{"type":"string","description":"Guide topic (overview, syntax, types, memory, errors, capabilities, concurrency, simd, web, mdpp, cli, builtins, diagnostics, recipes)"},"module":{"type":"string","description":"Embedded module (e.g. std.math, x.scene3d)"},"symbol":{"type":"string","description":"Symbol or Type.Member (e.g. Sin or std.math.Sin)"},"search":{"type":"string","description":"Ranked search query across all embedded API surfaces and diagnostics"},"compact":{"type":"boolean","description":"Signatures, attrs, and capabilities only (zero prose)"},"all":{"type":"boolean","description":"Return full offline API dump"}}}`,
		s.toolAPI,
	)
	s.addTool("kuda_doc",
		"Extract truth-first cross-file GoDoc documentation with [Symbol] cross-reference resolution for a local file/dir or embedded std.*/x.* module.",
		`{"type":"object","required":["target"],"properties":{"target":{"type":"string","description":"Local .kd file, directory, or embedded std.*/x.* module (e.g. std.math, x.web)"},"symbol":{"type":"string","description":"Optional Symbol or Type.Member lookup"},"short":{"type":"boolean","description":"Compact signatures only without prose"},"format":{"type":"string","enum":["md","mdpp","json"],"description":"Output format (default md)"}}}`,
		s.toolDoc,
	)
}

func (s *Server) toolAPI(raw json.RawMessage) ToolCallResult {
	var args struct {
		Topic   string `json:"topic"`
		Module  string `json:"module"`
		Symbol  string `json:"symbol"`
		Search  string `json:"search"`
		Compact bool   `json:"compact"`
		All     bool   `json:"all"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return errorToolResult(fmt.Sprintf("invalid arguments: %v", err))
		}
	}
	textOK := func(txt string) ToolCallResult {
		return ToolCallResult{Content: []ContentBlock{{Type: "text", Text: txt}}}
	}
	cat := apidoc.DefaultCatalog()
	if args.All {
		return textOK(cat.RenderAll(args.Compact))
	}
	if strings.TrimSpace(args.Search) != "" {
		hits := cat.Search(args.Search)
		return jsonTextResult(map[string]any{"query": args.Search, "hits": hits}, false)
	}
	target := strings.TrimSpace(args.Topic)
	if args.Module != "" {
		target = strings.TrimSpace(args.Module)
		if args.Symbol != "" {
			target += "." + strings.TrimSpace(args.Symbol)
		}
	} else if args.Symbol != "" {
		target = strings.TrimSpace(args.Symbol)
	}
	if target == "" {
		return textOK(cat.RenderOverview(args.Compact))
	}
	item, ok := cat.Lookup(target)
	if !ok {
		return errorToolResult(fmt.Sprintf("unknown API target %q", target))
	}
	switch v := item.(type) {
	case apidoc.GuideTopic:
		return textOK(fmt.Sprintf("# %s\n\n%s\n\n%s\n", v.Name, v.Summary, v.Body))
	case *apidoc.PackageDoc:
		return textOK(v.RenderText(args.Compact))
	case *apidoc.SymbolDoc:
		return textOK(v.RenderText(args.Compact))
	default:
		return jsonTextResult(item, false)
	}
}

func (s *Server) toolDoc(raw json.RawMessage) ToolCallResult {
	var args struct {
		Target string `json:"target"`
		Symbol string `json:"symbol"`
		Short  bool   `json:"short"`
		Format string `json:"format"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return errorToolResult(fmt.Sprintf("invalid arguments: %v", err))
	}
	textOK := func(txt string) ToolCallResult {
		return ToolCallResult{Content: []ContentBlock{{Type: "text", Text: txt}}}
	}
	target := strings.TrimSpace(args.Target)
	if target == "" {
		return errorToolResult("target is required")
	}
	var (
		pd  *apidoc.PackageDoc
		sym *apidoc.SymbolDoc
		mem *apidoc.MemberDoc
	)
	if strings.HasPrefix(target, "std.") || strings.HasPrefix(target, "x.") {
		cat := apidoc.DefaultCatalog()
		full := target
		if args.Symbol != "" {
			full += "." + strings.TrimSpace(args.Symbol)
		}
		item, ok := cat.Lookup(full)
		if !ok {
			return errorToolResult(fmt.Sprintf("unknown embedded doc target %q", full))
		}
		switch v := item.(type) {
		case *apidoc.PackageDoc:
			pd = v
		case *apidoc.SymbolDoc:
			sym = v
		case *apidoc.MemberDoc:
			mem = v
		}
	} else {
		_, loaded, err := apidoc.LoadPath(s.resolvePath(target))
		if err != nil {
			return errorToolResult(err.Error())
		}
		pd = loaded
		if args.Symbol != "" {
			var found bool
			sym, mem, found = pd.Lookup(args.Symbol)
			if !found {
				return errorToolResult(fmt.Sprintf("symbol %q not found in %s", args.Symbol, pd.Name))
			}
		}
	}
	switch strings.ToLower(strings.TrimSpace(args.Format)) {
	case "json":
		if mem != nil {
			return jsonTextResult(mem, false)
		}
		if sym != nil {
			return jsonTextResult(sym, false)
		}
		return jsonTextResult(pd, false)
	case "mdpp":
		if sym != nil {
			return textOK((&apidoc.PackageDoc{Name: sym.Package, Symbols: []*apidoc.SymbolDoc{sym}}).RenderMDPP(args.Short))
		}
		if mem != nil {
			return textOK(fmt.Sprintf("## `%s`\n\n```kuda\n%s\n```\n", mem.Name, mem.Signature))
		}
		return textOK(pd.RenderMDPP(args.Short))
	default:
		if mem != nil {
			return textOK(fmt.Sprintf("## `%s`\n\n%s\n", mem.Signature, mem.Doc))
		}
		if sym != nil {
			return textOK(sym.RenderMarkdown(args.Short))
		}
		return textOK(pd.RenderMarkdown(args.Short))
	}
}

func (s *Server) resolvePath(p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(s.opts.WorkspaceDir, p)
}

func (s *Server) readInput(path, source, defaultName string) (filename string, data []byte, err error) {
	if source != "" {
		if path != "" {
			return path, []byte(source), nil
		}
		return defaultName, []byte(source), nil
	}
	if path == "" {
		return "", nil, fmt.Errorf("either path or source must be provided")
	}
	full := s.resolvePath(path)
	b, err := os.ReadFile(full)
	if err != nil {
		return "", nil, err
	}
	return full, b, nil
}

func (s *Server) compileInputModule(path, source, defaultName string, target ir.Target) (*ir.Module, string, []byte, error) {
	if source == "" && path != "" {
		full := s.resolvePath(path)
		if info, err := os.Stat(full); err == nil && (info.IsDir() || filepath.Base(full) == pkg.DefaultManifestFile) {
			var opts []pkg.Options
			if target != 0 {
				opts = append(opts, pkg.Options{Target: target})
			}
			var (
				mod *ir.Module
				err error
			)
			if info.IsDir() {
				mod, _, err = pkg.CompilePackage(full, opts...)
			} else {
				mod, _, err = pkg.CompileProject(full, opts...)
			}
			if err != nil {
				return nil, full, nil, err
			}
			return mod, full, nil, nil
		}
	}
	filename, src, err := s.readInput(path, source, defaultName)
	if err != nil {
		return nil, "", nil, err
	}
	var (
		mod   *ir.Module
		diags any
	)
	if target != 0 {
		m, ds, cerr := frontend.CompileForTarget(filename, src, target)
		mod, diags, err = m, ds, cerr
	} else {
		m, ds, cerr := frontend.Compile(filename, src)
		mod, diags, err = m, ds, cerr
	}
	if err != nil {
		if ds, ok := diags.(interface{}); ok && ds != nil {
			return nil, filename, src, fmt.Errorf("%v", err)
		}
		return nil, filename, src, err
	}
	return mod, filename, src, nil
}

func (s *Server) toolCheck(raw json.RawMessage) ToolCallResult {
	var in struct {
		Path     string `json:"path"`
		Source   string `json:"source"`
		Filename string `json:"filename"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return errorToolResult("invalid arguments: " + err.Error())
		}
	}
	if in.Filename == "" {
		in.Filename = "main.kd"
	}
	// Multi-file directory / kuda.toml project check.
	if in.Source == "" && in.Path != "" {
		full := s.resolvePath(in.Path)
		if info, err := os.Stat(full); err == nil && (info.IsDir() || filepath.Base(full) == pkg.DefaultManifestFile) {
			var (
				mod *ir.Module
				pr  *pkg.Project
			)
			if info.IsDir() {
				mod, pr, err = pkg.CompilePackage(full)
			} else {
				mod, pr, err = pkg.CompileProject(full)
			}
			if err != nil {
				return jsonTextResult(map[string]any{
					"clean":       false,
					"path":        in.Path,
					"diagnostics": err.Error(),
				}, false)
			}
			return jsonTextResult(map[string]any{
				"clean":       true,
				"package":     mod.Package,
				"packages":    pr.Order,
				"cache_hit":   pr.CacheHit,
				"diag_count":  0,
				"diagnostics": []any{},
			}, false)
		}
	}
	filename, src, err := s.readInput(in.Path, in.Source, in.Filename)
	if err != nil {
		return errorToolResult(err.Error())
	}
	mod, diags, cerr := frontend.Compile(filename, src)
	if cerr != nil || len(diags) > 0 {
		return jsonTextResult(map[string]any{
			"clean":       false,
			"filename":    filename,
			"diag_count":  len(diags),
			"diagnostics": diags,
			"rendered":    frontend.RenderDiagnostics(src, diags),
		}, false)
	}
	return jsonTextResult(map[string]any{
		"clean":       true,
		"filename":    filename,
		"package":     mod.Package,
		"diag_count":  0,
		"diagnostics": []any{},
		"sig_digest":  mod.SigDigest,
		"body_digest": mod.BodyDigest,
	}, false)
}

func (s *Server) toolBuild(raw json.RawMessage) ToolCallResult {
	var in struct {
		Path       string `json:"path"`
		Source     string `json:"source"`
		Filename   string `json:"filename"`
		Target     string `json:"target"`
		OutDir     string `json:"out_dir"`
		Minify     *bool  `json:"minify"`
		WasmBridge *bool  `json:"wasm_bridge"`
		NavLoader  bool   `json:"nav_loader"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return errorToolResult("invalid arguments: " + err.Error())
	}
	if in.Filename == "" {
		in.Filename = "main.kd"
	}
	outDir := in.OutDir
	if outDir == "" {
		td, err := os.MkdirTemp("", "kuda-mcp-build-*")
		if err != nil {
			return errorToolResult(err.Error())
		}
		outDir = td
	} else {
		outDir = s.resolvePath(outDir)
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			return errorToolResult(err.Error())
		}
	}
	t0 := time.Now()
	switch strings.ToLower(strings.TrimSpace(in.Target)) {
	case "wasm32":
		mod, _, _, err := s.compileInputModule(in.Path, in.Source, in.Filename, ir.TargetWasm32)
		if err != nil {
			return errorToolResult(err.Error())
		}
		art, err := wasm32.EmitArtifact(mod)
		if err != nil {
			return errorToolResult(err.Error())
		}
		outPath := filepath.Join(outDir, mod.Package+".wasm")
		if err := os.WriteFile(outPath, art.Bytes, 0o644); err != nil {
			return errorToolResult(err.Error())
		}
		gz, _ := emitjs.GzipBest(art.Bytes)
		sum := sha256.Sum256(art.Bytes)
		return jsonTextResult(map[string]any{
			"target":         "wasm32",
			"artifact_paths": []string{outPath},
			"bytes":          len(art.Bytes),
			"gzip_bytes":     len(gz),
			"sha256":         hex.EncodeToString(sum[:]),
			"receipt":        art.Receipt,
			"compile_ms":     float64(time.Since(t0).Microseconds()) / 1000.0,
		}, false)

	case "js":
		mod, _, _, err := s.compileInputModule(in.Path, in.Source, in.Filename, 0)
		if err != nil {
			return errorToolResult(err.Error())
		}
		minify := true
		if in.Minify != nil {
			minify = *in.Minify
		}
		bridge := true
		if in.WasmBridge != nil {
			bridge = *in.WasmBridge
		}
		bundle, err := emitjs.EmitWithReceipt(mod, emitjs.Options{
			Minify:     minify,
			WasmBridge: bridge,
			NavLoader:  in.NavLoader,
		})
		if err != nil {
			return errorToolResult(err.Error())
		}
		outPath := filepath.Join(outDir, mod.Package+".mjs")
		if err := os.WriteFile(outPath, bundle.JS, 0o644); err != nil {
			return errorToolResult(err.Error())
		}
		sum := sha256.Sum256(bundle.JS)
		return jsonTextResult(map[string]any{
			"target":         "js",
			"artifact_paths": []string{outPath},
			"bytes":          len(bundle.JS),
			"gzip_bytes":     len(bundle.Gzip),
			"sha256":         hex.EncodeToString(sum[:]),
			"capabilities":   bundle.Capabilities,
			"receipt":        bundle.Receipt,
			"compile_ms":     float64(time.Since(t0).Microseconds()) / 1000.0,
		}, false)

	case "gopkg":
		mod, _, _, err := s.compileInputModule(in.Path, in.Source, in.Filename, ir.TargetGoPkg)
		if err != nil {
			return errorToolResult(err.Error())
		}
		res, err := gopkg.Emit(mod, outDir, gopkg.Options{
			FTLCPath:            s.opts.FTLCPath,
			AllowPureGoFallback: true,
		})
		if err != nil {
			return errorToolResult(err.Error())
		}
		return jsonTextResult(map[string]any{
			"target":           "gopkg",
			"package":          res.PackageName,
			"out_dir":          res.OutDir,
			"artifact_paths":   res.Files,
			"asm_kernels":      res.AsmKernels,
			"total_text_bytes": res.TotalTextBytes,
			"receipt":          res.Receipt,
			"compile_ms":       float64(time.Since(t0).Microseconds()) / 1000.0,
		}, false)

	case "bin":
		mod, _, src, err := s.compileInputModule(in.Path, in.Source, in.Filename, ir.TargetC23)
		if err != nil {
			return errorToolResult(err.Error())
		}
		cRes, err := c23.Emit(mod, c23.Options{EnableDCE: true})
		if err != nil {
			return errorToolResult(err.Error())
		}
		cPath := filepath.Join(outDir, mod.Package+".c")
		if err := os.WriteFile(cPath, []byte(cRes.Source), 0o644); err != nil {
			return errorToolResult(err.Error())
		}
		paths := []string{cPath}
		resp := map[string]any{
			"target":         "bin",
			"artifact_paths": paths,
			"c_source_bytes": len(cRes.Source),
			"c_sha256":       cRes.SourceSHA256,
			"wire_asserts":   cRes.WireAsserts,
		}
		if ftlcBin := s.opts.FTLCPath; ftlcBin != "" {
			br, bErr := c23.Build(context.Background(), mod, c23.BuildOptions{
				FTLCPath:          ftlcBin,
				OutputPath:        filepath.Join(outDir, mod.Package),
				CSourcePath:       cPath,
				ReceiptPath:       filepath.Join(outDir, mod.Package+".kdreceipt.json"),
				VerifyAssertFacts: true,
				SourceBytes:       src,
			})
			if bErr == nil {
				resp["artifact_paths"] = []string{br.BinaryPath, cPath}
				resp["bytes"] = br.BinarySize
				resp["receipt"] = br.Receipt
			} else {
				resp["ftlc_note"] = bErr.Error()
			}
		} else if br, bErr := c23.Build(context.Background(), mod, c23.BuildOptions{
			OutputPath:        filepath.Join(outDir, mod.Package),
			CSourcePath:       cPath,
			ReceiptPath:       filepath.Join(outDir, mod.Package+".kdreceipt.json"),
			VerifyAssertFacts: true,
			SourceBytes:       src,
		}); bErr == nil {
			resp["artifact_paths"] = []string{br.BinaryPath, cPath}
			resp["bytes"] = br.BinarySize
			resp["receipt"] = br.Receipt
		} else {
			resp["ftlc_note"] = bErr.Error()
		}
		resp["compile_ms"] = float64(time.Since(t0).Microseconds()) / 1000.0
		return jsonTextResult(resp, false)

	default:
		return errorToolResult(fmt.Sprintf("unsupported target %q (expected bin, gopkg, wasm32, or js)", in.Target))
	}
}

func (s *Server) toolTest(raw json.RawMessage) ToolCallResult {
	var in struct {
		Path     string `json:"path"`
		Source   string `json:"source"`
		Filename string `json:"filename"`
		Filter   string `json:"filter"`
		Seed     uint64 `json:"seed"`
		Trials   int    `json:"trials"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return errorToolResult("invalid arguments: " + err.Error())
		}
	}
	if in.Filename == "" {
		in.Filename = "main.kd"
	}
	mod, _, _, err := s.compileInputModule(in.Path, in.Source, in.Filename, 0)
	if err != nil {
		return errorToolResult(err.Error())
	}
	rep, err := verify.VerifyModule(mod, verify.Options{
		Seed:         in.Seed,
		Trials:       in.Trials,
		Filter:       in.Filter,
		IncludeTests: true,
	})
	if err != nil {
		return errorToolResult(err.Error())
	}
	return jsonTextResult(map[string]any{
		"ok":      rep.Failed == 0,
		"package": rep.Package,
		"passed":  rep.Passed,
		"failed":  rep.Failed,
		"summary": rep.Format(),
		"reports": rep.Reports,
	}, rep.Failed > 0)
}

func (s *Server) toolExplain(raw json.RawMessage) ToolCallResult {
	var in struct {
		Path     string `json:"path"`
		Source   string `json:"source"`
		Filename string `json:"filename"`
		Line     int    `json:"line"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return errorToolResult("invalid arguments: " + err.Error())
		}
	}
	if in.Filename == "" {
		in.Filename = "main.kd"
	}
	filename, src, err := s.readInput(in.Path, in.Source, in.Filename)
	if err != nil {
		return errorToolResult(err.Error())
	}
	text, err := frontend.Explain(filename, src, in.Line)
	if err != nil {
		return errorToolResult(err.Error())
	}
	resp := map[string]any{
		"filename": filename,
		"explain":  text,
	}
	if mod, _, cerr := frontend.Compile(filename, src); cerr == nil && mod != nil {
		var structs []map[string]any
		for _, sd := range mod.Structs {
			structs = append(structs, map[string]any{
				"name":  sd.Name,
				"size":  sd.Size,
				"align": sd.Align,
				"repr":  sd.Repr,
			})
		}
		var funcs []map[string]any
		for _, fn := range mod.Funcs {
			var uses []string
			for _, u := range fn.Uses {
				uses = append(uses, u.String())
			}
			funcs = append(funcs, map[string]any{
				"name": fn.Name,
				"uses": uses,
				"pure": fn.IsPure(),
			})
		}
		resp["package"] = mod.Package
		resp["structs"] = structs
		resp["functions"] = funcs
	}
	return jsonTextResult(resp, false)
}

func (s *Server) toolAcidInspect(raw json.RawMessage) ToolCallResult {
	var in struct {
		Path     string `json:"path"`
		Source   string `json:"source"`
		Filename string `json:"filename"`
		Line     int    `json:"line"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return errorToolResult("invalid arguments: " + err.Error())
	}
	if in.Line <= 0 {
		return errorToolResult("line must be >= 1")
	}
	if in.Filename == "" {
		in.Filename = "main.kd"
	}
	var (
		idx  *check.WorkspaceIndex
		res  *check.CheckResult
		file string
		err  error
	)
	if in.Source != "" {
		lang, lerr := grammar.Language()
		if lerr != nil {
			return errorToolResult(lerr.Error())
		}
		layer := overlay.New()
		file = in.Filename
		if in.Path != "" {
			file = in.Path
		}
		if err := layer.Put(file, overlay.Document{Language: lang, Source: []byte(in.Source)}); err != nil {
			return errorToolResult(err.Error())
		}
		idx, res, err = check.BuildWorkspaceIndex(lang, layer)
	} else if in.Path != "" {
		full := s.resolvePath(in.Path)
		file = full
		idx, res, err = check.CheckPath(full)
	} else {
		return errorToolResult("either path or source must be provided")
	}
	if err != nil {
		return errorToolResult(err.Error())
	}
	info, err := idx.InspectAt(file, in.Line, res)
	if err != nil {
		return errorToolResult(err.Error())
	}
	return jsonTextResult(info, false)
}

func (s *Server) toolVerify(raw json.RawMessage) ToolCallResult {
	var in struct {
		Path         string `json:"path"`
		Source       string `json:"source"`
		Filename     string `json:"filename"`
		IncludeTests bool   `json:"include_tests"`
		Filter       string `json:"filter"`
		Seed         uint64 `json:"seed"`
		Trials       int    `json:"trials"`
		ReplayToken  string `json:"replay_token"`
		EmitTLADir   string `json:"emit_tla_dir"`
		EmitLeanDir  string `json:"emit_lean_dir"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return errorToolResult("invalid arguments: " + err.Error())
		}
	}
	if in.Filename == "" {
		in.Filename = "main.kd"
	}
	mod, _, _, err := s.compileInputModule(in.Path, in.Source, in.Filename, 0)
	if err != nil {
		return errorToolResult(err.Error())
	}
	opts := verify.Options{
		Seed:         in.Seed,
		Trials:       in.Trials,
		Filter:       in.Filter,
		ReplayToken:  in.ReplayToken,
		IncludeTests: in.IncludeTests,
		EmitTLADir:   s.resolvePath(in.EmitTLADir),
		EmitLeanDir:  s.resolvePath(in.EmitLeanDir),
	}
	rep, err := verify.VerifyModule(mod, opts)
	if err != nil {
		return errorToolResult(err.Error())
	}
	return jsonTextResult(map[string]any{
		"ok":        rep.Failed == 0,
		"package":   rep.Package,
		"passed":    rep.Passed,
		"failed":    rep.Failed,
		"tla_files": rep.TLAFiles,
		"lean_file": rep.LeanFile,
		"ledger":    rep.Ledger,
		"summary":   rep.Format(),
	}, rep.Failed > 0)
}

func (s *Server) toolFmt(raw json.RawMessage) ToolCallResult {
	var in struct {
		Path      string `json:"path"`
		Filename  string `json:"filename"`
		Source    string `json:"source"`
		CheckOnly bool   `json:"check_only"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return errorToolResult("invalid arguments: " + err.Error())
		}
	}
	defName := "main.kd"
	if in.Filename != "" {
		defName = in.Filename
	}
	filename, src, err := s.readInput(in.Path, in.Source, defName)
	if err != nil {
		return errorToolResult(err.Error())
	}
	var formatted []byte
	if strings.HasSuffix(strings.ToLower(filename), ".kdm") || strings.HasSuffix(strings.ToLower(in.Filename), ".kdm") {
		formatted, err = kdm.FormatKDM(src)
	} else {
		formatted, err = frontend.Format(src)
	}
	if err != nil {
		return errorToolResult(err.Error())
	}
	changed := string(formatted) != string(src)
	return jsonTextResult(map[string]any{
		"ok":        !in.CheckOnly || !changed,
		"changed":   changed,
		"formatted": string(formatted),
	}, false)
}

func compileKDMInput(filename string, src []byte, fromDisk bool) (*kdm.Program, []kdm.Diagnostic, error) {
	if fromDisk {
		return kdm.CompileEntry(filename, src, nil)
	}
	// A diagnostic filename on inline input never authorizes disk imports.
	return kdm.Compile(filename, src)
}

func (s *Server) toolKDMCheck(raw json.RawMessage) ToolCallResult {
	var in struct {
		Path     string `json:"path"`
		Source   string `json:"source"`
		Filename string `json:"filename"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return errorToolResult("invalid arguments: " + err.Error())
		}
	}
	if in.Filename == "" {
		in.Filename = "page.kdm"
	}
	filename, src, err := s.readInput(in.Path, in.Source, in.Filename)
	if err != nil {
		return errorToolResult(err.Error())
	}
	prog, all, compileErr := compileKDMInput(filename, src, in.Source == "")
	comps := make([]map[string]any, 0)
	if prog != nil {
		for _, c := range prog.File.Components {
			var uses []string
			for _, u := range c.Uses {
				uses = append(uses, u.String())
			}
			comps = append(comps, map[string]any{
				"name":      c.Name,
				"pub":       c.Pub,
				"is_island": c.Island,
				"uses":      uses,
			})
		}
	}
	hasErr := compileErr != nil || kdm.HasErrors(all)
	return jsonTextResult(map[string]any{
		"clean":       !hasErr && len(all) == 0,
		"has_errors":  hasErr,
		"filename":    filename,
		"diag_count":  len(all),
		"diagnostics": all,
		"rendered":    kdm.RenderDiagnostics(all),
		"components":  comps,
	}, false)
}

func (s *Server) toolKDMBuild(raw json.RawMessage) ToolCallResult {
	var in struct {
		Path      string `json:"path"`
		Source    string `json:"source"`
		Filename  string `json:"filename"`
		Component string `json:"component"`
		Title     string `json:"title"`
		OutDir    string `json:"out_dir"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return errorToolResult("invalid arguments: " + err.Error())
		}
	}
	if in.Filename == "" {
		in.Filename = "page.kdm"
	}
	filename, src, err := s.readInput(in.Path, in.Source, in.Filename)
	if err != nil {
		return errorToolResult(err.Error())
	}
	prog, diags, err := compileKDMInput(filename, src, in.Source == "")
	if err != nil {
		return jsonTextResult(map[string]any{
			"ok":          false,
			"error":       err.Error(),
			"diagnostics": diags,
			"rendered":    kdm.RenderDiagnostics(diags),
		}, true)
	}
	bundle, err := kdm.CompileBundle(prog)
	if err != nil {
		return errorToolResult(err.Error())
	}
	root := in.Component
	if root == "" {
		for _, nm := range prog.Order {
			if cp, ok := prog.Components[nm]; ok && cp.Pub {
				root = nm
				break
			}
		}
		if root == "" && len(prog.Order) > 0 {
			root = prog.Order[0]
		}
	}
	var htmlBuf bytes.Buffer
	pageOpts := kdm.PageOptions{Title: in.Title}
	if len(bundle.Islands) > 0 {
		first := bundle.Islands[0]
		pageOpts.WasmURL = "/" + first.IslandID + ".wasm"
		pageOpts.WasmSRI = first.SRI
		pageOpts.ClientWasmBytes = first.WasmBytes
	}
	pageRes, err := kdm.RenderPage(&htmlBuf, prog, root, nil, pageOpts)
	if err != nil {
		return errorToolResult(err.Error())
	}
	sris := make(map[string]string, len(bundle.Islands))
	islandSummaries := make([]map[string]any, 0, len(bundle.Islands))
	var written []string
	var outDir string
	if in.OutDir != "" {
		outDir = s.resolvePath(in.OutDir)
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			return errorToolResult(err.Error())
		}
		htmlPath := filepath.Join(outDir, "index.html")
		if err := os.WriteFile(htmlPath, htmlBuf.Bytes(), 0o644); err != nil {
			return errorToolResult(err.Error())
		}
		written = append(written, htmlPath)
		if bundle.ScopedCSS != "" {
			cssPath := filepath.Join(outDir, "scoped.css")
			if err := os.WriteFile(cssPath, []byte(bundle.ScopedCSS), 0o644); err != nil {
				return errorToolResult(err.Error())
			}
			written = append(written, cssPath)
		}
	}
	for _, isl := range bundle.Islands {
		sris[isl.IslandID] = isl.SRI
		item := map[string]any{
			"name":       isl.Name,
			"island_id":  isl.IslandID,
			"wasm_bytes": isl.WasmBytes,
			"sri":        isl.SRI,
			"patch_path": isl.PatchPath,
			"exports":    isl.Exports,
		}
		if outDir != "" {
			wp := filepath.Join(outDir, isl.IslandID+".wasm")
			if err := os.WriteFile(wp, isl.Wasm, 0o644); err != nil {
				return errorToolResult(err.Error())
			}
			item["wasm_path"] = wp
			written = append(written, wp)
		}
		islandSummaries = append(islandSummaries, item)
	}
	return jsonTextResult(map[string]any{
		"ok":                true,
		"package":           prog.Package,
		"root_component":    root,
		"html_bytes":        htmlBuf.Len(),
		"scoped_css_bytes":  len(bundle.ScopedCSS),
		"client_js_bytes":   bundle.TotalClientJSBytes,
		"client_wasm_bytes": bundle.TotalClientWasmBytes,
		"csp_header":        pageRes.CSPHeader,
		"style_nonce":       pageRes.StyleNonce,
		"sri_hashes":        sris,
		"islands":           islandSummaries,
		"artifact_paths":    written,
		"diag_count":        len(diags),
	}, false)
}

func (s *Server) toolKDMVerify(raw json.RawMessage) ToolCallResult {
	var in struct {
		Path             string `json:"path"`
		Source           string `json:"source"`
		Filename         string `json:"filename"`
		MaxStates        int    `json:"max_states"`
		IncludeArtifacts bool   `json:"include_artifacts"`
		BindWasm         bool   `json:"bind_wasm"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return errorToolResult("invalid arguments: " + err.Error())
		}
	}
	if in.Filename == "" {
		in.Filename = "page.kdm"
	}
	filename, src, err := s.readInput(in.Path, in.Source, in.Filename)
	if err != nil {
		return errorToolResult(err.Error())
	}

	vOpts := kdm.VerifyOptions{
		MaxStates:       in.MaxStates,
		ValidateLeanCST: true,
	}

	wasmByComp := make(map[string]*kdm.IslandArtifact)
	prog, compDiags, compErr := compileKDMInput(filename, src, in.Source == "")
	if compErr != nil {
		return jsonTextResult(map[string]any{"verified": false, "error": compErr.Error(), "diagnostics": compDiags}, true)
	}
	if in.BindWasm {
		bundle, err := kdm.CompileBundle(prog)
		if err != nil {
			return jsonTextResult(map[string]any{"verified": false, "error": err.Error()}, true)
		}
		for _, isl := range bundle.Islands {
			wasmByComp[isl.Name] = isl
		}
		vOpts.WasmArtifacts = wasmByComp
	}
	rep := kdm.VerifyProgram(prog, src, vOpts)

	comps := make([]map[string]any, 0, len(rep.Components))
	for _, cp := range rep.Components {
		item := map[string]any{
			"name":                 cp.Component,
			"verified":             cp.Verified,
			"dag_valid":            cp.DAG.Valid,
			"max_depth":            cp.DAG.MaxDepth,
			"states_explored":      cp.StatesExplored,
			"transitions_explored": cp.TransitionsExplored,
			"exhausted":            cp.Exhausted,
			"invariants_proven":    cp.InvariantsProven,
			"ensures_proven":       cp.EnsuresProven,
			"liveness_proven":      cp.LivenessProven,
			"dead_handlers":        cp.DeadHandlers,
			"counterexamples":      cp.Counterexamples,
			"diagnostics":          cp.Diagnostics,
			"tla_sha256":           cp.TLASHA256,
			"lean_sha256":          cp.LeanSHA256,
			"lean_cst_valid":       cp.LeanCSTValid,
			"proof_receipt":        cp.Receipt,
		}
		if isl, ok := wasmByComp[cp.Component]; ok {
			item["wasm_bytes"] = isl.WasmBytes
			item["wasm_sri"] = isl.SRI
		}
		if in.IncludeArtifacts {
			item["tla_source"] = cp.TLA
			item["tla_cfg"] = cp.TLACFG
			item["lean_source"] = cp.Lean
			if rBytes, rErr := kdm.MarshalProofReceipt(cp.Receipt); rErr == nil {
				item["proof_receipt_json"] = string(rBytes)
			}
		}
		comps = append(comps, item)
	}

	return jsonTextResult(map[string]any{
		"verified":      rep.Verified,
		"source_sha256": rep.SourceSHA256,
		"components":    comps,
		"diagnostics":   rep.Diagnostics,
	}, false)
}

func (s *Server) toolArbVerify(raw json.RawMessage) ToolCallResult {
	var in struct {
		Path        string `json:"path"`
		Source      string `json:"source"`
		Filename    string `json:"filename"`
		EmitTLADir  string `json:"emit_tla_dir"`
		EmitLeanDir string `json:"emit_lean_dir"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return errorToolResult("invalid arguments: " + err.Error())
		}
	}
	if in.Filename == "" {
		in.Filename = "policy.arb"
	}
	filename, src, err := s.readInput(in.Path, in.Source, in.Filename)
	if err != nil {
		return errorToolResult(err.Error())
	}
	pol, diags, err := arbiter.Parse(filename, src)
	if err != nil {
		return jsonTextResult(map[string]any{
			"ok":          false,
			"error":       err.Error(),
			"diagnostics": diags,
		}, true)
	}
	proof, err := arbiter.VerifyPolicy(pol, arbiter.VerifyOptions{
		EmitTLADir:  s.resolvePath(in.EmitTLADir),
		EmitLeanDir: s.resolvePath(in.EmitLeanDir),
	})
	if err != nil {
		return errorToolResult(err.Error())
	}
	return jsonTextResult(map[string]any{
		"ok":    proof.OK(),
		"proof": proof,
	}, false)
}

func (s *Server) toolArbCompile(raw json.RawMessage) ToolCallResult {
	var in struct {
		Path          string `json:"path"`
		Source        string `json:"source"`
		Filename      string `json:"filename"`
		OutDir        string `json:"out_dir"`
		SkipC23Binary bool   `json:"skip_c23_binary"`
		PureGoOnly    bool   `json:"pure_go_only"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return errorToolResult("invalid arguments: " + err.Error())
		}
	}
	if in.Filename == "" {
		in.Filename = "policy.arb"
	}
	filename, src, err := s.readInput(in.Path, in.Source, in.Filename)
	if err != nil {
		return errorToolResult(err.Error())
	}
	pol, diags, err := arbiter.Parse(filename, src)
	if err != nil {
		return jsonTextResult(map[string]any{
			"ok":          false,
			"error":       err.Error(),
			"diagnostics": diags,
		}, true)
	}
	outDir := in.OutDir
	if outDir != "" {
		outDir = s.resolvePath(outDir)
	}
	bundle, err := arbiter.CompileAll(context.Background(), pol, arbiter.CompileOptions{
		OutDir:        outDir,
		FTLCPath:      s.opts.FTLCPath,
		SkipC23Binary: in.SkipC23Binary,
		PureGoOnly:    in.PureGoOnly,
	})
	if err != nil {
		return errorToolResult(err.Error())
	}
	return jsonTextResult(map[string]any{
		"ok":             true,
		"policy":         pol.Name,
		"c23_sha256":     bundle.C23SHA256,
		"c23_zero_alloc": bundle.C23ZeroAlloc,
		"c23_bin_bytes":  bundle.C23BinBytes,
		"wasm_raw_bytes": bundle.WasmRawBytes,
		"wasm_gz_bytes":  bundle.WasmGzBytes,
		"gopkg_result":   bundle.GoPkgResult,
	}, false)
}

func (s *Server) toolEOSVerify(raw json.RawMessage) ToolCallResult {
	var in struct {
		Path            string `json:"path"`
		Source          string `json:"source"`
		Filename        string `json:"filename"`
		VRAMBudgetBytes int64  `json:"vram_budget_bytes"`
		CompileAll      bool   `json:"compile_all"`
		IncludeLean     bool   `json:"include_lean"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return errorToolResult("invalid arguments: " + err.Error())
		}
	}
	if in.Filename == "" {
		in.Filename = "pipeline.eos"
	}
	filename, src, err := s.readInput(in.Path, in.Source, in.Filename)
	if err != nil {
		return errorToolResult(err.Error())
	}
	prog, diags, perr := eos.ParseString(filename, string(src))
	if perr != nil {
		errs := []string{perr.Error()}
		for _, d := range diags {
			errs = append(errs, d.Error())
		}
		return jsonTextResult(map[string]any{
			"verified":    false,
			"errors":      errs,
			"diagnostics": diags,
		}, true)
	}
	budget := eos.BudgetOptions{
		MaxVRAMBytes: in.VRAMBudgetBytes,
	}
	mem, err := eos.EstimateMemory(prog, nil, budget)
	if err != nil {
		return errorToolResult(err.Error())
	}
	proof, err := eos.VerifyGraph(prog, nil, eos.VerifyOptions{Budget: budget})
	if err != nil {
		return errorToolResult(err.Error())
	}
	leanValid, leanReason := kdm.ValidateLeanCST(proof.LeanSource)
	pipelines := make([]map[string]any, 0, len(prog.Pipelines))
	for _, p := range prog.Pipelines {
		params := make([]string, 0, len(p.Params))
		for _, pp := range p.Params {
			params = append(params, pp.Name+": "+pp.Type.String())
		}
		rets := make([]string, 0, len(p.Returns))
		for _, r := range p.Returns {
			if r.Name != "" {
				rets = append(rets, r.Name+": "+r.Type.String())
			} else {
				rets = append(rets, r.Type.String())
			}
		}
		pipelines = append(pipelines, map[string]any{
			"name":    p.Name,
			"params":  params,
			"returns": rets,
		})
	}
	seenErr := make(map[string]bool)
	errs := make([]string, 0)
	addErr := func(msg string) {
		msg = strings.TrimSpace(msg)
		if msg == "" || seenErr[msg] {
			return
		}
		seenErr[msg] = true
		errs = append(errs, msg)
	}
	for _, v := range mem.Violations {
		addErr(v)
	}
	for _, sc := range proof.Shapes {
		if !sc.OK {
			if sc.Reason != "" {
				addErr(sc.Reason)
			} else {
				addErr(fmt.Sprintf("%s failed (%s: %s)", sc.Kind, sc.Subject, sc.Formula))
			}
		}
	}
	resp := map[string]any{
		"verified":           proof.OK,
		"program":            prog.Name,
		"filename":           filename,
		"pipelines":          pipelines,
		"vram_estimate":      mem,
		"shapes":             proof.Shapes,
		"lean_theorem_count": proof.LeanTheoremCount,
		"lean_sha256":        proof.LeanSHA256,
		"lean_cst_valid":     leanValid,
		"errors":             errs,
	}
	if !leanValid && leanReason != "" {
		resp["lean_cst_error"] = leanReason
	}
	if in.IncludeLean {
		resp["lean_source"] = proof.LeanSource
	}
	if in.CompileAll {
		bundle, cerr := eos.CompileAll(context.Background(), prog, eos.CompileOptions{
			FTLCPath: s.opts.FTLCPath,
			Budget:   budget,
		})
		if cerr != nil {
			return errorToolResult(cerr.Error())
		}
		var gopkgBytes int
		for _, b := range bundle.GoPkgFiles {
			gopkgBytes += len(b)
		}
		resp["targets"] = map[string]any{
			"ptx_target":          bundle.PTXTarget,
			"cuda_ptx_bytes":      len(bundle.PTX),
			"metal_msl_bytes":     len(bundle.MSL),
			"vulkan_glsl_bytes":   len(bundle.GLSL450),
			"webgpu_wgsl_bytes":   len(bundle.WGSL),
			"webgl2_gather_bytes": len(bundle.WebGL2Gather.FragmentShader),
			"c23_source_bytes":    len(bundle.C23Source),
			"c23_bin_bytes":       bundle.C23BinBytes,
			"c23_zero_alloc":      bundle.C23ZeroAlloc,
			"gopkg_bytes":         gopkgBytes,
			"gopkg_files":         len(bundle.GoPkgFiles),
			"wasm32_bytes":        bundle.WasmRawBytes,
			"wasm32_gzip_bytes":   bundle.WasmGzBytes,
		}
		resp["mll_receipt"] = bundle.MLLReceipt
	}
	return jsonTextResult(resp, false)
}

func (s *Server) toolLint(raw json.RawMessage) ToolCallResult {
	var in struct {
		Mode      string `json:"mode"`
		Filename  string `json:"filename"`
		Source    string `json:"source"`
		Path      string `json:"path"`
		Strict    bool   `json:"strict"`
		CheckArch *bool  `json:"check_arch"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return errorToolResult("invalid arguments: " + err.Error())
		}
	}
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	checkArch := true
	if in.CheckArch != nil {
		checkArch = *in.CheckArch
	}
	opts := lint.Options{
		Strict:              in.Strict,
		CheckArchInvariants: checkArch,
	}

	var (
		rep *lint.Report
		err error
	)
	switch mode {
	case "kd":
		fn := in.Filename
		if fn == "" {
			fn = "input.kd"
		}
		filename, src, rerr := s.readInput(in.Path, in.Source, fn)
		if rerr != nil {
			return errorToolResult(rerr.Error())
		}
		rep, err = lint.LintKDSource(filename, src, opts)
	case "kdm":
		fn := in.Filename
		if fn == "" {
			fn = "input.kdm"
		}
		filename, src, rerr := s.readInput(in.Path, in.Source, fn)
		if rerr != nil {
			return errorToolResult(rerr.Error())
		}
		rep, err = lint.LintKDMSource(filename, src, opts)
	case "path":
		if strings.TrimSpace(in.Path) == "" {
			return errorToolResult("path must be provided for mode \"path\"")
		}
		rep, err = lint.LintPath(s.resolvePath(in.Path), opts)
	case "arch":
		root := in.Path
		if strings.TrimSpace(root) == "" {
			if s.opts.WorkspaceDir != "" {
				root = s.opts.WorkspaceDir
			} else {
				root = "."
			}
		} else {
			root = s.resolvePath(root)
		}
		rep, err = lint.AuditRepoArchitecture(root)
		if err == nil && rep != nil && in.Strict && rep.Warnings > 0 {
			rep.Passed = false
		}
	default:
		return errorToolResult(fmt.Sprintf("unsupported lint mode %q (expected kd, kdm, path, or arch)", in.Mode))
	}
	if err != nil {
		return errorToolResult(err.Error())
	}
	findings := rep.Findings
	if findings == nil {
		findings = []lint.Finding{}
	}
	return jsonTextResult(map[string]any{
		"mode":          mode,
		"files_checked": rep.FilesChecked,
		"errors":        rep.Errors,
		"warnings":      rep.Warnings,
		"passed":        rep.Passed,
		"findings":      findings,
	}, false)
}

func (s *Server) toolPortLegacy(raw json.RawMessage) ToolCallResult {
	var in struct {
		Language string `json:"language"`
		Path     string `json:"path"`
		Source   string `json:"source"`
		Filename string `json:"filename"`
		Verify   bool   `json:"verify"`
		NumCases int    `json:"num_cases"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return errorToolResult("invalid arguments: " + err.Error())
	}
	lang, ok := legacy.ParseLanguage(in.Language)
	if !ok {
		return errorToolResult(fmt.Sprintf("unsupported language %q (expected cobol or fortran)", in.Language))
	}
	defaultExt := "legacy.cob"
	if lang == legacy.LanguageFortran {
		defaultExt = "legacy.f90"
	}
	if in.Filename == "" {
		in.Filename = defaultExt
	}
	filename, src, err := s.readInput(in.Path, in.Source, in.Filename)
	if err != nil {
		return errorToolResult(err.Error())
	}
	res, err := legacy.PortSource(lang, filename, src, legacy.PortOptions{
		FTLCPath: s.opts.FTLCPath,
	})
	if err != nil {
		return errorToolResult(err.Error())
	}
	out := map[string]any{
		"language":    res.Language,
		"unit_name":   res.UnitName,
		"kuda_source": res.KudaSource,
		"c23_source":  res.C23Source,
		"receipt":     res.Receipt,
	}
	if in.Verify {
		vSum, vErr := legacy.VerifyPort(res, legacy.VerifyOptions{
			NumCases: in.NumCases,
			FTLCPath: s.opts.FTLCPath,
		})
		if vErr != nil {
			out["verify_error"] = vErr.Error()
		} else {
			out["verify_summary"] = vSum
		}
	}
	return jsonTextResult(out, false)
}

func (s *Server) toolExplainError(raw json.RawMessage) ToolCallResult {
	var in struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(raw, &in); err != nil || strings.TrimSpace(in.Code) == "" {
		return errorToolResult("expected non-empty diagnostic code (e.g. KD3003)")
	}
	code := strings.ToUpper(strings.TrimSpace(in.Code))
	if s.opts.DiagLookupFunc != nil {
		if doc, ok := s.opts.DiagLookupFunc(code); ok {
			return jsonTextResult(doc, false)
		}
		return errorToolResult("unknown diagnostic code: " + code)
	}
	if doc, ok := fallbackDiagDoc(code); ok {
		return jsonTextResult(doc, false)
	}
	return errorToolResult("unknown diagnostic code: " + code)
}

func (s *Server) toolDoctor(_ json.RawMessage) ToolCallResult {
	if s.opts.DoctorFunc != nil {
		res, err := s.opts.DoctorFunc()
		if err != nil {
			return errorToolResult(err.Error())
		}
		return jsonTextResult(res, false)
	}
	tools := []string{"go", "ftlc", "node", "naga", "glslangValidator", "spirv-val"}
	found := make(map[string]string, len(tools))
	for _, t := range tools {
		if t == "ftlc" && s.opts.FTLCPath != "" {
			if _, err := os.Stat(s.opts.FTLCPath); err == nil {
				found[t] = s.opts.FTLCPath
				continue
			}
		}
		if p, err := exec.LookPath(t); err == nil {
			found[t] = p
		} else {
			found[t] = ""
		}
	}
	return jsonTextResult(map[string]any{
		"server":        s.opts.Name,
		"version":       s.opts.Version,
		"protocol":      ProtocolVersion,
		"workspace_dir": s.opts.WorkspaceDir,
		"tools":         found,
	}, false)
}

func fallbackDiagDoc(code string) (map[string]string, bool) {
	switch {
	case strings.HasPrefix(code, "KD1"):
		return map[string]string{"code": code, "category": "syntax", "summary": "CST syntax error detected by grammar/kuda.bin.", "remediation": "Check delimiters, newlines, and Type.{ ... } struct literal syntax."}, true
	case strings.HasPrefix(code, "KD22"):
		return map[string]string{"code": code, "category": "wire-layout", "summary": "@wire / @repr(c) exact size or alignment mismatch.", "remediation": "Adjust field widths, padding, or @wire(size=N, align=M) contract."}, true
	case strings.HasPrefix(code, "KD23"):
		return map[string]string{"code": code, "category": "exhaustiveness", "summary": "Non-exhaustive enum match expression.", "remediation": "Handle all enum variants or add a wildcard _ arm."}, true
	case code == "KD2701":
		return map[string]string{"code": code, "category": "fsm", "summary": "Invalid @fsm or @transition specification on an enum (missing/duplicate initial, unknown variant, or malformed edge).", "remediation": "Declare @fsm(initial = <State>, terminal = \"...\") and quote every edge as \"From -> To\" or \"From -> To1 | To2\" using declared enum variants."}, true
	case code == "KD2702":
		return map[string]string{"code": code, "category": "fsm", "summary": "Unreachable @fsm state with no incoming transition path from initial.", "remediation": "Add a @transition path from initial reaching the variant, or remove the unreachable variant."}, true
	case code == "KD2703":
		return map[string]string{"code": code, "category": "fsm", "summary": "Non-terminal dead-end @fsm state with zero outgoing transitions.", "remediation": "Add an outgoing @transition edge from the state, or mark it as terminal in @fsm(terminal = \"...\")."}, true
	case strings.HasPrefix(code, "KD2"):
		return map[string]string{"code": code, "category": "type-check", "summary": "Type, unit, generic, or symbol resolution error.", "remediation": "Check parameter/return types, physical units, and imported modules."}, true
	case strings.HasPrefix(code, "KD3"):
		return map[string]string{"code": code, "category": "memory-safety", "summary": "3-rule zero-GC memory safety violation (borrow, arena escape, linear Fid leak/move, or &mut alias).", "remediation": "Ensure linear Fids are consumed exactly once and arena slices do not escape their block."}, true
	case strings.HasPrefix(code, "KD4"):
		return map[string]string{"code": code, "category": "capabilities", "summary": "Plan 9 namespace capability violation: callee requires a capability not subsumed by caller uses.", "remediation": "Declare a subsuming `uses /path:mode` row on the enclosing exported func or narrow the callee."}, true
	case strings.HasPrefix(code, "KD5"):
		return map[string]string{"code": code, "category": "packages", "summary": "Package manifest, import resolution, or dependency cycle error.", "remediation": "Check kuda.toml dependencies and break circular imports."}, true
	case code == "KD6000":
		return map[string]string{"code": code, "category": "kdm", "summary": "Kuda Markup (.kdm) syntax or duplicate declaration error.", "remediation": "Check component tags, braces, attributes, and unique component/signal names."}, true
	case code == "KD6001":
		return map[string]string{"code": code, "category": "kdm", "summary": "Raw HTML inline event handler attribute (on*) is forbidden in .kdm.", "remediation": "Replace onclick=\"...\" with a typed event binding such as @click={handler}."}, true
	case code == "KD6002":
		return map[string]string{"code": code, "category": "kdm", "summary": "Dangerous raw HTML tag (<script>, <object>, <embed>, <applet>, <base>, <iframe srcdoc>, or <meta refresh>) is forbidden in .kdm.", "remediation": "Remove raw executable tags and model interactive behavior in an @island component."}, true
	case code == "KD6003":
		return map[string]string{"code": code, "category": "kdm", "summary": "Unsafe URL scheme (e.g. javascript:, vbscript:, data:text/html) rejected in .kdm attribute.", "remediation": "Use relative paths or http:, https:, mailto:, or tel: URLs."}, true
	case code == "KD6004":
		return map[string]string{"code": code, "category": "kdm", "summary": "Compile-time accessibility (A11y) or interactive @for key error/warning in .kdm.", "remediation": "Add alt on <img>, text/aria-label on <button>, and key={...} on @for inside @island components."}, true
	case code == "KD6005":
		return map[string]string{"code": code, "category": "kdm", "summary": "Unsafe CSS inside .kdm <style> block (javascript:, expression(, @import, behavior:, or unbalanced braces).", "remediation": "Keep scoped <style> blocks pure and free of external @import or legacy executable CSS constructs."}, true
	case code == "KD6006":
		return map[string]string{"code": code, "category": "kdm", "summary": "Missing Plan 9 capability declaration or invalid @island handler structure in .kdm.", "remediation": "Declare subsuming uses /dom/<id>:rw (or /nav:ctl) rows on the @island component."}, true
	case code == "KD6007":
		return map[string]string{"code": code, "category": "kdm", "summary": "Cyclic reactive derived dependency DAG detected in .kdm @island component.", "remediation": "Break the cycle between derived signals so dependencies form a finite DAG."}, true
	case code == "KD6008":
		return map[string]string{"code": code, "category": "kdm", "summary": "Component formal verification failure (@invariant, @ensures(old(...)), @eventually/@fair liveness, or invalid placement).", "remediation": "Inspect the counterexample event trace or lasso cycle from kuda_kdm_verify and strengthen guards or transitions."}, true
	case strings.HasPrefix(code, "KD6"):
		return map[string]string{"code": code, "category": "kdm", "summary": "Kuda Markup (.kdm) compile-time security, A11y, CSS, capability, or verification diagnostic.", "remediation": "Run kuda_kdm_check or kuda_kdm_verify for exact spans and counterexamples."}, true
	default:
		return nil, false
	}
}
