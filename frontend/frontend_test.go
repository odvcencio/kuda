package frontend

import (
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/ir"
)

func TestParseAndMultiSpanSyntaxDiag(t *testing.T) {
	bad := []byte("pkg demo\npub func broken(x: u32) -> u32 {\n    let y = ;\n    return x;\n}\n")
	_, diags, err := Parse("broken.kd", bad)
	if err == nil || len(diags) == 0 {
		t.Fatalf("expected syntax error diagnostics, got err=%v diags=%v", err, diags)
	}
	rendered := RenderDiagnostics(bad, diags)
	if !strings.Contains(rendered, "KD100") || !strings.Contains(rendered, "^") {
		t.Fatalf("expected taproot/diag formatted error with caret, got:\n%s", rendered)
	}
}

func TestWireStructVerificationAndMismatch(t *testing.T) {
	good := `
pkg wire_ok

@wire(size = 24, align = 4)
@derive(Eq, Debug, Wire)
pub struct GsxmHeader {
    pub magic: u32le = 0x4d585347,
    pub version: u16le = 1,
    pub opcode: u16le,
    pub request_id: u32le,
    pub payload_size: u32le,
    pub status: i32le,
    pub flags: u32le,
}
`
	mod, diags, err := Compile("gsxm.kd", []byte(good))
	if err != nil {
		t.Fatalf("expected valid @wire struct, got err=%v diags=%v", err, diags)
	}
	sd := mod.StructByName("GsxmHeader")
	if sd == nil || sd.Size != 24 || sd.ByName["payload_size"].Offset != 12 {
		t.Fatalf("unexpected GsxmHeader layout: %+v", sd)
	}

	mismatch := `
pkg wire_bad

@wire(size = 20, align = 4)
pub struct BadHeader {
    magic: u32le,
    flags: u32le,
}
`
	_, diags, err = Compile("bad.kd", []byte(mismatch))
	if err == nil || !hasDiagCode(diags, "KD2201") {
		t.Fatalf("expected KD2201 @wire size mismatch, got err=%v diags=%+v", err, diags)
	}
}

func TestExhaustiveEnumMatchChecking(t *testing.T) {
	nonExhaustive := `
pkg match_bad

@repr(u8)
pub enum Color {
    Red(0),
    Green(1),
    Blue(2),
}

pub func to_code(c: Color) -> u32 {
    return match c {
        Color.Red => 1,
        Color.Green => 2,
    };
}
`
	_, diags, err := Compile("match_bad.kd", []byte(nonExhaustive))
	if err == nil || !hasDiagCode(diags, "KD2301") {
		t.Fatalf("expected KD2301 non-exhaustive match, got err=%v diags=%+v", err, diags)
	}
	if !strings.Contains(diags[0].Message, "Color::Blue") {
		t.Fatalf("expected missing variant Color::Blue in diagnostic, got: %s", diags[0].Message)
	}

	exhaustive := `
pkg match_ok

@repr(u8)
pub enum Color {
    Red(0),
    Green(1),
    Blue(2),
}

pub func to_code(c: Color) -> u32 {
    return match c {
        Color.Red | Color.Green => 1,
        Color.Blue => 2,
    };
}
`
	if _, diags, err := Compile("match_ok.kd", []byte(exhaustive)); err != nil {
		t.Fatalf("expected exhaustive match to pass, got err=%v diags=%v", err, diags)
	}
}

func TestPlan9CapabilityCheckingAndPrivateInference(t *testing.T) {
	// Private helper infers `/clock:ro` + `/fs/journal/wal:rw`; pub fn must declare subsuming `uses`.
	okSrc := `
pkg cap_ok

func helper_log() -> !void {
    let t = clock.mono()?;
    let fd = plan9.open("/fs/journal/wal", OpenMode.Append)?;
    defer plan9.clunk(fd);
}

pub func run_job() -> !void uses /fs/journal:rw, /clock:ro {
    helper_log()?;
}
`
	mod, diags, err := Compile("cap_ok.kd", []byte(okSrc))
	if err != nil {
		t.Fatalf("expected capability check pass, got err=%v diags=%v", err, diags)
	}
	helper := mod.FuncByName("helper_log")
	if helper == nil || len(helper.Uses) < 2 {
		t.Fatalf("expected inferred uses on private helper_log, got %+v", helper)
	}

	// Missing capability on `pub fn` must fail with KD4201.
	badSrc := `
pkg cap_bad

func secret_reader() -> !void {
    let fd = plan9.open("/secrets/api_key", OpenMode.Read)?;
    defer plan9.clunk(fd);
}

pub func pure_endpoint() -> !void {
    secret_reader()?;
}
`
	_, diags, err = Compile("cap_bad.kd", []byte(badSrc))
	if err == nil || !hasDiagCode(diags, "KD4201") {
		t.Fatalf("expected KD4201 capability violation, got err=%v diags=%+v", err, diags)
	}
}

