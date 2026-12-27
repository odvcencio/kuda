package corpus

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	gts "github.com/odvcencio/gotreesitter"
	gc "github.com/odvcencio/gotreesitter/grammars/c"
	gcsv "github.com/odvcencio/gotreesitter/grammars/csv"
	gdot "github.com/odvcencio/gotreesitter/grammars/dot"
	ggraphql "github.com/odvcencio/gotreesitter/grammars/graphql"
	gini "github.com/odvcencio/gotreesitter/grammars/ini"
	gjson "github.com/odvcencio/gotreesitter/grammars/json"
	gjson5 "github.com/odvcencio/gotreesitter/grammars/json5"
	"github.com/odvcencio/kuda/bootstrap/ddc"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/ir"
)

const (
	fnvOffset64 uint64 = 14695981039346656037
	fnvPrime64  uint64 = 1099511628211
)

// driverKD compiles alongside pure-Kuda `kudac/gtsv3.kd`.
// It loads any GTSV3RAW grammar blob once and times pure in-memory parsing across
// N repetitions of each corpus file (excluding disk read and println latency).
const driverKD = `
// Outside the timed loop, emit every visible node, including punctuation.
// Depth in preorder captures the tree structure after folding hidden nodes.
func trace_tree(blob: []u8, id: u32, start: u32, alias_sym: u32, depth: u32) -> void {
    let idx: usize = id as usize
    var sym: u32 = cst_sym[idx] as u32
    var child_depth: u32 = depth
    if alias_sym != 0u32 {
        sym = alias_sym
    }
    if alias_sym != 0u32 || ((cst_flags[idx] as u32) & GTSV3_NODE_VISIBLE) != 0u32 {
        let begin: u32 = start + cst_pad[idx]
        eprintln("{} {} {} {}", depth, sym, begin, begin + cst_size[idx])
        child_depth = depth + 1u32
    }
    var pos: u32 = start
    var structural: u32 = 0u32
    var i: u32 = 0u32
    while i < cst_kids_len[idx] {
        let child: u32 = gtsv3_node_child(id, i)
        let ci: usize = child as usize
        var child_alias: u32 = 0u32
        if ((cst_flags[ci] as u32) & GTSV3_NODE_EXTRA) == 0u32 {
            if cst_sym[ci] != 0u16 {
                child_alias = alias_at(blob, cst_prod_id[idx], structural)
            }
            structural = structural + 1u32
        }
        trace_tree(blob, child, pos, child_alias, child_depth)
        pos = pos + cst_pad[ci] + cst_size[ci]
        i = i + 1u32
    }
}

func parse_bench_file(blob_raw: []u8, fpath: str, use_asi: bool, iters: u32) -> !i32 uses /fs:ro, /clock:ro {
    arena file_arena(262144) {
        let raw_src: []u8 = fs.read_file(file_arena, fpath)?
        var src: []u8 = raw_src
        if use_asi {
            src = asi_normalize(raw_src)
        }
        var res: ParseResult = gtsv3_parse(blob_raw, src)
        var t0: Duration = clock.mono_ns()
        var k: u32 = 0u32
        while k < iters {
            res = gtsv3_parse(blob_raw, src)
            k = k + 1u32
        }
        var t1: Duration = clock.mono_ns()
        var elapsed_ns: i64 = (t1 as i64) - (t0 as i64)
        if res.ok {
            trace_tree(blob_raw, res.root, 0u32, 0u32, 0u32)
        }
        println("OK={} ROOT={} NODES={} VIS={} NAMED={} ERR={} DIGEST={} PARSE_NS={} BYTES={}",
            res.ok, res.root_sym, res.node_count, res.visible_count,
            res.named_count, res.error_count, res.digest, elapsed_ns, raw_src.len)
    }
    return 0
}

pub func main() -> i32 uses /fs:ro, /clock:ro {
    if os.argc() < 3 {
        eprintln("usage: corpus_driver <blob> (lookup | <raw|asi> <iters> <file>...)")
        return 2
    }
    arena blob_arena(4194304) {
        let blob_path: str = os.argv(1)
        let mode_s: str = os.argv(2)
        let blob_raw: []u8 = fs.read_file(blob_arena, blob_path)?
        let rc: i32 = gtsv3_load(blob_raw)
        if rc != 0 {
            eprintln("gtsv3_load failed: {}", rc)
            return 3
        }
        if str.eq(mode_s, "lookup") {
            var state: u32 = 0u32
            while state <= g_state_count {
                println("{} {} {}", tbl_act_idx(blob_raw, state, 0u32),
                    tbl_act_idx(blob_raw, state, 1u32), tbl_act_idx(blob_raw, state, g_sym_count))
                state = state + 1u32
            }
            return 0
        }
        if os.argc() < 5 { return 2 }
        let use_asi: bool = str.eq(mode_s, "asi")
        let iters_opt: ?i64 = str.parse_i64(os.argv(3))
        var iters: u32 = 1u32
        if iters_opt.is_some() {
            let iv: i64 = iters_opt.unwrap_or(1)
            if iv > 0 {
                iters = iv as u32
            }
        }
        var fi: usize = 4usize
        while fi < os.argc() {
            let fpath: str = os.argv(fi)
            let _ok: i32 = parse_bench_file(blob_raw, fpath, use_asi, iters)?
            fi = fi + 1usize
        }
    }
    return 0
}
`

