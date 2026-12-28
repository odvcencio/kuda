package stdlib_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

func TestP9TextWireCursors(t *testing.T) {
	src := checkStdlibSourceClean(t, "wire")
	const driver = `
func CheckWire(mut buf: []mut u8, ro: []u8, mut tiny: []mut u8) -> u32 {
    var w = NewByteWriter(buf)
    if !WriteU16BE(&mut w,0x1234) || !WriteI32LE(&mut w,-78) { return 1; }
    if !WriteU64BE(&mut w,0xffffffffffffffffu64) { return 2; }
    if !WriteF32BE(&mut w,1.5) || !WriteF64LE(&mut w,-0.25) { return 3; }
    if !WriteZigZag(&mut w,-9223372036854775807i64-1) || !WriteZigZag(&mut w,17) { return 4; }
    if !WriteBytes(&mut w,b"abc") || !WriteBytes(&mut w,b"") { return 5; }
    if ro[0] != 18 || ro[1] != 52 || ro[2] != 178 || ro[5] != 255 { return 6; }
    if ro[14] != 63 || ro[15] != 192 || ro[24] != 208 || ro[25] != 191 { return 7; }
    if ro[35] != 1 || ro[36] != 34 || ro[37] != 3 || w.pos != 42 { return 8; }
    var r = NewByteReader(ro[0..w.pos])
    if ReadU16BE(&mut r) != 0x1234 || ReadI32LE(&mut r) != -78 { return 9; }
    if ReadU64BE(&mut r) != 0xffffffffffffffffu64 { return 10; }
    if ReadF32BE(&mut r) != 1.5 || ReadF64LE(&mut r) != -0.25 { return 11; }
    if ReadZigZag(&mut r) != -9223372036854775807i64-1 || ReadZigZag(&mut r) != 17 { return 12; }
    let s = ReadBytes(&mut r)
    if s.len != 3 || s[2] != 99 || ReadBytes(&mut r).len != 0 { return 13; }
    if r.pos != w.pos || r.err != CursorError.Ok { return 14; }
    if ReadU8(&mut r) != 0 || r.err != CursorError.Eof || r.pos != w.pos { return 15; }
    tiny[0] = 91
    var small = NewByteWriter(tiny)
    if WriteBytes(&mut small,b"1234") || WriteU8(&mut small,1) { return 16; }
    if tiny[0] != 91 || small.pos != 0 || small.err != CursorError.Eof { return 17; }
    var short = NewByteReader(b"\x03ab")
    if ReadBytes(&mut short).len != 0 || short.pos != 0 || short.err != CursorError.Eof { return 18; }
    var bad = NewByteReader(b"\xff\xff\xff\xff\xff\xff\xff\xff\xff\x02")
    if ReadUvarint(&mut bad) != 0 || bad.err != CursorError.Overflow || bad.pos != 0 { return 19; }
    var overlong = NewByteReader(b"\x80\x00")
    if ReadUvarint(&mut overlong) != 0 || overlong.err != CursorError.Overflow { return 20; }
    var incomplete = NewByteReader(b"\x80")
    if ReadUvarint(&mut incomplete) != 0 || incomplete.err != CursorError.Eof || incomplete.pos != 0 { return 21; }
    return 0
}
`
	runDualC23AndWasm32Buf(t, "std_wire", "wire", string(src)+driver, "CheckWire", 128, 0, true)
}

func TestWireFloatBits(t *testing.T) {
	src := checkStdlibSourceClean(t, "wire")
	const driver = `
func CheckFloatBits(mut buf: []mut u8, ro: []u8, mut tiny: []mut u8) -> u32 {
    // Signed zero, smallest subnormal, finite maximum, infinity and a quiet NaN payload.
    let words: [5]u32 = [0x80000000u32, 1u32, 0x7f7fffffu32, 0x7f800000u32, 0x7fc01234u32]
    let longs: [5]u64 = [0x8000000000000000u64, 1u64, 0x7fefffffffffffffu64, 0x7ff0000000000000u64, 0x7ff8000012345678u64]
    var w = NewByteWriter(buf[1..])
    for i in 0..5 {
        let a = math.f32_from_bits(words[i])
        let b = math.f64_from_bits(longs[i])
        if !WriteF32LE(&mut w,a) || !WriteF32BE(&mut w,a) { return 1 }
        if !WriteF64LE(&mut w,b) || !WriteF64BE(&mut w,b) { return 2 }
    }
    if w.pos != 120 || ro[4] != 128 || ro[5] != 128 || ro[16] != 128 || ro[17] != 128 { return 3 }
    var r = NewByteReader(ro[1..121])
    for i in 0..5 {
        if math.f32_bits(ReadF32LE(&mut r)) != words[i] || math.f32_bits(ReadF32BE(&mut r)) != words[i] { return 4 }
        if math.f64_bits(ReadF64LE(&mut r)) != longs[i] || math.f64_bits(ReadF64BE(&mut r)) != longs[i] { return 5 }
    }
    tiny[0] = 77
    var short = NewByteWriter(tiny[0..1])
    if WriteF32LE(&mut short,1.0) || short.pos != 0 || tiny[0] != 77 { return 6 }
    return 0
}
`
	runDualC23AndWasm32Buf(t, "std_wire", "wire", string(src)+driver, "CheckFloatBits", 128, 0, true)
}

