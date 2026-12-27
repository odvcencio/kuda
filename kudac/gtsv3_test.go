package kudac

import (
	"bytes"
	"context"
	"encoding/binary"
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
	"github.com/odvcencio/gotreesitter/taproot/walk"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/c23parser"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/lint"
)

const (
	fnvOffset64 uint64 = 14695981039346656037
	fnvPrime64  uint64 = 1099511628211
)

// encodeGTSV3Raw serializes a decoded *gotreesitter.Language (from grammar/kuda.bin)
// into the flat little-endian GTSV3RAW binary table layout consumed zero-copy by
// pure-Kuda `kudac/gtsv3.kd`.
func encodeGTSV3Raw(lang *gts.Language) ([]byte, error) {
	if lang == nil {
		return nil, fmt.Errorf("nil language")
	}
	symCount := int(lang.SymbolCount)
	stateCount := int(lang.StateCount)
	largeCount := int(lang.LargeStateCount)
	if len(lang.ParseTable) < largeCount {
		largeCount = len(lang.ParseTable)
	}

	// Build symbol metadata & extra nonterminals.
	symMeta := make([]byte, symCount)
	for i := 0; i < symCount && i < len(lang.SymbolMetadata); i++ {
		m := lang.SymbolMetadata[i]
		var fl byte
		if m.Visible {
			fl |= 1
		}
		if m.Named {
			fl |= 2
		}
		if m.Supertype {
			fl |= 4
		}
		if m.GeneratedRepeatAux {
			fl |= 8
		}
		symMeta[i] = fl
	}
	extraNT := make([]byte, symCount)
	for _, ae := range lang.ParseActions {
		for _, a := range ae.Actions {
			if a.Extra && int(a.Symbol) < symCount {
				extraNT[a.Symbol] = 1
			}
		}
	}

	// Immediate tokens.
	immTok := make([]byte, len(lang.ImmediateTokens))
	for i, v := range lang.ImmediateTokens {
		if v {
			immTok[i] = 1
		}
	}

	// Lex modes (8 bytes each).
	lexModesBuf := make([]byte, len(lang.LexModes)*8)
	for i, lm := range lang.LexModes {
		off := i * 8
		ls := lm.LexStateIndex()
		var fl uint16
		if lm.LexState == 0xFFFF || ls == ^uint32(0) {
			fl |= 1
			ls = 0
		}
		aws := lm.AfterWhitespaceLexStateIndex()
		if aws == ^uint32(0) {
			aws = 0
		}
		binary.LittleEndian.PutUint16(lexModesBuf[off:], uint16(ls))
		binary.LittleEndian.PutUint16(lexModesBuf[off+2:], uint16(aws))
		binary.LittleEndian.PutUint16(lexModesBuf[off+4:], lm.ReservedWordSetID)
		binary.LittleEndian.PutUint16(lexModesBuf[off+6:], fl)
	}

	encodeLexDFA := func(states []gts.LexState, checkEndBeforeEOF bool) ([]byte, []byte, []byte, int, error) {
		var flatTrans []gts.LexTransition
		statesBuf := make([]byte, len(states)*16)
		asciiBuf := make([]byte, len(states)*128*2)
		for i, st := range states {
			trStart := uint32(len(flatTrans))
			flatTrans = append(flatTrans, st.Transitions...)
			off := i * 16
			binary.LittleEndian.PutUint32(statesBuf[off:], trStart)
			binary.LittleEndian.PutUint16(statesBuf[off+4:], uint16(len(st.Transitions)))
			binary.LittleEndian.PutUint16(statesBuf[off+6:], uint16(st.AcceptToken))
			binary.LittleEndian.PutUint16(statesBuf[off+8:], uint16(int16(st.AcceptPriority)))
			defSt := int16(-1)
			if st.Default >= 0 {
				defSt = int16(st.Default)
			}
			eofSt := int16(-1)
			if st.EOF >= 0 {
				eofSt = int16(st.EOF)
			}
			binary.LittleEndian.PutUint16(statesBuf[off+10:], uint16(defSt))
			binary.LittleEndian.PutUint16(statesBuf[off+12:], uint16(eofSt))
			var fl byte
			if st.Skip {
				fl |= 1
			}
			if st.AcceptEOF {
				fl |= 2
			}
			if checkEndBeforeEOF && lang.LexerStateAcceptsEndBeforeEOF(i) {
				fl |= 4
			}
			statesBuf[off+14] = fl

			// ASCII 0..127 fast path.
			rowOff := i * 128 * 2
			for c := 0; c < 128; c++ {
				binary.LittleEndian.PutUint16(asciiBuf[rowOff+c*2:], 0x7fff)
			}
			filled := make([]bool, 128)
			for _, tr := range st.Transitions {
				if tr.Hi < 0 || tr.Lo >= 128 {
					continue
				}
				lo, hi := tr.Lo, tr.Hi
				if lo < 0 {
					lo = 0
				}
				if hi > 127 {
					hi = 127
				}
				if tr.NextState < 0 || tr.NextState >= 0x7fff {
					return nil, nil, nil, 0, fmt.Errorf("lex next state %d out of range", tr.NextState)
				}
				v := uint16(tr.NextState)
				if tr.Skip {
					v |= 0x8000
				}
				for c := lo; c <= hi; c++ {
					if !filled[c] {
						filled[c] = true
						binary.LittleEndian.PutUint16(asciiBuf[rowOff+int(c)*2:], v)
					}
				}
			}
		}
		transBuf := make([]byte, len(flatTrans)*12)
		for i, tr := range flatTrans {
			off := i * 12
			binary.LittleEndian.PutUint32(transBuf[off:], uint32(tr.Lo))
			binary.LittleEndian.PutUint32(transBuf[off+4:], uint32(tr.Hi))
			binary.LittleEndian.PutUint16(transBuf[off+8:], uint16(tr.NextState))
			if tr.Skip {
				transBuf[off+10] = 1
			}
		}
		return statesBuf, transBuf, asciiBuf, len(flatTrans), nil
	}

	lexStatesBuf, lexTransBuf, lexAsciiBuf, lexTransCount, err := encodeLexDFA(lang.LexStates, true)
	if err != nil {
		return nil, err
	}
	kwStatesBuf, kwTransBuf, kwAsciiBuf, kwTransCount, err := encodeLexDFA(lang.KeywordLexStates, false)
	if err != nil {
		return nil, err
	}

	// Parse actions (entry = 8 B, action = 12 B).
	actEntriesBuf := make([]byte, len(lang.ParseActions)*8)
	var flatActions []gts.ParseAction
	for i, ae := range lang.ParseActions {
		off := i * 8
		binary.LittleEndian.PutUint32(actEntriesBuf[off:], uint32(len(flatActions)))
		binary.LittleEndian.PutUint16(actEntriesBuf[off+4:], uint16(len(ae.Actions)))
		if ae.Reusable {
			actEntriesBuf[off+6] = 1
		}
		flatActions = append(flatActions, ae.Actions...)
	}
	actionsBuf := make([]byte, len(flatActions)*12)
	for i, a := range flatActions {
		off := i * 12
		switch a.Type {
		case gts.ParseActionShift:
			actionsBuf[off] = 1
		case gts.ParseActionReduce:
			actionsBuf[off] = 2
		case gts.ParseActionAccept:
			actionsBuf[off] = 3
		case gts.ParseActionRecover:
			actionsBuf[off] = 4
		default:
			return nil, fmt.Errorf("unknown parse action type %d", a.Type)
		}
		if a.Extra {
			actionsBuf[off+1] = 1
		}
		actionsBuf[off+2] = a.ChildCount
		if a.Repetition {
			actionsBuf[off+3] = 1
		}
		binary.LittleEndian.PutUint16(actionsBuf[off+4:], uint16(a.Symbol))
		binary.LittleEndian.PutUint16(actionsBuf[off+6:], uint16(a.State))
		binary.LittleEndian.PutUint16(actionsBuf[off+8:], a.ProductionID)
		binary.LittleEndian.PutUint16(actionsBuf[off+10:], uint16(int16(a.DynamicPrecedence)))
	}

	// Large dense table.
	largeBuf := make([]byte, largeCount*symCount*2)
	for s := 0; s < largeCount; s++ {
		row := lang.ParseTable[s]
		for sym := 0; sym < symCount && sym < len(row); sym++ {
			binary.LittleEndian.PutUint16(largeBuf[(s*symCount+sym)*2:], row[sym])
		}
	}

	// Small parse table & map.
	smallTblBuf := make([]byte, len(lang.SmallParseTable)*2)
	for i, v := range lang.SmallParseTable {
		binary.LittleEndian.PutUint16(smallTblBuf[i*2:], v)
	}
	smallMapBuf := make([]byte, len(lang.SmallParseTableMap)*4)
	for i, v := range lang.SmallParseTableMap {
		binary.LittleEndian.PutUint32(smallMapBuf[i*4:], v)
	}

	// Large state gotos sorted by (state, sym).
	type gotoKV struct {
		state  uint32
		sym    uint16
		target uint32
	}
	var gotos []gotoKV
	for key, tgt := range lang.LargeStateGotos {
		gotos = append(gotos, gotoKV{state: uint32(key >> 32), sym: uint16(key), target: uint32(tgt)})
	}
	sort.Slice(gotos, func(i, j int) bool {
		if gotos[i].state != gotos[j].state {
			return gotos[i].state < gotos[j].state
		}
		return gotos[i].sym < gotos[j].sym
	})
	gotoBuf := make([]byte, len(gotos)*12)
	for i, g := range gotos {
		off := i * 12
		binary.LittleEndian.PutUint32(gotoBuf[off:], g.state)
		binary.LittleEndian.PutUint16(gotoBuf[off+4:], g.sym)
		binary.LittleEndian.PutUint32(gotoBuf[off+8:], g.target)
	}

	// Reserved words.
	resBuf := make([]byte, len(lang.ReservedWords)*2)
	for i, w := range lang.ReservedWords {
		binary.LittleEndian.PutUint16(resBuf[i*2:], uint16(w))
	}

	// Alias sequences.
	aliasSlicesBuf := make([]byte, len(lang.AliasSequences)*8)
	var aliasFlat []uint16
	for i, seq := range lang.AliasSequences {
		off := i * 8
		binary.LittleEndian.PutUint32(aliasSlicesBuf[off:], uint32(len(aliasFlat)))
		binary.LittleEndian.PutUint32(aliasSlicesBuf[off+4:], uint32(len(seq)))
		for _, sym := range seq {
			aliasFlat = append(aliasFlat, uint16(sym))
		}
	}
	aliasEntriesBuf := make([]byte, len(aliasFlat)*2)
	for i, v := range aliasFlat {
		binary.LittleEndian.PutUint16(aliasEntriesBuf[i*2:], v)
	}

	// Symbol name table.
	symOffsBuf := make([]byte, symCount*8)
	var symNamesBuf bytes.Buffer
	for i := 0; i < symCount; i++ {
		name := ""
		if i < len(lang.SymbolNames) {
			name = lang.SymbolNames[i]
		}
		off := uint32(symNamesBuf.Len())
		symNamesBuf.WriteString(name)
		binary.LittleEndian.PutUint32(symOffsBuf[i*8:], off)
		binary.LittleEndian.PutUint32(symOffsBuf[i*8+4:], uint32(len(name)))
	}

	sections := [][]byte{
		symMeta, extraNT, immTok, lexModesBuf,
		lexStatesBuf, lexTransBuf, lexAsciiBuf,
		kwStatesBuf, kwTransBuf, kwAsciiBuf,
		actEntriesBuf, actionsBuf, largeBuf, smallTblBuf,
		smallMapBuf, gotoBuf, resBuf, aliasSlicesBuf,
		aliasEntriesBuf, symOffsBuf, symNamesBuf.Bytes(),
	}
	// 112-byte header + 21 section descriptors (168 bytes) = 280 bytes.
	hdrSize := 112 + len(sections)*8
	out := make([]byte, hdrSize)
	copy(out[0:8], "GTSV3RAW")
	binary.LittleEndian.PutUint32(out[8:], 1)
	binary.LittleEndian.PutUint32(out[12:], 0)
	binary.LittleEndian.PutUint32(out[16:], uint32(symCount))
	binary.LittleEndian.PutUint32(out[20:], uint32(lang.TokenCount))
	binary.LittleEndian.PutUint32(out[24:], uint32(stateCount))
	binary.LittleEndian.PutUint32(out[28:], uint32(largeCount))
	binary.LittleEndian.PutUint32(out[32:], uint32(lang.InitialState))
	binary.LittleEndian.PutUint32(out[36:], uint32(lang.KeywordCaptureToken))
	binary.LittleEndian.PutUint32(out[40:], uint32(lang.MaxReservedWordSetSize))
	binary.LittleEndian.PutUint32(out[44:], uint32(len(lang.LexModes)))
	binary.LittleEndian.PutUint32(out[48:], uint32(len(lang.LexStates)))
	binary.LittleEndian.PutUint32(out[52:], uint32(lexTransCount))
	binary.LittleEndian.PutUint32(out[56:], uint32(len(lang.KeywordLexStates)))
	binary.LittleEndian.PutUint32(out[60:], uint32(kwTransCount))
	binary.LittleEndian.PutUint32(out[64:], uint32(len(lang.ParseActions)))
	binary.LittleEndian.PutUint32(out[68:], uint32(len(flatActions)))
	binary.LittleEndian.PutUint32(out[72:], uint32(len(lang.SmallParseTable)))
	binary.LittleEndian.PutUint32(out[76:], uint32(len(lang.SmallParseTableMap)))
	binary.LittleEndian.PutUint32(out[80:], uint32(len(gotos)))
	binary.LittleEndian.PutUint32(out[84:], uint32(len(immTok)))
	binary.LittleEndian.PutUint32(out[88:], uint32(len(extraNT)))
	binary.LittleEndian.PutUint32(out[92:], uint32(len(lang.ReservedWords)))
	binary.LittleEndian.PutUint32(out[96:], uint32(len(lang.AliasSequences)))
	binary.LittleEndian.PutUint32(out[100:], uint32(len(aliasFlat)))
	binary.LittleEndian.PutUint32(out[104:], uint32(symNamesBuf.Len()))

	for i, sec := range sections {
		for len(out)%8 != 0 {
			out = append(out, 0)
		}
		off := uint32(len(out))
		out = append(out, sec...)
		binary.LittleEndian.PutUint32(out[112+i*8:], off)
		binary.LittleEndian.PutUint32(out[112+i*8+4:], uint32(len(sec)))
	}
	return out, nil
}

