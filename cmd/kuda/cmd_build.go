package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/odvcencio/kuda/attest"
	"github.com/odvcencio/kuda/emit/abi"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/gopkg"
	emitjs "github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/emit/portable"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
	"github.com/odvcencio/kuda/verify"
)

func isKudaProject(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	if info.IsDir() {
		_, err := os.Stat(filepath.Join(path, pkg.DefaultManifestFile))
		return err == nil
	}
	return filepath.Base(path) == pkg.DefaultManifestFile
}

func defaultProjectTarget(path string) ir.Target {
	mPath := path
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		mPath = filepath.Join(path, pkg.DefaultManifestFile)
	}
	m, err := pkg.LoadManifest(mPath)
	if err == nil && len(m.Targets) > 0 {
		if t, ok := ir.ParseTarget(m.Targets[0]); ok {
			return t
		}
	}
	return ir.TargetC23
}

func isWorkspaceProject(path string) bool {
	mPath := path
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	if info.IsDir() {
		mPath = filepath.Join(path, pkg.DefaultManifestFile)
	} else if filepath.Base(path) != pkg.DefaultManifestFile {
		return false
	}
	m, err := pkg.LoadManifest(mPath)
	return err == nil && len(m.Workspace.Members) > 0
}

func compileProjectTarget(path string, target ir.Target, disableCache bool) (*ir.Module, *pkg.Project, error) {
	return compileProjectTargetLocked(path, target, disableCache, false)
}

