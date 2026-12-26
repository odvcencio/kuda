package c23parser

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/taproot/walk"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/ir"
)

// ErrFTLCNotFound is returned when the ftlc compiler cannot be found via
// Options.FTLCPath, $FTLC, PATH, or ~/.local/bin/ftlc.
var ErrFTLCNotFound = errors.New("ftlc compiler not found")

// Options configures C23 batch parser emission, `ftlc -O3 --facts` compilation,
// zero-allocation fact verification, and differential S-expression parity testing.
type Options struct {
	OutDir      string
	Language    *gts.Language // defaults to grammar.Language() (`kuda.bin`)
	FTLCPath    string        // optional explicit path to ftlc
	NativeArch  bool          // pass -march=native to ftlc
	Samples     []Sample      // defaults to DefaultKudaCorpus() (100 .kd programs)
	SkipParity  bool          // skip running the differential parity gate after compiling
	KeepCorpus  bool          // keep materialized corpus/*.kd files in OutDir after parity
}

// FactsAudit summarizes the `ftlc --facts` optimizer & zero-allocation verification
// across all `gts_*` C23 parser engine functions.
type FactsAudit struct {
	TotalBinaryFunctions      int           `json:"total_binary_functions"`
	EngineFunctions           int           `json:"engine_functions"`
	AllocatingEngineFunctions []string      `json:"allocating_engine_functions,omitempty"`
	SyscallEngineFunctions    []string      `json:"syscall_engine_functions,omitempty"`
	EngineCodeBytes           int           `json:"engine_code_bytes"`
	TotalInlinedCallsites     int           `json:"total_inlined_callsites"`
	EngineFacts               []ir.FtlcFact `json:"engine_facts,omitempty"`
}

// ParityResult records the differential S-expression & FieldMap parity run
// comparing gotreesitter (internal/ccore) against the compiled C23 batch parser.
type ParityResult struct {
	TotalFiles         int     `json:"total_files"`
	MatchedFiles       int     `json:"matched_files"`
	SExprTotalBytes    int     `json:"sexpr_total_bytes"`
	TaprootNamedDecls  int     `json:"taproot_named_decls"`
	C23FieldNamedDecls int     `json:"c23_field_named_decls"`
	GoSExprSHA256      string  `json:"go_sexpr_sha256"`
	C23SExprSHA256     string  `json:"c23_sexpr_sha256"`
	ElapsedMs          float64 `json:"elapsed_ms"`
}

// BenchResult records sustained batch CST parsing throughput from `--bench`.
type BenchResult struct {
	Engine           string  `json:"engine"`
	WithSExpr        bool    `json:"with_sexpr"`
	Iters            int     `json:"iters"`
	CorpusFiles      int     `json:"corpus_files"`
	CorpusBytes      int     `json:"corpus_bytes"`
	TotalFilesParsed float64 `json:"total_files_parsed"`
	TotalBytesParsed float64 `json:"total_bytes_parsed"`
	ElapsedMs        float64 `json:"elapsed_ms"`
	MBPerSec         float64 `json:"mb_per_sec"`
	FilesPerSec      float64 `json:"files_per_sec"`
	TotalCSTNodes    uint64  `json:"total_cst_nodes"`
	SExprBytes       uint64  `json:"sexpr_bytes"`
	ArenaPeakBytes   int     `json:"arena_peak_bytes"`
}

// BuildResult summarizes an end-to-end Stage-2 C23 batch parser build and audit.
type BuildResult struct {
	SourcePath  string        `json:"source_path"`
	BinaryPath  string        `json:"binary_path"`
	FactsPath   string        `json:"facts_path"`
	SourceBytes int           `json:"source_bytes"`
	BinaryBytes int           `json:"binary_bytes"`
	CompileMs   float64       `json:"compile_ms"`
	TableStats  TableStats    `json:"table_stats"`
	Facts       FactsAudit    `json:"facts"`
	Parity      *ParityResult `json:"parity,omitempty"`
}

// FindFTLC locates the `ftlc` C23 compiler binary.
func FindFTLC(explicit string) (string, error) {
	candidates := []string{explicit, os.Getenv("FTLC")}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if c == "none" {
			return "", ErrFTLCNotFound
		}
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, nil
		}
	}
	if p, err := exec.LookPath("ftlc"); err == nil {
		return p, nil
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cand := filepath.Join(home, ".local", "bin", "ftlc")
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand, nil
		}
	}
	return "", ErrFTLCNotFound
}

