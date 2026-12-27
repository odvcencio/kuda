package frontend

import (
	"strings"
	"testing"

	"github.com/odvcencio/kuda/ir"
)

func TestGradBuiltinAutodiffLowering(t *testing.T) {
	src := `
pkg grad_prim

@grad
pub func rosenbrock(x: f64, y: f64) -> f64 {
    let t1: f64 = y - x * x;
    let t2: f64 = 1.0 - x;
    return 100.0 * t1 * t1 + t2 * t2;
}

@grad
pub func neural_loss(w: []f64, x: []f64, b: f64, target: f64) -> f64 {
    var z: f64 = b;
    for i in 0..4 {
        z = z + w[i] * x[i];
    }
    let h: f64 = tanh(z);
    let r: f64 = relu(h - 0.1);
    let d: f64 = r - target;
    return d * d + exp(b * 0.1) + log(r + 2.0) + sin(b) + cos(b) + sqrt(d * d + 1.0);
}

@grad
pub func dynamic_dot_loss(w: []f64, x: []f64, b: f64) -> f64 {
    var acc: f64 = b;
    for i in 0..w.len {
        acc = acc + w[i] * x[i];
    }
    if acc > 0.0 {
        return acc * acc;
    } else {
        return -acc;
    }
}

pub func call_grad_directly(x: f64, y: f64, dx: []mut f64, dy: []mut f64) -> f64 {
    return rosenbrock_grad(x, y, dx, dy);
}
`
	mod, diags, err := Compile("grad_prim.kd", []byte(src))
	if err != nil {
		t.Fatalf("Compile failed: err=%v diags=%+v", err, diags)
	}

	rg := mod.FuncByName("rosenbrock_grad")
	if rg == nil {
		t.Fatalf("expected rosenbrock_grad synthesized by frontend.Lower")
	}
	if !rg.IsPure() || len(rg.Params) != 4 || rg.Ret.Kind != ir.TypeF64 {
		t.Fatalf("unexpected rosenbrock_grad signature: pure=%v params=%+v ret=%s", rg.IsPure(), rg.Params, rg.Ret)
	}
	if rg.Params[2].RawName != "d_x" || !rg.Params[2].Type.Equal(ir.SliceOf(ir.TyF64, true)) ||
		rg.Params[3].RawName != "d_y" || !rg.Params[3].Type.Equal(ir.SliceOf(ir.TyF64, true)) {
		t.Fatalf("unexpected gradient out params: %+v", rg.Params)
	}
	if len(rg.AssertFacts) == 0 || rg.AssertFacts[0].Field != "allocates" || rg.AssertFacts[0].Value != "none" {
		t.Fatalf("expected allocates == none fact on rosenbrock_grad, got %+v", rg.AssertFacts)
	}

	ng := mod.FuncByName("neural_loss_grad")
	if ng == nil || !ng.IsPure() || len(ng.Params) != 8 {
		t.Fatalf("unexpected neural_loss_grad: %+v", ng)
	}
	for _, helper := range []string{"__kuda_ad_exp_f64", "__kuda_ad_log_f64", "__kuda_ad_sin_f64", "__kuda_ad_cos_f64", "__kuda_ad_relu_f64", "__kuda_ad_tanh_f64"} {
		if mod.FuncByName(helper) == nil {
			t.Fatalf("expected pure autodiff math helper %s in module", helper)
		}
	}

	dg := mod.FuncByName("dynamic_dot_loss_grad")
	if dg == nil || !dg.IsPure() || len(dg.Params) != 6 {
		t.Fatalf("unexpected dynamic_dot_loss_grad: %+v", dg)
	}

	// Verify caller invokes rosenbrock_grad cleanly as a local MIR function.
	caller := mod.FuncByName("call_grad_directly")
	if caller == nil {
		t.Fatalf("missing call_grad_directly")
	}
	foundCall := false
	for _, st := range caller.Body {
		if ret, ok := st.(*ir.Return); ok {
			if call, ok := ret.Val.(*ir.Call); ok && call.FuncName == "rosenbrock_grad" && !call.IsExtern {
				foundCall = true
			}
		}
	}
	if !foundCall {
		t.Fatalf("expected direct non-extern call to rosenbrock_grad, got body=%+v", caller.Body)
	}

	// Negative checks: impure and non-float @grad functions rejected with KD2602.
	badImpure := `
pkg grad_bad
@grad
pub func impure(x: f64) -> f64 uses /clock:ro {
    let _ = clock.mono();
    return x * x;
}
`
	_, diags, err = Compile("grad_bad.kd", []byte(badImpure))
	if err == nil || !hasDiagCode(diags, "KD2602") {
		t.Fatalf("expected KD2602 for impure @grad, got err=%v diags=%+v", err, diags)
	}

	badRet := `
pkg grad_bad_ret
@grad
pub func int_sq(x: i64) -> i64 { return x * x; }
`
	_, diags, err = Compile("grad_bad_ret.kd", []byte(badRet))
	if err == nil || !hasDiagCode(diags, "KD2602") {
		t.Fatalf("expected KD2602 for non-float @grad, got err=%v diags=%+v", err, diags)
	}
}

