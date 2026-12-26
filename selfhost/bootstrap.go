package selfhost

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/taproot/walk"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/c23parser"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/ir"
)

//go:embed compiler.kd
var embeddedCompilerSource []byte

// DefaultCompilerSource returns a copy of the embedded self-hosted Kuda compiler source (`compiler.kd`).
func DefaultCompilerSource() []byte {
	out := make([]byte, len(embeddedCompilerSource))
	copy(out, embeddedCompilerSource)
	return out
}

// BootstrapOptions configures the Stage-0 -> Stage-1 -> Stage-2 -> Stage-3 fixed-point bootstrap.
type BootstrapOptions struct {
	// SourcePath overrides the embedded `compiler.kd` when non-empty.
	SourcePath string
	// WorkDir holds intermediate `.c` and binary artifacts; when empty, a temporary directory is created.
	WorkDir string
	// FTLCPath overrides automatic `ftlc` discovery (`c23.FindFTLC()`).
	FTLCPath string
	// KeepArtifacts prevents cleanup of a temporary WorkDir after RunBootstrap finishes.
	KeepArtifacts bool
	// VerifyParserParity runs the 100/100 `emit/c23parser` differential CST parity check as part of bootstrap.
	VerifyParserParity bool
	// WarningsAsErrors enforces `-Wall -Wextra -Werror` across Stage 1, Stage 2, and Stage 3 (default true).
	WarningsAsErrors *bool
	// NovelSource optionally overrides the built-in unseen external Kuda program compiled by stage3.
	NovelSource []byte
	// NovelExpectedStdout optionally overrides the expected stdout for NovelSource.
	NovelExpectedStdout string
	// SkipNegativeChecks skips negative diagnostic checks against stage3.
	SkipNegativeChecks bool
}

// BootstrapReport records measured hashes, timings, sizes, allocation audits, and parity proofs
// from a complete Stage-0 -> Stage-1 -> Stage-2 -> Stage-3 self-hosting bootstrap.
type BootstrapReport struct {
	WorkDir  string `json:"work_dir,omitempty"`
	FTLCPath string `json:"ftlc_path"`

	SelfHostLOC   int `json:"self_host_loc"`
	SelfHostBytes int `json:"self_host_bytes"`
	CSTErrorNodes int `json:"cst_error_nodes"`

	Stage0To1EmitMs float64 `json:"stage0_to_1_emit_ms"`
	Stage1CompileMs float64 `json:"stage1_compile_ms"`
	Stage2EmitMs    float64 `json:"stage2_emit_ms"`
	Stage2CompileMs float64 `json:"stage2_compile_ms"`
	Stage3EmitMs    float64 `json:"stage3_emit_ms"`
	Stage3CompileMs float64 `json:"stage3_compile_ms"`

	Stage1CBytes int `json:"stage1_c_bytes"`
	Stage2CBytes int `json:"stage2_c_bytes"`
	Stage3CBytes int `json:"stage3_c_bytes"`

	Stage1BinBytes int `json:"stage1_bin_bytes"`
	Stage2BinBytes int `json:"stage2_bin_bytes"`
	Stage3BinBytes int `json:"stage3_bin_bytes"`

	Stage1CSHA256   string `json:"stage1_c_sha256"`
	Stage2CSHA256   string `json:"stage2_c_sha256"`
	Stage3CSHA256   string `json:"stage3_c_sha256"`
	Stage1BinSHA256 string `json:"stage1_bin_sha256"`
	Stage2BinSHA256 string `json:"stage2_bin_sha256"`
	Stage3BinSHA256 string `json:"stage3_bin_sha256"`

	FixedPointC   bool `json:"fixed_point_c"`
	FixedPointBin bool `json:"fixed_point_bin"`

	Stage1AllZeroAlloc bool     `json:"stage1_all_zero_alloc"`
	Stage2AllZeroAlloc bool     `json:"stage2_all_zero_alloc"`
	Stage3AllZeroAlloc bool     `json:"stage3_all_zero_alloc"`
	Stage1FuncCount    int      `json:"stage1_func_count"`
	Stage2FuncCount    int      `json:"stage2_func_count"`
	Stage3FuncCount    int      `json:"stage3_func_count"`
	Stage1Allocs       []string `json:"stage1_allocs,omitempty"`
	Stage2Allocs       []string `json:"stage2_allocs,omitempty"`
	Stage3Allocs       []string `json:"stage3_allocs,omitempty"`

	NovelProgramOK       bool   `json:"novel_program_ok"`
	NovelProgramOutput   string `json:"novel_program_output"`
	NovelProgramBinBytes int    `json:"novel_program_bin_bytes"`
	ContractTrapOK       bool   `json:"contract_trap_ok"`
	ContractTrapStderr   string `json:"contract_trap_stderr,omitempty"`
	DogfoodOK            bool   `json:"dogfood_ok"`
	DogfoodBinBytes      int    `json:"dogfood_bin_bytes"`
	DogfoodAllZeroAlloc  bool   `json:"dogfood_all_zero_alloc"`
	DogfoodFuncCount     int    `json:"dogfood_func_count"`
	DogfoodOutput        string `json:"dogfood_output,omitempty"`
	DogfoodWrittenTag    string `json:"dogfood_written_tag,omitempty"`
	DogfoodEmitMs        float64 `json:"dogfood_emit_ms"`
	DogfoodCompileMs     float64 `json:"dogfood_compile_ms"`

	NegativeDiagnosticsOK bool     `json:"negative_diagnostics_ok"`
	NegativeDiagnostics   []string `json:"negative_diagnostics,omitempty"`

	ParserParity *c23parser.ParityResult `json:"parser_parity,omitempty"`
}