// AuditFacts parses `ftlc --facts` JSON bytes via ir.ParseFtlcFacts and verifies
// that zero `gts_*` parser/lexer/CST/field/S-expr engine functions allocate heap
// memory or invoke system calls.
func AuditFacts(factsJSON []byte) (FactsAudit, error) {
	facts, err := ir.ParseFtlcFacts(factsJSON)
	if err != nil {
		return FactsAudit{}, err
	}
	audit := FactsAudit{
		TotalBinaryFunctions: len(facts),
	}
	for _, f := range facts {
		audit.TotalInlinedCallsites += len(f.Inlined)
		if !strings.HasPrefix(f.Name, "gts_") {
			continue
		}
		audit.EngineFunctions++
		audit.EngineCodeBytes += f.CodeBytes
		audit.EngineFacts = append(audit.EngineFacts, f)
		if f.Allocates != nil {
			audit.AllocatingEngineFunctions = append(audit.AllocatingEngineFunctions, f.Name)
		}
		sys := strings.TrimSpace(string(f.Syscall))
		if sys != "" && sys != "null" && sys != "false" {
			audit.SyscallEngineFunctions = append(audit.SyscallEngineFunctions, f.Name)
		}
	}
	if audit.EngineFunctions == 0 {
		return audit, fmt.Errorf("ftlc facts contained 0 gts_* engine functions")
	}
	if len(audit.AllocatingEngineFunctions) > 0 {
		return audit, fmt.Errorf("engine functions unexpectedly allocate on heap: %v", audit.AllocatingEngineFunctions)
	}
	if len(audit.SyscallEngineFunctions) > 0 {
		return audit, fmt.Errorf("engine functions unexpectedly invoke syscalls: %v", audit.SyscallEngineFunctions)
	}
	return audit, nil
}

// EmitAndVerify generates the standalone C23 parser source, compiles it with
// `ftlc -std=gnu23 -O3 -Wall -Wextra --facts`, verifies zero engine heap
// allocations/syscalls, and runs the 100% differential CST S-expression parity gate.
func EmitAndVerify(opts Options) (*BuildResult, error) {
	if opts.OutDir == "" {
		return nil, fmt.Errorf("Options.OutDir is required")
	}
	lang := opts.Language
	if lang == nil {
		var err error
		lang, err = grammar.Language()
		if err != nil {
			return nil, fmt.Errorf("load default kuda language: %w", err)
		}
	}
	ftlcBin, err := FindFTLC(opts.FTLCPath)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(opts.OutDir, 0o755); err != nil {
		return nil, fmt.Errorf("mkdir %s: %w", opts.OutDir, err)
	}

	c23Code, tstats, err := Emit(lang)
	if err != nil {
		return nil, fmt.Errorf("emit C23 parser: %w", err)
	}

	prefix := lang.Name
	if prefix == "" {
		prefix = "kuda"
	}
	srcPath := filepath.Join(opts.OutDir, prefix+"_c23_parse.c")
	binPath := filepath.Join(opts.OutDir, prefix+"_c23_parse")
	factsPath := filepath.Join(opts.OutDir, prefix+"_c23_parse_facts.json")

	if err := os.WriteFile(srcPath, []byte(c23Code), 0o644); err != nil {
		return nil, fmt.Errorf("write %s: %w", srcPath, err)
	}

	args := []string{
		"--cache=off",
		"-std=gnu23",
		"-O3",
		"-Wall",
		"-Wextra",
		"--facts=" + factsPath,
		"-o", binPath,
		srcPath,
	}
	if opts.NativeArch {
		args = append([]string{"--cache=off", "-std=gnu23", "-O3", "-march=native", "-Wall", "-Wextra", "--facts=" + factsPath, "-o", binPath}, srcPath)
	}

	t0 := time.Now()
	out, err := exec.Command(ftlcBin, args...).CombinedOutput()
	compileMs := float64(time.Since(t0).Microseconds()) / 1000.0
	if err != nil {
		return nil, fmt.Errorf("ftlc compile failed: %w\n%s", err, string(out))
	}
	if trimmed := strings.TrimSpace(string(out)); trimmed != "" {
		return nil, fmt.Errorf("ftlc emitted warnings:\n%s", trimmed)
	}

	binInfo, err := os.Stat(binPath)
	if err != nil {
		return nil, fmt.Errorf("stat compiled binary: %w", err)
	}
	factsBytes, err := os.ReadFile(factsPath)
	if err != nil {
		return nil, fmt.Errorf("read facts %s: %w", factsPath, err)
	}
	factsAudit, err := AuditFacts(factsBytes)
	if err != nil {
		return nil, fmt.Errorf("audit ftlc facts: %w", err)
	}

	res := &BuildResult{
		SourcePath:  srcPath,
		BinaryPath:  binPath,
		FactsPath:   factsPath,
		SourceBytes: len(c23Code),
		BinaryBytes: int(binInfo.Size()),
		CompileMs:   compileMs,
		TableStats:  tstats,
		Facts:       factsAudit,
	}

	if !opts.SkipParity {
		samples := opts.Samples
		if len(samples) == 0 {
			samples = DefaultKudaCorpus()
		}
		corpusDir := filepath.Join(opts.OutDir, "corpus")
		if err := os.MkdirAll(corpusDir, 0o755); err != nil {
			return nil, fmt.Errorf("mkdir corpus: %w", err)
		}
		if !opts.KeepCorpus {
			defer os.RemoveAll(corpusDir)
		}
		for _, s := range samples {
			if err := os.WriteFile(filepath.Join(corpusDir, s.Name), s.Source, 0o644); err != nil {
				return nil, fmt.Errorf("write sample %s: %w", s.Name, err)
			}
		}
		parity, err := VerifyDirectory(lang, binPath, corpusDir)
		if err != nil {
			return nil, err
		}
		res.Parity = parity
	}

	return res, nil
}