func TestDesignByContractRequiresAndEnsures(t *testing.T) {
	src := `
pkg contracts_ok

@requires(d != 0)
@ensures("result >= 0 || n < 0 || d < 0")
pub func safe_div(n: i64, d: i64) -> i64 {
    return n / d;
}

@requires("lo <= hi")
@ensures(result >= lo)
@ensures(result <= hi)
pub func clamp_i64(x: i64, lo: i64, hi: i64) -> i64 {
    if x < lo {
        return lo;
    }
    if x > hi {
        return hi;
    }
    x
}

@requires(flag)
@ensures("limit > 0")
pub func guarded_void(flag: bool, limit: i64) -> void {
    if limit == 1 {
        return;
    }
}
`
	mod, diags, err := Compile("contracts_ok.kd", []byte(src))
	if err != nil {
		t.Fatalf("Compile failed: err=%v diags=%+v", err, diags)
	}

	sd := mod.FuncByName("safe_div")
	if sd == nil || len(sd.Body) < 2 {
		t.Fatalf("expected entry assert + return in safe_div, got %+v", sd)
	}
	if !isAssertStmt(sd.Body[0]) {
		t.Fatalf("expected @requires lowered to entry assert, got %T", sd.Body[0])
	}
	if !hasAttrPrefix(sd.Attrs, "requires(") || !hasAttrPrefix(sd.Attrs, "ensures(") {
		t.Fatalf("expected preserved requires/ensures in Func.Attrs, got %v", sd.Attrs)
	}
	// @ensures stores return value into __contract_result temp local before assert.
	if ls, ok := sd.Body[1].(*ir.LocalSet); !ok || !strings.HasPrefix(sd.LocalByID(ls.LocalID).RawName, "__contract_result") {
		t.Fatalf("expected @ensures temp local capture, got %#v", sd.Body[1])
	}
	if !isAssertStmt(sd.Body[2]) {
		t.Fatalf("expected @ensures assert before return, got %T", sd.Body[2])
	}
	if ret, ok := sd.Body[3].(*ir.Return); !ok {
		t.Fatalf("expected return after @ensures assert, got %T", sd.Body[3])
	} else if _, isLG := ret.Val.(*ir.LocalGet); !isLG {
		t.Fatalf("expected return to read preserved temp local, got %T", ret.Val)
	}

	// Verify clamp_i64 has entry assert and @ensures asserts on tail return too.
	cl := mod.FuncByName("clamp_i64")
	if cl == nil || !isAssertStmt(cl.Body[0]) {
		t.Fatalf("expected entry assert on clamp_i64, got %+v", cl)
	}
	assertCount := countAssertStmts(cl.Body)
	// 1 @requires + 3 returns * 2 @ensures = 7 assertions.
	if assertCount != 7 {
		t.Fatalf("expected 7 contract assertions in clamp_i64, got %d", assertCount)
	}

	gv := mod.FuncByName("guarded_void")
	if gv == nil || !isAssertStmt(gv.Body[0]) || !isAssertStmt(gv.Body[len(gv.Body)-1]) {
		t.Fatalf("expected entry and exit assertions on void guarded_void, got %+v", gv.Body)
	}

	// Negative contract tests -> KD2601.
	badCases := []struct {
		name string
		src  string
	}{
		{"result_in_requires", `pkg b
@requires(result > 0)
pub func f(n: i64) -> i64 { return n; }`},
		{"result_in_void_ensures", `pkg b
@ensures(result > 0)
pub func f(n: i64) -> void {}`},
		{"unknown_ident", `pkg b
@requires(missing_var > 0)
pub func f(n: i64) -> i64 { return n; }`},
		{"non_bool_cond", `pkg b
@requires("n + 1")
pub func f(n: i64) -> i64 { return n; }`},
		{"syntax_error", `pkg b
@requires("n >")
pub func f(n: i64) -> i64 { return n; }`},
		{"empty_requires", `pkg b
@requires()
pub func f(n: i64) -> i64 { return n; }`},
	}
	for _, tc := range badCases {
		_, diags, err := Compile(tc.name+".kd", []byte(tc.src))
		if err == nil || !hasDiagCode(diags, "KD2601") {
			t.Fatalf("%s: expected KD2601, got err=%v diags=%+v", tc.name, err, diags)
		}
	}
}