// goCSTStats computes the exact same FNV-64a structural + symbol-name + byte-span
// digest and visible/named counts over Go gotreesitter's CST root.
func goCSTStats(lang *gts.Language, root *gts.Node) (vis, named uint32, digest uint64) {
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
	var walkNode func(n *gts.Node)
	walkNode = func(n *gts.Node) {
		if n == nil {
			return
		}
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
			walkNode(n.Child(i))
		}
		if isNamed {
			h = fnvByte(h, ')')
		}
	}
	walkNode(root)
	return vis, named, h
}

const gtsv3DriverKD = `
func parse_one(blob_raw: []u8, fpath: str) -> !i32 uses /fs:ro {
    arena file_arena(262144) {
        let raw_src: []u8 = fs.read_file(file_arena, fpath)?
        let src: []u8 = asi_normalize(raw_src)
        let res: ParseResult = gtsv3_parse(blob_raw, src);
        println("OK={} ROOT={} NODES={} VIS={} NAMED={} ERR={} DIGEST={}",
            res.ok, res.root_sym, res.node_count, res.visible_count,
            res.named_count, res.error_count, res.digest);
    }
    return 0;
}

func main() -> i32 uses /fs:ro, /clock:ro {
    if os.argc() < 3 {
        eprintln("usage: gtsv3_driver <blob> <file>...");
        return 2;
    }
    arena blob_arena(524288) {
        let blob_path: str = os.argv(1);
        let blob_raw: []u8 = fs.read_file(blob_arena, blob_path)?;
        let rc: i32 = gtsv3_load(blob_raw);
        if rc != 0 {
            eprintln("gtsv3_load failed: {}", rc);
            return 3;
        }
        let t0: Duration = clock.mono_ns();
        var fi: usize = 2usize;
        while fi < os.argc() {
            let fpath: str = os.argv(fi);
            let _ok: i32 = parse_one(blob_raw, fpath)?;
            fi = fi + 1usize;
        }
        let t1: Duration = clock.mono_ns();
        let elapsed_ns: i64 = (t1 as i64) - (t0 as i64);
        println("BENCH files={} elapsed_ns={}", (os.argc() - 2usize), elapsed_ns);
    }
    return 0;
}
`

