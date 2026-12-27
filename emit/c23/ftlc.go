package c23

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/ir"
)

// ErrFTLCNotFound is returned when no usable `ftlc` compiler executable can be discovered.
var ErrFTLCNotFound = errors.New("emit/c23: ftlc compiler not found (set FTLC or add ftlc to PATH)")

// FindFTLC locates the `ftlc` compiler executable via:
//  1. $FTLC environment variable ("none"/"off" explicitly disables discovery),
//  2. PATH (`exec.LookPath("ftlc")`),
//  3. ~/.local/bin/ftlc,
//  4. ~/.ftlc/bin/ftlc.
func FindFTLC() (string, error) {
	if env := strings.TrimSpace(os.Getenv("FTLC")); env != "" {
		low := strings.ToLower(env)
		if low == "none" || low == "off" || low == "false" {
			return "", ErrFTLCNotFound
		}
		if isExecFile(env) {
			return env, nil
		}
		return "", fmt.Errorf("%w: FTLC=%q is not an executable file", ErrFTLCNotFound, env)
	}
	if p, err := exec.LookPath("ftlc"); err == nil && isExecFile(p) {
		return p, nil
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		for _, cand := range []string{
			filepath.Join(home, ".local", "bin", "ftlc"),
			filepath.Join(home, ".ftlc", "bin", "ftlc"),
		} {
			if isExecFile(cand) {
				return cand, nil
			}
		}
	}
	return "", ErrFTLCNotFound
}

func isExecFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir() && (info.Mode().Perm()&0o111 != 0)
}

// BuildOptions configures `ftlc` compilation, diagnostic mapping, and receipt generation.
type BuildOptions struct {
	FTLCPath          string
	OutputPath        string
	CSourcePath       string
	ReceiptPath       string
	Debug             bool   // emit DWARF with Kuda source locations
	OptLevel          string // defaults to -O3, or -O0 with Debug
	March             string // e.g. "native", "haswell"
	WarningsAsErrors  *bool  // defaults to true when nil
	NoCache           bool
	ExtraFlags        []string
	EmitOptions       *Options
	VerifyAssertFacts bool
	SourceBytes       []byte // optional original `.kd` source for taproot/diag.Render
}

// BuildResult captures the compiled static ELF, `ftlc --facts` receipt, and mapped diagnostics.
type BuildResult struct {
	BinaryPath          string
	BinarySize          int64
	CSource             string
	CSourcePath         string
	SourceSHA256        string
	FactsRaw            []byte
	Facts               []ir.FtlcFact
	Receipt             *ir.Receipt
	ReceiptPath         string
	CompileTime         time.Duration
	Diagnostics         []diag.Diagnostic
	RenderedDiagnostics []string
	AllZeroAlloc        bool
	UserFuncCount       int
	FuncNames           map[string]string
}

// RunResult captures native execution output and resource usage for a built ELF.
type RunResult struct {
	Build        *BuildResult
	ExitCode     int
	Stdout       string
	Stderr       string
	Duration     time.Duration
	PeakRSSBytes int64
}

// DiffOptResult captures `ftlc --diff-opt` (-O0 vs -O3) differential verification results.
type DiffOptResult struct {
	Agreed      bool
	Output      string
	Duration    time.Duration
	CSourcePath string
}

// Build emits C23 for mod, compiles it to a static ELF with `ftlc -std=gnu23 -O3 -Wall -Wextra --facts`,
// parses any JSON diagnostics back into Kuda `taproot/diag` spans, and merges `ftlc --facts`
// into `ir.Receipt` (`.kdreceipt.json`).
func Build(ctx context.Context, mod *ir.Module, opts BuildOptions) (*BuildResult, error) {
	if mod == nil {
		return nil, fmt.Errorf("emit/c23: nil module")
	}
	emitOpts := DefaultOptions()
	if opts.EmitOptions != nil {
		emitOpts = *opts.EmitOptions
	}
	if opts.Debug {
		emitOpts.Debug = true
		emitOpts.EmitLineDirectives = true
	}
	emitted, err := Emit(mod, emitOpts)
	if err != nil {
		return nil, err
	}

	res, err := compileCSource(ctx, emitted.Source, mod, emitted.FuncNames, opts)
	if res != nil {
		res.SourceSHA256 = emitted.SourceSHA256
		res.FuncNames = emitted.FuncNames
	}
	return res, err
}

