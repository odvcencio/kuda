// Package cellrun compiles Kuda (`.kd`) programs via `emit/c23` + `ftlc -O3`
// into tiny static ELFs and executes them directly inside hardened Tier-1 `cells`
// Linux sandboxes (`CLONE_NEWUSER|NEWNS|NEWPID|NEWUTS|NEWIPC|NEWNET`, private
// `overlayfs`, Landlock, Seccomp-BPF, `cells-zygote`/`cells-shim` data plane,
// and optional Plan 9 `9P2000.L` `cap9p` synthetic capability namespaces).
package cellrun

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/odvcencio/cells"
	"github.com/odvcencio/cells/cap9p"
	"github.com/odvcencio/cells/dataplane"
	"github.com/odvcencio/cells/format"
	"github.com/odvcencio/cells/seccomp"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

// Options controls compilation and hardened Tier-1 `cells` sandbox execution.
type Options struct {
	// FTLCPath optionally overrides `ftlc` binary discovery.
	FTLCPath string
	// OptLevel selects the `ftlc` optimization level (default "-O3").
	OptLevel string
	// NetworkMode selects `cells.NetworkPolicy.Mode` ("none", "gateway", "host"); defaults to "none".
	NetworkMode string
	// Allowlist specifies allowed hosts when NetworkMode is "gateway".
	Allowlist []string
	// MinimumTier specifies the required cells isolation tier; defaults to cells.TierHardened (Tier 1).
	MinimumTier cells.Tier
	// SealedBuild compiles the emitted C23 source itself inside a hardened Tier-1 `cells` build cell
	// (`--network none`, private `overlayfs`, Landlock) before launching the execution cell.
	SealedBuild bool
	// EnableSeccomp compiles and enforces the synthesized cBPF Seccomp-BPF policy (both via
	// `cells/seccomp` policy verification and in-process `SECCOMP_SET_MODE_FILTER` in the ELF).
	EnableSeccomp bool
	// EnableCap9P starts an optional Plan 9 `9P2000.L` `cap9p` synthetic capability server over
	// `AF_UNIX` serving `/ctl`, `/clock`, `/env`, `/net/allowlist`, and `/pkg/*`, and projects a
	// read-only `/cap` snapshot into the cell workspace.
	EnableCap9P bool
	// Cap9PClockFreezeNS optionally freezes `/clock` inside `cap9p` to a deterministic nanosecond timestamp.
	Cap9PClockFreezeNS int64
	// Limits bounds memory, CPU, PID count, and wall clock inside the execution cell.
	Limits cells.Limits
	// Args are passed to the compiled Kuda static binary inside the cell.
	Args []string
	// Env specifies additional environment variables inside the cell.
	Env map[string]string
	// ReceiptPath optionally writes the `.kdreceipt.json` build receipt to disk.
	ReceiptPath string
	// BinaryOutputPath optionally saves a copy of the compiled static ELF to disk.
	BinaryOutputPath string
	// VerifyAssertFacts enforces `@assert_fact(...)` directives against `ftlc --facts`.
	VerifyAssertFacts bool
	// DiffOpt runs `ftlc --diff-opt` (-O0 vs -O3) differential verification before execution.
	DiffOpt bool
}

// DefaultOptions returns hardened Tier-1 offline execution defaults.
func DefaultOptions() Options {
	return Options{
		OptLevel:          "-O3",
		NetworkMode:       "none",
		MinimumTier:       cells.TierHardened,
		EnableSeccomp:     true,
		VerifyAssertFacts: true,
		Limits: cells.Limits{
			MemoryBytes: 256 << 20, // 256 MiB RLIMIT_AS
			CPUMillis:   10_000,    // 10s CPU
			MaxPIDs:     64,
			Timeout:     30 * time.Second,
		},
	}
}

// SeccompInfo reports the cBPF Seccomp-BPF policy enforced for the cell execution.
type SeccompInfo struct {
	Enabled        bool   `json:"enabled"`
	NetworkMode    string `json:"network_mode"`
	FilterInsns    int    `json:"filter_insns"`
	FilterBytes    int    `json:"filter_bytes"`
	InProcessHook  bool   `json:"in_process_hook"`
}