const defaultNovelProgram = `module novel_selfhost_test;

const BASE_ARENA: usize = 64KiB * 2;
const TIMEOUT_NS: Duration = 5s + 250ms;
const TICK_NS: Duration = 500us + 100ns;
const ORDER_CENTS: Money = $12.50 + $2.25;
const RAW_BUF: Bytes = 1MiB + 512B;

var trace_val: i64 = 0;

@wire(size = 8, align = 4)
pub struct PairPacket {
    id: u32 = 7,
    value: u32 = 0,
}

pub enum OpKind : i32 {
    Fib = 1,
    Sum = 2,
}

pub fn push_trace(d: i64) -> void {
    trace_val = trace_val * 10 + d;
}

@requires(n > 0)
@requires("d != 0")
pub fn checked_scale(n: i32, d: i32) -> i64 {
    return ((n as i64) * 10) / (d as i64);
}

pub fn test_defer(flag: i32) -> i64 {
    defer push_trace(1);
    defer push_trace(2);
    {
        defer push_trace(3);
        push_trace(9);
    }
    if flag > 0 {
        defer push_trace(4);
        return 77;
    }
    return 0;
}

pub fn fib_iter(n: i32) -> i64 {
    let mut a: i64 = 0;
    let mut b: i64 = 1;
    for i in 0..n {
        let next = a + b;
        a = b;
        b = next;
    }
    return a;
}

pub fn eval_op(op: OpKind, n: i32) -> i64 {
    let mut out: i64 = 0;
    match op {
        OpKind::Fib => { out = fib_iter(n); }
        OpKind::Sum => {
            for i in 1..n {
                out = out + (i as i64);
            }
        }
    }
    return out;
}

pub fn main() -> i32 {
    var nums: [4]i64 = null;
    nums[0] = eval_op(OpKind::Fib, 10);
    nums[1] = eval_op(OpKind::Fib, 15);
    nums[2] = eval_op(OpKind::Sum, 11);
    let pkt = PairPacket.{ value: 42u32 };
    nums[3] = (pkt.id as i64) * 100 + (pkt.value as i64);

    let dval = test_defer(1);
    let sval = checked_scale(10, 2);
    let mut arena_ok: i64 = 0;
    arena scratch(BASE_ARENA) {
        let b1 = scratch.alloc_zeroed(64);
        let b2 = scratch.alloc_bytes(32);
        let rem1 = scratch.remaining();
        scratch.reset();
        let rem2 = scratch.remaining();
        assert(b1.len == 64);
        assert(b2.len == 32);
        assert(rem1 == BASE_ARENA - 96);
        assert(rem2 == BASE_ARENA);
        arena_ok = rem1 as i64;
    }

    assert(nums[0] == 55);
    assert(nums[1] == 610);
    assert(nums[2] == 55);
    assert(nums[3] == 742);
    assert(dval == 77);
    assert(trace_val == 93421);
    assert(sval == 50);
    assert((TIMEOUT_NS as i64) == 5250000000);
    assert((TICK_NS as i64) == 500100);
    assert((ORDER_CENTS as i64) == 1475);
    assert((RAW_BUF as i64) == 1049088);

    println("fib10={} fib15={} sum10={} pkt={} defer={} scale={} arena={} dur={} tick={} money={} bytes={}", nums[0], nums[1], nums[2], nums[3], trace_val, sval, arena_ok, TIMEOUT_NS, TICK_NS, ORDER_CENTS, RAW_BUF);
    return 0;
}
`

