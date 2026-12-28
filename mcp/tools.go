package mcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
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
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/gopkg"
	emitjs "github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/internal/apidoc"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/kdm"
	"github.com/odvcencio/kuda/lint"
	"github.com/odvcencio/kuda/pkg"
	"github.com/odvcencio/kuda/verify"
)

//go:embed tools.json
var embeddedToolsJSON []byte

func (s *Server) registerTools() {
	var defs []ToolDef
	if err := json.Unmarshal(embeddedToolsJSON, &defs); err != nil {
		panic("mcp: invalid embedded tools.json: " + err.Error())
	}
	handlers := map[string]toolHandler{
		"kuda_benchmark": s.toolBenchmark, "kuda_check": s.toolCheck, "kuda_build": s.toolBuild,
		"kuda_test": s.toolTest, "kuda_explain": s.toolExplain, "kuda_acid_inspect": s.toolAcidInspect,
		"kuda_verify": s.toolVerify, "kuda_fmt": s.toolFmt, "kuda_kdm_check": s.toolKDMCheck,
		"kuda_kdm_build": s.toolKDMBuild, "kuda_kdm_verify": s.toolKDMVerify, "kuda_lint": s.toolLint,
		"kuda_audit": s.toolAudit, "kuda_miri": s.toolMIRI, "kuda_abi": s.toolABI,
		"kuda_fix": s.toolFix, "kuda_k8s_emit": s.toolK8sEmit, "kuda_explain_error": s.toolExplainError,
		"kuda_doctor": s.toolDoctor, "kuda_api": s.toolAPI, "kuda_doc": s.toolDoc,
	}
	for _, d := range defs {
		if d.Name == "kuda_benchmark" && !s.opts.AllowBenchmarks {
			continue
		}
		if fn := handlers[d.Name]; fn != nil {
			s.tools = append(s.tools, d)
			s.handlers[d.Name] = fn
		}
	}
}

func (s *Server) toolAPI(raw json.RawMessage) ToolCallResult {
	var args struct {
		Topic   string `json:"topic"`
		Module  string `json:"module"`
		Symbol  string `json:"symbol"`
		Search  string `json:"search"`
		Source  bool   `json:"source"`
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
	if args.Source {
		rawSrc, _, ok := cat.RawSource(target)
		if !ok {
			return errorToolResult(fmt.Sprintf("no embedded source for %q", target))
		}
		return textOK(string(rawSrc))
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
		Write     bool   `json:"write"`
		CheckOnly bool   `json:"check_only"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return errorToolResult("invalid arguments: " + err.Error())
		}
	}
	fmtBytes := func(name string, src []byte) ([]byte, error) {
		if strings.HasSuffix(strings.ToLower(name), ".kdm") {
			return kdm.FormatKDM(src)
		}
		return frontend.Format(src)
	}
	if in.Path != "" && in.Source == "" {
		target := s.resolvePath(in.Path)
		if info, serr := os.Stat(target); serr == nil && info.IsDir() {
			files, _, cerr := frontend.CollectFormatFiles([]string{target})
			if cerr != nil {
				return errorToolResult(cerr.Error())
			}
			var changedFiles []string
			for _, cur := range files {
				src, rerr := os.ReadFile(cur)
				if rerr != nil {
					return errorToolResult(rerr.Error())
				}
				out, ferr := fmtBytes(cur, src)
				if ferr != nil {
					return errorToolResult(fmt.Sprintf("%s: %v", cur, ferr))
				}
				if !bytes.Equal(src, out) {
					rel, _ := filepath.Rel(s.opts.WorkspaceDir, cur)
					if rel == "" {
						rel = cur
					}
					changedFiles = append(changedFiles, rel)
					if in.Write && !in.CheckOnly {
						mode := os.FileMode(0o644)
						if fi, err := os.Stat(cur); err == nil && fi.Mode().Perm() != 0 {
							mode = fi.Mode().Perm()
						}
						if err := os.WriteFile(cur, out, mode); err != nil {
							return errorToolResult(err.Error())
						}
					}
				}
			}
			return jsonTextResult(map[string]any{
				"ok":            !in.CheckOnly || len(changedFiles) == 0,
				"changed":       len(changedFiles) > 0,
				"written":       in.Write && !in.CheckOnly,
				"files_checked": len(files),
				"changed_files": changedFiles,
			}, false)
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
	nameForExt := filename
	if strings.HasSuffix(strings.ToLower(in.Filename), ".kdm") {
		nameForExt = in.Filename
	}
	formatted, err := fmtBytes(nameForExt, src)
	if err != nil {
		return errorToolResult(err.Error())
	}
	changed := string(formatted) != string(src)
	written := false
	if in.Path != "" && in.Source == "" && in.Write && !in.CheckOnly && changed {
		if err := os.WriteFile(filename, formatted, 0o644); err != nil {
			return errorToolResult(err.Error())
		}
		written = true
	}
	return jsonTextResult(map[string]any{
		"ok":        !in.CheckOnly || !changed,
		"changed":   changed,
		"written":   written,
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