// Cap9PInfo reports telemetry from an optional Plan 9 `9P2000.L` `cap9p` capability server.
type Cap9PInfo struct {
	Active          bool     `json:"active"`
	RootEntries     []string `json:"root_entries,omitempty"`
	ClockValue      string   `json:"clock_value,omitempty"`
	CtlStatus       string   `json:"ctl_status,omitempty"`
	NetAllowlist    string   `json:"net_allowlist,omitempty"`
	ServerZeroAlloc bool     `json:"server_zero_alloc,omitempty"`
	MountDirInCell  string   `json:"mount_dir_in_cell,omitempty"`
}

// RunResult captures complete compilation, sandbox, execution, and `ftlc --facts` telemetry.
type RunResult struct {
	SourceFile      string             `json:"source_file"`
	Package         string             `json:"package"`
	ExitCode        int                `json:"exit_code"`
	Signal          string             `json:"signal,omitempty"`
	Reason          string             `json:"reason,omitempty"`
	Stdout          string             `json:"stdout"`
	Stderr          string             `json:"stderr"`
	CompileTime     time.Duration      `json:"compile_time"`
	CellExecTime    time.Duration      `json:"cell_exec_time"`
	TotalTime       time.Duration      `json:"total_time"`
	WallTimeMS      float64            `json:"wall_time_ms"`
	PeakRSSBytes    int64              `json:"peak_rss_bytes"`
	BinarySize      int64              `json:"binary_size"`
	AllZeroAlloc    bool               `json:"all_zero_alloc"`
	SealedBuildUsed bool               `json:"sealed_build_used"`
	Backend         string             `json:"backend"`
	Tier            cells.Tier         `json:"tier"`
	TrustBoundary   string             `json:"trust_boundary"`
	LandlockABI     int                `json:"landlock_abi"`
	OverlayFS       bool               `json:"overlayfs"`
	NetworkIsolated bool               `json:"network_isolated"`
	DataplaneActive bool               `json:"dataplane_active"`
	DataplaneMode   string             `json:"dataplane_mode"`
	Seccomp         SeccompInfo        `json:"seccomp"`
	Cap9P           Cap9PInfo          `json:"cap9p"`
	Receipt         *ir.Receipt        `json:"receipt,omitempty"`
	ReceiptPath     string             `json:"receipt_path,omitempty"`
	DiffOptAgreed   bool               `json:"diff_opt_agreed,omitempty"`
	Capabilities    cells.Capabilities `json:"capabilities"`
	CSource         string             `json:"-"`
}

// FormatSummary renders a concise human-readable telemetry report for `kuda cell-run`.
func (r *RunResult) FormatSummary() string {
	var b strings.Builder
	allocStatus := "allocates: null (100% zero-alloc)"
	if !r.AllZeroAlloc {
		allocStatus = "allocates: non-null"
	}
	fmt.Fprintf(&b, "cell-run %s (%s) -> exit=%d\n", r.SourceFile, r.Package, r.ExitCode)
	fmt.Fprintf(&b, "  sandbox:   tier=%d (%s) backend=%s dataplane=%s landlock=abi%d overlayfs=%v net_isolated=%v\n",
		r.Tier, r.TrustBoundary, r.Backend, r.DataplaneMode, r.LandlockABI, r.OverlayFS, r.NetworkIsolated)
	fmt.Fprintf(&b, "  seccomp:   enabled=%v insns=%d (%dB) mode=%s in_process=%v\n",
		r.Seccomp.Enabled, r.Seccomp.FilterInsns, r.Seccomp.FilterBytes, r.Seccomp.NetworkMode, r.Seccomp.InProcessHook)
	if r.Cap9P.Active {
		fmt.Fprintf(&b, "  cap9p:     active=true entries=%v clock=%s zero_alloc=%v mount=%s\n",
			r.Cap9P.RootEntries, strings.TrimSpace(r.Cap9P.ClockValue), r.Cap9P.ServerZeroAlloc, r.Cap9P.MountDirInCell)
	}
	fmt.Fprintf(&b, "  artifact:  static_elf=%d B compile=%.2f ms cell_exec=%.2f ms peak_rss=%d B sealed_build=%v\n",
		r.BinarySize,
		float64(r.CompileTime)/float64(time.Millisecond),
		float64(r.CellExecTime)/float64(time.Millisecond),
		r.PeakRSSBytes,
		r.SealedBuildUsed,
	)
	fmt.Fprintf(&b, "  receipt:   %s\n", allocStatus)
	return b.String()
}