type parsedLine struct {
	ok       bool
	rootSym  uint32
	nodes    uint32
	vis      uint32
	named    uint32
	errs     uint32
	digest   uint64
	parseNS  int64
	rawBytes int64
}

func goCSTStats(lang *gts.Language, root *gts.Node, trace *bytes.Buffer) (vis, named uint32, digest uint64) {
	fnvByte := func(h uint64, b byte) uint64 {
		return (h ^ uint64(b)) * fnvPrime64
	}
	fnvU32 := func(h uint64, v uint32) uint64 {
		h = fnvByte(h, byte(v))
		h = fnvByte(h, byte(v>>8))
		h = fnvByte(h, byte(v>>16))
		h = fnvByte(h, byte(v>>24))
		return h
	}
	h := fnvOffset64
	var walk func(n *gts.Node, depth int)
	walk = func(n *gts.Node, depth int) {
		if n == nil {
			return
		}
		fmt.Fprintf(trace, "%d %d %d %d\n", depth, n.Symbol(), n.StartByte(), n.EndByte())
		vis++
		isNamed := n.IsNamed()
		if isNamed {
			named++
			h = fnvByte(h, '(')
			name := n.Type(lang)
			for i := 0; i < len(name); i++ {
				h = fnvByte(h, name[i])
			}
			h = fnvByte(h, '@')
			h = fnvU32(h, n.StartByte())
			h = fnvByte(h, ':')
			h = fnvU32(h, n.EndByte())
		}
		for i := 0; i < n.ChildCount(); i++ {
			walk(n.Child(i), depth+1)
		}
		if isNamed {
			h = fnvByte(h, ')')
		}
	}
	walk(root, 0)
	return vis, named, h
}

func parseDriverLine(line string) (parsedLine, error) {
	var p parsedLine
	fields := strings.Fields(line)
	if len(fields) < 9 {
		return p, fmt.Errorf("unexpected driver line: %q", line)
	}
	kv := make(map[string]string, len(fields))
	for _, f := range fields {
		k, v, ok := strings.Cut(f, "=")
		if !ok {
			return p, fmt.Errorf("malformed token %q in line %q", f, line)
		}
		kv[k] = v
	}
	p.ok = kv["OK"] == "true"
	parseU32 := func(k string) uint32 {
		v, _ := strconv.ParseUint(kv[k], 10, 32)
		return uint32(v)
	}
	p.rootSym = parseU32("ROOT")
	p.nodes = parseU32("NODES")
	p.vis = parseU32("VIS")
	p.named = parseU32("NAMED")
	p.errs = parseU32("ERR")
	p.digest, _ = strconv.ParseUint(kv["DIGEST"], 10, 64)
	p.parseNS, _ = strconv.ParseInt(kv["PARSE_NS"], 10, 64)
	p.rawBytes, _ = strconv.ParseInt(kv["BYTES"], 10, 64)
	return p, nil
}

func collectFiles(t *testing.T, pattern string) []string {
	t.Helper()
	matches, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatalf("glob %s: %v", pattern, err)
	}
	sort.Strings(matches)
	if len(matches) == 0 {
		t.Fatalf("no corpus files matched %s", pattern)
	}
	return matches
}