func TestP9TextWireText(t *testing.T) {
	src := checkStdlibSourceClean(t, "text")
	const driver = `
func CheckText(mut buf: []mut u8, ro: []u8, mut tiny: []mut u8) -> u32 {
    if ValidUTF8(b"\xc0\x80") || ValidUTF8(b"\xe0\x9f\x80") || ValidUTF8(b"\xed\xa0\x80") { return 1; }
    if ValidUTF8(b"\xf4\x90\x80\x80") || ValidUTF8(b"\xe1\x80") || ValidUTF8(b"\x80") { return 2; }
    var b = NewStringBuilder(buf)
    if !AppendStr(&mut b,"Go") || !AppendCodepoint(&mut b,0x20ac) || !AppendCodepoint(&mut b,0x10ffff) { return 3; }
    if AppendCodepoint(&mut b,0xdfff) || BuilderString(&b).len != 9 || !ValidUTF8(ro[0..9]) { return 4; }
    let a = UTF8Next(ro,2)
    if !a.ok || a.value != 0x20ac || a.next != 5 || UTF8Next(ro,5).value != 0x10ffff { return 5; }
    BuilderReset(&mut b)
    if b.count != 0 { return 6; }
    var t = NewStringBuilder(tiny)
    if !AppendByte(&mut t,88) || AppendCodepoint(&mut t,0x10000) || AppendStr(&mut t,"abcd") || t.count != 1 { return 7; }
    if UpperUnicode(0x3c2) != 0x3a3 || LowerUnicode(0x10400) != 0x10428 || UpperUnicode(0xb5) != 0x39c { return 8; }
    if LowerUnicode(0x130) != 105 || UpperUnicode(0x44f) != 0x42f || LowerUnicode(0x212a) != 107 { return 9; }
    if LowerUnicode(65) != 97 || UpperASCII(122) != 90 || LowerUnicode(0xfffd) != 0xfffd { return 10; }
    if IndexOfSub(b"aaaaaaab",b"aaab") != 4 || IndexOfSub(b"abc",b"") != 0 || IndexOfSub(b"xy",b"xyz") != -1 { return 11; }
    return 0
}
`
	runDualC23AndWasm32Buf(t, "std_text", "text", string(src)+driver, "CheckText", 128, 0, true)
}

func TestP9TextWireFloat(t *testing.T) {
	src := checkStdlibSourceClean(t, "text")
	const driver = `
func float_eq(buf: []u8, n: usize, want: []u8) -> bool {
    if n != want.len { return false; }
    for i in 0..n {
        if buf[i] != want[i] { return false; }
    }
    return true
}

func CheckFloat(mut buf: []mut u8, ro: []u8, mut tiny: []mut u8) -> u32 {
    let x = ParseF64(b"-12.5e-1")
    if !x.ok || x.val != -1.25 || x.consumed != 8 { return 1; }
    if !float_eq(ro,FmtF64(x.val,2,false,8,48,buf),b"-0001.25") { return 2; }
    if !float_eq(ro,FmtF64(9.999,2,true,10,32,buf),b"  1.00e+01") { return 3; }
    if !float_eq(ro,FmtF64(2.5,0,false,0,32,buf),b"2") || !float_eq(ro,FmtF64(3.5,0,false,0,32,buf),b"4") { return 4; }
    if !float_eq(ro,FmtF64(0.1,17,false,0,32,buf),b"0.10000000000000001") { return 5; }
    if !float_eq(ro,FmtF64(0.00123,2,true,0,32,buf),b"1.23e-03") { return 6; }
    if ParseF64(b".").ok || ParseF64(b"1e-").ok || ParseF64(b"nan").ok || ParseF64(b"1.0x").ok { return 7; }
    if ParseF64(b"1.7976931348623159e308").ok || ParseF64(b"1e9090").ok { return 8; }
    let z = ParseF64(b"-1e-1000")
    if !z.ok || math.f64_bits(z.val) != (1u64 << 63) || !float_eq(ro,FmtF64(z.val,0,false,0,32,buf),b"-0") { return 9; }
    let min = ParseF64(b"4.9406564584124654e-324")
    if !min.ok || math.f64_bits(min.val) != 1 || !float_eq(ro,FmtF64(min.val,3,true,0,32,buf),b"4.941e-324") { return 10; }
    let max = ParseF64(b"1.7976931348623157e308")
    if !max.ok || math.f64_bits(max.val) != 0x7fefffffffffffffu64 { return 11; }
    if !float_eq(ro,FmtF64(max.val,16,true,0,32,buf),b"1.7976931348623157e+308") { return 12; }
    tiny[0] = 99
    if FmtF64(1.0,3,false,0,32,tiny) != 0 || tiny[0] != 99 { return 13; }
    if ParseF64(b"9007199254740993").val != 9007199254740992.0 { return 14; }
    return 0
}
`
	runDualC23AndWasm32Buf(t, "std_text", "text", string(src)+driver, "CheckFloat", 128, 0, true)
}

