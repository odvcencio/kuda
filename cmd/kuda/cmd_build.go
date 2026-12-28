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
	"github.com/odvcencio/kuda/emit/ptx"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/kdm"
	"github.com/odvcencio/kuda/pkg"
	"github.com/odvcencio/kuda/verify"
)

func dirHasKDFiles(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, de := range entries {
		if !de.IsDir() && strings.HasSuffix(de.Name(), ".kd") {
			return true
		}
	}
	return false
}

// Resolve siblings and local imports consistently for build, check and run.
// Keep missing paths intact for diagnostics and preserve standalone scripts.
func enclosingPackage(path string) string {
	if filepath.Ext(path) == ".kd" {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			if _, _, ok := pkg.FindModuleRoot(path); ok {
				return filepath.Dir(path)
			}
		}
	}
	return path
}

func isKudaProject(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	if !info.IsDir() {
		return filepath.Base(path) == pkg.DefaultManifestFile
	}
	if _, err := os.Stat(filepath.Join(path, pkg.DefaultManifestFile)); err == nil {
		return true
	}
	if _, _, found := pkg.FindModuleRoot(path); found && dirHasKDFiles(path) {
		return true
	}
	return false
}

func defaultProjectTarget(path string) ir.Target {
	mPath := path
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		if _, foundPath, ok := pkg.FindModuleRoot(path); ok {
			mPath = foundPath
		} else {
			mPath = filepath.Join(path, pkg.DefaultManifestFile)
		}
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

type emitPrepOptions struct {
	MIROpt      bool
	OptDCE      bool
	ProofOpt    bool
	Instrument  string
	Explain     bool
	Debug       bool
	LogLevel    ir.LogLevel
	LogLevelSet bool
}

type emitPrepResult struct {
	ProofOpt  *verify.ProofOptResult
	ConstTime *verify.ConstTimeReport
	Fusion    *verify.FusionReport
	Summary   string
}

func formatConstTimeError(rep *verify.ConstTimeReport) error {
	var b strings.Builder
	fmt.Fprintf(&b, "constant-time verification failed (%d violation(s)):", len(rep.Violations))
	for _, v := range rep.Violations {
		fmt.Fprintf(&b, "\n  %s [%s] %s: %s", v.Code, v.Kind, v.Func, v.Detail)
	}
	return fmt.Errorf("%s", b.String())
}

// prepareModuleForEmit applies the unified build/run optimization and safety pipeline:
// pre-opt constant-time check (when any function is secret/constant-time annotated),
// proof-guided optimization (--proof-opt) or default-on safe MIR optimization (ir.OptimizeModule),
// and post-opt constant-time verification so optimization can never introduce KD4401 violations.
func prepareModuleForEmit(mod *ir.Module, opts emitPrepOptions) (emitPrepResult, error) {
	var res emitPrepResult
	if mod == nil {
		return res, fmt.Errorf("prepareModuleForEmit: nil module")
	}
	var parts []string
	ir.ElideDebugPrints(mod, opts.Debug)
	if opts.LogLevelSet {
		if n := ir.ElideLogCalls(mod, opts.LogLevel); n > 0 {
			parts = append(parts, fmt.Sprintf("log_elided=%d", n))
		}
	}
	rt, err := verify.VerifyRealtime(mod)
	if err != nil {
		return res, err
	}
	if !rt.Passed {
		return res, fmt.Errorf("%s", rt.Format())
	}
	preCT, err := verify.VerifyConstantTime(mod)
	if err != nil {
		return res, err
	}
	if !preCT.Passed {
		return res, formatConstTimeError(preCT)
	}
	res.ConstTime = preCT

	// Verify loop-fusion proofs before optimizer passes so pre-opt tampering is rejected.
	preFus := verify.VerifyFusion(mod)
	res.Fusion = preFus
	if !preFus.Passed {
		return res, fmt.Errorf("%s", preFus.Format())
	}
	if opts.ProofOpt {
		pr, perr := verify.OptimizeWithContractProofs(mod, ir.OptOptions{EnableDCE: opts.OptDCE})
		if perr != nil {
			return res, fmt.Errorf("proof-opt failed: %w", perr)
		}
		res.ProofOpt = pr
		parts = append(parts, fmt.Sprintf("proof_opt=elided:%d,pruned:%d,folded:%d,stmts:%d,funcs:%d",
			len(pr.Hints), len(pr.PrunedGuards), pr.Stats.FoldedExprs, pr.Stats.EliminatedStmts, pr.Stats.EliminatedFuncs))
	} else if opts.MIROpt {
		st := ir.OptimizeModule(mod, ir.OptOptions{EnableDCE: opts.OptDCE})
		parts = append(parts, fmt.Sprintf("mir_opt=passes:%d,folded:%d,pruned:%d,stmts:%d,funcs:%d,copies:%d",
			st.Passes, st.FoldedExprs, st.PrunedBranches, st.EliminatedStmts, st.EliminatedFuncs, st.PropagatedCopies))
	}

	if opts.ProofOpt || opts.MIROpt {
		postCT, perr := verify.VerifyConstantTime(mod)
		if perr != nil {
			return res, perr
		}
		if !postCT.Passed {
			return res, formatConstTimeError(postCT)
		}
		res.ConstTime = postCT
		postFus := verify.VerifyFusionPostOpt(mod)
		res.Fusion = postFus
		if !postFus.Passed {
			return res, fmt.Errorf("%s", postFus.Format())
		}
	}
	if res.Fusion != nil && res.Fusion.Checked > 0 {
		parts = append(parts, fmt.Sprintf("fusion=checked:%d,ok", res.Fusion.Checked))
	}
	if opts.Instrument != "" && opts.Instrument != "none" {
		if _, ierr := verify.InstrumentCounts(mod, opts.Instrument); ierr != nil {
			return res, ierr
		}
		parts = append(parts, "instrument="+opts.Instrument)
	}
	if res.ConstTime != nil && res.ConstTime.CheckedFuncs > 0 {
		parts = append(parts, fmt.Sprintf("ct=checked:%d,ok", res.ConstTime.CheckedFuncs))
	}
	res.Summary = strings.Join(parts, " ")
	return res, nil
}

func debugFlag(fs *flag.FlagSet) *bool {
	debug := fs.Bool("debug", false, "emit C23 DWARF debug information (defaults to -O0)")
	fs.BoolVar(debug, "g", false, "alias for --debug")
	return debug
}

func logLevelFlag(fs *flag.FlagSet) *string {
	return fs.String("log-level", "", "compile-time log.* level: off, error, warn, info, or debug (default info in release, debug with --debug)")
}

func defaultOptLevel(opt string, debug bool) string {
	if opt != "" {
		return opt
	}
	if debug {
		return "-O0"
	}
	return "-O3"
}

func c23EmitOptions(proj *pkg.Project, debug, useFibers bool) c23.Options {
	opts := c23.DefaultOptions()
	opts.UseFibers = useFibers
	opts.Debug = debug
	if debug {
		if proj != nil {
			opts.SourceRoot = proj.RootDir
		} else {
			opts.SourceRoot = "."
		}
	}
	return opts
}

func packageInput(inFile string) string {
	// A source path selects its enclosing package, including sibling files,
	// local imports, lock checks and manifest capabilities. Standalone files
	// outside modules exclude sibling files.
	if filepath.Ext(inFile) == ".kd" {
		if info, err := os.Stat(inFile); err == nil && !info.IsDir() {
			if _, _, found := pkg.FindModuleRoot(inFile); found {
				inFile = filepath.Dir(inFile)
			}
		}
	}
	return inFile
}

func cmdBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	targetStr := fs.String("target", "bin", "compilation target: bin, native, gopkg, wasm32, js, ptx")
	outPath := fs.String("o", "", "output file or directory path")
	receiptPath := fs.String("receipt", "", "optional .kdreceipt.json output path")
	debug := debugFlag(fs)
	logLevelStr := logLevelFlag(fs)
	optLevel := fs.String("opt", "", "C23 optimization level (default -O3, -O0 with --debug)")
	ptxSplitRows := fs.Bool("ptx-split-rows", false, "also emit split PTX row argmax and fast column-major sums")
	ptxIndexedRows := fs.Bool("ptx-indexed-rows", false, "select matrix banks from device indices for @fastmath PTX row sums")
	ptxBatchRows := fs.Int("ptx-batch-rows", 0, "share a row of weights across N vectors per warp (2..8)")
	ptxBlockRows := fs.Bool("ptx-block-rows", false, "also emit a 256-thread block per @fastmath PTX row sum")
	ptxRows := fs.Bool("ptx-rows", false, "also emit row-batched PTX entries for block reductions with a map")
	ptxGroups := fs.Int("ptx-groups", 0, "also emit grouped PTX kernels for up to N jobs (1..32)")
	march := fs.String("march", "", "target microarchitecture (e.g. native, haswell, sm_80)")
	diffOpt := fs.Bool("diff-opt", false, "run ftlc --diff-opt (-O0 vs -O3) differential check for bin")
	noCache := fs.Bool("no-cache", false, "disable .kuda/cache/ incremental build cache")
	locked := fs.Bool("locked", false, "fail closed unless kuda.lock matches all sources, manifests, and stdlib (KD5010)")
	mirOpt := fs.Bool("mir-opt", true, "run pure deterministic Typed MIR optimizer (ir.OptimizeModule) before emission (default: true)")
	noMIROpt := fs.Bool("no-mir-opt", false, "disable default Typed MIR optimizer (ir.OptimizeModule) before emission")
	optDCE := fs.Bool("opt-dce", false, "enable call-graph dead-function elimination with --mir-opt")
	proofOpt := fs.Bool("proof-opt", false, "run proof-guided bounds/div0/overflow elision (verify.OptimizeWithContractProofs) and stamp receipt")
	instrumentStr := fs.String("instrument", "", "optional profiling instrumentation mode: counts")
	explainBuild := fs.Bool("explain", false, "emit pipeline optimization and fusion proof explanation")
	profileStr := fs.String("profile", "", "optional build profile: freestanding (zero-libc ELF + stack/no-panic/WCET analysis)")
	emitABIStr := fs.String("emit-abi", "", "emit sealed polyglot ABI headers (comma-separated: c,ts,py,lean)")
	pkgName := fs.String("pkg", "", "Go package name override for --target=gopkg")
	modPath := fs.String("module", "", "optional go.mod module path for --target=gopkg")
	emitParity := fs.Bool("emit-parity-test", false, "emit 1,000-trial parity & -race tests for --target=gopkg")
	pureGoOnly := fs.Bool("purego", false, "emit pure-Go only package for --target=gopkg")
	minifyJS := fs.Bool("minify", true, "minify ES2022 output for --target=js")
	wasmBridge := fs.Bool("wasm-bridge", true, "synthesize Plan 9 Fid /nav+/dom+/gpu WASM bridge for --target=js")
	browserRuntime := fs.Bool("browser-runtime", false, "emit the standalone core ES module for GSXM, navigation and live streams (lazy-loads GPU v2)")
	gpuRuntime := fs.Bool("gpu-runtime", false, "emit the standalone KGPU v2 decoder and WebGPU player ES module")
	emitKD := fs.Bool("emit-kd", false, "lower a .kdm file to caller-buffer Kuda SSR functions")
	navLoader := fs.Bool("nav-loader", false, "emit standalone < 1.5 KB managed navigation loader for --target=js")
	iifeJS := fs.Bool("iife", false, "wrap JS output in a classic-script IIFE")
	emitAttest := fs.Bool("attest", false, "emit SLSA v1.0 provenance (.slsa.json) and CycloneDX 1.5 SBOM (.cdx.json)")
	platformStr := fs.String("platform", "", "native cross-compile target(s): os/arch[,os/arch...] or all")
	ccStr := fs.String("cc", "", "native compiler backend: auto, native, ftlc, zig, clang, gcc, or portable")
	runtimeStr := fs.String("runtime", "fibers", "concurrency runtime for bin target: pthread or fibers")
	simdStr := fs.String("simd", "auto", "SIMD codegen mode: auto, scalar, avx2, neon, simd128")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return err
	}

	*optLevel = defaultOptLevel(*optLevel, *debug)
	effLogLevel, err := ir.EffectiveLogLevel(*logLevelStr, *debug)
	if err != nil {
		return err
	}
	targetExplicit := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "target" {
			targetExplicit = true
		}
	})
	if !targetExplicit {
		switch strings.ToLower(filepath.Ext(*outPath)) {
		case ".wasm":
			*targetStr = "wasm32"
		case ".ptx":
			*targetStr = "ptx"
		case ".js":
			*targetStr = "js"
		default:
			if len(pos) >= 1 && isKudaProject(packageInput(pos[0])) {
				*targetStr = defaultProjectTarget(packageInput(pos[0])).String()
			} else {
				*targetStr = "bin"
			}
		}
	}
	target, ok := ir.ParseTarget(*targetStr)
	if !ok {
		return fmt.Errorf("unknown --target=%q (expected bin, native, gopkg, wasm32, js, or ptx)", *targetStr)
	}
	if err := ir.ValidateSIMDFeature(target, *simdStr); err != nil {
		return err
	}
	if *ptxRows && target != ir.TargetPTX {
		return fmt.Errorf("--ptx-rows requires --target=ptx")
	}
	if *ptxIndexedRows && target != ir.TargetPTX {
		return fmt.Errorf("--ptx-indexed-rows requires --target=ptx")
	}
	if *ptxBatchRows != 0 && target != ir.TargetPTX {
		return fmt.Errorf("--ptx-batch-rows requires --target=ptx")
	}
	if *ptxBlockRows && target != ir.TargetPTX {
		return fmt.Errorf("--ptx-block-rows requires --target=ptx")
	}
	if *ptxSplitRows && target != ir.TargetPTX {
		return fmt.Errorf("--ptx-split-rows requires --target=ptx")
	}
	ptxOpt := ptx.Options{Groups: *ptxGroups, Rows: *ptxRows, BlockRows: *ptxBlockRows, SplitRows: *ptxSplitRows, BatchRows: *ptxBatchRows, IndexedRows: *ptxIndexedRows}
	if *ptxGroups != 0 && target != ir.TargetPTX {
		return fmt.Errorf("--ptx-groups requires --target=ptx")
	}
	runtimeMode, err := parseC23RuntimeFlag(*runtimeStr)
	if err != nil {
		return err
	}
	useFibers := runtimeMode == "fibers"
	useMultiPlatform := strings.TrimSpace(*platformStr) != "" || strings.TrimSpace(*ccStr) != ""
	if *ccStr == "native" && target == ir.TargetC23 {
		target = ir.TargetNative
	}
	if useMultiPlatform && target != ir.TargetC23 && target != ir.TargetNative {
		return fmt.Errorf("--platform/--cc only apply to bin or native builds (got --target=%s)", target)
	}

	if *browserRuntime {
		if len(pos) != 0 || target != ir.TargetJS || *emitKD || *navLoader || *gpuRuntime {
			return fmt.Errorf("--browser-runtime requires --target=js and no source")
		}
		if *outPath == "" {
			*outPath = "boot.js"
		}
		data, err := emitjs.EmitBrowserCore(*minifyJS)
		if err != nil {
			return err
		}
		return writeWebSource(*outPath, data)
	}
	if *gpuRuntime {
		if len(pos) != 0 || target != ir.TargetJS || *emitKD || *navLoader {
			return fmt.Errorf("--gpu-runtime requires --target=js and no source")
		}
		if *outPath == "" {
			*outPath = "gpu.js"
		}
		data, err := emitjs.EmitGPUV2(*minifyJS)
		if err != nil {
			return err
		}
		return writeWebSource(*outPath, data)
	}
	if *emitKD {
		if len(pos) != 1 || filepath.Ext(pos[0]) != ".kdm" || filepath.Ext(*outPath) != ".kd" {
			return fmt.Errorf("--emit-kd requires one .kdm source and -o <file.kd>")
		}
		data, err := os.ReadFile(pos[0])
		if err != nil {
			return err
		}
		source, err := kdm.EmitKD(pos[0], data)
		if err != nil {
			return err
		}
		return writeWebSource(*outPath, source)
	}

	// Allow standalone `kuda build --target=js --nav-loader -o nav_loader.min.js` without an input file.
	if target == ir.TargetJS && *navLoader && len(pos) == 0 {
		return buildJSNavLoader(*outPath, *receiptPath, *minifyJS, *iifeJS)
	}

	if len(pos) < 1 {
		return fmt.Errorf("missing input <file.kd|dir|kuda.toml>")
	}
	inFile := packageInput(pos[0])
	if target == ir.TargetNative {
		if len(pos) != 1 {
			return fmt.Errorf("native build expects one input")
		}
		if err := nativeFlags(fs); err != nil {
			return err
		}
		if *ccStr != "" && *ccStr != "native" {
			return fmt.Errorf("--target=native cannot use --cc=%s", *ccStr)
		}
		opts := nativeOptions{platform: *platformStr, output: *outPath, receipt: *receiptPath, attest: *emitAttest, noCache: *noCache, locked: *locked,
			prep: emitPrepOptions{MIROpt: *mirOpt && !*noMIROpt, OptDCE: *optDCE, ProofOpt: *proofOpt, Debug: *debug, LogLevel: effLogLevel, LogLevelSet: true}}
		return buildNative(inFile, opts)
	}
	if target == ir.TargetPTX {
		if *emitAttest || *profileStr != "" || *emitABIStr != "" {
			return fmt.Errorf("--target=ptx does not support --attest, --profile or --emit-abi")
		}
		if *march == "" {
			*march = "sm_80"
		}
		if _, err := ptx.Header(*march); err != nil {
			return err
		}
	}
	if strings.TrimSpace(*emitABIStr) != "" {
		return buildEmitABI(inFile, *outPath, *emitABIStr, *noCache, *locked)
	}
	prepOpts := emitPrepOptions{
		MIROpt:      *mirOpt && !*noMIROpt,
		OptDCE:      *optDCE,
		ProofOpt:    *proofOpt,
		Instrument:  *instrumentStr,
		Explain:     *explainBuild,
		Debug:       *debug,
		LogLevel:    effLogLevel,
		LogLevelSet: true,
	}
	if s := strings.ToLower(strings.TrimSpace(*profileStr)); s != "" {
		if s != "freestanding" {
			return fmt.Errorf("unknown --profile=%q (expected freestanding)", *profileStr)
		}
		return buildFreestandingProfile(inFile, *outPath, *optLevel, *noCache, *locked, prepOpts)
	}

	t0 := time.Now()
	var lastProofOpt *verify.ProofOptResult
	var lastMod *ir.Module
	applyPrep := func(mod *ir.Module) (string, error) {
		pr, perr := prepareModuleForEmit(mod, prepOpts)
		if perr != nil {
			return "", perr
		}
		lastMod = mod
		if pr.ProofOpt != nil {
			lastProofOpt = pr.ProofOpt
		}
		if prepOpts.Explain && mod.SourceFile != "" {
			if src, serr := os.ReadFile(mod.SourceFile); serr == nil {
				if out, eerr := frontend.Explain(mod.SourceFile, src, 0); eerr == nil {
					fmt.Fprint(os.Stderr, out)
				}
			}
		}
		return pr.Summary, nil
	}
	stampProofReceipt := func(recPath string) error {
		if recPath == "" {
			return nil
		}
		if lastProofOpt == nil && (lastMod == nil || len(lastMod.FusionProofs) == 0) {
			return nil
		}
		raw, rerr := os.ReadFile(recPath)
		var rec *ir.Receipt
		if rerr == nil {
			rec, _ = ir.UnmarshalReceipt(raw)
		}
		if rec == nil && lastProofOpt != nil && lastProofOpt.Receipt != nil {
			rec = lastProofOpt.Receipt
		}
		if rec == nil && lastMod != nil {
			rec = ir.BuildReceipt(lastMod, target.String())
		}
		if rec == nil {
			return nil
		}
		rec.Version = ir.ReceiptVersion
		if lastProofOpt != nil && lastProofOpt.Receipt != nil {
			rec.GuardsElided = lastProofOpt.Receipt.GuardsElided
			rec.ProofElisions = lastProofOpt.Receipt.ProofElisions
		}
		if lastMod != nil && len(lastMod.FusionProofs) > 0 {
			rec.FusionProofs = append([]ir.FusionProof(nil), lastMod.FusionProofs...)
		}
		return writeReceiptFile(recPath, rec)
	}

	if isWorkspaceProject(inFile) {
		if target == ir.TargetPTX && *outPath == "" {
			return fmt.Errorf("PTX workspace builds need -o <output directory>")
		}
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
			note, perr := applyPrep(mod)
			if perr != nil {
				return fmt.Errorf("workspace member %s: %w", name, perr)
			}
			if note != "" {
				optSummary.WriteString(" " + name + ":" + note)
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
						if err := buildMultiPlatformModule(mod, inFile, nil, memberProj, memberOut, name, *platformStr, *ccStr, *optLevel, *emitAttest, useFibers, *debug, t0); err != nil {
							return err
						}
					} else if err := buildC23Module(mod, inFile, nil, memberProj, memberOut, "", name, *optLevel, *march, *diffOpt, wsRes.CacheHits[name], *emitAttest, useFibers, *debug, t0); err != nil {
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
				case ir.TargetPTX:
					if err := buildPTXModule(mod, memberOut+".ptx", "", name, *march, ptxOpt, lastProofOpt); err != nil {
						return fmt.Errorf("workspace member %s: %w", name, err)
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
		note, perr := applyPrep(mod)
		if perr != nil {
			return perr
		}
		if note != "" {
			fmt.Println(note)
		}
		stem := proj.Manifest.Package.Name
		if proj.EntryPackage != "" && proj.EntryPackage != proj.Manifest.Package.Name && proj.EntryDir != "" {
			stem = filepath.Base(proj.EntryDir)
		}
		switch target {
		case ir.TargetC23:
			if useMultiPlatform {
				return buildMultiPlatformModule(mod, inFile, nil, proj, *outPath, stem, *platformStr, *ccStr, *optLevel, *emitAttest, useFibers, *debug, t0)
			}
			err = buildC23Module(mod, inFile, nil, proj, *outPath, *receiptPath, stem, *optLevel, *march, *diffOpt, proj.CacheHit, *emitAttest, useFibers, *debug, t0)
			if err == nil && lastProofOpt != nil {
				rp := *receiptPath
				if rp == "" {
					op := *outPath
					if op == "" {
						op = stem
					}
					rp = op + ".kdreceipt.json"
				}
				return stampProofReceipt(rp)
			}
			return err
		case ir.TargetGoPkg:
			return buildGoPkgModule(mod, inFile, nil, proj, *outPath, *receiptPath, stem, *pkgName, *modPath, *march, *emitParity, *pureGoOnly, *emitAttest, t0)
		case ir.TargetJS:
			return buildJSModule(mod, inFile, nil, proj, *outPath, *receiptPath, stem, *minifyJS, *wasmBridge, *navLoader, *iifeJS, *emitAttest, t0)
		case ir.TargetPTX:
			return buildPTXModule(mod, *outPath, *receiptPath, stem, *march, ptxOpt, lastProofOpt)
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
		mod, diags, err := frontend.CompileForTarget(inFile, src, ir.TargetC23)
		if err != nil {
			if len(diags) > 0 {
				return fmt.Errorf("compile %s:\n%s", inFile, frontend.RenderDiagnostics(src, diags))
			}
			return err
		}
		note, perr := applyPrep(mod)
		if perr != nil {
			return perr
		}
		if note != "" {
			fmt.Println(note)
		}
		if useMultiPlatform {
			return buildMultiPlatformModule(mod, inFile, src, nil, *outPath, defaultStem(inFile), *platformStr, *ccStr, *optLevel, *emitAttest, useFibers, *debug, t0)
		}
		err = buildC23Module(mod, inFile, src, nil, *outPath, *receiptPath, defaultStem(inFile), *optLevel, *march, *diffOpt, false, *emitAttest, useFibers, *debug, t0)
		if err == nil && lastProofOpt != nil {
			rp := *receiptPath
			if rp == "" {
				op := *outPath
				if op == "" {
					op = defaultStem(inFile)
				}
				rp = op + ".kdreceipt.json"
			}
			return stampProofReceipt(rp)
		}
		return err
	case ir.TargetGoPkg:
		mod, diags, err := pkg.CompileGoPkgFile(inFile, src)
		if err != nil {
			if len(diags) > 0 {
				return fmt.Errorf("compile %s:\n%s", inFile, frontend.RenderDiagnostics(src, diags))
			}
			return err
		}
		note, perr := applyPrep(mod)
		if perr != nil {
			return perr
		}
		if note != "" {
			fmt.Println(note)
		}
		return buildGoPkgModule(mod, inFile, src, nil, *outPath, *receiptPath, defaultStem(inFile), *pkgName, *modPath, *march, *emitParity, *pureGoOnly, *emitAttest, t0)
	case ir.TargetJS:
		mod, diags, err := frontend.Compile(inFile, src)
		if err != nil {
			if len(diags) > 0 {
				return fmt.Errorf("compile %s:\n%s", inFile, frontend.RenderDiagnostics(src, diags))
			}
			return err
		}
		note, perr := applyPrep(mod)
		if perr != nil {
			return perr
		}
		if note != "" {
			fmt.Println(note)
		}
		return buildJSModule(mod, inFile, src, nil, *outPath, *receiptPath, defaultStem(inFile), *minifyJS, *wasmBridge, *navLoader, *iifeJS, *emitAttest, t0)
	case ir.TargetWasm32, ir.TargetPTX:
		mod, diags, err := frontend.CompileForTarget(inFile, src, target)
		if err != nil {
			if len(diags) > 0 {
				return fmt.Errorf("compile %s:\n%s", inFile, frontend.RenderDiagnostics(src, diags))
			}
			return err
		}
		note, perr := applyPrep(mod)
		if perr != nil {
			return perr
		}
		if note != "" {
			fmt.Println(note)
		}
		if target == ir.TargetPTX {
			return buildPTXModule(mod, *outPath, *receiptPath, defaultStem(inFile), *march, ptxOpt, lastProofOpt)
		}
		return buildWasm32Module(mod, inFile, src, nil, *outPath, *receiptPath, defaultStem(inFile), *emitAttest, t0)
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

func parseC23RuntimeFlag(raw string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	if mode == "" {
		return "fibers", nil
	}
	switch mode {
	case "pthread", "fibers":
		return mode, nil
	default:
		return "", fmt.Errorf("invalid --runtime=%q (expected pthread or fibers)", raw)
	}
}

func buildC23Module(mod *ir.Module, inFile string, src []byte, proj *pkg.Project, outPath, receiptPath, stem, optLevel, march string, diffOpt, cacheHit, emitAttest, useFibers, debug bool, t0 time.Time) error {
	if outPath == "" {
		outPath = stem
	}
	if receiptPath == "" {
		receiptPath = outPath + ".kdreceipt.json"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	emitOpts := c23EmitOptions(proj, debug, useFibers)
	bopts := c23.BuildOptions{
		Debug:             debug,
		OutputPath:        outPath,
		ReceiptPath:       receiptPath,
		OptLevel:          optLevel,
		March:             march,
		EmitOptions:       &emitOpts,
		VerifyAssertFacts: true,
		SourceBytes:       src,
	}
	res, err := c23.Build(ctx, mod, bopts)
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
			EmitOptions: &emitOpts,
			SourceBytes: src,
		})
		if derr != nil {
			return fmt.Errorf("diff-opt failed: %w", derr)
		}
		if !dres.Agreed {
			return fmt.Errorf("diff-opt mismatch:\n%s", dres.Output)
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
		slsaPath, sbomPath, aerr := emitAttestationFiles(res.BinaryPath, binBytes, "bin", mod, res.Receipt, res.AllZeroAlloc, inFile, src, proj)
		if aerr != nil {
			return aerr
		}
		attestMsg = fmt.Sprintf(" slsa=%s sbom=%s", slsaPath, sbomPath)
	}
	fmt.Printf("built %s (target=bin size=%d B compile=%.2f ms %s receipt=%s%s%s%s)\n",
		res.BinaryPath, res.BinarySize, float64(time.Since(t0).Microseconds())/1000.0, allocStatus, res.ReceiptPath, diffMsg, cacheMsg, attestMsg)
	return nil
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

func writeWebSource(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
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

// Reject aliases before truncating either output. Opening the PTX first
// lets SameFile also catch a receipt symlink to a previously absent file.
func writePTXOutput(path, receipt, code string) (err error) {
	dst, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	rec, err := filepath.Abs(receipt)
	if err != nil {
		return err
	}
	collision := fmt.Errorf("PTX output and receipt paths must differ")
	if dst == rec {
		return collision
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer func() {
		if e := f.Close(); err == nil {
			err = e
		}
	}()
	if other, e := os.Stat(receipt); e == nil {
		info, e := f.Stat()
		if e != nil {
			return e
		}
		if os.SameFile(info, other) {
			return collision
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	if err := f.Truncate(0); err != nil {
		return err
	}
	_, err = f.WriteString(code)
	return err
}

func buildPTXModule(mod *ir.Module, outPath, receiptPath, stem, march string, opt ptx.Options, proof *verify.ProofOptResult) error {
	code, err := ptx.EmitWithOptions(mod, march, opt)
	if err != nil {
		return err
	}
	if outPath == "" {
		outPath = stem + ".ptx"
	}
	if receiptPath == "" {
		receiptPath = outPath + ".kdreceipt.json"
	}
	if err := writePTXOutput(outPath, receiptPath, code); err != nil {
		return err
	}
	receipt := ir.BuildReceipt(mod, "ptx")
	if proof != nil && proof.Receipt != nil {
		receipt.GuardsElided = proof.Receipt.GuardsElided
		receipt.ProofElisions = proof.Receipt.ProofElisions
	}
	if err := writeReceiptFile(receiptPath, receipt); err != nil {
		return err
	}
	fmt.Printf("built %s (target=ptx march=%s size=%d B receipt=%s)\n", outPath, march, len(code), receiptPath)
	return nil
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

func buildMultiPlatformModule(mod *ir.Module, inFile string, src []byte, proj *pkg.Project, outPath, stem, platformStr, ccStr, optLevel string, emitAttest, useFibers, debug bool, t0 time.Time) error {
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
			targetLabel = "bin"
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
			emitOpts := c23EmitOptions(proj, debug, useFibers)
			res, berr := c23.BuildNative(ctx, mod, c23.NativeBuildOptions{
				Platform:   c23Plat,
				Compiler:   c23.CompilerKind(cc),
				OptLevel:   optLevel,
				OutputPath: binPath,
				EmitFacts:  true,
				Static:     true,
				EmitOpts:   &emitOpts,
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
				receipt = ir.BuildReceipt(mod, "bin")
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
			targetLabel = "bin"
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

func buildFreestandingProfile(inFile, outPath, optLevel string, noCache, locked bool, prepOpts emitPrepOptions) error {
	t0 := time.Now()
	mod, stem, err := loadCompileSingleOrProject(inFile, ir.TargetC23, noCache, locked)
	if err != nil {
		return err
	}
	if _, perr := prepareModuleForEmit(mod, prepOpts); perr != nil {
		return perr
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