func loadKudaLanguage(t *testing.T) *gts.Language {
	t.Helper()
	lang, err := grammar.Language()
	if err != nil {
		t.Fatalf("grammar.Language(): %v", err)
	}
	return lang
}

func verifyPureParserFacts(t *testing.T, rawFacts []byte) int {
	t.Helper()
	facts, err := ir.ParseFtlcFacts(rawFacts)
	if err != nil {
		t.Fatalf("ParseFtlcFacts: %v", err)
	}
	byName := make(map[string]string, len(facts))
	for _, f := range facts {
		if f.Allocates != nil {
			t.Fatalf("function %s unexpectedly allocates on heap: %v", f.Name, f.Allocates)
		}
		byName[f.Name] = strings.TrimSpace(string(f.Syscall))
	}
	checked := 0
	for _, f := range facts {
		if strings.Contains(f.Name, "gtsv3_") || strings.Contains(f.Name, "scan_dfa") || strings.Contains(f.Name, "reduce_glr0") ||
			strings.Contains(f.Name, "tbl_act_idx") || strings.Contains(f.Name, "has_actions") {
			checked++
			cur := byName[f.Name]
			seen := make(map[string]bool)
			for cur != "" && cur != "null" && cur != "false" {
				var entry struct {
					Callee string `json:"callee"`
				}
				if err := json.Unmarshal([]byte(cur), &entry); err != nil || entry.Callee == "" {
					t.Fatalf("pure function %s invokes ambient syscall: %s", f.Name, cur)
				}
				if entry.Callee == "kd_trap" {
					break
				}
				if seen[entry.Callee] {
					t.Fatalf("cyclic syscall chain at %s -> %s", f.Name, entry.Callee)
				}
				seen[entry.Callee] = true
				cur = byName[entry.Callee]
			}
		}
	}
	if checked == 0 {
		t.Fatalf("expected pure gtsv3_* functions in ftlc facts")
	}
	return checked
}