const defaultNovelExpectedStdout = "fib10=55 fib15=610 sum10=55 pkt=742 defer=93421 scale=50 arena=130976 dur=5250000000 tick=500100 money=1475 bytes=1049088\n"

const defaultContractTrapProgram = `module contract_trap_test;

@requires(n > 0)
pub fn positive_double(n: i32) -> i32 {
    return n * 2;
}

pub fn main() -> i32 {
    return positive_double(0);
}
`

const defaultDogfoodProgram = `module kdgrep_fsm_dogfood;

@fsm(initial = Idle, terminal = "Done | Failed")
@transition("Idle -> Scanning", "Scanning -> Matched | Done | Failed", "Matched -> Scanning | Done")
pub enum ScanState : u8 {
    Idle = 0,
    Scanning = 1,
    Matched = 2,
    Done = 3,
    Failed = 4,
}

pub fn main() -> i32 {
    if os::argc() < 4 {
        eprintln("usage: kdgrep <pattern> <in_file> <out_file>");
        return 2;
    }
    let pattern: str = os::argv(1);
    let in_path: str = os::argv(2);
    let out_path: str = os::argv(3);

    if !fs::exists(in_path) {
        return 3;
    }

    let mut st: ScanState = ScanState_initial();
    assert(ScanState_state_count() == 5u32);
    assert(!ScanState_is_terminal(st));
    assert(ScanState_can_transition(ScanState::Idle, ScanState::Scanning));
    assert(!ScanState_can_transition(ScanState::Idle, ScanState::Matched));
    let bad = ScanState_transition(ScanState::Idle, ScanState::Matched);
    assert(bad.is_err());

    st = ScanState_transition(st, ScanState::Scanning)?;
    let mut matches: i64 = 0;
    let mut lines: i64 = 0;

    arena scratch(64KiB) {
        let mut first_tag: str = "";
        let raw: []u8 = fs::read_file(scratch, in_path)?;
        let text: str = str::from_bytes(raw);
        let mut off: usize = 0;
        while off < text.len {
            let line: str = str::split_line(text, off);
            lines += 1;
            if str::contains(line, pattern) {
                st = ScanState_transition(st, ScanState::Matched)?;
                matches += 1;
                if matches == 1 && line.len >= 5usize {
                    first_tag = str::slice(line, 0, 5);
                }
                println("MATCH {}: {}", lines, line);
                st = ScanState_transition(st, ScanState::Scanning)?;
            }
            off = off + line.len;
            if off < text.len && text[off] == 13 {
                off = off + 1;
            }
            if off < text.len && text[off] == 10 {
                off = off + 1;
            }
        }
        st = ScanState_transition(st, ScanState::Done)?;
        assert(ScanState_is_terminal(st));
        let wrote: usize = fs::write_file(out_path, str::as_bytes(first_tag))?;
        assert(wrote == first_tag.len);
        assert(fs::exists(out_path));
    }

    println("SUMMARY lines={} matches={} states={} terminal={}", lines, matches, ScanState_state_count(), ScanState_is_terminal(st));
    return 0;
}
`