// RunFile reads a `.kd` source file, compiles it via `frontend` -> `emit/c23` -> `ftlc -O3`,
// and executes the resulting static ELF inside a hardened Tier-1 `cells` sandbox.
func RunFile(ctx context.Context, path string, opts Options) (*RunResult, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cellrun: read %s: %w", path, err)
	}
	return RunSource(ctx, path, src, opts)
}

// RunSource parses, checks, lowers, compiles, and executes Kuda source inside a hardened Tier-1 `cells` sandbox.
func RunSource(ctx context.Context, filename string, src []byte, opts Options) (*RunResult, error) {
	mod, diags, err := frontend.Compile(filename, src)
	if err != nil {
		if len(diags) > 0 {
			return nil, fmt.Errorf("cellrun: compile %s failed:\n%s", filename, frontend.RenderDiagnostics(src, diags))
		}
		return nil, fmt.Errorf("cellrun: compile %s: %w", filename, err)
	}
	return RunModule(ctx, mod, src, opts)
}

// RunModule lowers a checked `ir.Module` to C23, compiles it via `ftlc -O3` to a tiny static ELF
// (optionally inside a sealed Tier-1 build cell), and executes it inside a hardened Tier-1 `cells` sandbox.
func RunModule(ctx context.Context, mod *ir.Module, srcBytes []byte, opts Options) (*RunResult, error) {
	if mod == nil {
		return nil, fmt.Errorf("cellrun: nil module")
	}
	totalStart := time.Now()
	opts = normalizeOptions(opts)

	ftlcBin := strings.TrimSpace(opts.FTLCPath)
	if ftlcBin == "" {
		var err error
		ftlcBin, err = c23.FindFTLC()
		if err != nil {
			return nil, fmt.Errorf("cellrun: locate ftlc: %w", err)
		}
	}

	// Stage isolated host directories for the cell workspace, state, and cache.
	stageDir, err := os.MkdirTemp("", "kuda-cellrun-*")
	if err != nil {
		return nil, fmt.Errorf("cellrun: tempdir: %w", err)
	}
	defer os.RemoveAll(stageDir)

	wsDir := filepath.Join(stageDir, "workspace")
	stateDir := filepath.Join(stageDir, "state")
	cacheDir := filepath.Join(stageDir, "cache")
	for _, d := range []string{wsDir, stateDir, cacheDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, fmt.Errorf("cellrun: mkdir %s: %w", d, err)
		}
	}

	// Build and verify the cBPF seccomp policy matching cells' NetworkPolicy.
	secInfo, err := buildSeccompInfo(opts.NetworkMode, opts.EnableSeccomp)
	if err != nil {
		return nil, err
	}

	// Initialize cells.Runtime once so sealed build cell (optional) and exec cell share the warm zygote!
	rt, err := cells.New(
		cells.WithWorkDir(wsDir),
		cells.WithStateDir(stateDir),
		cells.WithCacheDir(cacheDir),
		cells.WithZygoteWarmup(1),
	)
	if err != nil {
		return nil, fmt.Errorf("cellrun: init cells runtime: %w", err)
	}
	defer rt.Close()

	caps, err := rt.Probe(ctx)
	if err != nil {
		return nil, fmt.Errorf("cellrun: probe cells backend: %w", err)
	}
	if uint8(opts.MinimumTier) > caps.MaxTier {
		return nil, fmt.Errorf("cellrun: host backend %q max tier %d < requested tier %d (%s)",
			caps.Backend, caps.MaxTier, opts.MinimumTier, caps.UnavailableReason)
	}

	dpActive, dpMode := detectDataplaneMode()

	// Step A: Compile the Kuda module -> static ELF + ftlc --facts receipt.
	emitOpts := c23.DefaultOptions()
	emitOpts.AutoSeccompMain = opts.EnableSeccomp && runtime.GOOS == "linux" && runtime.GOARCH == "amd64"
	if emitOpts.AutoSeccompMain {
		secInfo.InProcessHook = true
	}

	appPath := filepath.Join(wsDir, "app")
	var buildRes *c23.BuildResult
	sealedUsed := false
	if opts.SealedBuild {
		buildRes, err = buildInSealedCell(ctx, rt, mod, srcBytes, ftlcBin, appPath, stageDir, emitOpts, opts)
		if err != nil {
			return nil, err
		}
		sealedUsed = true
	} else {
		buildRes, err = c23.Build(ctx, mod, c23.BuildOptions{
			FTLCPath:          ftlcBin,
			OutputPath:        appPath,
			ReceiptPath:       opts.ReceiptPath,
			OptLevel:          opts.OptLevel,
			EmitOptions:       &emitOpts,
			VerifyAssertFacts: opts.VerifyAssertFacts,
			SourceBytes:       srcBytes,
		})
		if err != nil {
			return nil, fmt.Errorf("cellrun: build static ELF: %w", err)
		}
	}

	if opts.BinaryOutputPath != "" {
		rawBin, rerr := os.ReadFile(appPath)
		if rerr != nil {
			return nil, fmt.Errorf("cellrun: read built ELF: %w", rerr)
		}
		if err := os.MkdirAll(filepath.Dir(opts.BinaryOutputPath), 0o755); err != nil {
			return nil, fmt.Errorf("cellrun: mkdir for binary output: %w", err)
		}
		if err := os.WriteFile(opts.BinaryOutputPath, rawBin, 0o755); err != nil {
			return nil, fmt.Errorf("cellrun: save binary output: %w", err)
		}
	}

	// Optional differential verification (`ftlc --diff-opt`).
	diffAgreed := false
	if opts.DiffOpt {
		diffRes, derr := c23.DiffOpt(ctx, mod, c23.BuildOptions{
			FTLCPath:    ftlcBin,
			EmitOptions: &emitOpts,
		}, opts.Args...)
		if derr != nil {
			return nil, fmt.Errorf("cellrun: diff-opt failed: %w", derr)
		}
		diffAgreed = diffRes.Agreed
	}

	// Optional Plan 9 9P2000.L `cap9p` synthetic capability server over AF_UNIX.
	var capInfo Cap9PInfo
	var capSession *cap9p.ServerSession
	if opts.EnableCap9P {
		var cerr error
		capInfo, capSession, cerr = startAndProjectCap9P(ctx, stageDir, wsDir, appPath, buildRes.Receipt, opts)
		if cerr != nil {
			return nil, fmt.Errorf("cellrun: cap9p setup: %w", cerr)
		}
		if capSession != nil {
			defer capSession.Close()
		}
	}

	// Step B: Resolve & instantiate hardened Tier-1 execution cell.
	spec := cells.Spec{
		Workspace:      wsDir,
		MinimumTier:    opts.MinimumTier,
		SkipTreeDigest: true,
		Network: cells.NetworkPolicy{
			Mode:      opts.NetworkMode,
			Allowlist: opts.Allowlist,
		},
		Limits: opts.Limits,
	}
	resolved, err := rt.Resolve(ctx, spec)
	if err != nil {
		return nil, fmt.Errorf("cellrun: resolve cell spec: %w", err)
	}
	inst, err := rt.Instantiate(ctx, resolved, "")
	if err != nil {
		return nil, fmt.Errorf("cellrun: instantiate cell: %w", err)
	}
	defer inst.Destroy(context.Background())

	env := make(map[string]string, len(opts.Env)+4)
	for k, v := range opts.Env {
		env[k] = v
	}
	env["KUDA_CELL_TIER"] = fmt.Sprintf("%d", opts.MinimumTier)
	env["KUDA_CELL_NET"] = opts.NetworkMode
	if capInfo.Active {
		env["KUDA_CAP_DIR"] = capInfo.MountDirInCell
	}

	var stdoutBuf, stderrBuf bytes.Buffer
	argv := append([]string{"./app"}, opts.Args...)

	execStart := time.Now()
	exit, execErr := inst.Exec(ctx, cells.Command{
		Argv:    argv,
		Env:     env,
		Timeout: opts.Limits.Timeout,
	}, cells.Streams{
		Stdout: &stdoutBuf,
		Stderr: &stderrBuf,
	})
	execWall := time.Since(execStart)
	if exit.Duration > 0 {
		execWall = exit.Duration
	}

	totalWall := time.Since(totalStart)
	effCaps := inst.Effective()

	res := &RunResult{
		SourceFile:      mod.SourceFile,
		Package:         mod.Package,
		ExitCode:        exit.Code,
		Signal:          exit.Signal,
		Reason:          exit.Reason,
		Stdout:          stdoutBuf.String(),
		Stderr:          stderrBuf.String(),
		CompileTime:     buildRes.CompileTime,
		CellExecTime:    execWall,
		TotalTime:       totalWall,
		WallTimeMS:      float64(execWall) / float64(time.Millisecond),
		PeakRSSBytes:    exit.PeakMemory,
		BinarySize:      buildRes.BinarySize,
		AllZeroAlloc:    buildRes.AllZeroAlloc,
		SealedBuildUsed: sealedUsed,
		Backend:         effCaps.Backend,
		Tier:            opts.MinimumTier,
		TrustBoundary:   effCaps.TrustBoundary,
		LandlockABI:     effCaps.LandlockABI,
		OverlayFS:       inst.UsesOverlay(),
		NetworkIsolated: opts.NetworkMode != "host" && effCaps.NetworkIsolation,
		DataplaneActive: dpActive,
		DataplaneMode:   dpMode,
		Seccomp:         secInfo,
		Cap9P:           capInfo,
		Receipt:         buildRes.Receipt,
		ReceiptPath:     buildRes.ReceiptPath,
		DiffOptAgreed:   diffAgreed,
		Capabilities:    effCaps,
		CSource:         buildRes.CSource,
	}
	if execErr != nil && exit.Code == 0 {
		return res, fmt.Errorf("cellrun: cell exec: %w", execErr)
	}
	return res, nil
}