func TestCapSchemaSynthesisAndLatticeChecks(t *testing.T) {
	okSrc := `
pkg cap_synth_ok

pub cap AppCfg at "/etc/app" {
    file "config": ro str,
    file "state": rw u64,
    file "ctl": ctl str,
    dir "items": ro u8,
}

pub func read_cfg() -> str uses /etc/app:ro {
    let fd: Fid = AppCfg_open_config();
    defer plan9.clunk(fd);
    let _m: str = AppCfg_MOUNT;
    return AppCfg_config_PATH;
}

pub func unused_check() -> str {
    return AppCfg_items_PATH;
}
`
	mod, diags, err := Compile("cap_synth_ok.kd", []byte(okSrc))
	if err != nil {
		t.Fatalf("Compile failed: err=%v diags=%+v", err, diags)
	}
	wantConsts := map[string]string{
		"AppCfg_MOUNT":       "/etc/app",
		"AppCfg_config_PATH": "/etc/app/config",
		"AppCfg_state_PATH":  "/etc/app/state",
		"AppCfg_ctl_PATH":    "/etc/app/ctl",
		"AppCfg_items_PATH":  "/etc/app/items",
	}
	for name, wantVal := range wantConsts {
		found := false
		for _, cd := range mod.Consts {
			if cd.Name == name && cd.ValStr == wantVal && cd.Type.Kind == ir.TypeStr {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing or wrong synthesized cap const %s=%q in %+v", name, wantVal, mod.Consts)
		}
	}
	opener := mod.FuncByName("AppCfg_open_config")
	if opener == nil || opener.Ret.Kind != ir.TypeFid || len(opener.Uses) != 1 ||
		opener.Uses[0].Path != "/etc/app/config" || opener.Uses[0].Mode != ir.CapRO {
		t.Fatalf("unexpected synthesized opener AppCfg_open_config: %+v", opener)
	}
	// Verify DCE keeps only called opener and drops unused openers.
	dceMod := mod.DCE(ir.TargetC23)
	if dceMod.FuncByName("AppCfg_open_config") == nil {
		t.Fatalf("expected DCE to keep called AppCfg_open_config")
	}
	if dceMod.FuncByName("AppCfg_open_ctl") != nil {
		t.Fatalf("expected DCE to drop unused AppCfg_open_ctl")
	}

	// Escalation: calling rw opener inside ro pub fn must fail with KD4201.
	badRO := `
pkg cap_synth_bad

cap AppCfg at "/etc/app" {
    file "state": rw u64,
}

pub func escalate() -> void uses /etc/app:ro {
    let fd: Fid = AppCfg_open_state();
    plan9.clunk(fd);
}
`
	_, diags, err = Compile("cap_synth_bad.kd", []byte(badRO))
	if err == nil || !hasDiagCode(diags, "KD4201") {
		t.Fatalf("expected KD4201 on rw opener from ro caller, got err=%v diags=%+v", err, diags)
	}

	// Constant path resolution inside plan9::open(AppCfg_state_PATH, OpenMode::Write).
	badPathConst := `
pkg cap_synth_const_bad

cap AppCfg at "/etc/app" {
    file "state": rw u64,
}

pub func escalate_const() -> !void uses /etc/app:ro {
    let fd: Fid = plan9.open(AppCfg_state_PATH, OpenMode.Write)?;
    plan9.clunk(fd);
}
`
	_, diags, err = Compile("cap_synth_const_bad.kd", []byte(badPathConst))
	if err == nil || !hasDiagCode(diags, "KD4201") {
		t.Fatalf("expected KD4201 on plan9::open(const_path, Write) from ro caller, got err=%v diags=%+v", err, diags)
	}

	// Linear Fid leak check still applies to synthesized openers.
	badLeak := `
pkg cap_synth_leak

cap AppCfg at "/etc/app" {
    file "config": ro str,
}

pub func leak() -> void uses /etc/app:ro {
    let fd: Fid = AppCfg_open_config();
}
`
	_, diags, err = Compile("cap_synth_leak.kd", []byte(badLeak))
	if err == nil || !hasDiagCode(diags, "KD3003") {
		t.Fatalf("expected KD3003 linear Fid leak on synthesized opener, got err=%v diags=%+v", err, diags)
	}
}

func TestConstEvalAndArenaFolding(t *testing.T) {
	src := `
pkg const_ok

@wire(size = 24, align = 4)
pub struct Hdr {
    magic: u32le,
    ver: u16le,
    op: u16le,
    seq: u64le,
    len: u32le,
    flags: u32le,
}

pub const BITS: i64 = (~0i64 & 0xff) ^ 0x0f;
pub const SHIFTED: u64 = ((1u64 << 6) | 4u64) + 12u64 % 5u64;
pub const HDR_PLUS: usize = sizeof(Hdr) + @sizeof(Hdr) + @offsetof(Hdr, seq);
pub const TOTAL_DUR: Duration = 5s + 250ms;
pub const RATIO_DUR: i64 = (5s + 500ms) / 500ms;
pub const SLAB: Bytes = 64KiB * 4;
pub const CHUNKS: u64 = (64KiB * 2) / 4KiB;
pub const TOTAL_MONEY: Money = $1.50 * 4 + $2.00;
pub const MONEY_SPLIT: Money = $10.00 / 4;
pub const MONEY_RATIO: i64 = $10.00 / $2.50;
pub const CHAINED: u64 = SLAB.as_u64();

@repr(u8)
pub enum Flags {
    Mask = (1 << 3) | 2,
}

pub func use_arena() -> usize {
    arena a(64KiB * 2) {
        let _b: []mut u8 = arena.alloc_bytes(a, 64);
        return arena.remaining(a);
    }
}
`
	mod, diags, err := Compile("const_ok.kd", []byte(src))
	if err != nil {
		t.Fatalf("Compile failed: err=%v diags=%+v", err, diags)
	}
	constByName := func(name string) *ir.ConstDef {
		for _, cd := range mod.Consts {
			if cd.Name == name {
				return cd
			}
		}
		t.Fatalf("missing const %s", name)
		return nil
	}
	if got := constByName("BITS").ValI64; got != 0xf0 {
		t.Fatalf("BITS=%d, want 240", got)
	}
	if got := constByName("SHIFTED").ValU64; got != 70 {
		t.Fatalf("SHIFTED=%d, want 70", got)
	}
	if got := constByName("HDR_PLUS").ValU64; got != 24+24+8 {
		t.Fatalf("HDR_PLUS=%d, want 56", got)
	}
	if got := constByName("TOTAL_DUR").ValI64; got != 5_250_000_000 {
		t.Fatalf("TOTAL_DUR=%d, want 5250000000", got)
	}
	if got := constByName("RATIO_DUR").ValI64; got != 11 {
		t.Fatalf("RATIO_DUR=%d, want 11", got)
	}
	if got := constByName("SLAB").ValU64; got != 262144 {
		t.Fatalf("SLAB=%d, want 262144", got)
	}
	if got := constByName("CHUNKS").ValU64; got != 32 {
		t.Fatalf("CHUNKS=%d, want 32", got)
	}
	if got := constByName("TOTAL_MONEY").ValI64; got != 8_000_000 {
		t.Fatalf("TOTAL_MONEY=%d, want 8000000", got)
	}
	if got := constByName("MONEY_SPLIT").ValI64; got != 2_500_000 {
		t.Fatalf("MONEY_SPLIT=%d, want 2500000", got)
	}
	if got := constByName("MONEY_RATIO").ValI64; got != 4 {
		t.Fatalf("MONEY_RATIO=%d, want 4", got)
	}

	flags := mod.EnumByName("Flags")
	if flags == nil || flags.ByName["Mask"].Discriminant != 10 {
		t.Fatalf("expected Flags::Mask = 10, got %+v", flags)
	}

	ua := mod.FuncByName("use_arena")
	if ua == nil || len(ua.Body) != 1 {
		t.Fatalf("unexpected use_arena body: %+v", ua)
	}
	ab, ok := ua.Body[0].(*ir.ArenaBlock)
	if !ok {
		t.Fatalf("expected ArenaBlock, got %T", ua.Body[0])
	}
	ci, ok := ab.Capacity.(*ir.ConstInt)
	if !ok || ci.Val != 131072 || ci.Ty.Kind != ir.TypeBytes {
		t.Fatalf("expected folded ArenaBlock capacity ConstInt(Bytes, 131072), got %#v", ab.Capacity)
	}

	// Negative constant unit mix -> KD2101.
	badConst := `
pkg const_bad
const X: Duration = 5s + 4KiB;
`
	_, diags, err = Compile("const_bad.kd", []byte(badConst))
	if err == nil || !hasDiagCode(diags, "KD2101") {
		t.Fatalf("expected KD2101 on invalid const unit mix, got err=%v diags=%+v", err, diags)
	}
}

func TestUnitsOptionalsMatchPayloadVec4StrAndArenaBuiltins(t *testing.T) {
	src := `
pkg deep_prims

pub enum Shape {
    Circle(f64),
    Rect(f64, f64),
    Tagged{ id: u32, val: i64 },
}

pub enum Either {
    Left(i64),
    Right(bool),
}

pub func unit_math(d: Duration, b: Bytes, m: Money) -> i64 {
    let d2: Duration = d * 3i64;
    let d3: Duration = 2i64 * d;
    let d4: Duration = (d2 + d3) / 5i64;
    let dr: i64 = d4 / 1ms;

    let b2: Bytes = (b * 4u64) / 2u64;
    let br: u64 = b2 / 64KiB;

    let m2: Money = (m * 10i64) / 5i64;
    let mr: i64 = m2 / $1.00;
    let fee: Money = money_mul_bps(m2, 250i64);
    let fee2: Money = money.mul_bps(fee, 50i64);
    return dr + (br as i64) + mr + fee2.as_i64();
}

pub func opt_ops(x: ?i64) -> i64 {
    if x.is_none() {
        return x.unwrap_or(42i64);
    }
    if x.is_some() {
        return x.unwrap_or(0i64);
    }
    return 0i64;
}

pub func shape_area(s: Shape) -> f64 {
    return match s {
        Shape.Circle(r) => 3.14 * r * r,
        Shape.Rect(w, h) => w * h,
        Shape.Tagged{ id, val } => (id as f64) + (val as f64),
    };
}

pub func either_val(e: Either) -> i64 {
    let out: i64 = match e {
        Either.Left(v) => v,
        Either.Right(_) => 0i64,
    };
    return out;
}

pub func vec_math(m: mat4f) -> f32 {
    let a: vec4f = vec4f(1.0, 2.0, 3.0, 4.0);
    let b: vec4f = vec4f(2.0);
    let c: vec4f = (a + b) * (a - b) / b;
    let d: vec4f = m * c;
    let vi1: vec4i = vec4i(1, 2, 3, 4);
    let vi2: vec4i = vi1 + vec4i(10);
    let sum_i: i32 = vi2.x + vi2.y + vi2.z + vi2.w;
    return d.x + d.y + d.z + d.w + (sum_i as f32);
}

pub func str_and_arena(s: str) -> i64 {
    let eq: bool = str.eq(s, "42");
    let sw: bool = str.starts_with(s, "4");
    let ct: bool = str.contains(s, "2");
    let idx: i64 = str.index_of(s, "2");
    let parsed: ?i64 = str.parse_i64(s);
    arena scratch(4KiB) {
        let _buf: []mut u8 = arena.alloc_bytes(scratch, 128);
        let rem: usize = arena.remaining(scratch);
        if eq && sw && ct && rem > 0 {
            return parsed.unwrap_or(idx);
        }
    }
    return parsed.unwrap_or(-1i64);
}
`
	mod, diags, err := Compile("deep_prims.kd", []byte(src))
	if err != nil {
		t.Fatalf("Compile failed: err=%v diags=%+v", err, diags)
	}

	// Verify Shape match lowers to ir.Switch with TagOf + nested FieldGet payload extraction.
	sa := mod.FuncByName("shape_area")
	if sa == nil {
		t.Fatalf("missing shape_area")
	}
	sw, ok := sa.Body[0].(*ir.Switch)
	if !ok {
		t.Fatalf("expected Switch in shape_area, got %T", sa.Body[0])
	}
	if _, ok := sw.Scrutinee.(*ir.TagOf); !ok {
		t.Fatalf("expected TagOf scrutinee on payload enum match, got %T", sw.Scrutinee)
	}
	if len(sw.Cases) != 3 {
		t.Fatalf("expected 3 switch cases, got %d", len(sw.Cases))
	}
	if ls, ok := sw.Cases[0].Body[0].(*ir.LocalSet); !ok || !isNestedPayloadGet(ls.Val, "Circle", "f0") {
		t.Fatalf("expected Circle payload extraction into local, got %#v", sw.Cases[0].Body[0])
	}
	if ls, ok := sw.Cases[1].Body[1].(*ir.LocalSet); !ok || !isNestedPayloadGet(ls.Val, "Rect", "f1") {
		t.Fatalf("expected Rect f1 payload extraction, got %#v", sw.Cases[1].Body[1])
	}
	if ls, ok := sw.Cases[2].Body[1].(*ir.LocalSet); !ok || !isNestedPayloadGet(ls.Val, "Tagged", "val") {
		t.Fatalf("expected Tagged.val payload extraction, got %#v", sw.Cases[2].Body[1])
	}

	// Verify opt_ops emits opt::is_none, opt::is_some, opt::unwrap_or.
	optFn := mod.FuncByName("opt_ops")
	if optFn == nil {
		t.Fatalf("missing opt_ops")
	}
	for _, want := range []string{"opt::is_none", "opt::is_some", "opt::unwrap_or"} {
		if !funcCallsName(optFn, want) {
			t.Fatalf("expected opt_ops to call %s", want)
		}
	}

	// Verify vec_math emits SimdOp make/splat/add/sub/mul/div.
	vm := mod.FuncByName("vec_math")
	if vm == nil {
		t.Fatalf("missing vec_math")
	}
	for _, op := range []string{"make", "splat", "add", "sub", "mul", "div"} {
		if !funcHasSimdOp(vm, op) {
			t.Fatalf("expected vec_math to contain SimdOp %q", op)
		}
	}

	// Verify str_and_arena emits all required non-extern intrinsics.
	strFn := mod.FuncByName("str_and_arena")
	for _, want := range []string{"str::eq", "str::starts_with", "str::contains", "str::index_of", "str::parse_i64", "arena::alloc_bytes", "arena::remaining"} {
		if !funcCallsName(strFn, want) {
			t.Fatalf("expected str_and_arena to call %s", want)
		}
	}

	// Negative checks: unit mismatches rejected with KD2101.
	badUnits := []string{
		`pkg u1
pub func f(d: Duration, b: Bytes) -> Duration { return d + b; }`,
		`pkg u2
pub func f(m: Money) -> Money { return m + 1i64; }`,
		`pkg u3
pub func f(d: Duration) -> Duration { return d * d; }`,
		`pkg u4
pub func f(d: Duration) -> Money { return money_mul_bps(d, 100i64); }`,
	}
	for i, bs := range badUnits {
		_, diags, err := Compile("bad_unit.kd", []byte(bs))
		if err == nil || !hasDiagCode(diags, "KD2101") {
			t.Fatalf("badUnits[%d]: expected KD2101, got err=%v diags=%+v", i, err, diags)
		}
	}

	// Negative check: arena::alloc_bytes escape still triggers KD3002.
	badEscape := `
pkg esc
pub func leak() -> []mut u8 {
    arena a(1KiB) {
        let b: []mut u8 = arena.alloc_bytes(a, 16);
        return b;
    }
}
`
	_, diags, err = Compile("esc.kd", []byte(badEscape))
	if err == nil || !hasDiagCode(diags, "KD3002") {
		t.Fatalf("expected KD3002 on escaped arena::alloc_bytes slice, got err=%v diags=%+v", err, diags)
	}

	// Negative check: unwrap_or fallback type mismatch -> KD2015.
	badOpt := `
pkg opt_bad
pub func f(x: ?i64) -> i64 { return x.unwrap_or(true); }
`
	_, diags, err = Compile("opt_bad.kd", []byte(badOpt))
	if err == nil || !hasDiagCode(diags, "KD2015") {
		t.Fatalf("expected KD2015 on unwrap_or type mismatch, got err=%v diags=%+v", err, diags)
	}
}

func isAssertStmt(st ir.Stmt) bool {
	ev, ok := st.(*ir.Eval)
	if !ok {
		return false
	}
	call, ok := ev.Expr.(*ir.Call)
	return ok && call.FuncName == "assert"
}

func countAssertStmts(stmts []ir.Stmt) int {
	n := 0
	for _, st := range stmts {
		if isAssertStmt(st) {
			n++
		}
		if ifs, ok := st.(*ir.If); ok {
			n += countAssertStmts(ifs.Then)
			n += countAssertStmts(ifs.Else)
		}
	}
	return n
}

func hasAttrPrefix(attrs []string, prefix string) bool {
	for _, a := range attrs {
		if strings.HasPrefix(a, prefix) {
			return true
		}
	}
	return false
}

func isNestedPayloadGet(e ir.Expr, variant, field string) bool {
	fg3, ok := e.(*ir.FieldGet)
	if !ok || fg3.Field != field {
		return false
	}
	fg2, ok := fg3.Base.(*ir.FieldGet)
	if !ok || fg2.Field != variant {
		return false
	}
	fg1, ok := fg2.Base.(*ir.FieldGet)
	return ok && fg1.Field == "payload"
}

func funcCallsName(fn *ir.Func, name string) bool {
	found := false
	var walkE func(ir.Expr)
	var walkS func([]ir.Stmt)
	walkE = func(e ir.Expr) {
		if e == nil || found {
			return
		}
		switch x := e.(type) {
		case *ir.Call:
			if x.FuncName == name {
				found = true
				return
			}
			for _, a := range x.Args {
				walkE(a)
			}
		case *ir.Unary:
			walkE(x.Operand)
		case *ir.Binary:
			walkE(x.Left)
			walkE(x.Right)
		case *ir.Cast:
			walkE(x.Src)
		}
	}
	walkS = func(stmts []ir.Stmt) {
		for _, st := range stmts {
			if found {
				return
			}
			switch s := st.(type) {
			case *ir.LocalSet:
				walkE(s.Val)
			case *ir.Return:
				walkE(s.Val)
			case *ir.Eval:
				walkE(s.Expr)
			case *ir.If:
				walkE(s.Cond)
				walkS(s.Then)
				walkS(s.Else)
			case *ir.ArenaBlock:
				walkS(s.Body)
			}
		}
	}
	walkS(fn.Body)
	return found
}

func funcHasSimdOp(fn *ir.Func, op string) bool {
	found := false
	var walkE func(ir.Expr)
	walkE = func(e ir.Expr) {
		if e == nil || found {
			return
		}
		switch x := e.(type) {
		case *ir.SimdOp:
			if x.Op == op {
				found = true
				return
			}
			for _, a := range x.Args {
				walkE(a)
			}
		case *ir.Binary:
			walkE(x.Left)
			walkE(x.Right)
		case *ir.Cast:
			walkE(x.Src)
		}
	}
	for _, st := range fn.Body {
		if ls, ok := st.(*ir.LocalSet); ok {
			walkE(ls.Val)
		} else if ret, ok := st.(*ir.Return); ok {
			walkE(ret.Val)
		}
	}
	return found
}
