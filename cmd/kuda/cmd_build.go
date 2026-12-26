package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/gopkg"
	emitjs "github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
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

func compileProjectTarget(path string, target ir.Target, disableCache bool) (*ir.Module, *pkg.Project, error) {
	var ptrSize uint32 = 8
	if target == ir.TargetWasm32 {
		ptrSize = 4
	}
	opts := pkg.Options{
		Target:              target,
		PtrSize:             ptrSize,
		DisableCache:        disableCache,
		EnforceCapabilities: true,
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
	pkgName := fs.String("pkg", "", "Go package name override for --target=gopkg")
	modPath := fs.String("module", "", "optional go.mod module path for --target=gopkg")
	emitParity := fs.Bool("emit-parity-test", false, "emit 1,000-trial parity & -race tests for --target=gopkg")
	pureGoOnly := fs.Bool("purego", false, "emit pure-Go only package for --target=gopkg")
	minifyJS := fs.Bool("minify", true, "minify ES2022 output for --target=js")
	wasmBridge := fs.Bool("wasm-bridge", true, "synthesize Plan 9 Fid /nav+/dom+/gpu WASM bridge for --target=js")
	navLoader := fs.Bool("nav-loader", false, "emit standalone < 1.5 KB managed navigation loader for --target=js")
	iifeJS := fs.Bool("iife", false, "wrap JS output in a classic-script IIFE")
	emitAttest := fs.Bool("attest", false, "emit SLSA v1.0 provenance (.slsa.json) and CycloneDX 1.5 SBOM (.cdx.json)")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return err
	}

	target, ok := ir.ParseTarget(*targetStr)
	if !ok {
		return fmt.Errorf("unknown --target=%q (expected c23, gopkg, wasm32, or js)", *targetStr)
	}

	// Allow standalone `kuda build --target=js --nav-loader -o nav_loader.min.js` without an input file.
	if target == ir.TargetJS && *navLoader && len(pos) == 0 {
		return buildJSNavLoader(*outPath, *receiptPath, *minifyJS, *iifeJS)
	}

	if len(pos) < 1 {
		return fmt.Errorf("missing input <file.kd|dir|kuda.toml>")
	}
	inFile := pos[0]

	t0 := time.Now()
	if isKudaProject(inFile) {
		mod, proj, err := compileProjectTarget(inFile, target, *noCache)
		if err != nil {
			return err
		}
		stem := proj.Manifest.Package.Name
		switch target {
		case ir.TargetC23:
			return buildC23Module(mod, inFile, nil, proj, *outPath, *receiptPath, stem, *optLevel, *march, *diffOpt, proj.CacheHit, *emitAttest, t0)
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
		return buildC23(inFile, src, *outPath, *receiptPath, *optLevel, *march, *diffOpt, *emitAttest, t0)
	case ir.TargetGoPkg:
		return buildGoPkg(inFile, src, *outPath, *receiptPath, *pkgName, *modPath, *march, *emitParity, *pureGoOnly, *emitAttest, t0)
	case ir.TargetJS:
		return buildJS(inFile, src, *outPath, *receiptPath, *minifyJS, *wasmBridge, *navLoader, *iifeJS, *emitAttest, t0)
	case ir.TargetWasm32:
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