func TestThreeRuleMemorySafetyArenaEscapeAndLinearFid(t *testing.T) {
	// 1. Arena escape into outer variable (KD3002).
	escapeAssign := `
pkg mem_escape

pub func bad_escape() -> void {
    var leaked: []mut u8 = b"";
    arena scratch(4KiB) {
        let tmp = scratch.alloc(64);
        leaked = tmp;
    }
}
`
	_, diags, err := Compile("escape.kd", []byte(escapeAssign))
	if err == nil || !hasDiagCode(diags, "KD3002") {
		t.Fatalf("expected KD3002 arena escape, got err=%v diags=%+v", err, diags)
	}

	// 2. Arena escape via return (KD3002).
	escapeRet := `
pkg mem_ret

pub func bad_return() -> []mut u8 {
    arena scratch(4KiB) {
        let tmp = scratch.alloc(64);
        return tmp;
    }
}
`
	_, diags, err = Compile("escape_ret.kd", []byte(escapeRet))
	if err == nil || !hasDiagCode(diags, "KD3002") {
		t.Fatalf("expected KD3002 arena return escape, got err=%v diags=%+v", err, diags)
	}

	// 3. Linear Fid leak (KD3003) and use-after-move (KD3004).
	fidLeak := `
pkg fid_leak

pub func leak() -> !void uses /fs:ro {
    let fd: Fid = plan9.open("/fs/a", OpenMode.Read)?;
}
`
	_, diags, err = Compile("fid_leak.kd", []byte(fidLeak))
	if err == nil || !hasDiagCode(diags, "KD3003") {
		t.Fatalf("expected KD3003 unconsumed linear Fid, got err=%v diags=%+v", err, diags)
	}

	fidUseAfterMove := `
pkg fid_uam

pub func double_clunk() -> !void uses /fs:ro {
    let fd: Fid = plan9.open("/fs/a", OpenMode.Read)?;
    plan9.clunk(fd);
    plan9.clunk(fd);
}
`
	_, diags, err = Compile("fid_uam.kd", []byte(fidUseAfterMove))
	if err == nil || !hasDiagCode(diags, "KD3004") {
		t.Fatalf("expected KD3004 use-after-move Fid, got err=%v diags=%+v", err, diags)
	}

	// 4. Second-class borrowed ref inside struct forbidden (KD3001).
	structBorrow := `
pkg struct_ref

pub struct BadHolder {
    x: &u32,
}
`
	_, diags, err = Compile("struct_ref.kd", []byte(structBorrow))
	if err == nil || !hasDiagCode(diags, "KD3001") {
		t.Fatalf("expected KD3001 second-class ref in struct, got err=%v diags=%+v", err, diags)
	}

	// 5. Call-site &mut aliasing conflict (KD3005).
	aliasBad := `
pkg alias_bad

func swap(a: &mut u32, b: &mut u32) -> void {}

pub func trigger() -> void {
    var x: u32 = 1;
    swap(&mut x, &mut x);
}
`
	_, diags, err = Compile("alias_bad.kd", []byte(aliasBad))
	if err == nil || !hasDiagCode(diags, "KD3005") {
		t.Fatalf("expected KD3005 call-site &mut aliasing conflict, got err=%v diags=%+v", err, diags)
	}
}

func TestPhysicalUnitTypeSafety(t *testing.T) {
	good := `
pkg units_ok

pub func budget_ok(a: Duration, b: Bytes) -> u64 {
    let total_t: Duration = a + 10ms;
    let total_b: Bytes = b + 64KiB;
    let cost: Money = $1.50 + $2.25;
    return total_t.as_u64() + total_b.as_u64() + cost.as_u64();
}
`
	if _, diags, err := Compile("units_ok.kd", []byte(good)); err != nil {
		t.Fatalf("expected valid unit ops to compile, got err=%v diags=%v", err, diags)
	}

	badMix := `
pkg units_bad

pub func mix() -> Duration {
    let x = 10ms + 64KiB;
    return x;
}
`
	_, diags, err := Compile("units_bad.kd", []byte(badMix))
	if err == nil || !hasDiagCode(diags, "KD2101") {
		t.Fatalf("expected KD2101 unit mismatch on Duration + Bytes, got err=%v diags=%+v", err, diags)
	}
}