// buildInSealedCell runs `ftlc -std=gnu23 -O3 -Wall -Wextra -Werror --facts=...`
// inside a dedicated Tier-1 offline build cell (private overlayfs + Landlock,
// zero host writes outside the CoW workspace) and extracts the compiled static ELF
// and `facts.json` from the cell's CoW upper layer.
func buildInSealedCell(
	ctx context.Context,
	rt *cells.Runtime,
	mod *ir.Module,
	srcBytes []byte,
	ftlcBin string,
	outBinPath string,
	stageDir string,
	emitOpts c23.Options,
	opts Options,
) (*c23.BuildResult, error) {
	emitted, err := c23.Emit(mod, emitOpts)
	if err != nil {
		return nil, fmt.Errorf("cellrun: emit c23 for sealed build: %w", err)
	}

	buildWS := filepath.Join(stageDir, "build-ws")
	if err := os.MkdirAll(buildWS, 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(buildWS, "module.c"), []byte(emitted.Source), 0o644); err != nil {
		return nil, err
	}

	spec := cells.Spec{
		Workspace:      buildWS,
		MinimumTier:    opts.MinimumTier,
		SkipTreeDigest: true,
		Network:        cells.NetworkPolicy{Mode: "none"},
		Limits: cells.Limits{
			CPUMillis: 30_000,
			MaxPIDs:   64,
			Timeout:   30 * time.Second,
		},
		Artifacts: []cells.ArtifactMount{
			{Name: "ftlc", Source: ftlcBin, ReadOnly: true},
		},
	}
	resolved, err := rt.Resolve(ctx, spec)
	if err != nil {
		return nil, fmt.Errorf("cellrun: resolve sealed build cell: %w", err)
	}
	inst, err := rt.Instantiate(ctx, resolved, "")
	if err != nil {
		return nil, fmt.Errorf("cellrun: instantiate sealed build cell: %w", err)
	}
	defer inst.Destroy(context.Background())

	optLevel := opts.OptLevel
	if optLevel == "" {
		optLevel = "-O3"
	}
	argv := []string{
		ftlcBin,
		"-std=gnu23", optLevel, "-Wall", "-Wextra", "-Werror",
		"-j", "1", "--cache=off",
		"--diagnostics-format=json",
		"--facts=module.facts.json",
		"module.c", "-o", "app",
	}

	var outBuf, errBuf bytes.Buffer
	t0 := time.Now()
	exit, execErr := inst.Exec(ctx, cells.Command{
		Argv:    argv,
		Timeout: 30 * time.Second,
	}, cells.Streams{
		Stdout: &outBuf,
		Stderr: &errBuf,
	})
	compileDur := time.Since(t0)

	combined := append(outBuf.Bytes(), errBuf.Bytes()...)
	diags, rendered := c23.ParseFTLCDiagnostics(combined, srcBytes)
	if execErr != nil || exit.Code != 0 {
		detail := strings.TrimSpace(string(combined))
		if len(rendered) > 0 {
			detail = strings.Join(rendered, "\n")
		}
		return nil, fmt.Errorf("cellrun: sealed build cell failed (exit=%d err=%v):\n%s", exit.Code, execErr, detail)
	}

	binBytes, err := inst.ReadFile("app")
	if err != nil {
		return nil, fmt.Errorf("cellrun: extract ELF from sealed build cell: %w", err)
	}
	if err := os.WriteFile(outBinPath, binBytes, 0o755); err != nil {
		return nil, fmt.Errorf("cellrun: write extracted ELF: %w", err)
	}

	factsRaw, err := inst.ReadFile("module.facts.json")
	if err != nil {
		return nil, fmt.Errorf("cellrun: extract facts.json from sealed build cell: %w", err)
	}
	parsed, allZero, userCount, err := c23.ParseFTLCFactsDetailed(factsRaw)
	if err != nil {
		return nil, fmt.Errorf("cellrun: parse sealed facts: %w", err)
	}

	rec := ir.BuildReceipt(mod, "c23-ftlc"+optLevel+"-sealed")
	rec.MergeFtlcFacts(reorderFactsForReceipt(parsed, emitted.FuncNames))

	if opts.ReceiptPath != "" {
		if err := os.MkdirAll(filepath.Dir(opts.ReceiptPath), 0o755); err != nil {
			return nil, err
		}
		recBytes, merr := rec.MarshalJSONIndent()
		if merr != nil {
			return nil, merr
		}
		if err := os.WriteFile(opts.ReceiptPath, recBytes, 0o644); err != nil {
			return nil, err
		}
	}
	if opts.VerifyAssertFacts {
		if assertErrs := rec.VerifyAssertFacts(mod); len(assertErrs) > 0 {
			msgs := make([]string, len(assertErrs))
			for i, ae := range assertErrs {
				msgs[i] = ae.Error()
			}
			return nil, fmt.Errorf("cellrun: @assert_fact verification failed:\n  %s", strings.Join(msgs, "\n  "))
		}
	}

	return &c23.BuildResult{
		BinaryPath:          outBinPath,
		BinarySize:          int64(len(binBytes)),
		CSource:             emitted.Source,
		SourceSHA256:        emitted.SourceSHA256,
		FactsRaw:            factsRaw,
		Facts:               parsed,
		Receipt:             rec,
		ReceiptPath:         opts.ReceiptPath,
		CompileTime:         compileDur,
		Diagnostics:         diags,
		RenderedDiagnostics: rendered,
		AllZeroAlloc:        allZero,
		UserFuncCount:       userCount,
		FuncNames:           emitted.FuncNames,
	}, nil
}