func compileProjectTargetLocked(path string, target ir.Target, disableCache, locked bool) (*ir.Module, *pkg.Project, error) {
	var ptrSize uint32 = 8
	if target == ir.TargetWasm32 {
		ptrSize = 4
	}
	opts := pkg.Options{
		Target:              target,
		PtrSize:             ptrSize,
		DisableCache:        disableCache,
		EnforceCapabilities: true,
		Locked:              locked,
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if info.IsDir() {
		return pkg.CompilePackage(path, opts)
	}
	return pkg.CompileProject(path, opts)
}

func cmdBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	targetStr := fs.String("target", "c23", "compilation target: c23, gopkg, wasm32, js")
	outPath := fs.String("o", "", "output file or directory path")
	receiptPath := fs.String("receipt", "", "optional .kdreceipt.json output path")
	optLevel := fs.String("opt", "-O3", "ftlc optimization level for c23 target")
	march := fs.String("march", "", "target microarchitecture (e.g. native, haswell)")
	diffOpt := fs.Bool("diff-opt", false, "run ftlc --diff-opt (-O0 vs -O3) differential check for c23")
	noCache := fs.Bool("no-cache", false, "disable .kuda/cache/ incremental build cache")
	locked := fs.Bool("locked", false, "fail closed unless kuda.lock matches all sources, manifests, and stdlib (KD5010)")
	mirOpt := fs.Bool("mir-opt", false, "run pure deterministic Typed MIR optimizer (ir.OptimizeModule) before emission")
	optDCE := fs.Bool("opt-dce", false, "enable call-graph dead-function elimination with --mir-opt")
	proofOpt := fs.Bool("proof-opt", false, "run proof-guided bounds/div0/overflow elision (verify.OptimizeWithContractProofs) and stamp receipt")
	profileStr := fs.String("profile", "", "optional build profile: freestanding (zero-libc ELF + stack/no-panic/WCET analysis)")
	emitABIStr := fs.String("emit-abi", "", "emit sealed polyglot ABI headers (comma-separated: c,ts,py,lean)")
	pkgName := fs.String("pkg", "", "Go package name override for --target=gopkg")
	modPath := fs.String("module", "", "optional go.mod module path for --target=gopkg")
	emitParity := fs.Bool("emit-parity-test", false, "emit 1,000-trial parity & -race tests for --target=gopkg")
	pureGoOnly := fs.Bool("purego", false, "emit pure-Go only package for --target=gopkg")
	minifyJS := fs.Bool("minify", true, "minify ES2022 output for --target=js")
	wasmBridge := fs.Bool("wasm-bridge", true, "synthesize Plan 9 Fid /nav+/dom+/gpu WASM bridge for --target=js")
	navLoader := fs.Bool("nav-loader", false, "emit standalone < 1.5 KB managed navigation loader for --target=js")
	iifeJS := fs.Bool("iife", false, "wrap JS output in a classic-script IIFE")
	emitAttest := fs.Bool("attest", false, "emit SLSA v1.0 provenance (.slsa.json) and CycloneDX 1.5 SBOM (.cdx.json)")
	platformStr := fs.String("platform", "", "native cross-compile target(s): os/arch[,os/arch...] or all")
	ccStr := fs.String("cc", "", "native compiler backend: auto, ftlc, zig, clang, gcc, or portable")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return err
	}

	target, ok := ir.ParseTarget(*targetStr)
	if !ok {
		return fmt.Errorf("unknown --target=%q (expected c23, gopkg, wasm32, or js)", *targetStr)
	}
	useMultiPlatform := strings.TrimSpace(*platformStr) != "" || strings.TrimSpace(*ccStr) != ""
	if useMultiPlatform && target != ir.TargetC23 {
		return fmt.Errorf("--platform/--cc only apply to native c23 builds (got --target=%s)", target)
	}

	// Allow standalone `kuda build --target=js --nav-loader -o nav_loader.min.js` without an input file.
	if target == ir.TargetJS && *navLoader && len(pos) == 0 {
		return buildJSNavLoader(*outPath, *receiptPath, *minifyJS, *iifeJS)
	}

	if len(pos) < 1 {
		return fmt.Errorf("missing input <file.kd|dir|kuda.toml>")
	}
	inFile := pos[0]

	if strings.TrimSpace(*emitABIStr) != "" {
		return buildEmitABI(inFile, *outPath, *emitABIStr, *noCache, *locked)
	}
	if s := strings.ToLower(strings.TrimSpace(*profileStr)); s != "" {
		if s != "freestanding" {
			return fmt.Errorf("unknown --profile=%q (expected freestanding)", *profileStr)
		}
		return buildFreestandingProfile(inFile, *outPath, *optLevel, *noCache, *locked, *proofOpt, *optDCE)
	}

	t0 := time.Now()
	var lastProofOpt *verify.ProofOptResult
	applyMIROpt := func(mod *ir.Module) string {
		if *proofOpt {
			pr, perr := verify.OptimizeWithContractProofs(mod, ir.OptOptions{EnableDCE: *optDCE})
			if perr != nil {
				fmt.Fprintf(os.Stderr, "proof-opt failed: %v\n", perr)
				return " proof_opt=ERROR:" + perr.Error()
			}
			lastProofOpt = pr
			return fmt.Sprintf(" proof_opt=elided:%d,pruned:%d,folded:%d,stmts:%d,funcs:%d",
				len(pr.Hints), len(pr.PrunedGuards), pr.Stats.FoldedExprs, pr.Stats.EliminatedStmts, pr.Stats.EliminatedFuncs)
		}
		if !*mirOpt {
			return ""
		}
		st := ir.OptimizeModule(mod, ir.OptOptions{EnableDCE: *optDCE})
		return fmt.Sprintf(" mir_opt=passes:%d,folded:%d,pruned:%d,stmts:%d,funcs:%d,copies:%d",
			st.Passes, st.FoldedExprs, st.PrunedBranches, st.EliminatedStmts, st.EliminatedFuncs, st.PropagatedCopies)
	}
	stampProofReceipt := func(recPath string) error {
		if lastProofOpt == nil || recPath == "" {
			return nil
		}
		raw, rerr := os.ReadFile(recPath)
		if rerr != nil {
			return writeReceiptFile(recPath, lastProofOpt.Receipt)
		}
		rec, uerr := ir.UnmarshalReceipt(raw)
		if uerr != nil || rec == nil {
			return writeReceiptFile(recPath, lastProofOpt.Receipt)
		}
		if lastProofOpt.Receipt != nil {
			rec.GuardsElided = lastProofOpt.Receipt.GuardsElided
			rec.ProofElisions = lastProofOpt.Receipt.ProofElisions
		}
		return writeReceiptFile(recPath, rec)
	}

	if isWorkspaceProject(inFile) {
		var ptrSize uint32 = 8
		if target == ir.TargetWasm32 {
			ptrSize = 4
		}
		wsRes, err := pkg.CompileWorkspace(inFile, pkg.Options{
			Target:              target,
			PtrSize:             ptrSize,
			DisableCache:        *noCache,
			EnforceCapabilities: true,
			Locked:              *locked,
		})
		if err != nil {
			return err
		}
		var optSummary strings.Builder
		var hits []string
		for _, name := range wsRes.Order {
			mod := wsRes.Modules[name]
			if *mirOpt {
				optSummary.WriteString(" " + name + ":" + strings.TrimSpace(applyMIROpt(mod)))
			}
			if wsRes.CacheHits[name] {
				hits = append(hits, name)
			}
			if *outPath != "" {
				memberOut := filepath.Join(*outPath, name)
				memberProj := wsRes.Workspace.MemberByName[name]
				switch target {
				case ir.TargetC23:
					if useMultiPlatform {
						if err := buildMultiPlatformModule(mod, inFile, nil, memberProj, memberOut, name, *platformStr, *ccStr, *optLevel, *emitAttest, t0); err != nil {
							return err
						}
					} else if err := buildC23Module(mod, inFile, nil, memberProj, memberOut, "", name, *optLevel, *march, *diffOpt, wsRes.CacheHits[name], *emitAttest, t0); err != nil {
						return err
					}
				case ir.TargetGoPkg:
					if err := buildGoPkgModule(mod, inFile, nil, memberProj, memberOut, "", name, *pkgName, *modPath, *march, *emitParity, *pureGoOnly, *emitAttest, t0); err != nil {
						return err
					}
				case ir.TargetJS:
					if err := buildJSModule(mod, inFile, nil, memberProj, memberOut+".mjs", "", name, *minifyJS, *wasmBridge, *navLoader, *iifeJS, *emitAttest, t0); err != nil {
						return err
					}
				case ir.TargetWasm32:
					if err := buildWasm32Module(mod, inFile, nil, memberProj, memberOut+".wasm", "", name, *emitAttest, t0); err != nil {
						return err
					}
				}
			}
		}
		fmt.Printf("built workspace %s (members=%d order=%v target=%s cache_hits=%v%s compile=%.2f ms)\n",
			inFile, len(wsRes.Order), wsRes.Order, target, hits, optSummary.String(),
			float64(time.Since(t0).Microseconds())/1000.0)
		return nil
	}

	if isKudaProject(inFile) {
		mod, proj, err := compileProjectTargetLocked(inFile, target, *noCache, *locked)
		if err != nil {
			return err
		}
		if note := applyMIROpt(mod); note != "" {
			if strings.Contains(note, "proof_opt=ERROR:") {
				return fmt.Errorf("%s", strings.TrimSpace(note))
			}
			fmt.Println(strings.TrimSpace(note))
		}
		stem := proj.Manifest.Package.Name
		switch target {
		case ir.TargetC23:
			if useMultiPlatform {
				return buildMultiPlatformModule(mod, inFile, nil, proj, *outPath, stem, *platformStr, *ccStr, *optLevel, *emitAttest, t0)
			}
			err = buildC23Module(mod, inFile, nil, proj, *outPath, *receiptPath, stem, *optLevel, *march, *diffOpt, proj.CacheHit, *emitAttest, t0)
			if err == nil && lastProofOpt != nil {
				rp := *receiptPath
				if rp == "" {
					op := *outPath
					if op == "" {
						op = stem
					}
					rp = op + ".kdreceipt.json"
				}
				_ = stampProofReceipt(rp)
			}
			return err
		case ir.TargetGoPkg:
			return buildGoPkgModule(mod, inFile, nil, proj, *outPath, *receiptPath, stem, *pkgName, *modPath, *march, *emitParity, *pureGoOnly, *emitAttest, t0)
		case ir.TargetJS:
			return buildJSModule(mod, inFile, nil, proj, *outPath, *receiptPath, stem, *minifyJS, *wasmBridge, *navLoader, *iifeJS, *emitAttest, t0)
		case ir.TargetWasm32:
			return buildWasm32Module(mod, inFile, nil, proj, *outPath, *receiptPath, stem, *emitAttest, t0)
		default:
			return fmt.Errorf("unsupported target %s", target)
		}
	}

	src, err := os.ReadFile(inFile)
	if err != nil {
		return fmt.Errorf("read %s: %w", inFile, err)
	}

	switch target {
	case ir.TargetC23:
		if useMultiPlatform {
			mod, diags, err := frontend.CompileForTarget(inFile, src, ir.TargetC23)
			if err != nil {
				if len(diags) > 0 {
					return fmt.Errorf("compile %s:\n%s", inFile, frontend.RenderDiagnostics(src, diags))
				}
				return err
			}
			if note := applyMIROpt(mod); note != "" {
				if strings.Contains(note, "proof_opt=ERROR:") {
					return fmt.Errorf("%s", strings.TrimSpace(note))
				}
				fmt.Println(strings.TrimSpace(note))
			}
			return buildMultiPlatformModule(mod, inFile, src, nil, *outPath, defaultStem(inFile), *platformStr, *ccStr, *optLevel, *emitAttest, t0)
		}
		if *mirOpt || *proofOpt {
			mod, diags, err := frontend.CompileForTarget(inFile, src, ir.TargetC23)
			if err != nil {
				if len(diags) > 0 {
					return fmt.Errorf("compile %s:\n%s", inFile, frontend.RenderDiagnostics(src, diags))
				}
				return err
			}
			if note := applyMIROpt(mod); note != "" {
				if strings.Contains(note, "proof_opt=ERROR:") {
					return fmt.Errorf("%s", strings.TrimSpace(note))
				}
				fmt.Println(strings.TrimSpace(note))
			}
			err = buildC23Module(mod, inFile, src, nil, *outPath, *receiptPath, defaultStem(inFile), *optLevel, *march, *diffOpt, false, *emitAttest, t0)
			if err == nil && lastProofOpt != nil {
				rp := *receiptPath
				if rp == "" {
					op := *outPath
					if op == "" {
						op = defaultStem(inFile)
					}
					rp = op + ".kdreceipt.json"
				}
				_ = stampProofReceipt(rp)
			}
			return err
		}
		return buildC23(inFile, src, *outPath, *receiptPath, *optLevel, *march, *diffOpt, *emitAttest, t0)
	case ir.TargetGoPkg:
		if *mirOpt {
			mod, diags, err := frontend.CompileForTarget(inFile, src, ir.TargetGoPkg)
			if err != nil {
				if len(diags) > 0 {
					return fmt.Errorf("compile %s:\n%s", inFile, frontend.RenderDiagnostics(src, diags))
				}
				return err
			}
			if note := applyMIROpt(mod); note != "" {
				fmt.Println(strings.TrimSpace(note))
			}
			return buildGoPkgModule(mod, inFile, src, nil, *outPath, *receiptPath, defaultStem(inFile), *pkgName, *modPath, *march, *emitParity, *pureGoOnly, *emitAttest, t0)
		}
		return buildGoPkg(inFile, src, *outPath, *receiptPath, *pkgName, *modPath, *march, *emitParity, *pureGoOnly, *emitAttest, t0)
	case ir.TargetJS:
		if *mirOpt {
			mod, diags, err := frontend.Compile(inFile, src)
			if err != nil {
				if len(diags) > 0 {
					return fmt.Errorf("compile %s:\n%s", inFile, frontend.RenderDiagnostics(src, diags))
				}
				return err
			}
			if note := applyMIROpt(mod); note != "" {
				fmt.Println(strings.TrimSpace(note))
			}
			return buildJSModule(mod, inFile, src, nil, *outPath, *receiptPath, defaultStem(inFile), *minifyJS, *wasmBridge, *navLoader, *iifeJS, *emitAttest, t0)
		}
		return buildJS(inFile, src, *outPath, *receiptPath, *minifyJS, *wasmBridge, *navLoader, *iifeJS, *emitAttest, t0)
	case ir.TargetWasm32:
		if *mirOpt {
			mod, diags, err := frontend.CompileForTarget(inFile, src, ir.TargetWasm32)
			if err != nil {
				if len(diags) > 0 {
					return fmt.Errorf("compile %s:\n%s", inFile, frontend.RenderDiagnostics(src, diags))
				}
				return err
			}
			if note := applyMIROpt(mod); note != "" {
				fmt.Println(strings.TrimSpace(note))
			}
			return buildWasm32Module(mod, inFile, src, nil, *outPath, *receiptPath, defaultStem(inFile), *emitAttest, t0)
		}
		return buildWasm32(inFile, src, *outPath, *receiptPath, *emitAttest, t0)
	default:
		return fmt.Errorf("unsupported target %s", target)
	}
}

