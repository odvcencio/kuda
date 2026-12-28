package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/odvcencio/kuda/cellrun"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/internal/embedded"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
)

const scriptCacheSchema = "kuda-script-cache-v2"

func cmdRun(args []string) (int, error) {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	targetName := fs.String("target", "bin", "execution backend: bin or native")
	var prof profileOutput
	prof.flags(fs)
	durable := fs.Bool("durable", false, "record effects for replay")
	journal := fs.String("journal", "", "durable journal directory (default .kuda/runs)")
	debug := debugFlag(fs)
	logLevelStr := logLevelFlag(fs)
	optLevel := fs.String("opt", "", "ftlc optimization level (default -O3, -O0 with --debug)")
	march := fs.String("march", "", "target microarchitecture")
	diffOpt := fs.Bool("diff-opt", false, "verify -O0 vs -O3 agreement before running")
	noCache := fs.Bool("no-cache", false, "disable .kuda/cache/ and native script binary cache")
	mirOpt := fs.Bool("mir-opt", true, "run pure deterministic Typed MIR optimizer (ir.OptimizeModule) before running (default: true)")
	noMIROpt := fs.Bool("no-mir-opt", false, "disable default Typed MIR optimizer before running")
	optDCE := fs.Bool("opt-dce", false, "enable call-graph dead-function elimination with --mir-opt")
	proofOpt := fs.Bool("proof-opt", false, "run proof-guided optimization before running")
	profileOut := fs.String("profile-out", "", "enable saturating execution counters and write JSON measurements after completion")
	runtimeStr := fs.String("runtime", "fibers", "concurrency runtime: pthread or fibers")
	inFile, progArgs, err := parseInterspersed(fs, args)
	if err != nil {
		return 2, err
	}
	target, ok := ir.ParseTarget(*targetName)
	if !ok || (target != ir.TargetC23 && target != ir.TargetNative) {
		return 2, fmt.Errorf("run expects --target=bin or --target=native")
	}
	effLogLevel, err := ir.EffectiveLogLevel(*logLevelStr, *debug)
	if err != nil {
		return 2, err
	}
	if target == ir.TargetNative {
		if err := nativeFlags(fs); err != nil {
			return 2, err
		}
		return runNative(packageInput(inFile), progArgs, nativeOptions{noCache: *noCache, prep: emitPrepOptions{MIROpt: *mirOpt && !*noMIROpt, OptDCE: *optDCE, ProofOpt: *proofOpt, Debug: *debug, LogLevel: effLogLevel, LogLevelSet: true}})
	}
	*optLevel = defaultOptLevel(*optLevel, *debug)
	runtimeMode, err := parseC23RuntimeFlag(*runtimeStr)
	if err != nil {
		return 2, err
	}

	if prof.kind != "" {
		if *durable || *diffOpt || *debug || *march != "" || *optLevel != "-O3" {
			return 2, errors.New("profiling requires a separate hosted -O3 run without debug, march, diff-opt or durable")
		}
		*noCache = true
	}
	var dr *durableRun
	if *durable {
		if *diffOpt {
			return 2, errors.New("--diff-opt runs the program twice and cannot be used with --durable")
		}
		dr, err = newDurableRun(*journal, inFile, progArgs)
		if err != nil {
			return 1, err
		}
	}

	prep := emitPrepOptions{
		MIROpt:      *mirOpt && !*noMIROpt,
		OptDCE:      *optDCE,
		ProofOpt:    *proofOpt,
		Debug:       *debug,
		LogLevel:    effLogLevel,
		LogLevelSet: true,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	inFile = enclosingPackage(inFile)
	if isKudaProject(inFile) {
		mod, proj, cerr := compileProjectTarget(inFile, ir.TargetC23, *noCache)
		if cerr != nil {
			return 1, cerr
		}
		if _, perr := prepareModuleForEmit(mod, prep); perr != nil {
			return 1, perr
		}
		if prof.kind != "" {
			return prof.run(ctx, mod, proj, runtimeMode, progArgs)
		}
		if *profileOut != "" {
			return runWithCounterProfile(mod, *profileOut)
		}
		extra := mod.SigDigest + "|" + mod.BodyDigest
		return buildCacheAndExecModule(ctx, mod, nil, *optLevel, *march, runtimeMode, prep, extra, proj, *debug, *noCache, *diffOpt, progArgs, dr)
	}

	var rawSrc []byte
	displayName := inFile
	if inFile == "-" {
		rawSrc, err = io.ReadAll(os.Stdin)
		if err != nil {
			return 1, fmt.Errorf("read stdin: %w", err)
		}
		displayName = "<stdin>"
	} else {
		rawSrc, err = os.ReadFile(inFile)
		if err != nil {
			return 1, fmt.Errorf("read %s: %w", inFile, err)
		}
	}
	if *profileOut != "" {
		mod, diags, cerr := frontend.Compile(displayName, rawSrc)
		if cerr != nil {
			return 1, fmt.Errorf("compile %s:\n%s", displayName, frontend.RenderDiagnostics(rawSrc, diags))
		}
		if _, perr := prepareModuleForEmit(mod, prep); perr != nil {
			return 1, perr
		}
		return runWithCounterProfile(mod, *profileOut)
	}
	return runScriptSourceWithRuntime(ctx, displayName, rawSrc, *optLevel, *march, runtimeMode, prep, *debug, *noCache, *diffOpt, progArgs, dr, prof)
}

// normalizeScriptSource strips a leading `#!...` shebang line (preserving line
// numbers 1-for-1) and inserts `pkg main` if the script omits a package header.
func normalizeScriptSource(src []byte) []byte {
	text := string(src)
	hadShebang := false
	shebangRest := ""
	if strings.HasPrefix(text, "#!") {
		hadShebang = true
		if nl := strings.IndexByte(text, '\n'); nl >= 0 {
			shebangRest = text[nl+1:]
		} else {
			shebangRest = ""
		}
		text = "//\n" + shebangRest
	}
	if hasPackageDecl(text) {
		return []byte(text)
	}
	if hadShebang {
		// Replace the blanked shebang line with `pkg main` so line numbers match 1-for-1.
		return []byte("pkg main\n" + shebangRest)
	}
	return []byte("pkg main\n" + text)
}

func hasPackageDecl(src string) bool {
	inBlock := false
	i := 0
	for i < len(src) {
		// Skip whitespace.
		for i < len(src) && (src[i] == ' ' || src[i] == '\t' || src[i] == '\r' || src[i] == '\n') {
			i++
		}
		if i >= len(src) {
			return false
		}
		if inBlock {
			if src[i] == '*' && i+1 < len(src) && src[i+1] == '/' {
				inBlock = false
				i += 2
			} else {
				i++
			}
			continue
		}
		if src[i] == '/' && i+1 < len(src) && src[i+1] == '/' {
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		}
		if src[i] == '/' && i+1 < len(src) && src[i+1] == '*' {
			inBlock = true
			i += 2
			continue
		}
		// Check first non-comment token for `pkg` or `package`.
		end := i
		for end < len(src) && ((src[end] >= 'a' && src[end] <= 'z') || (src[end] >= 'A' && src[end] <= 'Z') || (src[end] >= '0' && src[end] <= '9') || src[end] == '_') {
			end++
		}
		tok := src[i:end]
		return tok == "pkg" || tok == "package"
	}
	return false
}

func scriptCacheDir() (string, error) {
	if custom := strings.TrimSpace(os.Getenv("KUDA_SCRIPT_CACHE")); custom != "" {
		if err := os.MkdirAll(custom, 0o700); err != nil {
			return "", fmt.Errorf("create KUDA_SCRIPT_CACHE %s: %w", custom, err)
		}
		return custom, nil
	}
	root, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("resolve user cache dir: %w", err)
	}
	dir := filepath.Join(root, "kuda", "scripts")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create script cache %s: %w", dir, err)
	}
	return dir, nil
}