// VerifyDirectory parses every `.kd` (or `.p9`) file in dir with both
// gotreesitter (`internal/ccore`) and the compiled standalone C23 parser binary,
// asserting zero parse errors, 100% byte-for-byte S-expression equality, and
// `FieldMap` declaration query parity against `taproot/walk`.
func VerifyDirectory(lang *gts.Language, binaryPath, dir string) (*ParityResult, error) {
	if lang == nil {
		var err error
		lang, err = grammar.Language()
		if err != nil {
			return nil, err
		}
	}
	t0 := time.Now()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("readdir %s: %w", dir, err)
	}
	var paths []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if strings.HasSuffix(e.Name(), ".kd") || strings.HasSuffix(e.Name(), ".p9") {
			paths = append(paths, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(paths)
	if len(paths) == 0 {
		return nil, fmt.Errorf("no .kd files found in %s", dir)
	}

	cmdArgs := append([]string{"--batch-sexpr"}, paths...)
	c23Out, err := exec.Command(binaryPath, cmdArgs...).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("c23 batch parser failed: %w\n%s", err, string(c23Out))
	}
	c23Map, err := parseBatchSExprOutput(c23Out)
	if err != nil {
		return nil, err
	}

	parser := gts.NewParser(lang)
	goHasher := sha256.New()
	c23Hasher := sha256.New()
	matched := 0
	sexprBytes := 0
	lastNamedDecls := 0

	for idx, p := range paths {
		src, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", p, err)
		}
		tree, err := parser.ParseStrict(src)
		if err != nil {
			return nil, fmt.Errorf("gotreesitter ParseStrict failed on %s: %w", filepath.Base(p), err)
		}
		root := tree.RootNode()
		if root == nil || root.HasError() || root.HasErrorOrMissing() || tree.ParseStoppedEarly() {
			var sexpr string
			if root != nil {
				sexpr = root.SExpr(lang)
			}
			tree.Release()
			return nil, fmt.Errorf("gotreesitter produced error/missing CST on %s: %s", filepath.Base(p), sexpr)
		}

		if idx == len(paths)-1 {
			w := walk.NewWalker(lang, src)
			for ci := 0; ci < root.ChildCount(); ci++ {
				ch := root.Child(ci)
				target := ch
				if inner := w.Field(ch, "decl"); inner != nil {
					target = inner
				}
				if w.Field(target, "name") != nil {
					lastNamedDecls++
				}
			}
		}

		goSExpr := root.SExpr(lang)
		tree.Release()

		c23SExpr, ok := c23Map[p]
		if !ok {
			return nil, fmt.Errorf("missing C23 S-expression output for %s", p)
		}

		_, _ = goHasher.Write([]byte(goSExpr))
		_, _ = goHasher.Write([]byte{'\n'})
		_, _ = c23Hasher.Write([]byte(c23SExpr))
		_, _ = c23Hasher.Write([]byte{'\n'})

		if goSExpr != c23SExpr {
			pos := firstDiffIndex(goSExpr, c23SExpr)
			return nil, fmt.Errorf("S-expression parity mismatch on %s at byte %d:\n  gotreesitter: %s\n  c23_parser:   %s",
				filepath.Base(p), pos, excerpt(goSExpr, pos), excerpt(c23SExpr, pos))
		}
		matched++
		sexprBytes += len(goSExpr)
	}

	// Verify FieldMap lookup parity on the final (largest) file
	lastPath := paths[len(paths)-1]
	fcOut, err := exec.Command(binaryPath, "--field-check", lastPath).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("c23 --field-check failed on %s: %w (%s)", filepath.Base(lastPath), err, string(fcOut))
	}
	var fc struct {
		RootChildren int `json:"root_children"`
		NamedDecls   int `json:"named_decls"`
		FnWithBody   int `json:"fn_with_body"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(fcOut), &fc); err != nil {
		return nil, fmt.Errorf("unmarshal --field-check output: %w (%s)", err, string(fcOut))
	}
	if fc.NamedDecls != lastNamedDecls {
		return nil, fmt.Errorf("FieldMap parity mismatch on %s: taproot/walk=%d vs C23=%d",
			filepath.Base(lastPath), lastNamedDecls, fc.NamedDecls)
	}

	return &ParityResult{
		TotalFiles:         len(paths),
		MatchedFiles:       matched,
		SExprTotalBytes:    sexprBytes,
		TaprootNamedDecls:  lastNamedDecls,
		C23FieldNamedDecls: fc.NamedDecls,
		GoSExprSHA256:      hex.EncodeToString(goHasher.Sum(nil)),
		C23SExprSHA256:     hex.EncodeToString(c23Hasher.Sum(nil)),
		ElapsedMs:          float64(time.Since(t0).Microseconds()) / 1000.0,
	}, nil
}

// RunBench invokes `<binaryPath> --bench <iters>` across `.kd` files in dir.
func RunBench(binaryPath, dir string, iters int, withSExpr bool) (*BenchResult, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, e := range entries {
		if !e.IsDir() && (strings.HasSuffix(e.Name(), ".kd") || strings.HasSuffix(e.Name(), ".p9")) {
			paths = append(paths, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(paths)
	if len(paths) == 0 {
		return nil, fmt.Errorf("no .kd files in %s", dir)
	}
	args := []string{"--bench", fmt.Sprintf("%d", iters)}
	if withSExpr {
		args = append(args, "--with-sexpr")
	}
	args = append(args, paths...)
	out, err := exec.Command(binaryPath, args...).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("c23 --bench failed: %w\n%s", err, string(out))
	}
	var res BenchResult
	if err := json.Unmarshal(bytes.TrimSpace(out), &res); err != nil {
		return nil, fmt.Errorf("unmarshal bench output: %w (%s)", err, string(out))
	}
	return &res, nil
}

func parseBatchSExprOutput(out []byte) (map[string]string, error) {
	res := make(map[string]string)
	trimmed := strings.TrimRight(string(out), "\n")
	if trimmed == "" {
		return res, nil
	}
	lines := strings.Split(trimmed, "\n")
	for i := 0; i < len(lines); i += 2 {
		hdr := lines[i]
		if !strings.HasPrefix(hdr, "=== ") || !strings.HasSuffix(hdr, " ===") {
			return nil, fmt.Errorf("unexpected C23 batch header line %d: %q", i, hdr)
		}
		path := strings.TrimSuffix(strings.TrimPrefix(hdr, "=== "), " ===")
		if i+1 >= len(lines) {
			return nil, fmt.Errorf("missing sexpr line after %q", hdr)
		}
		res[path] = lines[i+1]
	}
	return res, nil
}

func firstDiffIndex(a, b string) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}

func excerpt(s string, pos int) string {
	lo := pos - 60
	if lo < 0 {
		lo = 0
	}
	hi := pos + 100
	if hi > len(s) {
		hi = len(s)
	}
	return s[lo:hi]
}