func reorderFactsForReceipt(facts []ir.FtlcFact, funcNames map[string]string) []ir.FtlcFact {
	cToKuda := make(map[string]string, len(funcNames))
	known := make(map[string]bool, len(funcNames))
	for lcName, cName := range funcNames {
		cToKuda[cName] = lcName
		known[lcName] = true
	}
	matched := make([]ir.FtlcFact, 0, len(funcNames))
	extra := make([]ir.FtlcFact, 0, len(facts))
	for _, f := range facts {
		if lcName, ok := cToKuda[f.Name]; ok {
			f.Name = lcName
			matched = append(matched, f)
		} else if known[f.Name] {
			matched = append(matched, f)
		} else {
			extra = append(extra, f)
		}
	}
	return append(matched, extra...)
}

var (
	cap9pCacheMu     sync.Mutex
	cap9pCached      cap9p.FTLCBundle
	cap9pCacheLoaded bool
)

func ensureCap9PBundle() (cap9p.FTLCBundle, error) {
	cap9pCacheMu.Lock()
	defer cap9pCacheMu.Unlock()
	if cap9pCacheLoaded {
		if st, err := os.Stat(cap9pCached.Cap9P.BinaryPath); err == nil && !st.IsDir() {
			return cap9pCached, nil
		}
	}
	baseCache, err := os.UserCacheDir()
	if err != nil || strings.TrimSpace(baseCache) == "" {
		baseCache = os.TempDir()
	}
	capBinDir := filepath.Join(baseCache, "kuda", "cap9p-v1")
	if err := os.MkdirAll(capBinDir, 0o755); err != nil {
		return cap9p.FTLCBundle{}, err
	}
	bundle, err := cap9p.BuildFTLCBinaries(capBinDir)
	if err != nil {
		return cap9p.FTLCBundle{}, err
	}
	cap9pCached = bundle
	cap9pCacheLoaded = true
	return bundle, nil
}

