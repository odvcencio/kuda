package kudac

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/lint"
)

const astDriverKD = `
fn ast_one(blob_raw: []u8, fpath: str) -> !i32 uses /fs:ro {
    arena file_arena(262144) {
        let src: []u8 = fs::read_file(file_arena, fpath)?;
        let s: AstSummary = ast_build_from_src(blob_raw, src);
        println("OK={} DECL={} IMP={} FN={} ST={} EN={} TR={} IMPL={} CAP={} CONST={} VAR={} ALIAS={} EXT={} VER={} TST={} ATTR={} LIN={} FSM={} WIRE={} BITS={} SPEC={} RECV={} USES={} ERRU={} PKG={} DIG={}",
            s.ok, s.decl_count, s.import_count, s.fn_count, s.struct_count, s.enum_count,
            s.trait_count, s.impl_count, s.cap_count, s.const_count, s.global_count,
            s.alias_count, s.extern_count, s.verify_count, s.test_count, s.attr_count,
            s.linear_count, s.fsm_count, s.wire_count, s.bits_count, s.specialize_count,
            s.receiver_count, s.uses_count, s.err_union_count, s.has_pkg, s.digest);
        let mut i: u32 = 0u32;
        let mut kinds_h: u64 = 14695981039346656037u64;
        while i < s.decl_count {
            kinds_h = (kinds_h ^ (ast_decl_kind(i) as u64)) * 1099511628211u64;
            i = i + 1u32;
        }
        println("KINDS_DIG={}", kinds_h);
    }
    return 0;
}

pub fn main() -> i32 uses /fs:ro, /clock:ro {
    if os::argc() < 3 {
        eprintln("usage: ast_driver <blob> <file>...");
        return 2;
    }
    arena blob_arena(262144) {
        let blob_path: str = os::argv(1);
        let blob_raw: []u8 = fs::read_file(blob_arena, blob_path)?;
        let rc: i32 = gtsv3_load(blob_raw);
        if rc != 0 {
            eprintln("gtsv3_load failed: {}", rc);
            return 3;
        }
        let mut fi: usize = 2usize;
        while fi < os::argc() {
            let fpath: str = os::argv(fi);
            let _ok: i32 = ast_one(blob_raw, fpath)?;
            fi = fi + 1usize;
        }
    }
    return 0;
}
`

const (
	goDeclImport uint32 = 2
	goDeclFn     uint32 = 3
	goDeclStruct uint32 = 4
	goDeclEnum   uint32 = 5
	goDeclTrait  uint32 = 6
	goDeclImpl   uint32 = 7
	goDeclCap    uint32 = 8
	goDeclConst  uint32 = 9
	goDeclGlobal uint32 = 10
	goDeclAlias  uint32 = 11
	goDeclExtern uint32 = 12
	goDeclVerify uint32 = 13
	goDeclTest   uint32 = 14
)

type goDeclSummary struct {
	declCount, impCount, fnCount, stCount, enCount   uint32
	trCount, implCount, capCount, constCount         uint32
	glbCount, aliasCount, extCount, verCount, tstCnt uint32
	kindsDigest                                      uint64
}

func summarizeGoAST(f *frontend.File) goDeclSummary {
	var s goDeclSummary
	kh := fnvOffset64
	mix := func(k uint32) {
		kh = (kh ^ uint64(k)) * fnvPrime64
		s.declCount++
	}
	for _, d := range f.Decls {
		switch x := d.(type) {
		case *frontend.ImportDecl:
			mix(goDeclImport)
			s.impCount++
		case *frontend.FnDecl:
			mix(goDeclFn)
			s.fnCount++
		case *frontend.StructDecl:
			mix(goDeclStruct)
			s.stCount++
		case *frontend.EnumDecl:
			mix(goDeclEnum)
			s.enCount++
		case *frontend.TraitDecl:
			mix(goDeclTrait)
			s.trCount++
		case *frontend.ImplDecl:
			mix(goDeclImpl)
			s.implCount++
		case *frontend.CapDecl:
			mix(goDeclCap)
			s.capCount++
		case *frontend.ConstDecl:
			mix(goDeclConst)
			s.constCount++
		case *frontend.GlobalDecl:
			mix(goDeclGlobal)
			s.glbCount++
		case *frontend.TypeAliasDecl:
			mix(goDeclAlias)
			s.aliasCount++
		case *frontend.ExternDecl:
			mix(goDeclExtern)
			s.extCount++
		case *frontend.VerifyDecl:
			if x.IsTest {
				mix(goDeclTest)
				s.tstCnt++
			} else {
				mix(goDeclVerify)
				s.verCount++
			}
		}
	}
	s.kindsDigest = kh
	return s
}