func defaultStem(inFile string) string {
	base := filepath.Base(inFile)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func writeReceiptFile(path string, r *ir.Receipt) error {
	if r == nil || path == "" {
		return nil
	}
	raw, err := r.MarshalJSONIndent()
	if err != nil {
		return fmt.Errorf("marshal receipt: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("mkdir receipt dir: %w", err)
	}
	return os.WriteFile(path, raw, 0o644)
}

func buildC23(inFile string, src []byte, outPath, receiptPath, optLevel, march string, diffOpt, emitAttest bool, t0 time.Time) error {
	mod, diags, err := frontend.CompileForTarget(inFile, src, ir.TargetC23)
	if err != nil {
		if len(diags) > 0 {
			return fmt.Errorf("compile %s:\n%s", inFile, frontend.RenderDiagnostics(src, diags))
		}
		return err
	}
	return buildC23Module(mod, inFile, src, nil, outPath, receiptPath, defaultStem(inFile), optLevel, march, diffOpt, false, emitAttest, t0)
}

func buildC23Module(mod *ir.Module, inFile string, src []byte, proj *pkg.Project, outPath, receiptPath, stem, optLevel, march string, diffOpt, cacheHit, emitAttest bool, t0 time.Time) error {
	if outPath == "" {
		outPath = stem
	}
	if receiptPath == "" {
		receiptPath = outPath + ".kdreceipt.json"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	res, err := c23.Build(ctx, mod, c23.BuildOptions{
		OutputPath:        outPath,
		ReceiptPath:       receiptPath,
		OptLevel:          optLevel,
		March:             march,
		VerifyAssertFacts: true,
		SourceBytes:       src,
	})
	if err != nil {
		if res != nil && len(res.RenderedDiagnostics) > 0 {
			return fmt.Errorf("%w\n%s", err, strings.Join(res.RenderedDiagnostics, "\n"))
		}
		return err
	}

	diffMsg := ""
	if diffOpt {
		dres, derr := c23.DiffOpt(ctx, mod, c23.BuildOptions{
			OptLevel:    optLevel,
			March:       march,
			SourceBytes: src,
		})
		if derr != nil {
			return fmt.Errorf("diff-opt failed: %w", derr)
		}
		diffMsg = fmt.Sprintf(" diff_opt=%v", dres.Agreed)
	}

	cacheMsg := ""
	if cacheHit {
		cacheMsg = " cache=hit"
	}
	allocStatus := "allocates:null"
	if !res.AllZeroAlloc {
		allocStatus = "allocates:non-null"
	}
	attestMsg := ""
	if emitAttest {
		binBytes, rerr := os.ReadFile(res.BinaryPath)
		if rerr != nil {
			return fmt.Errorf("read built binary for attestation: %w", rerr)
		}
		slsaPath, sbomPath, aerr := emitAttestationFiles(res.BinaryPath, binBytes, "c23", mod, res.Receipt, res.AllZeroAlloc, inFile, src, proj)
		if aerr != nil {
			return aerr
		}
		attestMsg = fmt.Sprintf(" slsa=%s sbom=%s", slsaPath, sbomPath)
	}
	fmt.Printf("built %s (target=c23 size=%d B compile=%.2f ms %s receipt=%s%s%s%s)\n",
		res.BinaryPath, res.BinarySize, float64(time.Since(t0).Microseconds())/1000.0, allocStatus, res.ReceiptPath, diffMsg, cacheMsg, attestMsg)
	return nil
}

func buildGoPkg(inFile string, src []byte, outDir, receiptPath, pkgName, modPath, march string, emitParity, pureGoOnly, emitAttest bool, t0 time.Time) error {
	mod, diags, err := frontend.CompileForTarget(inFile, src, ir.TargetGoPkg)
	if err != nil {
		if len(diags) > 0 {
			return fmt.Errorf("compile %s:\n%s", inFile, frontend.RenderDiagnostics(src, diags))
		}
		return err
	}
	return buildGoPkgModule(mod, inFile, src, nil, outDir, receiptPath, defaultStem(inFile), pkgName, modPath, march, emitParity, pureGoOnly, emitAttest, t0)
}

func buildGoPkgModule(mod *ir.Module, inFile string, src []byte, proj *pkg.Project, outDir, receiptPath, stem, pkgName, modPath, march string, emitParity, pureGoOnly, emitAttest bool, t0 time.Time) error {
	if outDir == "" {
		outDir = stem + "_gopkg"
	}
	res, err := gopkg.Emit(mod, outDir, gopkg.Options{
		PackageName:         pkgName,
		ModulePath:          modPath,
		March:               march,
		EmitParityTest:      emitParity,
		PureGoOnly:          pureGoOnly,
		AllowPureGoFallback: true,
	})
	if err != nil {
		return err
	}
	if receiptPath != "" {
		if err := writeReceiptFile(receiptPath, res.Receipt); err != nil {
			return err
		}
	} else {
		receiptPath = filepath.Join(res.OutDir, res.PackageName+".kdreceipt.json")
	}

	var totalSize int64
	for _, f := range res.Files {
		if st, err := os.Stat(f); err == nil {
			totalSize += st.Size()
		}
	}
	attestMsg := ""
	if emitAttest {
		digestBytes, _, derr := digestGoPkgDir(res.OutDir)
		if derr != nil {
			return fmt.Errorf("digest gopkg dir for attestation: %w", derr)
		}
		slsaPath, sbomPath, aerr := emitAttestationFiles(filepath.Join(res.OutDir, res.PackageName), digestBytes, "gopkg", mod, res.Receipt, false, inFile, src, proj)
		if aerr != nil {
			return aerr
		}
		attestMsg = fmt.Sprintf(" slsa=%s sbom=%s", slsaPath, sbomPath)
	}
	fmt.Printf("built %s (target=gopkg pkg=%s files=%d asm_kernels=%d text=%d B total=%d B compile=%.2f ms receipt=%s%s)\n",
		res.OutDir, res.PackageName, len(res.Files), len(res.AsmKernels), res.TotalTextBytes, totalSize,
		float64(time.Since(t0).Microseconds())/1000.0, receiptPath, attestMsg)
	return nil
}

func buildJS(inFile string, src []byte, outPath, receiptPath string, minify, wasmBridge, navLoader, iife, emitAttest bool, t0 time.Time) error {
	// Parse & lower full module so js.EmitWithReceipt sees wasm32 `uses` rows for dead-capability bridge synthesis.
	mod, diags, err := frontend.Compile(inFile, src)
	if err != nil {
		if len(diags) > 0 {
			return fmt.Errorf("compile %s:\n%s", inFile, frontend.RenderDiagnostics(src, diags))
		}
		return err
	}
	return buildJSModule(mod, inFile, src, nil, outPath, receiptPath, defaultStem(inFile), minify, wasmBridge, navLoader, iife, emitAttest, t0)
}

func buildJSModule(mod *ir.Module, inFile string, src []byte, proj *pkg.Project, outPath, receiptPath, stem string, minify, wasmBridge, navLoader, iife, emitAttest bool, t0 time.Time) error {
	bundle, err := emitjs.EmitWithReceipt(mod, emitjs.Options{
		Minify:     minify,
		WasmBridge: wasmBridge,
		NavLoader:  navLoader,
		IIFE:       iife,
	})
	if err != nil {
		return err
	}
	if outPath == "" {
		outPath = stem + ".mjs"
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(outPath, bundle.JS, 0o644); err != nil {
		return err
	}
	if receiptPath == "" {
		receiptPath = outPath + ".kdreceipt.json"
	}
	if err := writeReceiptFile(receiptPath, bundle.Receipt); err != nil {
		return err
	}

	attestMsg := ""
	if emitAttest {
		slsaPath, sbomPath, aerr := emitAttestationFiles(outPath, bundle.JS, "js", mod, bundle.Receipt, true, inFile, src, proj)
		if aerr != nil {
			return aerr
		}
		attestMsg = fmt.Sprintf(" slsa=%s sbom=%s", slsaPath, sbomPath)
	}
	fmt.Printf("built %s (target=js raw=%d B gzip=%d B caps=%v compile=%.2f ms receipt=%s%s)\n",
		outPath, len(bundle.JS), len(bundle.Gzip), bundle.Capabilities,
		float64(time.Since(t0).Microseconds())/1000.0, receiptPath, attestMsg)
	return nil
}

func buildJSNavLoader(outPath, receiptPath string, minify, _ bool) error {
	t0 := time.Now()
	bundle, err := emitjs.EmitWithReceipt(emitjs.NavLoaderModule(), emitjs.Options{
		Minify:    minify,
		NavLoader: true,
		IIFE:      true,
	})
	if err != nil {
		return err
	}
	if outPath == "" {
		outPath = "nav_loader.min.js"
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(outPath, bundle.JS, 0o644); err != nil {
		return err
	}
	if receiptPath == "" {
		receiptPath = outPath + ".kdreceipt.json"
	}
	if err := writeReceiptFile(receiptPath, bundle.Receipt); err != nil {
		return err
	}
	fmt.Printf("built %s (target=js-nav-loader raw=%d B gzip=%d B compile=%.2f ms receipt=%s)\n",
		outPath, len(bundle.JS), len(bundle.Gzip),
		float64(time.Since(t0).Microseconds())/1000.0, receiptPath)
	return nil
}

func buildWasm32(inFile string, src []byte, outPath, receiptPath string, emitAttest bool, t0 time.Time) error {
	mod, diags, err := frontend.CompileForTarget(inFile, src, ir.TargetWasm32)
	if err != nil {
		if len(diags) > 0 {
			return fmt.Errorf("compile %s:\n%s", inFile, frontend.RenderDiagnostics(src, diags))
		}
		return err
	}
	return buildWasm32Module(mod, inFile, src, nil, outPath, receiptPath, defaultStem(inFile), emitAttest, t0)
}

func buildWasm32Module(mod *ir.Module, inFile string, src []byte, proj *pkg.Project, outPath, receiptPath, stem string, emitAttest bool, t0 time.Time) error {
	art, err := wasm32.EmitArtifact(mod)
	if err != nil {
		return err
	}
	if outPath == "" {
		outPath = stem + ".wasm"
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(outPath, art.Bytes, 0o644); err != nil {
		return err
	}
	if receiptPath == "" {
		receiptPath = outPath + ".kdreceipt.json"
	}
	if err := writeReceiptFile(receiptPath, art.Receipt); err != nil {
		return err
	}
	attestMsg := ""
	if emitAttest {
		slsaPath, sbomPath, aerr := emitAttestationFiles(outPath, art.Bytes, "wasm32", mod, art.Receipt, true, inFile, src, proj)
		if aerr != nil {
			return aerr
		}
		attestMsg = fmt.Sprintf(" slsa=%s sbom=%s", slsaPath, sbomPath)
	}
	gz, _ := emitjs.GzipBest(art.Bytes)
	fmt.Printf("built %s (target=wasm32 raw=%d B gzip=%d B compile=%.2f ms receipt=%s%s)\n",
		outPath, len(art.Bytes), len(gz),
		float64(time.Since(t0).Microseconds())/1000.0, receiptPath, attestMsg)
	return nil
}

func expandPlatforms(platformStr string) ([]string, error) {
	raw := strings.TrimSpace(platformStr)
	if raw == "" {
		return []string{c23.HostPlatform().String()}, nil
	}
	if strings.EqualFold(raw, "all") {
		mat := c23.DefaultReleaseMatrix()
		out := make([]string, len(mat))
		for i, p := range mat {
			out[i] = p.String()
		}
		return out, nil
	}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		p := strings.TrimSpace(part)
		if p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("empty --platform specification")
	}
	return out, nil
}

func formatPlatformOutputPath(outPath, stem, osName, archName, suffix string, multi bool) string {
	if !multi {
		if outPath != "" {
			return outPath
		}
		return stem + suffix
	}
	base := outPath
	if base == "" {
		return fmt.Sprintf("%s-%s-%s%s", stem, osName, archName, suffix)
	}
	if strings.HasSuffix(base, string(os.PathSeparator)) || strings.HasSuffix(base, "/") {
		return filepath.Join(base, fmt.Sprintf("%s-%s-%s%s", stem, osName, archName, suffix))
	}
	if st, err := os.Stat(base); err == nil && st.IsDir() {
		return filepath.Join(base, fmt.Sprintf("%s-%s-%s%s", stem, osName, archName, suffix))
	}
	return fmt.Sprintf("%s-%s-%s%s", base, osName, archName, suffix)
}

func toolchainLabel(kind c23.CompilerKind) string {
	if kind == c23.CompilerZig {
		return "zig-cc"
	}
	return string(kind)
}

func buildMultiPlatformModule(mod *ir.Module, inFile string, src []byte, proj *pkg.Project, outPath, stem, platformStr, ccStr, optLevel string, emitAttest bool, t0 time.Time) error {
	cc := strings.ToLower(strings.TrimSpace(ccStr))
	if cc == "" {
		cc = "auto"
	}
	switch cc {
	case "auto", "ftlc", "zig", "clang", "gcc", "portable":
	default:
		return fmt.Errorf("unknown --cc=%q (expected auto, ftlc, zig, clang, gcc, or portable)", ccStr)
	}

	platList, err := expandPlatforms(platformStr)
	if err != nil {
		return err
	}
	multi := len(platList) > 1

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	type sumEntry struct {
		name string
		sha  string
	}
	var sums []sumEntry
	var sumsDir string

	for _, pStr := range platList {
		var (
			binPath     string
			canonPlat   string
			tcName      string
			targetLabel = "c23"
			runtimeDesc string
			sizeBytes   int64
			shaHex      string
			zeroAlloc   bool
			builtOS     string
			receipt     *ir.Receipt
			buildDur    time.Duration
		)

		usePortable := cc == "portable"
		var c23Plat c23.Platform
		var c23Err error
		if !usePortable {
			c23Plat, c23Err = c23.ParsePlatform(pStr)
			if c23Err != nil {
				if cc != "auto" {
					return c23Err
				}
				usePortable = true
			}
		}

		if !usePortable {
			binPath = formatPlatformOutputPath(outPath, stem, c23Plat.OS, c23Plat.Arch, c23Plat.ExeSuffix(), multi)
			res, berr := c23.BuildNative(ctx, mod, c23.NativeBuildOptions{
				Platform:   c23Plat,
				Compiler:   c23.CompilerKind(cc),
				OptLevel:   optLevel,
				OutputPath: binPath,
				EmitFacts:  true,
				Static:     true,
			})
			if berr != nil {
				if cc != "auto" {
					return berr
				}
				usePortable = true
			} else {
				canonPlat = res.Platform.String()
				tcName = toolchainLabel(res.Compiler)
				sizeBytes = res.SizeBytes
				shaHex = res.SHA256
				zeroAlloc = res.ZeroAlloc
				builtOS = res.Platform.OS
				buildDur = res.Duration
				receipt = ir.BuildReceipt(mod, "c23")
				if len(res.FactsJSON) > 0 {
					if facts, _, _, perr := c23.ParseFTLCFactsDetailed(res.FactsJSON); perr == nil {
						receipt.MergeFtlcFacts(facts)
					}
				}
			}
		}

		if usePortable {
			pt, perr := portable.ParseTarget(pStr)
			if perr != nil {
				return perr
			}
			binPath = formatPlatformOutputPath(outPath, stem, pt.OS, pt.Arch, pt.ExeSuffix(), multi)
			res, perr := portable.BuildExecutable(ctx, mod, portable.BuildOptions{
				Target:       pt,
				OutputPath:   binPath,
				Strip:        true,
				Reproducible: true,
			})
			if perr != nil {
				return perr
			}
			canonPlat = res.Target.String()
			tcName = "portable-go"
			targetLabel = "c23"
			runtimeDesc = "portable-go (CGO_ENABLED=0)"
			sizeBytes = res.SizeBytes
			shaHex = res.SHA256
			builtOS = res.Target.OS
			buildDur = res.Duration
		}

		binBytes, rerr := os.ReadFile(binPath)
		if rerr != nil {
			return fmt.Errorf("read built binary %s: %w", binPath, rerr)
		}
		if shaHex == "" {
			sum := sha256.Sum256(binBytes)
			shaHex = hex.EncodeToString(sum[:])
		}

		auditKind := "plan9"
		if builtOS == "plan9" {
			if fmtName := portable.DetectBinaryFormat(binBytes); fmtName != "plan9" {
				return fmt.Errorf("audit %s (%s): expected plan9 binary format, got %s", binPath, canonPlat, fmtName)
			}
		} else if tcName == "portable-go" && builtOS == "wasip1" {
			audit, aerr := attest.AuditWASM(binBytes, nil)
			if aerr != nil {
				return fmt.Errorf("audit %s (%s): %w", binPath, canonPlat, aerr)
			}
			for _, f := range audit.Findings {
				if f.Check == "wasm-import-allowlist" && strings.HasPrefix(f.Location, "import:wasi_snapshot_preview1.") {
					continue
				}
				if f.Check == "wasm-memory-bounded" && strings.Contains(f.Message, "no explicit maximum bound") {
					continue
				}
				return fmt.Errorf("audit %s (%s) failed: [%s] %s: %s", binPath, canonPlat, f.Check, f.Location, f.Message)
			}
			auditKind = audit.Kind
		} else {
			audit, aerr := attest.AuditBinaryAuto(binBytes)
			if aerr != nil {
				return fmt.Errorf("audit %s (%s): %w", binPath, canonPlat, aerr)
			}
			if !audit.OK {
				return fmt.Errorf("audit %s (%s) failed with %d finding(s)", binPath, canonPlat, len(audit.Findings))
			}
			auditKind = audit.Kind
		}

		attestMsg := ""
		if emitAttest {
			slsaPath, sbomPath, aerr := emitAttestationFilesWithMeta(binPath, binBytes, targetLabel, mod, receipt, zeroAlloc, inFile, src, proj, attestMeta{
				Platform:      canonPlat,
				Toolchain:     tcName,
				TargetRuntime: runtimeDesc,
			})
			if aerr != nil {
				return aerr
			}
			attestMsg = fmt.Sprintf(" slsa=%s sbom=%s", slsaPath, sbomPath)
		}

		sums = append(sums, sumEntry{name: filepath.Base(binPath), sha: shaHex})
		if sumsDir == "" {
			sumsDir = filepath.Dir(binPath)
		}
		fmt.Printf("built %s (platform=%s cc=%s audit=%s size=%d B sha256=%s zero_alloc=%v compile=%.2f ms%s)\n",
			binPath, canonPlat, tcName, auditKind, sizeBytes, shaHex[:min(12, len(shaHex))], zeroAlloc,
			float64(buildDur.Microseconds())/1000.0, attestMsg)
	}

	if multi && sumsDir != "" {
		sort.Slice(sums, func(i, j int) bool { return sums[i].name < sums[j].name })
		var sb strings.Builder
		for _, s := range sums {
			fmt.Fprintf(&sb, "%s  %s\n", s.sha, s.name)
		}
		sumsPath := filepath.Join(sumsDir, "SHA256SUMS")
		if err := os.WriteFile(sumsPath, []byte(sb.String()), 0o644); err != nil {
			return fmt.Errorf("write SHA256SUMS: %w", err)
		}
		fmt.Printf("wrote %s (%d artifacts, total=%.2f ms)\n", sumsPath, len(sums), float64(time.Since(t0).Microseconds())/1000.0)
	}
	return nil
}

func loadCompileSingleOrProject(inFile string, target ir.Target, noCache, locked bool) (*ir.Module, string, error) {
	if isKudaProject(inFile) {
		mod, proj, err := compileProjectTargetLocked(inFile, target, noCache, locked)
		if err != nil {
			return nil, "", err
		}
		return mod, proj.Manifest.Package.Name, nil
	}
	src, err := os.ReadFile(inFile)
	if err != nil {
		return nil, "", fmt.Errorf("read %s: %w", inFile, err)
	}
	mod, diags, err := frontend.CompileForTarget(inFile, src, target)
	if err != nil {
		if len(diags) > 0 {
			return nil, "", fmt.Errorf("compile %s:\n%s", inFile, frontend.RenderDiagnostics(src, diags))
		}
		return nil, "", err
	}
	return mod, defaultStem(inFile), nil
}

func buildEmitABI(inFile, outPath, emitABIStr string, noCache, locked bool) error {
	mod, stem, err := loadCompileSingleOrProject(inFile, ir.TargetC23, noCache, locked)
	if err != nil {
		return err
	}
	var targets []abi.Target
	for _, raw := range strings.Split(emitABIStr, ",") {
		t := strings.ToLower(strings.TrimSpace(raw))
		if t == "" {
			continue
		}
		switch t {
		case "c", "h":
			targets = append(targets, abi.TargetC)
		case "ts", "dts":
			targets = append(targets, abi.TargetTS)
		case "py", "pyi":
			targets = append(targets, abi.TargetPy)
		case "lean":
			targets = append(targets, abi.TargetLean)
		default:
			return fmt.Errorf("unknown --emit-abi target %q (expected c, ts, py, lean)", t)
		}
	}
	bundle, err := abi.Emit(mod, targets)
	if err != nil {
		return err
	}
	outDir := outPath
	if outDir == "" {
		outDir = stem + "_abi"
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	var names []string
	for name, data := range bundle.Files {
		if err := os.WriteFile(filepath.Join(outDir, name), data, 0o644); err != nil {
			return err
		}
		names = append(names, name)
	}
	sort.Strings(names)
	fmt.Printf("emitted abi -> %s (files=%v wire_layouts=%d exported_funcs=%d)\n",
		outDir, names, bundle.WireLayouts, bundle.ExportedFuncs)
	return nil
}

func buildFreestandingProfile(inFile, outPath, optLevel string, noCache, locked, proofOpt, optDCE bool) error {
	t0 := time.Now()
	mod, stem, err := loadCompileSingleOrProject(inFile, ir.TargetC23, noCache, locked)
	if err != nil {
		return err
	}
	if proofOpt {
		if _, perr := verify.OptimizeWithContractProofs(mod, ir.OptOptions{EnableDCE: optDCE}); perr != nil {
			return fmt.Errorf("proof-opt: %w", perr)
		}
	}
	frep, err := verify.AnalyzeFreestanding(mod)
	if err != nil {
		return err
	}
	if !frep.Passed {
		return fmt.Errorf("freestanding check failed:\n%s", frep.Format())
	}
	dest := outPath
	if dest == "" {
		dest = stem
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	res, err := c23.BuildFreestandingELF(ctx, mod, c23.FreestandingBuildOptions{
		OutputPath: dest,
		OptLevel:   optLevel,
		EmitFacts:  true,
	})
	if err != nil {
		return err
	}
	binBytes, err := os.ReadFile(res.OutputPath)
	if err != nil {
		return err
	}
	audit, err := attest.AuditELF(binBytes)
	if err != nil || !audit.OK {
		return fmt.Errorf("freestanding ELF audit failed: err=%v audit=%+v", err, audit)
	}
	dtNeeded := audit.Summary["dt_needed_count"]
	fmt.Printf("built freestanding %s (size=%d B dt_needed=%v zero_alloc=%v stack_peak=%d B no_panic=%v compile=%.2f ms)\n",
		res.OutputPath, res.SizeBytes, dtNeeded, res.ZeroAlloc, frep.StackPeakBytes, frep.NoPanicProven,
		float64(time.Since(t0).Microseconds())/1000.0)
	return nil
}