func startAndProjectCap9P(
	ctx context.Context,
	stageDir, wsDir, appPath string,
	rec *ir.Receipt,
	opts Options,
) (Cap9PInfo, *cap9p.ServerSession, error) {
	// Pack a minimal page-aligned CELLBIN\x01 artifact for the cap9p /pkg tree.
	pkgSrc := filepath.Join(stageDir, "cap9p-pkg")
	if err := os.MkdirAll(pkgSrc, 0o755); err != nil {
		return Cap9PInfo{}, nil, err
	}
	if appData, err := os.ReadFile(appPath); err == nil {
		_ = os.WriteFile(filepath.Join(pkgSrc, "app.bin"), appData, 0o755)
	}
	if rec != nil {
		if rb, err := rec.MarshalJSONIndent(); err == nil {
			_ = os.WriteFile(filepath.Join(pkgSrc, "receipt.json"), rb, 0o644)
		}
	}
	cellPath := filepath.Join(stageDir, "program.cell")
	if _, err := format.Pack(pkgSrc, cellPath, format.PackOptions{
		Name:     "kuda-cell",
		Profile:  "dev",
		Compress: false,
	}); err != nil {
		return Cap9PInfo{}, nil, fmt.Errorf("pack CELLBIN for cap9p: %w", err)
	}

	bundle, err := ensureCap9PBundle()
	if err != nil {
		return Cap9PInfo{}, nil, err
	}

	sess, err := cap9p.StartServer(ctx, bundle.Cap9P.BinaryPath, cellPath)
	if err != nil {
		return Cap9PInfo{}, nil, err
	}

	if opts.Cap9PClockFreezeNS > 0 {
		cmd := fmt.Sprintf("clock freeze %d\n", opts.Cap9PClockFreezeNS)
		if err := sess.Client.WriteFile([]byte(cmd), "ctl"); err != nil {
			_ = sess.Close()
			return Cap9PInfo{}, nil, fmt.Errorf("cap9p freeze clock: %w", err)
		}
	}

	// Read live synthetic capability entries over 9P2000.L (clone & open root fid first).
	rootFid := uint32(29)
	if _, err := sess.Client.Walk(0, rootFid); err != nil {
		_ = sess.Close()
		return Cap9PInfo{}, nil, fmt.Errorf("cap9p walk root: %w", err)
	}
	if _, _, err := sess.Client.Lopen(rootFid, cap9p.DotLRdonly); err != nil {
		_ = sess.Client.Clunk(rootFid)
		_ = sess.Close()
		return Cap9PInfo{}, nil, fmt.Errorf("cap9p lopen root: %w", err)
	}
	entries, err := sess.Client.Readdir(rootFid, 0, 1024)
	_ = sess.Client.Clunk(rootFid)
	if err != nil {
		_ = sess.Close()
		return Cap9PInfo{}, nil, fmt.Errorf("cap9p readdir root: %w", err)
	}
	rootNames := make([]string, 0, len(entries))
	for _, de := range entries {
		rootNames = append(rootNames, de.Name)
	}
	clockBytes, _ := sess.Client.ReadFile("clock")
	ctlBytes, _ := sess.Client.ReadFile("ctl")
	allowBytes, _ := sess.Client.ReadFile("net", "allowlist")

	// Project the read-only synthetic /cap snapshot into workspace/cap so the
	// sandboxed static binary can inspect `/cap` capabilities cleanly.
	capDir := filepath.Join(wsDir, "cap")
	if err := os.MkdirAll(filepath.Join(capDir, "net"), 0o755); err == nil {
		_ = os.WriteFile(filepath.Join(capDir, "clock"), clockBytes, 0o444)
		_ = os.WriteFile(filepath.Join(capDir, "ctl"), ctlBytes, 0o444)
		_ = os.WriteFile(filepath.Join(capDir, "net", "allowlist"), allowBytes, 0o444)
	}

	info := Cap9PInfo{
		Active:          true,
		RootEntries:     rootNames,
		ClockValue:      strings.TrimSpace(string(clockBytes)),
		CtlStatus:       strings.TrimSpace(string(ctlBytes)),
		NetAllowlist:    strings.TrimSpace(string(allowBytes)),
		ServerZeroAlloc: len(bundle.Cap9P.AllocatingFunctions) == 0,
		MountDirInCell:  "cap",
	}
	return info, sess, nil
}