// RunBootstrap executes the full Stage-0 (Go kuda) -> Stage-1 -> Stage-2 -> Stage-3
// cryptographic fixed-point self-hosting bootstrap, verifies a novel unseen `.kd`
// program compiled by stage3, runs negative diagnostic checks, and optionally
// verifies 100/100 CST parity via `emit/c23parser`.
func RunBootstrap(ctx context.Context, opts BootstrapOptions) (*BootstrapReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	var src []byte
	srcName := "compiler.kd"
	if strings.TrimSpace(opts.SourcePath) != "" {
		var err error
		src, err = os.ReadFile(opts.SourcePath)
		if err != nil {
			return nil, fmt.Errorf("selfhost: read %s: %w", opts.SourcePath, err)
		}
		srcName = filepath.Base(opts.SourcePath)
	} else {
		src = DefaultCompilerSource()
	}

	ftlcPath := strings.TrimSpace(opts.FTLCPath)
	if ftlcPath == "" {
		var err error
		ftlcPath, err = c23.FindFTLC()
		if err != nil {
			return nil, fmt.Errorf("selfhost: %w", err)
		}
	}

	workDir := strings.TrimSpace(opts.WorkDir)
	createdTemp := false
	if workDir == "" {
		var err error
		workDir, err = os.MkdirTemp("", "kuda-selfhost-*")
		if err != nil {
			return nil, fmt.Errorf("selfhost: create temp dir: %w", err)
		}
		createdTemp = true
	} else {
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			return nil, fmt.Errorf("selfhost: mkdir %s: %w", workDir, err)
		}
	}
	if createdTemp && !opts.KeepArtifacts {
		defer os.RemoveAll(workDir)
	}

	werror := true
	if opts.WarningsAsErrors != nil {
		werror = *opts.WarningsAsErrors
	}

	report := &BootstrapReport{
		FTLCPath:      ftlcPath,
		SelfHostLOC:   countLines(src),
		SelfHostBytes: len(src),
	}
	if opts.KeepArtifacts || !createdTemp {
		report.WorkDir = workDir
	}

	// 0. CST gate via gotreesitter (`grammar/kuda.bin`).
	cstErrs, err := countCSTErrors(src)
	if err != nil {
		return report, fmt.Errorf("selfhost: CST parse %s: %w", srcName, err)
	}
	report.CSTErrorNodes = cstErrs
	if cstErrs != 0 {
		return report, fmt.Errorf("selfhost: %s has %d CST ERROR/MISSING nodes", srcName, cstErrs)
	}

	// 1. Stage 0 (Go kuda) -> Stage 1 C23 & native binary.
	t0 := time.Now()
	mod, diags, err := frontend.Compile(srcName, src)
	if err != nil {
		return report, fmt.Errorf("selfhost: stage0 frontend.Compile failed: %w (diags=%v)", err, diags)
	}
	stage1Emitted, err := c23.Emit(mod, c23.DefaultOptions())
	if err != nil {
		return report, fmt.Errorf("selfhost: stage0 c23.Emit failed: %w", err)
	}
	report.Stage0To1EmitMs = msSince(t0)

	stage1CPath := filepath.Join(workDir, "stage1.c")
	stage1BinPath := filepath.Join(workDir, "stage1")
	stage1CBytes := []byte(stage1Emitted.Source)
	report.Stage1CBytes = len(stage1CBytes)
	report.Stage1CSHA256 = sha256Hex(stage1CBytes)

	stage1Build, err := c23.BuildCSource(ctx, stage1Emitted.Source, c23.BuildOptions{
		FTLCPath:         ftlcPath,
		CSourcePath:      stage1CPath,
		OutputPath:       stage1BinPath,
		OptLevel:         "-O3",
		NoCache:          true,
		WarningsAsErrors: &werror,
		SourceBytes:      src,
	})
	if err != nil {
		return report, fmt.Errorf("selfhost: stage1 ftlc compile failed: %w", err)
	}
	report.Stage1CompileMs = float64(stage1Build.CompileTime.Microseconds()) / 1000.0
	stage1Bin, err := os.ReadFile(stage1BinPath)
	if err != nil {
		return report, fmt.Errorf("selfhost: read stage1 binary: %w", err)
	}
	report.Stage1BinBytes = len(stage1Bin)
	report.Stage1BinSHA256 = sha256Hex(stage1Bin)
	report.Stage1AllZeroAlloc, report.Stage1FuncCount, report.Stage1Allocs = auditAllocFacts(stage1Build.FactsRaw)

	// 2. Stage 1 -> Stage 2 C23 & native binary.
	stage2CBytes, stage2EmitMs, err := runCompilerFilter(ctx, stage1BinPath, src)
	if err != nil {
		return report, fmt.Errorf("selfhost: stage1->stage2 failed: %w", err)
	}
	report.Stage2EmitMs = stage2EmitMs
	report.Stage2CBytes = len(stage2CBytes)
	report.Stage2CSHA256 = sha256Hex(stage2CBytes)

	stage2CPath := filepath.Join(workDir, "stage2.c")
	stage2BinPath := filepath.Join(workDir, "stage2")
	stage2Build, err := c23.BuildCSource(ctx, string(stage2CBytes), c23.BuildOptions{
		FTLCPath:         ftlcPath,
		CSourcePath:      stage2CPath,
		OutputPath:       stage2BinPath,
		OptLevel:         "-O3",
		NoCache:          true,
		WarningsAsErrors: &werror,
	})
	if err != nil {
		return report, fmt.Errorf("selfhost: stage2 ftlc compile failed: %w", err)
	}
	report.Stage2CompileMs = float64(stage2Build.CompileTime.Microseconds()) / 1000.0
	stage2Bin, err := os.ReadFile(stage2BinPath)
	if err != nil {
		return report, fmt.Errorf("selfhost: read stage2 binary: %w", err)
	}
	report.Stage2BinBytes = len(stage2Bin)
	report.Stage2BinSHA256 = sha256Hex(stage2Bin)
	report.Stage2AllZeroAlloc, report.Stage2FuncCount, report.Stage2Allocs = auditAllocFacts(stage2Build.FactsRaw)

	// 3. Stage 2 -> Stage 3 C23 & native binary.
	stage3CBytes, stage3EmitMs, err := runCompilerFilter(ctx, stage2BinPath, src)
	if err != nil {
		return report, fmt.Errorf("selfhost: stage2->stage3 failed: %w", err)
	}
	report.Stage3EmitMs = stage3EmitMs
	report.Stage3CBytes = len(stage3CBytes)
	report.Stage3CSHA256 = sha256Hex(stage3CBytes)

	stage3CPath := filepath.Join(workDir, "stage3.c")
	stage3BinPath := filepath.Join(workDir, "stage3")
	stage3Build, err := c23.BuildCSource(ctx, string(stage3CBytes), c23.BuildOptions{
		FTLCPath:         ftlcPath,
		CSourcePath:      stage3CPath,
		OutputPath:       stage3BinPath,
		OptLevel:         "-O3",
		NoCache:          true,
		WarningsAsErrors: &werror,
	})
	if err != nil {
		return report, fmt.Errorf("selfhost: stage3 ftlc compile failed: %w", err)
	}
	report.Stage3CompileMs = float64(stage3Build.CompileTime.Microseconds()) / 1000.0
	stage3Bin, err := os.ReadFile(stage3BinPath)
	if err != nil {
		return report, fmt.Errorf("selfhost: read stage3 binary: %w", err)
	}
	report.Stage3BinBytes = len(stage3Bin)
	report.Stage3BinSHA256 = sha256Hex(stage3Bin)
	report.Stage3AllZeroAlloc, report.Stage3FuncCount, report.Stage3Allocs = auditAllocFacts(stage3Build.FactsRaw)

	report.FixedPointC = report.Stage2CSHA256 == report.Stage3CSHA256
	report.FixedPointBin = report.Stage2BinSHA256 == report.Stage3BinSHA256
	if !report.FixedPointC {
		return report, fmt.Errorf("selfhost: C fixed point mismatch: stage2=%s stage3=%s", report.Stage2CSHA256, report.Stage3CSHA256)
	}
	if !report.FixedPointBin {
		return report, fmt.Errorf("selfhost: binary fixed point mismatch: stage2=%s stage3=%s", report.Stage2BinSHA256, report.Stage3BinSHA256)
	}

	// 4. Non-quine proof: compile & run an unseen external `.kd` program with stage3.
	novelSrc := opts.NovelSource
	novelWant := opts.NovelExpectedStdout
	if len(novelSrc) == 0 {
		novelSrc = []byte(defaultNovelProgram)
		novelWant = defaultNovelExpectedStdout
	}
	novelCBytes, _, err := runCompilerFilter(ctx, stage3BinPath, novelSrc)
	if err != nil {
		return report, fmt.Errorf("selfhost: stage3 failed on novel program: %w", err)
	}
	novelCPath := filepath.Join(workDir, "novel.c")
	novelBinPath := filepath.Join(workDir, "novel")
	novelBuild, err := c23.BuildCSource(ctx, string(novelCBytes), c23.BuildOptions{
		FTLCPath:         ftlcPath,
		CSourcePath:      novelCPath,
		OutputPath:       novelBinPath,
		OptLevel:         "-O3",
		NoCache:          true,
		WarningsAsErrors: &werror,
	})
	if err != nil {
		return report, fmt.Errorf("selfhost: ftlc failed on novel.c: %w\n--- novel.c ---\n%s", err, numberLines(novelCBytes))
	}
	report.NovelProgramBinBytes = int(novelBuild.BinarySize)

	novelCmd := exec.CommandContext(ctx, novelBinPath)
	var novelOut, novelErr bytes.Buffer
	novelCmd.Stdout = &novelOut
	novelCmd.Stderr = &novelErr
	if err := novelCmd.Run(); err != nil {
		return report, fmt.Errorf("selfhost: novel binary failed: %w (stdout=%q stderr=%q)\n--- novel.c ---\n%s", err, novelOut.String(), novelErr.String(), numberLines(novelCBytes))
	}
	report.NovelProgramOutput = novelOut.String()
	if novelWant != "" && report.NovelProgramOutput != novelWant {
		return report, fmt.Errorf("selfhost: novel stdout mismatch: got %q, want %q", report.NovelProgramOutput, novelWant)
	}
	report.NovelProgramOK = true

	// 4b. Live @requires contract trap verification via stage3.
	trapCBytes, _, err := runCompilerFilter(ctx, stage3BinPath, []byte(defaultContractTrapProgram))
	if err != nil {
		return report, fmt.Errorf("selfhost: stage3 failed on contract trap program: %w", err)
	}
	trapCPath := filepath.Join(workDir, "contract_trap.c")
	trapBinPath := filepath.Join(workDir, "contract_trap")
	if _, err := c23.BuildCSource(ctx, string(trapCBytes), c23.BuildOptions{
		FTLCPath:         ftlcPath,
		CSourcePath:      trapCPath,
		OutputPath:       trapBinPath,
		OptLevel:         "-O3",
		NoCache:          true,
		WarningsAsErrors: &werror,
	}); err != nil {
		return report, fmt.Errorf("selfhost: ftlc failed on contract_trap.c: %w\n--- contract_trap.c ---\n%s", err, numberLines(trapCBytes))
	}
	trapCmd := exec.CommandContext(ctx, trapBinPath)
	var trapErr bytes.Buffer
	trapCmd.Stderr = &trapErr
	trapRunErr := trapCmd.Run()
	report.ContractTrapStderr = strings.TrimSpace(trapErr.String())
	if trapRunErr == nil || !strings.Contains(report.ContractTrapStderr, "contract @requires failed at line 3:") {
		return report, fmt.Errorf("selfhost: expected @requires trap at line 3, got err=%v stderr=%q", trapRunErr, report.ContractTrapStderr)
	}
	report.ContractTrapOK = true

	// 4c. Real dogfood proof: compile & run an @fsm + kdgrep-style OS/FS CLI program via stage3.
	dogfoodCBytes, dogfoodEmitMs, err := runCompilerFilter(ctx, stage3BinPath, []byte(defaultDogfoodProgram))
	if err != nil {
		return report, fmt.Errorf("selfhost: stage3 failed on dogfood program: %w", err)
	}
	report.DogfoodEmitMs = dogfoodEmitMs
	dogfoodCPath := filepath.Join(workDir, "kdgrep_dogfood.c")
	dogfoodBinPath := filepath.Join(workDir, "kdgrep_dogfood")
	dogfoodBuild, err := c23.BuildCSource(ctx, string(dogfoodCBytes), c23.BuildOptions{
		FTLCPath:         ftlcPath,
		CSourcePath:      dogfoodCPath,
		OutputPath:       dogfoodBinPath,
		OptLevel:         "-O3",
		NoCache:          true,
		WarningsAsErrors: &werror,
	})
	if err != nil {
		return report, fmt.Errorf("selfhost: ftlc failed on kdgrep_dogfood.c: %w\n--- kdgrep_dogfood.c ---\n%s", err, numberLines(dogfoodCBytes))
	}
	report.DogfoodCompileMs = float64(dogfoodBuild.CompileTime.Microseconds()) / 1000.0
	report.DogfoodBinBytes = int(dogfoodBuild.BinarySize)
	dfZero, dfFuncs, dfAllocs := auditAllocFacts(dogfoodBuild.FactsRaw)
	report.DogfoodAllZeroAlloc = dfZero
	report.DogfoodFuncCount = dfFuncs
	if !dfZero {
		return report, fmt.Errorf("selfhost: dogfood binary had heap-allocating functions: %v", dfAllocs)
	}

	inFile := filepath.Join(workDir, "sample.txt")
	outFile := filepath.Join(workDir, "tag.out")
	sampleInput := "alpha: KUDA_OK first hit\r\nbeta: nothing here\ngamma: KUDA_OK second hit\ndelta: done\n"
	if err := os.WriteFile(inFile, []byte(sampleInput), 0o644); err != nil {
		return report, fmt.Errorf("selfhost: write dogfood input: %w", err)
	}
	dfCmd := exec.CommandContext(ctx, dogfoodBinPath, "KUDA_OK", inFile, outFile)
	var dfOut, dfErr bytes.Buffer
	dfCmd.Stdout = &dfOut
	dfCmd.Stderr = &dfErr
	if err := dfCmd.Run(); err != nil {
		return report, fmt.Errorf("selfhost: dogfood binary failed: %w (stdout=%q stderr=%q)\n--- kdgrep_dogfood.c ---\n%s", err, dfOut.String(), dfErr.String(), numberLines(dogfoodCBytes))
	}
	report.DogfoodOutput = dfOut.String()
	wantDFOut := "MATCH 1: alpha: KUDA_OK first hit\nMATCH 3: gamma: KUDA_OK second hit\nSUMMARY lines=4 matches=2 states=5 terminal=true\n"
	if report.DogfoodOutput != wantDFOut {
		return report, fmt.Errorf("selfhost: dogfood stdout mismatch:\n got: %q\nwant: %q", report.DogfoodOutput, wantDFOut)
	}
	tagBytes, err := os.ReadFile(outFile)
	if err != nil {
		return report, fmt.Errorf("selfhost: read dogfood output file: %w", err)
	}
	report.DogfoodWrittenTag = string(tagBytes)
	if report.DogfoodWrittenTag != "alpha" {
		return report, fmt.Errorf("selfhost: dogfood written tag mismatch: got %q, want %q", report.DogfoodWrittenTag, "alpha")
	}
	report.DogfoodOK = true

	// 5. Negative diagnostic checks against stage3.
	if !opts.SkipNegativeChecks {
		negCases := []struct {
			name string
			src  string
		}{
			{"syntax", "pub fn broken( -> i32 { return 1; }\n"},
			{"undefined_ident", "pub fn main() -> i32 { return missing_var; }\n"},
			{"wire_size_mismatch", "@wire(size = 4, align = 4)\npub struct Bad { a: u32, b: u32 }\npub fn main() -> i32 { return 0; }\n"},
		}
		allOK := true
		for _, tc := range negCases {
			_, stderrMsg, negErr := runCompilerFilterDetailed(ctx, stage3BinPath, []byte(tc.src))
			if negErr == nil || strings.TrimSpace(stderrMsg) == "" {
				allOK = false
				return report, fmt.Errorf("selfhost: negative case %q unexpectedly succeeded (err=%v, stderr=%q)", tc.name, negErr, stderrMsg)
			}
			report.NegativeDiagnostics = append(report.NegativeDiagnostics, fmt.Sprintf("%s: %s", tc.name, strings.TrimSpace(stderrMsg)))
		}
		report.NegativeDiagnosticsOK = allOK
	}

	// 6. Optional 100/100 C23 batch parser CST parity receipt (`emit/c23parser`).
	if opts.VerifyParserParity {
		parserDir := filepath.Join(workDir, "c23parser")
		pRes, err := c23parser.EmitAndVerify(c23parser.Options{
			OutDir:   parserDir,
			FTLCPath: ftlcPath,
		})
		if err != nil {
			return report, fmt.Errorf("selfhost: c23parser parity failed: %w", err)
		}
		report.ParserParity = pRes.Parity
	}

	return report, nil
}