func TestLoweringMerkleDigestsAndTargetDCE(t *testing.T) {
	src1 := `
pkg digests

@target(c23, gopkg)
pub func add(a: u32, b: u32) -> u32 {
    return a + b;
}

@target(js)
pub func dom_only(x: any) -> any {
    return x;
}
`
	// Whitespace/comment change only: both SigDigest AND BodyDigest must stay identical!
	src1Ws := "\n// extra comment\n\n" + src1 + "\n// trailing\n"

	// Body-only change: SigDigest stays identical, BodyDigest changes!
	src1BodyEdit := strings.Replace(src1, "a + b", "a + b + 1", 1)

	m1, _, err := Compile("a.kd", []byte(src1))
	if err != nil {
		t.Fatalf("Compile src1: %v", err)
	}
	mWs, _, err := Compile("a.kd", []byte(src1Ws))
	if err != nil {
		t.Fatalf("Compile src1Ws: %v", err)
	}
	mBody, _, err := Compile("a.kd", []byte(src1BodyEdit))
	if err != nil {
		t.Fatalf("Compile src1BodyEdit: %v", err)
	}

	if m1.SigDigest != mWs.SigDigest || m1.BodyDigest != mWs.BodyDigest {
		t.Fatalf("whitespace/comment edit mutated digests: (%s,%s) vs (%s,%s)",
			m1.SigDigest, m1.BodyDigest, mWs.SigDigest, mWs.BodyDigest)
	}
	if m1.FuncByName("add").SigDigest != mBody.FuncByName("add").SigDigest {
		t.Fatalf("body-only edit mutated SigDigest")
	}
	if m1.FuncByName("add").BodyDigest == mBody.FuncByName("add").BodyDigest {
		t.Fatalf("body edit did not update BodyDigest")
	}

	c23Mod := m1.DCE(ir.TargetC23)
	if len(c23Mod.Funcs) != 1 || c23Mod.Funcs[0].Name != "add" {
		t.Fatalf("expected TargetC23 DCE to keep only add, got %+v", c23Mod.Funcs)
	}
	jsMod := m1.DCE(ir.TargetJS)
	if len(jsMod.Funcs) != 1 || jsMod.Funcs[0].Name != "dom_only" {
		t.Fatalf("expected TargetJS DCE to keep only dom_only, got %+v", jsMod.Funcs)
	}
}

func TestCanonicalFormatterIdempotentAndExplain(t *testing.T) {
	messy := `// header comment
pkg   demo.fmt
import   std.wire as _
@wire(size=24,align=4)
@derive(Eq,Wire)
pub struct GsxmHeader{
pub magic:u32le=0x4d585347,
pub version:u16le=1,
pub opcode:u16le,
pub request_id:u32le,
pub payload_size:u32le,
pub status:i32le,
pub flags:u32le
}
pub func check_hdr(h:&GsxmHeader)->bool uses /clock:ro{
let t=clock.mono()?;
return h.magic==0x4d585347;
}
`
	fmt1, err := Format([]byte(messy))
	if err != nil {
		t.Fatalf("Format pass 1 failed: %v", err)
	}
	fmt2, err := Format(fmt1)
	if err != nil {
		t.Fatalf("Format pass 2 failed: %v", err)
	}
	if string(fmt1) != string(fmt2) {
		t.Fatalf("Format is not idempotent!\n--- pass 1 ---\n%s\n--- pass 2 ---\n%s", fmt1, fmt2)
	}

	out, err := Explain("demo.kd", fmt1, 0)
	if err != nil {
		t.Fatalf("Explain failed: %v", err)
	}
	for _, want := range []string{"GsxmHeader", "size=24B", "GSXMHEADER_WIRE_SIZE", "GsxmHeader_eq", "uses: /clock:ro", "Landlock ABI 3"} {
		if !strings.Contains(out, want) {
			t.Fatalf("Explain output missing %q:\n%s", want, out)
		}
	}
}

func hasDiagCode(diags []diag.Diagnostic, code string) bool {
	for _, d := range diags {
		if d.Code == code {
			return true
		}
	}
	return false
}