func scriptCacheKey(canonical []byte, optLevel, march, runtimeMode string, prep emitPrepOptions, extra string, debug bool) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%t\x00%t\x00%t\x00%s\x00",
		scriptCacheSchema, kudaVersion, pkg.CompilerVersion,
		optLevel, march, runtimeMode, prep.MIROpt, prep.OptDCE, prep.ProofOpt, extra)
	if debug {
		h.Write([]byte("debug\x00"))
	}
	if prep.LogLevelSet {
		fmt.Fprintf(h, "log=%s\x00", prep.LogLevel.String())
	}
	h.Write(canonical)
	return hex.EncodeToString(h.Sum(nil))
}

// Inspect the import declarations so grouped and aliased imports work too.
func hasEmbeddedImport(name string, src []byte) bool {
	if !strings.Contains(string(src), "import") {
		return false
	}
	file, _, err := frontend.Parse(name, src)
	if err != nil {
		return false
	}
	for _, imp := range file.Imports {
		if embedded.IsImport(strings.ReplaceAll(imp.Path, "/", ".")) {
			return true
		}
	}
	return false
}

func runScriptSource(ctx context.Context, displayName string, rawSrc []byte, optLevel, march string, prep emitPrepOptions, noCache, diffOpt bool, progArgs []string) (int, error) {
	return runScriptSourceWithRuntime(ctx, displayName, rawSrc, optLevel, march, "fibers", prep, false, noCache, diffOpt, progArgs, nil, profileOutput{})
}