func runCompilerFilter(ctx context.Context, binPath string, src []byte) ([]byte, float64, error) {
	t0 := time.Now()
	stdout, stderr, err := runCompilerFilterDetailed(ctx, binPath, src)
	elapsed := msSince(t0)
	if err != nil {
		return nil, elapsed, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr))
	}
	return stdout, elapsed, nil
}

func runCompilerFilterDetailed(ctx context.Context, binPath string, src []byte) ([]byte, string, error) {
	cmd := exec.CommandContext(ctx, binPath)
	cmd.Stdin = bytes.NewReader(src)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	return outBuf.Bytes(), errBuf.String(), err
}

func countCSTErrors(src []byte) (int, error) {
	root, _, err := walk.ParseFromBlob(grammar.LanguageName, grammar.Blob(), src)
	if err != nil {
		return 0, err
	}
	if root == nil {
		return 0, errors.New("nil CST root")
	}
	errCount := 0
	var visit func(n *gts.Node)
	visit = func(n *gts.Node) {
		if n == nil {
			return
		}
		if n.IsError() || n.IsMissing() {
			errCount++
		}
		for i := 0; i < n.ChildCount(); i++ {
			visit(n.Child(i))
		}
	}
	visit(root)
	return errCount, nil
}

func auditAllocFacts(factsRaw []byte) (allZero bool, count int, allocs []string) {
	if len(factsRaw) == 0 {
		return false, 0, nil
	}
	facts, err := ir.ParseFtlcFacts(factsRaw)
	if err != nil {
		return false, 0, []string{"parse_error: " + err.Error()}
	}
	allZero = true
	count = len(facts)
	for _, f := range facts {
		if f.Allocates != nil {
			allZero = false
			allocs = append(allocs, f.Name)
		}
	}
	return allZero, count, allocs
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func countLines(b []byte) int {
	if len(b) == 0 {
		return 0
	}
	n := bytes.Count(b, []byte{'\n'})
	if b[len(b)-1] != '\n' {
		n++
	}
	return n
}

func msSince(t time.Time) float64 {
	return float64(time.Since(t).Microseconds()) / 1000.0
}

func numberLines(b []byte) string {
	lines := strings.Split(string(b), "\n")
	var sb strings.Builder
	for i, line := range lines {
		fmt.Fprintf(&sb, "%4d: %s\n", i+1, line)
	}
	return sb.String()
}
