package stdlib_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/lint"
	"github.com/odvcencio/kuda/stdlib"
)

func findNode(t *testing.T) string {
	t.Helper()
	if p, err := exec.LookPath("node"); err == nil {
		return p
	}
	if envNode := os.Getenv("KUDA_NODE"); envNode != "" {
		if _, err := os.Stat(envNode); err == nil {
			return envNode
		}
	}
	t.Fatalf("node binary required for live WASM32 verification")
	return ""
}

// runDualC23AndWasm32Buf compiles source for BOTH native C23 (ftlc -std=gnu23 -O3 --facts,
// verifying allocates == null for every non-runtime function) AND freestanding 0-import WASM32,
// passes a shared mutable scratch buffer (mut buf: []mut u8, ro: []u8) of bufLen bytes,
// and asserts both backends return the exact same uint32 result `want`.
func runDualC23AndWasm32Buf(t *testing.T, pkgPrefix, name, source, entry string, bufLen int, want uint32, useBuf bool) {
	t.Helper()
	ftlc, ferr := c23.FindFTLC()
	if ferr != nil {
		t.Fatalf("ftlc required for zero-alloc proof: %v", ferr)
	}
	nodeBin := findNode(t)
	tmp := t.TempDir()

	// 1. Native C23 via ftlc -std=gnu23 -O3 -Wall -Wextra -Werror --facts.
	cMod, cDiags, err := frontend.Compile(name+".kd", []byte(source))
	if err != nil {
		t.Fatalf("%s C23 compile failed: %v\n%s", name, err, frontend.RenderDiagnostics([]byte(source), cDiags))
	}
	// An allocation assertion keeps the function out of line so ftlc
	// reports its own facts even when all call sites could be inlined.
	if name == "sort" || name == "collections" {
		for _, fn := range cMod.Funcs {
			fn.AssertFacts = append(fn.AssertFacts, ir.AssertFact{Field: "allocates", Value: "none"})
		}
	}
	cRes, err := c23.Emit(cMod, c23.Options{EmitMainWrapper: false, EnableDCE: false})
	if err != nil {
		t.Fatalf("%s c23.Emit failed: %v", name, err)
	}
	cEntry := cRes.FuncNames[entry]
	if cEntry == "" {
		cEntry = pkgPrefix + "_" + entry
	}
	var cDriver string
	if useBuf {
		cDriver = "\n#include <stdio.h>\n#include <stdint.h>\nint main(void) {\n" +
			"  uint8_t buf[" + uintToDec(uint32(bufLen)) + "] = {0};\n" +
			"  uint8_t tiny[4] = {0};\n" +
			"  uint32_t rc = " + cEntry + "((kd_slice_mut_u8){buf, " + uintToDec(uint32(bufLen)) + "}, (kd_slice_u8){buf, " + uintToDec(uint32(bufLen)) + "}, (kd_slice_mut_u8){tiny, 4});\n" +
			"  printf(\"%u\\n\", (unsigned)rc);\n" +
			"  return rc == " + uintToDec(want) + "u ? 0 : 1;\n}\n"
	} else {
		cDriver = "\n#include <stdio.h>\n#include <stdint.h>\nint main(void) {\n" +
			"  uint32_t rc = " + cEntry + "();\n" +
			"  printf(\"%u\\n\", (unsigned)rc);\n" +
			"  return rc == " + uintToDec(want) + "u ? 0 : 1;\n}\n"
	}
	cp := filepath.Join(tmp, name+".c")
	bp := filepath.Join(tmp, name+"_bin")
	fp := filepath.Join(tmp, "facts.json")
	if err := os.WriteFile(cp, []byte(cRes.Source+cDriver), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(ftlc, "--cache=off", "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--facts="+fp, cp, "-o", bp).CombinedOutput(); err != nil {
		t.Fatalf("%s ftlc compile failed: %v\n%s", name, err, string(out))
	}
	fraw, err := os.ReadFile(fp)
	if err != nil {
		t.Fatal(err)
	}
	var facts struct {
		Functions []struct {
			Name      string          `json:"name"`
			Runtime   bool            `json:"runtime"`
			Allocates json.RawMessage `json:"allocates"`
		} `json:"functions"`
	}
	if err := json.Unmarshal(fraw, &facts); err != nil {
		t.Fatal(err)
	}
	checked := make(map[string]bool)
	for _, fn := range facts.Functions {
		if fn.Runtime {
			continue
		}
		if string(fn.Allocates) != "null" {
			t.Fatalf("%s ftlc --facts for %s: expected allocates: null, got %s", name, fn.Name, fn.Allocates)
		}
		checked[fn.Name] = true
	}
	if name == "sort" || name == "collections" {
		for _, sym := range cRes.FuncNames {
			if !checked[sym] {
				t.Fatalf("missing allocation facts for %s (%d checked)", sym, len(checked))
			}
		}
	}
	t.Logf("%d user functions with allocates: null", len(checked))
	cOut, err := exec.Command(bp).CombinedOutput()
	if err != nil {
		t.Fatalf("%s C23 run failed: %v\n%s", name, err, string(cOut))
	}
	cGot := strings.TrimSpace(string(cOut))
	wantStr := uintToDec(want)
	if cGot != wantStr {
		t.Fatalf("%s C23 got=%s want=%s", name, cGot, wantStr)
	}

	// 2. Freestanding 0-import WASM32 + live Node execution.
	wMod, wDiags, err := frontend.Compile(name+".kd", []byte(source), frontend.WithPtrSize(4))
	if err != nil {
		t.Fatalf("%s WASM32 compile failed: %v\n%s", name, err, frontend.RenderDiagnostics([]byte(source), wDiags))
	}
	art, err := wasm32.EmitArtifact(wMod)
	if err != nil {
		t.Fatalf("%s wasm32.EmitArtifact failed: %v", name, err)
	}
	wp := filepath.Join(tmp, name+".wasm")
	if err := os.WriteFile(wp, art.Bytes, 0o600); err != nil {
		t.Fatal(err)
	}
	js := `
import fs from "node:fs";
const bytes = fs.readFileSync(process.argv[2]);
const mod = new WebAssembly.Module(bytes);
const imports = WebAssembly.Module.imports(mod);
if (imports.length !== 0) throw new Error("expected 0 host imports, got " + imports.length);
const ex = new WebAssembly.Instance(mod).exports;
const entry = process.argv[3];
const bufLen = Number(process.argv[4]);
const sl = (ptr, len) => (BigInt(len) << 32n) | BigInt(ptr);
let got;
if (bufLen > 0) {
  const bufPtr = 16384;
  const tinyPtr = 16384 + bufLen + 64;
  got = ex[entry](sl(bufPtr, bufLen), sl(bufPtr, bufLen), sl(tinyPtr, 4)) >>> 0;
} else {
  got = ex[entry]() >>> 0;
}
console.log(got);
`
	jp := filepath.Join(tmp, "run.mjs")
	if err := os.WriteFile(jp, []byte(js), 0o600); err != nil {
		t.Fatal(err)
	}
	argLen := "0"
	if useBuf {
		argLen = uintToDec(uint32(bufLen))
	}
	wOut, err := exec.Command(nodeBin, jp, wp, entry, argLen).CombinedOutput()
	if err != nil {
		t.Fatalf("%s Node WASM32 failed: %v\n%s", name, err, string(wOut))
	}
	wGot := strings.TrimSpace(string(wOut))
	if wGot != cGot || wGot != wantStr {
		t.Fatalf("%s parity mismatch: C23=%s WASM32=%s want=%s", name, cGot, wGot, wantStr)
	}
	t.Logf("std.%-11s C23(zero_alloc=true, funcs=%d) == WASM32(%d B, imports=0) == %s",
		name, len(facts.Functions), len(art.Bytes), wGot)
}

func uintToDec(v uint32) string {
	if v == 0 {
		return "0"
	}
	var buf [12]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

func checkStdlibSourceClean(t *testing.T, modName string) []byte {
	t.Helper()
	src, ok := stdlib.Source(modName)
	if !ok {
		t.Fatalf("stdlib.Source(%q) missing", modName)
	}
	_, diags, err := frontend.Compile("std/"+modName+".kd", src)
	if err != nil || len(diags) != 0 {
		t.Fatalf("std.%s frontend.Compile failed: err=%v\n%s", modName, err, frontend.RenderDiagnostics(src, diags))
	}
	rep, lerr := lint.LintKDSource("std/"+modName+".kd", src, lint.Options{Strict: true, CheckArchInvariants: true})
	if lerr != nil || !rep.Passed || rep.Errors != 0 || rep.Warnings != 0 {
		t.Fatalf("std.%s lint --strict failed: err=%v findings=%+v", modName, lerr, rep.Findings)
	}
	return src
}

func TestStdlibTextJsonPathErgonomics(t *testing.T) {
	if got := len(stdlib.Modules()); got != 17 {
		t.Fatalf("len(stdlib.Modules()) = %d, want 17 (%v)", got, stdlib.Modules())
	}

	// 1. std.text
	textSrc := checkStdlibSourceClean(t, "text")
	const textDriver = `
func bytes_eq(a: []u8, b: []u8) -> bool {
    if a.len != b.len {
        return false
    }
    for i in 0..a.len {
        if a[i] != b[i] {
            return false
        }
    }
    return true
}

@target(bin, wasm32)
func VerifyText(mut buf: []mut u8, ro: []u8, mut tiny: []mut u8) -> u32 {
    if IndexOfByte(b"hello/world/test", 47u8) != 5 { return 101u32 }
    if LastIndexOfByte(b"hello/world/test", 47u8) != 11 { return 102u32 }
    if IndexOfByte(b"abc", 122u8) != -1 { return 103u32 }
    if LastIndexOfByte(b"", 97u8) != -1 { return 104u32 }

    if IndexOfSub(b"aaaaab", b"aaab") != 2 { return 110u32 }
    if IndexOfSub(b"abc", b"") != 0 { return 111u32 }
    if IndexOfSub(b"ab", b"abc") != -1 { return 112u32 }
    if IndexOfSub(b"hello world", b"xyz") != -1 { return 113u32 }

    if !EqIgnoreAsciiCase(b"KuDa-V0.9!", b"kuda-v0.9!") { return 120u32 }
    if EqIgnoreAsciiCase(b"abc", b"abd") { return 121u32 }
    if EqIgnoreAsciiCase(b"abc", b"abcd") { return 122u32 }

    if !bytes_eq(TrimAscii(b" \t\r\nhello world\n\t "), b"hello world") { return 130u32 }
    if TrimAscii(b" \t\n ").len != 0 { return 131u32 }
    if !bytes_eq(TrimPrefix(b"std.text", b"std."), b"text") { return 132u32 }
    if !bytes_eq(TrimPrefix(b"std.text", b"foo."), b"std.text") { return 133u32 }
    if !bytes_eq(TrimSuffix(b"app.kd", b".kd"), b"app") { return 134u32 }
    if !bytes_eq(TrimSuffix(b"app.kd", b".go"), b"app.kd") { return 135u32 }

    // Delimiter cursor skipping empty segments: ",,alpha,beta,,gamma,"
    let csv: []u8 = b",,alpha,beta,,gamma,"
    let zsp = SplitSpan.{ start: 0, end: 0, next: 0 }
    let s1o = SplitNext(csv, 0, 44u8)
    let s1 = s1o ?? zsp
    if s1o.is_none() || !bytes_eq(csv[s1.start..s1.end], b"alpha") { return 140u32 }
    let s2o = SplitNext(csv, s1.next, 44u8)
    let s2 = s2o ?? zsp
    if s2o.is_none() || !bytes_eq(csv[s2.start..s2.end], b"beta") { return 141u32 }
    let s3o = SplitNext(csv, s2.next, 44u8)
    let s3 = s3o ?? zsp
    if s3o.is_none() || !bytes_eq(csv[s3.start..s3.end], b"gamma") { return 142u32 }
    if SplitNext(csv, s3.next, 44u8).is_some() { return 143u32 }

    // Integer parsing edge cases + exact overflow rejection.
    let zpu = Parsed.{ val: 0u64, consumed: 0 }
    let pu0o = ParseU64(b"0")
    if pu0o.is_none() || (pu0o ?? zpu).val != 0u64 { return 150u32 }
    let pumo = ParseU64(b"18446744073709551615")
    if pumo.is_none() || (pumo ?? zpu).val != 18446744073709551615u64 { return 151u32 }
    if ParseU64(b"18446744073709551616").is_some() { return 152u32 }
    if ParseU64(b"").is_some() || ParseU64(b"12a").is_some() { return 153u32 }

    let zpi = Parsed.{ val: 0i64, consumed: 0 }
    let pi0o = ParseI64(b"0")
    if pi0o.is_none() || (pi0o ?? zpi).val != 0 { return 160u32 }
    let pipo = ParseI64(b"+42")
    if pipo.is_none() || (pipo ?? zpi).val != 42 { return 161u32 }
    let pino = ParseI64(b"-9223372036854775808")
    let min_i64: i64 = (0 - 9223372036854775807) - 1
    if pino.is_none() || (pino ?? zpi).val != min_i64 { return 162u32 }
    if ParseI64(b"9223372036854775808").is_some() { return 163u32 }
    if ParseI64(b"-9223372036854775809").is_some() { return 164u32 }
    if ParseI64(b"-").is_some() { return 165u32 }

    let pho = ParseHexU64(b"0xdeadBEEF")
    if pho.is_none() || (pho ?? zpu).val != 0xdeadbeefu64 { return 170u32 }
    if ParseHexU64(b"0x").is_some() || ParseHexU64(b"10000000000000000").is_some() { return 171u32 }
    let phmo = ParseHexU64(b"ffffffffffffffff")
    if phmo.is_none() || (phmo ?? zpu).val != 0xffffffffffffffffu64 { return 172u32 }

    // Formatting into caller []mut u8 buffer (incl. 0, i64 min, u64 max, overflow).
    let nu0: usize = FmtU64(0u64, buf)
    if nu0 != 1 || !bytes_eq(ro[0..nu0], b"0") { return 180u32 }
    let num: usize = FmtU64(18446744073709551615u64, buf)
    if !bytes_eq(ro[0..num], b"18446744073709551615") { return 181u32 }
    let nim: usize = FmtI64(min_i64, buf)
    if !bytes_eq(ro[0..nim], b"-9223372036854775808") { return 182u32 }
    let nh: usize = FmtHexU64(0xdeadbeefu64, buf)
    if !bytes_eq(ro[0..nh], b"deadbeef") { return 183u32 }
    if FmtU64(12345u64, tiny) != 0 { return 184u32 }
    if FmtI64(-12345, tiny) != 0 { return 185u32 }
    if FmtHexU64(0x10000u64, tiny) != 0 { return 186u32 }
    return 1001u32
}
`
	runDualC23AndWasm32Buf(t, "std_text", "text", string(textSrc)+textDriver, "VerifyText", 64, 1001, true)

	// 2. std.json
	jsonSrc := checkStdlibSourceClean(t, "json")
	const jsonDriver = `
func jbytes_eq(a: []u8, b: []u8) -> bool {
    if a.len != b.len {
        return false
    }
    for i in 0..a.len {
        if a[i] != b[i] {
            return false
        }
    }
    return true
}

@target(bin, wasm32)
func VerifyJson(mut out: []mut u8, ro: []u8, mut tiny: []mut u8) -> u32 {
    var w: JsonBuf = JsonInit(256)
    ObjBegin(&mut w, out)
    Key(&mut w, out, b"nested")
    ObjBegin(&mut w, out)
    Key(&mut w, out, b"id")
    I64Val(&mut w, out, 999)
    ObjEnd(&mut w, out)
    Key(&mut w, out, b"msg")
    StrVal(&mut w, out, b"hi \"k\"\n\t\\\x01")
    Key(&mut w, out, b"arr")
    ArrBegin(&mut w, out)
    I64Val(&mut w, out, -42)
    BoolVal(&mut w, out, true)
    NullVal(&mut w, out)
    ArrEnd(&mut w, out)
    Key(&mut w, out, b"id")
    I64Val(&mut w, out, -7)
    Key(&mut w, out, b"maxu")
    U64Val(&mut w, out, 18446744073709551615u64)
    Key(&mut w, out, b"flag")
    BoolVal(&mut w, out, false)
    ObjEnd(&mut w, out)
    if w.overflow || w.depth != 0u32 { return 201u32 }

    let doc: []u8 = ro[0..w.pos]
    let want: []u8 = b"{\"nested\":{\"id\":999},\"msg\":\"hi \\\"k\\\"\\n\\t\\\\\\u0001\",\"arr\":[-42,true,null],\"id\":-7,\"maxu\":18446744073709551615,\"flag\":false}"
    if !jbytes_eq(doc, want) { return 202u32 }

    // Top-level find_field_value must skip nested decoy {"id":999} and return -7!
    let zsp = JsonSpan.{ start: 0, end: 0 }
    let zi = JsonI64.{ val: 0, end: 0 }
    let zb = JsonBool.{ end: 0, val: false }
    let id_spo = FindFieldValue(doc, b"id")
    if id_spo.is_none() { return 210u32 }
    let id_sp = id_spo ?? zsp
    let id_valo = ScanI64(doc[id_sp.start..id_sp.end], 0)
    if id_valo.is_none() || (id_valo ?? zi).val != -7 { return 211u32 }

    let msg_spo = FindFieldValue(doc, b"msg")
    if msg_spo.is_none() { return 212u32 }
    let msg_sp = msg_spo ?? zsp
    let msg_stro = ScanString(doc, msg_sp.start)
    if msg_stro.is_none() || (msg_stro ?? zsp).end != msg_sp.end { return 213u32 }

    let flag_spo = FindFieldValue(doc, b"flag")
    if flag_spo.is_none() { return 214u32 }
    let flag_sp = flag_spo ?? zsp
    let bvo = ScanBool(doc, flag_sp.start)
    if bvo.is_none() || (bvo ?? zb).val { return 215u32 }

    let nest_spo = FindFieldValue(doc, b"nested")
    let nest_sp = nest_spo ?? zsp
    if nest_spo.is_none() || !jbytes_eq(doc[nest_sp.start..nest_sp.end], b"{\"id\":999}") { return 216u32 }
    if FindFieldValue(doc, b"missing").is_some() { return 217u32 }

    // Escaped key matching + deep skip_value + invalid syntax rejections.
    let esc_doc: []u8 = b"{ \"a\\nb\" : [1, {\"x\": \"}]\\\"\", \"y\": -1.25e+3}, true, null] }"
    let evo = FindFieldValue(esc_doc, b"a\nb")
    let ev = evo ?? zsp
    if evo.is_none() || SkipValue(esc_doc, ev.start) != ev.end { return 220u32 }
    if SkipValue(b"[1, 2", 0) != 0 { return 221u32 }
    if ScanI64(b"01", 0).is_some() || ScanI64(b"+5", 0).is_some() { return 222u32 }
    if ScanString(b"\"bad\nstr\"", 0).is_some() || ScanString(b"\"\\q\"", 0).is_some() { return 223u32 }
    let min_i64: i64 = (0 - 9223372036854775807) - 1
    let jmo = ScanI64(b"-9223372036854775808", 0)
    if jmo.is_none() || (jmo ?? zi).val != min_i64 { return 224u32 }

    // Overflow flag when writer cap is too small.
    var tw: JsonBuf = JsonInit(4)
    ObjBegin(&mut tw, tiny)
    Key(&mut tw, tiny, b"hello")
    if !tw.overflow { return 225u32 }
    return 1002u32
}
`
	runDualC23AndWasm32Buf(t, "std_json", "json", string(jsonSrc)+jsonDriver, "VerifyJson", 256, 1002, true)

	// 3. std.path
	pathSrc := checkStdlibSourceClean(t, "path")
	const pathDriver = `
func pbytes_eq(a: []u8, b: []u8) -> bool {
    if a.len != b.len {
        return false
    }
    for i in 0..a.len {
        if a[i] != b[i] {
            return false
        }
    }
    return true
}

@target(bin, wasm32)
func VerifyPath(mut buf: []mut u8, ro: []u8, mut tiny: []mut u8) -> u32 {
    if !IsAbs(b"/etc/hosts") || IsAbs(b"etc/hosts") || IsAbs(b"") { return 301u32 }
    if !pbytes_eq(Basename(b"/a/b/c.kd"), b"c.kd") { return 302u32 }
    if !pbytes_eq(Basename(b"/a/b/"), b"b") { return 303u32 }
    if !pbytes_eq(Basename(b"///"), b"/") { return 304u32 }
    if !pbytes_eq(Basename(b""), b".") { return 305u32 }

    if !pbytes_eq(Dirname(b"/a/b/c.kd"), b"/a/b") { return 310u32 }
    if !pbytes_eq(Dirname(b"/foo"), b"/") { return 311u32 }
    if !pbytes_eq(Dirname(b"foo"), b".") { return 312u32 }
    if !pbytes_eq(Dirname(b"/a/b/"), b"/a") { return 313u32 }
    if !pbytes_eq(Dirname(b""), b".") { return 314u32 }

    if !pbytes_eq(Ext(b"foo.tar.gz"), b".gz") { return 320u32 }
    if Ext(b".gitignore").len != 0 { return 321u32 }
    if Ext(b"/dir.d/file").len != 0 { return 322u32 }
    if !pbytes_eq(Stem(b"foo.tar.gz"), b"foo.tar") { return 323u32 }
    if !pbytes_eq(Stem(b".gitignore"), b".gitignore") { return 324u32 }
    if !HasExt(b"src/main.kd", b".kd") || !HasExt(b"src/main.kd", b"kd") { return 325u32 }
    if HasExt(b"src/main.kd", b".go") { return 326u32 }

    let j1: usize = Join(b"a/b/", b"c.kd", buf)
    if !pbytes_eq(ro[0..j1], b"a/b/c.kd") { return 330u32 }
    let j2: usize = Join(b"/", b"fs", buf)
    if !pbytes_eq(ro[0..j2], b"/fs") { return 331u32 }
    let j3: usize = Join(b"a/b", b"/abs", buf)
    if !pbytes_eq(ro[0..j3], b"/abs") { return 332u32 }
    if Join(b"abcdef", b"ghijkl", tiny) != 0 { return 333u32 }

    let c1: usize = Clean(b"/a/../../b//./c", buf)
    if !pbytes_eq(ro[0..c1], b"/b/c") { return 340u32 }
    let c2: usize = Clean(b"a//b/./c/../d", buf)
    if !pbytes_eq(ro[0..c2], b"a/b/d") { return 341u32 }
    let c3: usize = Clean(b"../a/../b", buf)
    if !pbytes_eq(ro[0..c3], b"../b") { return 342u32 }
    let c4: usize = Clean(b"a/b/../..", buf)
    if !pbytes_eq(ro[0..c4], b".") { return 343u32 }
    let c5: usize = Clean(b"///", buf)
    if !pbytes_eq(ro[0..c5], b"/") { return 344u32 }

    if !IsSafeRel(b"src/main.kd") || !IsSafeRel(b"./a/b") || !IsSafeRel(b"a/../b") { return 350u32 }
    if IsSafeRel(b"") || IsSafeRel(b"/etc/passwd") { return 351u32 }
    if IsSafeRel(b"../secret") || IsSafeRel(b"a/../../secret") || IsSafeRel(b"..") { return 352u32 }
    if IsSafeRel(b"a\\b") { return 353u32 }
    return 1003u32
}
`
	runDualC23AndWasm32Buf(t, "std_path", "path", string(pathSrc)+pathDriver, "VerifyPath", 128, 1003, true)
}

const fixedCollectionsDriver = `
@target(bin, wasm32)
func VerifyCollectionsV09() -> u32 {
    let tables = CheckTables()
    if tables != 0u32 { return tables }
    var bs: BitSet256 = BitSet256.{}
    BitsetInit(&mut bs)
    if BitsetFirstSet(&bs) != -1 || BitsetPopcount(&bs) != 0u32 { return 401u32 }
    BitsetSet(&mut bs, 130u32)
    if BitsetFirstSet(&bs) != 130 || BitsetPopcount(&bs) != 1u32 { return 402u32 }
    BitsetSet(&mut bs, 5u32)
    BitsetSet(&mut bs, 255u32)
    if BitsetFirstSet(&bs) != 5 || BitsetPopcount(&bs) != 3u32 { return 403u32 }
    BitsetClear(&mut bs, 5u32)
    if BitsetFirstSet(&bs) != 130 || BitsetPopcount(&bs) != 2u32 { return 404u32 }

    if !BitsetHas(&bs, 130u32) || BitsetCount(&bs) != 2u32 { return 407u32 }
    var slab: Slab64
    Slab64Init(&mut slab)
    let h = SlabAlloc(&mut slab, 9)
    if !Slab64Has(&slab, h) || Slab64Get(&slab, h) != 9 || !SlabFree(&mut slab, h) { return 409u32 }
    return 1004u32
}
`