func buildSeccompInfo(networkMode string, enabled bool) (SeccompInfo, error) {
	info := SeccompInfo{
		Enabled:     enabled,
		NetworkMode: networkMode,
	}
	if !enabled {
		return info, nil
	}
	nm, err := seccomp.ParseNetworkMode(networkMode)
	if err != nil {
		return info, fmt.Errorf("cellrun: %w", err)
	}
	pol := seccomp.DefaultHardenedPolicy(nm)
	prog, err := seccomp.BuildFilterX86_64(pol)
	if err != nil {
		return info, fmt.Errorf("cellrun: build seccomp filter: %w", err)
	}
	info.FilterInsns = len(prog)
	info.FilterBytes = len(prog) * 8
	return info, nil
}

func detectDataplaneMode() (active bool, mode string) {
	if _, ok := dataplane.EnsureBinaries(); !ok {
		return false, "go-init"
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("CELLS_DATAPLANE_MODE")), "shim") {
		return true, "cells-shim"
	}
	return true, "cells-zygote"
}

func normalizeOptions(opts Options) Options {
	def := DefaultOptions()
	if strings.TrimSpace(opts.OptLevel) == "" {
		opts.OptLevel = def.OptLevel
	}
	if strings.TrimSpace(opts.NetworkMode) == "" {
		opts.NetworkMode = def.NetworkMode
	}
	if opts.Limits.Timeout == 0 {
		opts.Limits.Timeout = def.Limits.Timeout
	}
	if opts.Limits.MaxPIDs == 0 {
		opts.Limits.MaxPIDs = def.Limits.MaxPIDs
	}
	if opts.Limits.CPUMillis == 0 {
		opts.Limits.CPUMillis = def.Limits.CPUMillis
	}
	if opts.Limits.MemoryBytes == 0 {
		opts.Limits.MemoryBytes = def.Limits.MemoryBytes
	}
	return opts
}