func runScriptSourceWithRuntime(ctx context.Context, displayName string, rawSrc []byte, optLevel, march, runtimeMode string, prep emitPrepOptions, debug, noCache, diffOpt bool, progArgs []string, dr *durableRun, prof profileOutput) (int, error) {
	canonical := normalizeScriptSource(rawSrc)

	extra := ""
	if debug {
		extra = displayName
	}
	useCache := dr == nil && !noCache && !diffOpt
	var cachePath string
	if useCache {
		if cacheDir, err := scriptCacheDir(); err == nil {
			cachePath = filepath.Join(cacheDir, scriptCacheKey(canonical, optLevel, march, runtimeMode, prep, extra, debug))
			if st, serr := os.Stat(cachePath); serr == nil && !st.IsDir() {
				return execCachedScriptBinary(ctx, cachePath, progArgs)
			}
		}
	}

	mod, err := compileScriptModule(displayName, canonical, ir.TargetC23)
	if err != nil {
		return 1, err
	}
	if _, perr := prepareModuleForEmit(mod, prep); perr != nil {
		return 1, perr
	}
	if prof.kind != "" {
		return prof.run(ctx, mod, nil, runtimeMode, progArgs)
	}
	return buildCacheAndExecModule(ctx, mod, canonical, optLevel, march, runtimeMode, prep, extra, nil, debug, noCache, diffOpt, progArgs, dr)
}

func compileScriptModule(displayName string, canonical []byte, target ir.Target) (*ir.Module, error) {
	var mod *ir.Module
	var err error
	if hasEmbeddedImport(displayName, canonical) {
		tmpDir, terr := os.MkdirTemp("", "kuda-single-std-*")
		if terr != nil {
			return nil, terr
		}
		defer os.RemoveAll(tmpDir)
		pkgName := defaultStem(displayName)
		if displayName == "<stdin>" || pkgName == "" {
			pkgName = "main"
		}
		manifest := fmt.Sprintf("[package]\nname = %q\nversion = \"0.1.0\"\n\n[targets]\nenabled = [%q]\n", pkgName, target.String())
		mPath := filepath.Join(tmpDir, pkg.DefaultManifestFile)
		if werr := os.WriteFile(mPath, []byte(manifest), 0o600); werr != nil {
			return nil, werr
		}
		if werr := os.WriteFile(filepath.Join(tmpDir, "main.kd"), canonical, 0o600); werr != nil {
			return nil, werr
		}
		mod, _, err = pkg.CompileProject(mPath, pkg.Options{
			Target:              target,
			PtrSize:             8,
			DisableCache:        true,
			EnforceCapabilities: true,
		})
		if err != nil {
			return nil, err
		}
	} else {
		compiled, rawDiags, cerr := frontend.CompileForTarget(displayName, canonical, target)
		if cerr != nil {
			if len(rawDiags) > 0 {
				return nil, fmt.Errorf("compile %s:\n%s", displayName, frontend.RenderDiagnostics(canonical, rawDiags))
			}
			return nil, cerr
		}
		mod = compiled
	}

	return mod, nil
}

func buildCacheAndExecModule(ctx context.Context, mod *ir.Module, canonical []byte, optLevel, march, runtimeMode string, prep emitPrepOptions, extra string, proj *pkg.Project, debug, noCache, diffOpt bool, progArgs []string, dr *durableRun) (int, error) {
	useCache := dr == nil && !noCache && !diffOpt
	var cacheDir, cachePath string
	if useCache {
		if dir, err := scriptCacheDir(); err == nil {
			cacheDir = dir
			keySrc := canonical
			if len(keySrc) == 0 {
				keySrc = []byte(mod.Package + "\x00" + mod.SigDigest + "\x00" + mod.BodyDigest)
			}
			cachePath = filepath.Join(cacheDir, scriptCacheKey(keySrc, optLevel, march, runtimeMode, prep, extra, debug))
			if st, serr := os.Stat(cachePath); serr == nil && !st.IsDir() {
				return execCachedScriptBinary(ctx, cachePath, progArgs)
			}
		}
	}

	buildBase := cacheDir
	if dr != nil {
		buildBase = dr.dir
	}
	tmpBuildDir, err := os.MkdirTemp(buildBase, ".kuda-build-*")
	if err != nil {
		return 1, fmt.Errorf("create temp script build dir: %w", err)
	}
	defer os.RemoveAll(tmpBuildDir)

	tmpBin := filepath.Join(tmpBuildDir, "script.elf")
	emitOpts := c23EmitOptions(proj, debug, runtimeMode == "fibers")
	emitOpts.Durable = dr != nil
	bopts := c23.BuildOptions{
		Debug:             debug,
		OutputPath:        tmpBin,
		ReceiptPath:       filepath.Join(tmpBuildDir, "script.kdreceipt.json"),
		OptLevel:          optLevel,
		March:             march,
		EmitOptions:       &emitOpts,
		VerifyAssertFacts: true,
		SourceBytes:       canonical,
	}
	if diffOpt {
		dres, derr := c23.DiffOpt(ctx, mod, bopts, progArgs...)
		if derr != nil {
			return 1, fmt.Errorf("diff-opt: %w", derr)
		}
		if !dres.Agreed {
			return 1, fmt.Errorf("diff-opt mismatch:\n%s", dres.Output)
		}
	}

	if _, berr := c23.Build(ctx, mod, bopts); berr != nil {
		return 1, berr
	}
	if cerr := os.Chmod(tmpBin, 0o700); cerr != nil {
		return 1, cerr
	}

	if dr != nil {
		return dr.saveAndRun(ctx, tmpBin)
	}
	execPath := tmpBin
	if cachePath != "" {
		if rerr := os.Rename(tmpBin, cachePath); rerr == nil {
			execPath = cachePath
		}
	}
	return execCachedScriptBinary(ctx, execPath, progArgs)
}