// Force a separate FTLC fact for every function, including helpers normally
// inlined or dropped by the optimizer. Check the longest MIR frame chain too.
func TestP9TextWireFacts(t *testing.T) {
	cc, err := c23.FindFTLC()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"time", "text", "wire"} {
		t.Run(name, func(t *testing.T) {
			src := checkStdlibSourceClean(t, name)
			mod, _, err := frontend.Compile(name+".kd", src)
			if err != nil {
				t.Fatal(err)
			}
			report, err := verify.AnalyzeFreestanding(mod)
			if err != nil {
				t.Fatal(err)
			}
			if report.StackPeakBytes <= 0 || report.StackPeakBytes > 32*1024 {
				t.Fatalf("unexpected peak stack %d", report.StackPeakBytes)
			}
			for _, fn := range mod.Funcs {
				fn.AssertFacts = append(fn.AssertFacts, ir.AssertFact{Field: "allocates", Value: "none"})
			}
			res, err := c23.Emit(mod, c23.Options{EnableDCE: false})
			if err != nil {
				t.Fatal(err)
			}
			tmp := t.TempDir()
			cp, fp := filepath.Join(tmp, name+".c"), filepath.Join(tmp, "facts.json")
			// FTLC discards unreachable functions even with noinline. Build
			// (but never execute) a caller rooted at main for the facts pass.
			var driver strings.Builder
			driver.WriteString("\nint main(int argc, char **argv) { (void)argv;\n")
			for i, fn := range mod.Funcs {
				sym := res.FuncNames[fn.Name]
				_, decl, ok := strings.Cut(res.Source, " "+sym+"(")
				if !ok {
					t.Fatalf("no declaration for %s", sym)
				}
				params, _, _ := strings.Cut(decl, ");")
				var args []string
				if params != "void" {
					for _, param := range strings.Split(params, ", ") {
						typ, _, ok := strings.Cut(param, "kd_v")
						if !ok {
							t.Fatalf("invalid parameter %q", param)
						}
						args = append(args, "("+strings.TrimSpace(typ)+"){0}")
					}
				}
				fmt.Fprintf(&driver, "if (argc == %d) { (void)%s(%s); }\n", i+2, sym, strings.Join(args, ","))
			}
			driver.WriteString("return 0; }\n")
			if err := os.WriteFile(cp, []byte(res.Source+driver.String()), 0600); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(cc, "--cache=off", "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--facts="+fp, cp, "-o", filepath.Join(tmp, "probe")).CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			data, err := os.ReadFile(fp)
			if err != nil {
				t.Fatal(err)
			}
			var facts struct {
				Functions []struct {
					Name      string
					Allocates json.RawMessage
				}
			}
			if err := json.Unmarshal(data, &facts); err != nil {
				t.Fatal(err)
			}
			seen := map[string]string{}
			for _, f := range facts.Functions {
				seen[f.Name] = string(f.Allocates)
			}
			for _, fn := range mod.Funcs {
				sym := res.FuncNames[fn.Name]
				if seen[sym] != "null" {
					t.Fatalf("missing or allocating function %s (%s): %q", fn.Name, sym, seen[sym])
				}
			}
			t.Logf("%d/%d functions with allocates: null, peak MIR stack %d B", len(mod.Funcs), len(mod.Funcs), report.StackPeakBytes)
		})
	}
}