func checkTableLookup(t *testing.T, driver string) {
	t.Helper()
	// Dense row, repeated symbols, invalid offset, truncated list, missing map.
	blob, err := ddc.EncodeGTSV3Raw(&gts.Language{
		SymbolCount: 2, StateCount: 5, LargeStateCount: 1,
		ParseTable:         [][]uint16{{4, 5}},
		SmallParseTableMap: []uint32{0, ^uint32(0), 10},
		SmallParseTable: []uint16{
			3, 0, 1, 1, 7, 1, 1, 8, 1, 1,
			1, 9, 2, 1,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "lookup.raw")
	run := func(data []byte) (string, error) {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.CommandContext(t.Context(), driver, path, "lookup").CombinedOutput()
		return string(out), err
	}
	const want = "4 5 0\n0 7 0\n" + "0 0 0\n0 0 0\n0 0 0\n0 0 0\n"
	if got, err := run(blob); err != nil || got != want {
		t.Fatalf("lookup got %q, want %q (err=%v)", got, want, err)
	}
	// Counts whose byte sizes would wrap to zero in 32-bit arithmetic.
	for _, tc := range []struct{ off, count uint32 }{
		{28, 1 << 30}, {72, 1 << 31}, {76, 1 << 30},
	} {
		bad := bytes.Clone(blob)
		binary.LittleEndian.PutUint32(bad[tc.off:], tc.count)
		if got, err := run(bad); err == nil || !strings.Contains(got, "gtsv3_load failed: -9") {
			t.Fatalf("bad section count at %d: %s (%v)", tc.off, got, err)
		}
	}
}

func TestMultiLanguageGotreesitterComparisonCorpus(t *testing.T) {
	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc not available: %v", err)
	}

	// Build pure-Kuda gtsv3.kd + generic benchmark driver once.
	gtsv3Path := filepath.Join("..", "kudac", "gtsv3.kd")
	srcKD, err := os.ReadFile(gtsv3Path)
	if err != nil {
		t.Fatalf("read gtsv3.kd: %v", err)
	}
	combined := append(append([]byte(nil), srcKD...), []byte(driverKD)...)
	mod, diags, err := frontend.Compile("corpus_driver.kd", combined)
	if err != nil {
		t.Fatalf("frontend.Compile(corpus_driver.kd) failed: %v (diags=%v)", err, diags)
	}
	tmpDir := t.TempDir()
	binPath := filepath.Join(tmpDir, "corpus_driver")
	cPath := filepath.Join(tmpDir, "corpus_driver.c")
	werror := true
	buildRes, err := c23.Build(context.Background(), mod, c23.BuildOptions{
		OutputPath:       binPath,
		CSourcePath:      cPath,
		OptLevel:         "-O3",
		NoCache:          true,
		WarningsAsErrors: &werror,
		SourceBytes:      combined,
	})
	if err != nil {
		t.Fatalf("ftlc build failed: %v", err)
	}
	pureChecked := verifyPureParserFacts(t, buildRes.FactsRaw)
	checkTableLookup(t, binPath)

	languages := []struct {
		name    string
		load    func() *gts.Language
		pattern string
	}{
		{"json", gjson.Language, "testdata/json/*.json"},
		{"ini", gini.Language, "testdata/ini/*.ini"},
		{"dot", gdot.Language, "testdata/dot/*.dot"},
		{"csv", gcsv.Language, "testdata/csv/*.csv"},
		{"json5", gjson5.Language, "testdata/json5/*.json5"},
		{"graphql", ggraphql.Language, "testdata/graphql/*.graphql"},
		{"c", gc.Language, "testdata/c/*.c"},
		{"kuda", func() *gts.Language { return loadKudaLanguage(t) }, "../examples/*.kd"},
	}

	const benchIters = 100
	nonKudaFiles := 0
	binInfo, _ := os.Stat(binPath)
	var binBytes int64
	if binInfo != nil {
		binBytes = binInfo.Size()
	}
	t.Logf("pure-Kuda gtsv3.kd verified zero-alloc & zero-syscall across %d parser funcs (ELF=%d B)", pureChecked, binBytes)
	t.Logf("%-6s %5s %8s %9s %10s %10s %11s %11s %8s", "LANG", "FILES", "BYTES", "PARITY", "GO_MiB/s", "KD_MiB/s", "GO_files/s", "KD_files/s", "SPEEDUP")

	for _, lc := range languages {
		files := collectFiles(t, lc.pattern)
		if len(files) < 12 {
			t.Fatalf("%s has only %d fixtures", lc.name, len(files))
		}
		if lc.name != "kuda" {
			nonKudaFiles += len(files)
		}
		lang := lc.load()
		if lang.ExternalScanner != nil {
			t.Fatalf("%s requires external scanner (expected pure DFA leaf grammar)", lc.name)
		}
		blob, err := ddc.EncodeGTSV3Raw(lang)
		if err != nil {
			t.Fatalf("EncodeGTSV3Raw(%s): %v", lc.name, err)
		}
		if lc.name == "c" && uint64(lang.StateCount)*uint64(lang.SymbolCount) <= 524288 {
			t.Fatal("C grammar no longer exercises large tables")
		}
		blobPath := filepath.Join(tmpDir, lc.name+".gtsv3raw")
		if err := os.WriteFile(blobPath, blob, 0o644); err != nil {
			t.Fatalf("write blob %s: %v", blobPath, err)
		}

		mode := "raw"
		if lc.name == "kuda" {
			mode = "asi"
		}
		args := append([]string{blobPath, mode, strconv.Itoa(benchIters)}, files...)
		cmd := exec.CommandContext(t.Context(), binPath, args...)
		var outBuf, errBuf bytes.Buffer
		cmd.Stdout = &outBuf
		cmd.Stderr = &errBuf
		if err := cmd.Run(); err != nil {
			t.Fatalf("corpus_driver(%s) failed: %v\nstderr=%.500s\nstdout=%.500s", lc.name, err, errBuf.String(), outBuf.String())
		}

		if lc.name == "c" {
			multi := 0
			for _, entry := range lang.ParseActions {
				if len(entry.Actions) > 1 {
					multi++
				}
			}
			t.Logf("C gtsv3_load=0 blob=%d B symbols=%d states=%d multi=%d", len(blob), lang.SymbolCount, lang.StateCount, multi)
		}
		lines := strings.Split(strings.TrimSpace(outBuf.String()), "\n")
		if len(lines) != len(files) {
			t.Fatalf("%s: expected %d output lines, got %d:\n%s", lc.name, len(files), len(lines), outBuf.String())
		}

		parser := gts.NewParser(lang)
		var totalBytes int64
		var goNS, kdNS int64
		matched := 0

		for i, fpath := range files {
			src, err := os.ReadFile(fpath)
			if err != nil {
				t.Fatalf("read %s: %v", fpath, err)
			}
			parseSrc := src
			if lc.name == "kuda" {
				parseSrc = frontend.InsertSemicolons(src)
			}
			// Warmup + timed Go gotreesitter parse.
			tree, err := parser.Parse(parseSrc)
			if err != nil {
				t.Fatalf("gotreesitter.Parse(%s): %v", fpath, err)
			}
			root := tree.RootNode()
			var trace bytes.Buffer
			goVis, goNamed, goDigest := goCSTStats(lang, root, &trace)
			goErrs := uint32(0)
			if root.HasError() {
				goErrs = 1
			}
			tree.Release()

			t0 := time.Now()
			for k := 0; k < benchIters; k++ {
				tr, perr := parser.Parse(parseSrc)
				if perr != nil {
					t.Fatalf("gotreesitter timed Parse(%s): %v", fpath, perr)
				}
				tr.Release()
			}
			goNS += time.Since(t0).Nanoseconds()

			kd, err := parseDriverLine(lines[i])
			if err != nil {
				t.Fatalf("%s[%s]: %v", lc.name, fpath, err)
			}
			if !kd.ok {
				t.Fatalf("%s[%s]: pure-Kuda parse failed (err_count=%d)", lc.name, fpath, kd.errs)
			}
			if kd.rawBytes != int64(len(src)) {
				t.Fatalf("%s[%s]: byte count mismatch kd=%d go=%d", lc.name, fpath, kd.rawBytes, len(src))
			}
			if goErrs != 0 {
				t.Fatalf("%s[%s]: Go gotreesitter reported syntax error on valid corpus file", lc.name, fpath)
			}
			if kd.errs != 0 {
				t.Fatalf("%s[%s]: pure-Kuda reported %d syntax errors (Go had 0)", lc.name, fpath, kd.errs)
			}
			if kd.vis != goVis || kd.named != goNamed || kd.digest != goDigest {
				t.Fatalf("%s[%s]: CST PARITY MISMATCH:\n  Go: vis=%d named=%d digest=%d\n  KD: vis=%d named=%d digest=%d",
					lc.name, fpath, goVis, goNamed, goDigest, kd.vis, kd.named, kd.digest)
			}
			if got := errBuf.Next(trace.Len()); !bytes.Equal(got, trace.Bytes()) {
				t.Fatalf("%s: visible node mismatch: got %.250s want %.250s", fpath, got, trace.Bytes())
			}
			matched++
			totalBytes += int64(len(src))
			kdNS += kd.parseNS
		}

		if errBuf.Len() != 0 {
			t.Fatalf("unexpected extra trace: %.200s", errBuf.Bytes())
		}
		if goNS <= 0 || kdNS <= 0 {
			t.Fatalf("%s invalid timings: Go=%d Kuda=%d", lc.name, goNS, kdNS)
		}
		totalIterBytes := float64(totalBytes * benchIters)
		totalIterFiles := float64(len(files) * benchIters)
		goMBS := (totalIterBytes / (1024 * 1024)) / (float64(goNS) / 1e9)
		kdMBS := (totalIterBytes / (1024 * 1024)) / (float64(kdNS) / 1e9)
		goFPS := totalIterFiles / (float64(goNS) / 1e9)
		kdFPS := totalIterFiles / (float64(kdNS) / 1e9)
		speedup := float64(goNS) / float64(kdNS)

		t.Logf("%-6s %5d %8d %4d/%-4d %10.2f %10.2f %11.0f %11.0f %7.2fx",
			lc.name, len(files), totalBytes, matched, len(files), goMBS, kdMBS, goFPS, kdFPS, speedup)
	}

	if nonKudaFiles < 72 {
		t.Fatalf("expected >= 72 non-Kuda corpus files, got %d", nonKudaFiles)
	}
}