// BuildCSource compiles raw or pre-emitted `#line`-mapped C23 source via `ftlc`,
// returning parsed `taproot/diag` diagnostics and `ftlc --facts` telemetry.
func BuildCSource(ctx context.Context, cSource string, opts BuildOptions) (*BuildResult, error) {
	return compileCSource(ctx, cSource, nil, nil, opts)
}

func compileCSource(ctx context.Context, cSource string, mod *ir.Module, funcNames map[string]string, opts BuildOptions) (*BuildResult, error) {
	ftlcBin := strings.TrimSpace(opts.FTLCPath)
	if ftlcBin == "" {
		var ferr error
		ftlcBin, ferr = FindFTLC()
		if ferr != nil {
			return nil, ferr
		}
	}

	tmpDir, err := os.MkdirTemp("", "kuda-c23-*")
	if err != nil {
		return nil, fmt.Errorf("emit/c23: create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	cPath := opts.CSourcePath
	if cPath == "" {
		cPath = filepath.Join(tmpDir, "module.c")
	} else {
		if err := os.MkdirAll(filepath.Dir(cPath), 0o755); err != nil {
			return nil, fmt.Errorf("emit/c23: mkdir for c source: %w", err)
		}
	}
	if err := os.WriteFile(cPath, []byte(cSource), 0o644); err != nil {
		return nil, fmt.Errorf("emit/c23: write c source: %w", err)
	}

	outPath := opts.OutputPath
	if outPath == "" {
		return nil, fmt.Errorf("emit/c23: BuildOptions.OutputPath is required")
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return nil, fmt.Errorf("emit/c23: mkdir for output: %w", err)
	}
	factsPath := filepath.Join(tmpDir, "module.facts.json")

	optLevel := strings.TrimSpace(opts.OptLevel)
	if optLevel == "" {
		optLevel = "-O3"
		if opts.Debug {
			optLevel = "-O0"
		}
	}
	werror := true
	if opts.WarningsAsErrors != nil {
		werror = *opts.WarningsAsErrors
	}

	args := []string{"-std=gnu23", optLevel, "-ffp-contract=off", "-Wall", "-Wextra"}
	if opts.Debug {
		args = append(args, "-g")
	}
	if werror {
		args = append(args, "-Werror")
	}
	if opts.NoCache {
		args = append(args, "--cache=off")
	}
	if strings.TrimSpace(opts.March) != "" {
		args = append(args, "-march="+strings.TrimSpace(opts.March))
	}
	args = append(args, "--diagnostics-format=json", "--facts="+factsPath)
	args = append(args, opts.ExtraFlags...)
	args = append(args, cPath, "-o", outPath)

	t0 := time.Now()
	cmd := exec.CommandContext(ctx, ftlcBin, args...)
	var stdoutBuf, stderrBuf bytes.Buffer
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf
	runErr := cmd.Run()
	compileDur := time.Since(t0)

	combined := append(stdoutBuf.Bytes(), stderrBuf.Bytes()...)
	diags, rendered := ParseFTLCDiagnostics(combined, opts.SourceBytes)

	res := &BuildResult{
		BinaryPath:          outPath,
		CSource:             cSource,
		CSourcePath:         cPath,
		CompileTime:         compileDur,
		Diagnostics:         diags,
		RenderedDiagnostics: rendered,
	}

	if runErr != nil {
		detail := strings.TrimSpace(string(combined))
		if len(rendered) > 0 {
			detail = strings.Join(rendered, "\n")
		}
		return res, fmt.Errorf("emit/c23: ftlc compile failed: %w\n%s", runErr, detail)
	}

	if info, serr := os.Stat(outPath); serr == nil {
		res.BinarySize = info.Size()
	}

	factsRaw, ferr := os.ReadFile(factsPath)
	if ferr == nil {
		res.FactsRaw = factsRaw
		parsed, allZero, userCount, perr := ParseFTLCFactsDetailed(factsRaw)
		if perr != nil {
			return res, fmt.Errorf("emit/c23: parse ftlc facts: %w", perr)
		}
		res.Facts = parsed
		res.AllZeroAlloc = allZero
		res.UserFuncCount = userCount

		if mod != nil {
			targetLabel := "c23-ftlc" + optLevel
			rec := ir.BuildReceipt(mod, targetLabel)
			normalized := remapFactsToKudaNames(parsed, funcNames)
			rec.MergeFtlcFacts(normalized)
			res.Receipt = rec

			if opts.ReceiptPath != "" {
				if err := os.MkdirAll(filepath.Dir(opts.ReceiptPath), 0o755); err != nil {
					return res, fmt.Errorf("emit/c23: mkdir for receipt: %w", err)
				}
				recBytes, merr := rec.MarshalJSONIndent()
				if merr != nil {
					return res, fmt.Errorf("emit/c23: marshal receipt: %w", merr)
				}
				if werr := os.WriteFile(opts.ReceiptPath, recBytes, 0o644); werr != nil {
					return res, fmt.Errorf("emit/c23: write receipt: %w", werr)
				}
				res.ReceiptPath = opts.ReceiptPath
			}

			if opts.VerifyAssertFacts {
				if assertErrs := rec.VerifyAssertFacts(mod); len(assertErrs) > 0 {
					msgs := make([]string, len(assertErrs))
					for i, ae := range assertErrs {
						msgs[i] = ae.Error()
					}
					return res, fmt.Errorf("emit/c23: @assert_fact verification failed:\n  %s", strings.Join(msgs, "\n  "))
				}
			}
		}
	}

	return res, nil
}

// Run compiles mod to a temporary static ELF and executes it natively, capturing
// stdout, stderr, exit code, wall duration, and child PeakRSSBytes.
func Run(ctx context.Context, mod *ir.Module, opts BuildOptions, args ...string) (*RunResult, error) {
	tmpDir, err := os.MkdirTemp("", "kuda-run-*")
	if err != nil {
		return nil, fmt.Errorf("emit/c23: run tempdir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	if opts.OutputPath == "" {
		opts.OutputPath = filepath.Join(tmpDir, "kuda_app")
	}
	buildRes, err := Build(ctx, mod, opts)
	if err != nil {
		return &RunResult{Build: buildRes}, err
	}

	cmd := exec.CommandContext(ctx, buildRes.BinaryPath, args...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf

	t0 := time.Now()
	runErr := cmd.Run()
	dur := time.Since(t0)

	rr := &RunResult{
		Build:    buildRes,
		Stdout:   outBuf.String(),
		Stderr:   errBuf.String(),
		Duration: dur,
	}
	if cmd.ProcessState != nil {
		rr.ExitCode = cmd.ProcessState.ExitCode()
		rr.PeakRSSBytes = peakRSSBytes(cmd.ProcessState)
	}
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			return rr, nil
		}
		return rr, fmt.Errorf("emit/c23: run binary: %w", runErr)
	}
	return rr, nil
}

// DiffOpt emits C23 for mod and runs `ftlc --diff-opt <cPath> [args...]` to verify
// that -O0 and -O3 binaries produce identical output and exit status (UB oracle).
func DiffOpt(ctx context.Context, mod *ir.Module, opts BuildOptions, args ...string) (*DiffOptResult, error) {
	if mod == nil {
		return nil, fmt.Errorf("emit/c23: nil module")
	}
	ftlcBin := strings.TrimSpace(opts.FTLCPath)
	if ftlcBin == "" {
		var ferr error
		ftlcBin, ferr = FindFTLC()
		if ferr != nil {
			return nil, ferr
		}
	}
	emitOpts := DefaultOptions()
	if opts.EmitOptions != nil {
		emitOpts = *opts.EmitOptions
	}
	emitted, err := Emit(mod, emitOpts)
	if err != nil {
		return nil, err
	}

	tmpDir, err := os.MkdirTemp("", "kuda-diffopt-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	cPath := opts.CSourcePath
	if cPath == "" {
		cPath = filepath.Join(tmpDir, "diffopt.c")
	}
	if err := os.WriteFile(cPath, []byte(emitted.Source), 0o644); err != nil {
		return nil, err
	}

	cmdArgs := []string{"-std=gnu23", "-Wall", "-Wextra", "--diff-opt", cPath}
	cmdArgs = append(cmdArgs, args...)

	t0 := time.Now()
	cmd := exec.CommandContext(ctx, ftlcBin, cmdArgs...)
	out, runErr := cmd.CombinedOutput()
	dur := time.Since(t0)

	outStr := strings.TrimSpace(string(out))
	agreed := runErr == nil && strings.Contains(outStr, "agree")
	res := &DiffOptResult{
		Agreed:      agreed,
		Output:      outStr,
		Duration:    dur,
		CSourcePath: cPath,
	}
	if runErr != nil {
		return res, fmt.Errorf("emit/c23: ftlc --diff-opt failed: %w\n%s", runErr, outStr)
	}
	return res, nil
}

type ftlcJSONDiag struct {
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Col      int    `json:"col"`
	Message  string `json:"message"`
	Notes    []struct {
		File    string `json:"file"`
		Line    int    `json:"line"`
		Col     int    `json:"col"`
		Message string `json:"message"`
	} `json:"notes"`
	Fixits []struct {
		Message string `json:"message"`
		Text    string `json:"text"`
	} `json:"fixits"`
}

// ParseFTLCDiagnostics parses newline-delimited JSON objects emitted by
// `ftlc --diagnostics-format=json` into structured `taproot/diag.Diagnostic` values
// anchored back to the `#line`-mapped `.kd` source line/column.
func ParseFTLCDiagnostics(raw []byte, srcBytes []byte) ([]diag.Diagnostic, []string) {
	var diags []diag.Diagnostic
	var rendered []string

	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var fd ftlcJSONDiag
		if err := json.Unmarshal([]byte(line), &fd); err != nil {
			continue
		}
		if fd.Message == "" && fd.Kind == "" {
			continue
		}

		sev := diag.SeverityError
		switch strings.ToLower(fd.Severity) {
		case "warning":
			sev = diag.SeverityWarning
		case "note", "info":
			sev = diag.SeverityInfo
		}

		code := "KD9000"
		if fd.Kind != "" {
			code = "FTLC[" + fd.Kind + "]"
		}
		msg := fd.Message
		if fd.File != "" {
			msg = fmt.Sprintf("%s (%s)", fd.Message, fd.File)
		}
		var hints []string
		for _, n := range fd.Notes {
			if n.Message != "" {
				hints = append(hints, n.Message)
			}
		}
		for _, fx := range fd.Fixits {
			if fx.Message != "" {
				hints = append(hints, fx.Message)
			} else if fx.Text != "" {
				hints = append(hints, "suggested fix: "+fx.Text)
			}
		}
		d := diag.Diagnostic{
			Code:     code,
			Severity: sev,
			Line:     fd.Line,
			Col:      fd.Col,
			Message:  msg,
			Hint:     strings.Join(hints, "; "),
		}
		diags = append(diags, d)
		rendered = append(rendered, strings.TrimRight(diag.Render(srcBytes, d), "\n"))
	}
	return diags, rendered
}

type rawFtlcSite struct {
	Callee string `json:"callee"`
	What   string `json:"what"`
	At     string `json:"at"`
	Line   int    `json:"line"`
	Reason string `json:"reason"`
}

func (s *rawFtlcSite) toIR() *ir.FactSite {
	if s == nil {
		return nil
	}
	line := s.Line
	if line == 0 && s.At != "" {
		line = parseAtLine(s.At)
	}
	callee := s.Callee
	if callee == "" {
		callee = s.What
	}
	reason := s.Reason
	if reason == "" && s.What != "" && s.Callee != "" {
		reason = s.What
	}
	return &ir.FactSite{
		Callee: callee,
		Line:   line,
		Reason: reason,
	}
}

func parseAtLine(at string) int {
	idx := strings.LastIndexByte(at, ':')
	if idx < 0 || idx+1 >= len(at) {
		return 0
	}
	n, err := strconv.Atoi(at[idx+1:])
	if err != nil {
		return 0
	}
	return n
}

// ParseFTLCFactsDetailed parses `ftlc --facts` JSON (object or array format),
// populates `ir.FtlcFact` records with line/callee attribution, and reports whether
// all non-runtime functions satisfy `allocates == null`.
func ParseFTLCFactsDetailed(data []byte) (facts []ir.FtlcFact, allZeroAlloc bool, userFuncCount int, err error) {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return nil, true, 0, nil
	}

	type rawFunc struct {
		Name       string          `json:"name"`
		Shown      string          `json:"shown"`
		At         string          `json:"at"`
		Runtime    bool            `json:"runtime"`
		IRBefore   int             `json:"ir_before"`
		IRAfter    int             `json:"ir_after"`
		CodeBytes  int             `json:"code_bytes"`
		FrameBytes int             `json:"frame_bytes"`
		SpillSlots int             `json:"spill_slots"`
		Inlined    []rawFtlcSite   `json:"inlined"`
		MayThrow   *rawFtlcSite    `json:"may_throw"`
		Allocates  *rawFtlcSite    `json:"allocates"`
		Syscall    json.RawMessage `json:"syscall"`
		Loops      []ir.LoopFact   `json:"loops"`
	}

	var rawFuncs []rawFunc
	if strings.HasPrefix(trimmed, "[") {
		if uerr := json.Unmarshal(data, &rawFuncs); uerr != nil {
			return nil, false, 0, uerr
		}
	} else {
		var wrap struct {
			Functions []rawFunc `json:"functions"`
		}
		if uerr := json.Unmarshal(data, &wrap); uerr != nil {
			return nil, false, 0, uerr
		}
		rawFuncs = wrap.Functions
	}

	allZeroAlloc = true
	facts = make([]ir.FtlcFact, 0, len(rawFuncs))
	for _, rf := range rawFuncs {
		if !rf.Runtime {
			userFuncCount++
			if rf.Allocates != nil {
				allZeroAlloc = false
			}
		}
		inl := make([]ir.FactSite, 0, len(rf.Inlined))
		for i := range rf.Inlined {
			if site := rf.Inlined[i].toIR(); site != nil {
				inl = append(inl, *site)
			}
		}
		loops := make([]ir.LoopFact, len(rf.Loops))
		for i, lp := range rf.Loops {
			if lp.Line == 0 && lp.At != "" {
				lp.Line = parseAtLine(lp.At)
			}
			loops[i] = lp
		}
		facts = append(facts, ir.FtlcFact{
			Name:       rf.Name,
			IRBefore:   rf.IRBefore,
			IRAfter:    rf.IRAfter,
			CodeBytes:  rf.CodeBytes,
			FrameBytes: rf.FrameBytes,
			SpillSlots: rf.SpillSlots,
			Inlined:    inl,
			MayThrow:   rf.MayThrow.toIR(),
			Allocates:  rf.Allocates.toIR(),
			Syscall:    rf.Syscall,
			Loops:      loops,
		})
	}
	return facts, allZeroAlloc, userFuncCount, nil
}

func remapFactsToKudaNames(facts []ir.FtlcFact, funcNames map[string]string) []ir.FtlcFact {
	if len(funcNames) == 0 {
		return facts
	}
	cToKuda := make(map[string]string, len(funcNames))
	kudaKnown := make(map[string]bool, len(funcNames))
	for lcName, cName := range funcNames {
		cToKuda[cName] = lcName
		kudaKnown[lcName] = true
	}
	// Place facts for declared module functions before auxiliary/runtime symbols so
	// ir.Receipt.MergeFtlcFacts updates existing entries before any slice append.
	matched := make([]ir.FtlcFact, 0, len(funcNames))
	extra := make([]ir.FtlcFact, 0, len(facts))
	for _, f := range facts {
		if lcName, ok := cToKuda[f.Name]; ok {
			f.Name = lcName
			matched = append(matched, f)
		} else if kudaKnown[f.Name] {
			matched = append(matched, f)
		} else {
			extra = append(extra, f)
		}
	}
	return append(matched, extra...)
}