func execCachedScriptBinary(ctx context.Context, binPath string, progArgs []string) (int, error) {
	cmd := exec.CommandContext(ctx, binPath, progArgs...)
	return execScript(cmd)
}

func execScript(cmd *exec.Cmd) (int, error) {
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	err := cmd.Run()
	if err == nil {
		return 0, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), nil
	}
	return 1, err
}

func cmdCellRun(args []string) (int, error) {
	fs := flag.NewFlagSet("cell-run", flag.ContinueOnError)
	optLevel := fs.String("opt", "-O3", "ftlc optimization level")
	network := fs.String("network", "none", "cells network policy: none, gateway, host")
	sealedBuild := fs.Bool("sealed-build", false, "compile inside an offline Tier-1 cells build cell")
	enableCap9P := fs.Bool("cap9p", false, "attach Plan 9 9P2000.L cap9p synthetic capability server")
	cap9pClockNS := fs.Int64("cap9p-clock-ns", 0, "optional frozen cap9p /clock nanosecond timestamp")
	diffOpt := fs.Bool("diff-opt", false, "verify ftlc --diff-opt (-O0 vs -O3) before sandbox execution")
	receiptPath := fs.String("receipt", "", "write .kdreceipt.json to path")
	outBin := fs.String("o", "", "save compiled static ELF copy to path")
	quiet := fs.Bool("quiet", false, "suppress sandbox telemetry footer (print only guest stdout/stderr)")
	inFile, progArgs, err := parseInterspersed(fs, args)
	if err != nil {
		return 2, err
	}

	opts := cellrun.DefaultOptions()
	opts.OptLevel = *optLevel
	opts.NetworkMode = *network
	opts.SealedBuild = *sealedBuild
	opts.EnableCap9P = *enableCap9P
	opts.Cap9PClockFreezeNS = *cap9pClockNS
	opts.DiffOpt = *diffOpt
	opts.ReceiptPath = *receiptPath
	opts.BinaryOutputPath = *outBin
	opts.Args = progArgs

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	res, err := cellrun.RunFile(ctx, inFile, opts)
	if err != nil {
		return 1, err
	}

	if res.Stdout != "" {
		os.Stdout.WriteString(res.Stdout)
		if !strings.HasSuffix(res.Stdout, "\n") {
			os.Stdout.WriteString("\n")
		}
	}
	if res.Stderr != "" {
		os.Stderr.WriteString(res.Stderr)
	}
	if !*quiet {
		fmt.Fprint(os.Stderr, res.FormatSummary())
	}
	return res.ExitCode, nil
}

// parseInterspersed parses flags that appear before or after the single
// positional <file.kd> argument. Arguments after a literal "--" are passed
// verbatim to the guest program.
func parseInterspersed(fs *flag.FlagSet, args []string) (string, []string, error) {
	pos, guest, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return "", nil, err
	}
	if len(pos) < 1 {
		return "", nil, fmt.Errorf("missing input path")
	}
	return pos[0], append(pos[1:], guest...), nil
}

// parseInterspersedMulti parses flags interspersed with zero or more positional
// arguments. Arguments after a literal "--" are returned separately.
func parseInterspersedMulti(fs *flag.FlagSet, args []string) ([]string, []string, error) {
	var guest []string
	for i, a := range args {
		if a == "--" {
			guest = append([]string(nil), args[i+1:]...)
			args = args[:i]
			break
		}
	}
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			break
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
	return positional, guest, nil
}