func TestASTBuilderPureKudaParityAndZeroAlloc(t *testing.T) {
	gtsv3Src, err := os.ReadFile("gtsv3.kd")
	if err != nil {
		t.Fatalf("read gtsv3.kd: %v", err)
	}
	astSrc, err := os.ReadFile("ast.kd")
	if err != nil {
		t.Fatalf("read ast.kd: %v", err)
	}

	// Strip duplicate `pkg kudac` header when concatenating for single-module compile.
	astBody := strings.Replace(string(astSrc), "pkg kudac\n", "", 1)

	// 1. Strict lint check on combined pure library (0 errors, 0 warnings, Watch-Out #3!).
	pureLib := append(append([]byte(nil), gtsv3Src...), []byte("\n"+astBody)...)
	lintRep, err := lint.LintKDSource("kudac_ast.kd", pureLib, lint.Options{
		Strict:              true,
		CheckArchInvariants: true,
	})
	if err != nil {
		t.Fatalf("lint failed: %v", err)
	}
	if !lintRep.Passed {
		t.Fatalf("lint reported %d errors, %d warnings: %+v", lintRep.Errors, lintRep.Warnings, lintRep.Findings)
	}

	// 2. Compile pure library alone (0 diagnostics, 0 OS/FS/memfs runtime).
	libMod, libDiags, err := frontend.Compile("kudac_ast.kd", pureLib)
	if err != nil {
		t.Fatalf("frontend.Compile pure lib failed: %v (diags=%v)", err, libDiags)
	}
	if len(libDiags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", libDiags)
	}
	libC23, err := c23.Emit(libMod, c23.Options{EmitMainWrapper: false, EnableDCE: false})
	if err != nil {
		t.Fatalf("c23.Emit pure lib failed: %v", err)
	}
	if strings.Contains(libC23.Source, "kd_fs_") || strings.Contains(libC23.Source, "memfs") {
		t.Fatalf("pure library unexpectedly pulled OS/FS/memfs runtime")
	}

	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc not available: %v", err)
	}

	// 3. Compile pure library + CLI driver via ftlc -std=gnu23 -O3 -Wall -Wextra -Werror --facts.
	combined := append(append([]byte(nil), pureLib...), []byte(astDriverKD)...)
	mod, diags, err := frontend.Compile("ast_driver.kd", combined)
	if err != nil {
		t.Fatalf("frontend.Compile driver failed: %v (diags=%v)", err, diags)
	}
	tmpDir := t.TempDir()
	binPath := filepath.Join(tmpDir, "ast_driver")
	cPath := filepath.Join(tmpDir, "ast_driver.c")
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

	facts, err := ir.ParseFtlcFacts(buildRes.FactsRaw)
	if err != nil {
		t.Fatalf("ParseFtlcFacts failed: %v", err)
	}
	pureFuncs := 0
	for _, f := range facts {
		if f.Allocates != nil {
			t.Fatalf("function %s unexpectedly allocates on heap: %v", f.Name, f.Allocates)
		}
		if strings.Contains(f.Name, "gtsv3_") || strings.Contains(f.Name, "ast_build") || strings.Contains(f.Name, "ast_decl_") {
			pureFuncs++
			sys := strings.TrimSpace(string(f.Syscall))
			if sys != "" && sys != "null" && sys != "false" {
				t.Fatalf("pure AST function %s unexpectedly invokes syscall: %s", f.Name, sys)
			}
		}
	}

	// 4. Encode grammar/kuda.bin -> GTSV3RAW.
	lang, err := grammar.Language()
	if err != nil {
		t.Fatalf("grammar.Language() failed: %v", err)
	}
	rawBlob, err := encodeGTSV3Raw(lang)
	if err != nil {
		t.Fatalf("encodeGTSV3Raw failed: %v", err)
	}
	blobPath := filepath.Join(tmpDir, "kuda.gtsv3raw")
	if err := os.WriteFile(blobPath, rawBlob, 0o644); err != nil {
		t.Fatalf("write blob: %v", err)
	}

	// 5. Collect ALL examples/*.kd + stdlib/*.kd + selfhost/compiler.kd.
	var files []string
	for _, pat := range []string{"../examples/*.kd", "../stdlib/*.kd", "../selfhost/compiler.kd"} {
		m, gerr := filepath.Glob(pat)
		if gerr != nil {
			t.Fatalf("glob %s: %v", pat, gerr)
		}
		sort.Strings(m)
		files = append(files, m...)
	}
	if len(files) < 20 {
		t.Fatalf("expected >= 20 real .kd files, found %d", len(files))
	}

	args := append([]string{blobPath}, files...)
	cmd := exec.Command(binPath, args...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("ast_driver failed: %v\nstderr: %s", err, errBuf.String())
	}

	lines := strings.Split(strings.TrimSpace(outBuf.String()), "\n")
	if len(lines) != len(files)*2 {
		t.Fatalf("expected %d output lines, got %d:\n%s", len(files)*2, len(lines), outBuf.String())
	}

	totalDecls := uint32(0)
	totalLinear, totalFSM, totalWire, totalBits, totalSpec, totalRecv, totalErrU := uint32(0), uint32(0), uint32(0), uint32(0), uint32(0), uint32(0), uint32(0)
	parseKV := func(line string) map[string]string {
		m := make(map[string]string)
		for _, tok := range strings.Fields(line) {
			if eq := strings.IndexByte(tok, '='); eq > 0 {
				m[tok[:eq]] = tok[eq+1:]
			}
		}
		return m
	}
	getU32 := func(m map[string]string, k string) uint32 {
		v, _ := strconv.ParseUint(m[k], 10, 32)
		return uint32(v)
	}

	for i, fpath := range files {
		src, err := os.ReadFile(fpath)
		if err != nil {
			t.Fatalf("read %s: %v", fpath, err)
		}
		goFile, goDiags, perr := frontend.Parse(fpath, src)
		if perr != nil || len(goDiags) > 0 {
			t.Fatalf("frontend.Parse failed on %s: %v (%v)", fpath, perr, goDiags)
		}
		want := summarizeGoAST(goFile)
		got := parseKV(lines[i*2])
		gotK := parseKV(lines[i*2+1])
		if got["OK"] != "true" {
			t.Fatalf("pure-Kuda ast_build_from_src failed on %s: %s", fpath, lines[i*2])
		}
		kdKindsDig, _ := strconv.ParseUint(gotK["KINDS_DIG"], 10, 64)
		checkEq := func(field string, kdVal, goVal uint32) {
			if kdVal != goVal {
				t.Fatalf("AST parity mismatch on %s field %s: kuda=%d go=%d (raw: %s)", fpath, field, kdVal, goVal, lines[i*2])
			}
		}
		checkEq("DECL", getU32(got, "DECL"), want.declCount)
		checkEq("IMP", getU32(got, "IMP"), want.impCount)
		checkEq("FN", getU32(got, "FN"), want.fnCount)
		checkEq("ST", getU32(got, "ST"), want.stCount)
		checkEq("EN", getU32(got, "EN"), want.enCount)
		checkEq("TR", getU32(got, "TR"), want.trCount)
		checkEq("IMPL", getU32(got, "IMPL"), want.implCount)
		checkEq("CAP", getU32(got, "CAP"), want.capCount)
		checkEq("CONST", getU32(got, "CONST"), want.constCount)
		checkEq("VAR", getU32(got, "VAR"), want.glbCount)
		checkEq("ALIAS", getU32(got, "ALIAS"), want.aliasCount)
		checkEq("EXT", getU32(got, "EXT"), want.extCount)
		checkEq("VER", getU32(got, "VER"), want.verCount)
		checkEq("TST", getU32(got, "TST"), want.tstCnt)
		if kdKindsDig != want.kindsDigest {
			t.Fatalf("AST decl-kind sequence digest mismatch on %s: kuda=%d go=%d", fpath, kdKindsDig, want.kindsDigest)
		}
		totalDecls += want.declCount
		totalLinear += getU32(got, "LIN")
		totalFSM += getU32(got, "FSM")
		totalWire += getU32(got, "WIRE")
		totalBits += getU32(got, "BITS")
		totalSpec += getU32(got, "SPEC")
		totalRecv += getU32(got, "RECV")
		totalErrU += getU32(got, "ERRU")
	}

	if totalLinear == 0 || totalFSM == 0 || totalWire == 0 || totalBits == 0 || totalSpec == 0 || totalRecv == 0 || totalErrU == 0 {
		t.Fatalf("expected all feature flags > 0: linear=%d fsm=%d wire=%d bits=%d spec=%d recv=%d err_union=%d",
			totalLinear, totalFSM, totalWire, totalBits, totalSpec, totalRecv, totalErrU)
	}
	t.Logf("kudac/ast.kd: %d/%d real .kd files (%d top-level decls) 100%% EXACT AST decl count + kind-order parity!",
		len(files), len(files), totalDecls)
	t.Logf("  features extracted: linear=%d fsm=%d wire=%d bits=%d specialize=%d receiver=%d err_union=%d",
		totalLinear, totalFSM, totalWire, totalBits, totalSpec, totalRecv, totalErrU)
	t.Logf("  bin=%d B | compile=%v | zero_alloc=true (%d/%d binary funcs allocates:null, %d pure AST/parser funcs syscall:null)",
		buildRes.BinarySize, buildRes.CompileTime, len(facts), len(facts), pureFuncs)
}