func TestGTSV3PureKudaParityAndZeroAlloc(t *testing.T) {
	srcKD, err := os.ReadFile("gtsv3.kd")
	if err != nil {
		t.Fatalf("read gtsv3.kd: %v", err)
	}

	// 1. Lint gtsv3.kd strictly (0 errors, 0 warnings, Watch-Out #3 pure in-memory!).
	lintRep, err := lint.LintKDSource("gtsv3.kd", srcKD, lint.Options{
		Strict:              true,
		CheckArchInvariants: true,
	})
	if err != nil {
		t.Fatalf("lint gtsv3.kd failed: %v", err)
	}
	if !lintRep.Passed {
		t.Fatalf("lint gtsv3.kd reported %d errors, %d warnings: %+v", lintRep.Errors, lintRep.Warnings, lintRep.Findings)
	}

	// 2. Check standalone library gtsv3.kd compiles cleanly with 0 frontend diagnostics.
	libMod, libDiags, err := frontend.Compile("gtsv3.kd", srcKD)
	if err != nil {
		t.Fatalf("frontend.Compile(gtsv3.kd) failed: %v (diags=%v)", err, libDiags)
	}
	if len(libDiags) != 0 {
		t.Fatalf("unexpected diagnostics compiling gtsv3.kd: %v", libDiags)
	}
	// Verify library itself has ZERO OS/FS/memfs calls.
	libC23, err := c23.Emit(libMod, c23.Options{EmitMainWrapper: false, EnableDCE: false})
	if err != nil {
		t.Fatalf("c23.Emit(gtsv3.kd) failed: %v", err)
	}
	if strings.Contains(libC23.Source, "kd_fs_") || strings.Contains(libC23.Source, "memfs") {
		t.Fatalf("gtsv3.kd unexpectedly pulled OS/FS/memfs runtime into pure library")
	}

	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc not available: %v", err)
	}

	// 3. Compile gtsv3.kd + minimal CLI driver with ftlc -std=gnu23 -O3 -Wall -Wextra -Werror --facts.
	combined := append(append([]byte(nil), srcKD...), []byte(gtsv3DriverKD)...)
	mod, diags, err := frontend.Compile("gtsv3_driver.kd", combined)
	if err != nil {
		t.Fatalf("frontend.Compile(gtsv3_driver.kd) failed: %v (diags=%v)", err, diags)
	}
	tmpDir := t.TempDir()
	binPath := filepath.Join(tmpDir, "gtsv3_driver")
	cPath := filepath.Join(tmpDir, "gtsv3_driver.c")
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

	// Audit EVERY gtsv3_* function is zero-alloc AND zero-syscall!
	facts, err := ir.ParseFtlcFacts(buildRes.FactsRaw)
	if err != nil {
		t.Fatalf("ParseFtlcFacts failed: %v", err)
	}
	byName := buildSyscallMapFromFacts(facts)
	gtsv3Funcs := 0
	for _, f := range facts {
		if f.Allocates != nil {
			t.Fatalf("function %s unexpectedly allocates on heap: %v", f.Name, f.Allocates)
		}
		if strings.Contains(f.Name, "gtsv3_") || strings.Contains(f.Name, "scan_dfa") || strings.Contains(f.Name, "reduce_glr0") {
			gtsv3Funcs++
			assertPurePassNoAmbientSyscalls(t, f.Name, f.Syscall, byName)
		}
	}

	// 4. Encode grammar/kuda.bin -> GTSV3RAW blob.
	lang, err := grammar.Language()
	if err != nil {
		t.Fatalf("grammar.Language() failed: %v", err)
	}
	rawBlob, err := encodeGTSV3Raw(lang)
	if err != nil {
		t.Fatalf("encodeGTSV3Raw failed: %v", err)
	}
	t.Logf("GTSV3RAW size: %d B (lex_states=%d kw_states=%d states=%d syms=%d small_tbl=%d)",
		len(rawBlob), len(lang.LexStates), len(lang.KeywordLexStates), lang.StateCount, lang.SymbolCount, len(lang.SmallParseTable))
	blobPath := filepath.Join(tmpDir, "kuda.gtsv3raw")
	if err := os.WriteFile(blobPath, rawBlob, 0o644); err != nil {
		t.Fatalf("write blob: %v", err)
	}

	// 5. Collect ALL examples/*.kd + stdlib/*.kd + selfhost/compiler.kd + 100-file DefaultKudaCorpus!
	files := []string{"testdata/brace_endings.kd", "testdata/deref_stores.kd"}
	for _, pat := range []string{"../examples/*.kd", "../stdlib/*.kd", "../selfhost/compiler.kd"} {
		m, gerr := filepath.Glob(pat)
		if gerr != nil {
			t.Fatalf("glob %s: %v", pat, gerr)
		}
		sort.Strings(m)
		files = append(files, m...)
	}
	corpusDir := filepath.Join(tmpDir, "corpus")
	if err := os.MkdirAll(corpusDir, 0o755); err != nil {
		t.Fatalf("mkdir corpus: %v", err)
	}
	for i, s := range c23parser.DefaultKudaCorpus() {
		p := filepath.Join(corpusDir, fmt.Sprintf("%03d_%s", i, s.Name))
		if err := os.WriteFile(p, s.Source, 0o644); err != nil {
			t.Fatalf("write corpus %s: %v", p, err)
		}
		files = append(files, p)
	}
	if len(files) < 120 {
		t.Fatalf("expected >= 120 real .kd files, found %d", len(files))
	}

	// 6. Execute pure-Kuda native GTSV3 parser across all files.
	args := append([]string{blobPath}, files...)
	cmd := exec.Command(binPath, args...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("gtsv3_driver failed: %v\nstderr: %s", err, errBuf.String())
	}

	lines := strings.Split(strings.TrimSpace(outBuf.String()), "\n")
	if len(lines) != len(files)+1 {
		t.Fatalf("expected %d output lines, got %d:\n%s", len(files)+1, len(lines), outBuf.String())
	}

	// 7. Compare EVERY file against Go gotreesitter (`grammar/kuda.bin`).
	matched := 0
	var totalBytes int64
	goStart := time.Now()
	for i, fpath := range files {
		src, err := os.ReadFile(fpath)
		if err != nil {
			t.Fatalf("read %s: %v", fpath, err)
		}
		totalBytes += int64(len(src))
		norm := frontend.InsertSemicolons(src)
		root, _, perr := walk.ParseFromBlob(grammar.LanguageName, grammar.Blob(), norm)
		if perr != nil || root == nil {
			t.Fatalf("gotreesitter failed on %s: %v", fpath, perr)
		}
		if root.HasError() || root.HasErrorOrMissing() {
			t.Fatalf("gotreesitter found CST errors in %s", fpath)
		}
		goVis, goNamed, goDigest := goCSTStats(lang, root)
		goRootSym := uint32(root.Symbol())

		want := fmt.Sprintf("OK=true ROOT=%d", goRootSym)
		gotLine := lines[i]
		fields := make(map[string]string)
		for _, tok := range strings.Fields(gotLine) {
			if eq := strings.IndexByte(tok, '='); eq > 0 {
				fields[tok[:eq]] = tok[eq+1:]
			}
		}
		if fields["OK"] != "true" || fields["ERR"] != "0" {
			t.Fatalf("pure-Kuda gtsv3 failed on %s: %s (want %s)", fpath, gotLine, want)
		}
		kdRootSym, _ := strconv.ParseUint(fields["ROOT"], 10, 32)
		kdVis, _ := strconv.ParseUint(fields["VIS"], 10, 32)
		kdNamed, _ := strconv.ParseUint(fields["NAMED"], 10, 32)
		kdDigest, _ := strconv.ParseUint(fields["DIGEST"], 10, 64)
		if uint32(kdRootSym) != goRootSym || uint32(kdVis) != goVis || uint32(kdNamed) != goNamed || kdDigest != goDigest {
			t.Fatalf("CST parity mismatch on %s:\n  go:   root=%d vis=%d named=%d digest=%d\n  kuda: root=%d vis=%d named=%d digest=%d (raw: %s)",
				fpath, goRootSym, goVis, goNamed, goDigest, kdRootSym, kdVis, kdNamed, kdDigest, gotLine)
		}
		matched++
	}
	goElapsed := time.Since(goStart)

	benchLine := lines[len(lines)-1]
	bf := make(map[string]string)
	for _, tok := range strings.Fields(benchLine) {
		if eq := strings.IndexByte(tok, '='); eq > 0 {
			bf[tok[:eq]] = tok[eq+1:]
		}
	}
	elapsedNS, _ := strconv.ParseInt(bf["elapsed_ns"], 10, 64)
	mbPerSec := 0.0
	filesPerSec := 0.0
	if elapsedNS > 0 {
		sec := float64(elapsedNS) / 1e9
		mbPerSec = (float64(totalBytes) / (1024.0 * 1024.0)) / sec
		filesPerSec = float64(len(files)) / sec
	}
	t.Logf("kudac/gtsv3.kd: %d/%d real .kd files 100%% EXACT CST parity (root+vis+named+FNV-64a spans)!", matched, len(files))
	t.Logf("  kuda.bin=%d B | gtsv3raw=%d B | states=%d | syms=%d | bin=%d B | compile=%v",
		len(grammar.Blob()), len(rawBlob), lang.StateCount, lang.SymbolCount, buildRes.BinarySize, buildRes.CompileTime)
	t.Logf("  zero_alloc=true (%d/%d binary funcs allocates:null, %d pure parser funcs syscall:null)",
		len(facts), len(facts), gtsv3Funcs)
	t.Logf("  total=%d B | pure-Kuda=%.2f ms (%.2f MB/s, %.0f files/s) | Go gotreesitter=%.2f ms",
		totalBytes, float64(elapsedNS)/1e6, mbPerSec, filesPerSec, float64(goElapsed.Microseconds())/1000.0)
}
