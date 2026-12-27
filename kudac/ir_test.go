package kudac

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/lint"
)

const irDriverKD = `
pub func main() -> i32 {
    mir_reset();
    let ty_i64: u32 = mir_add_type(IR_TY_I64, IR_NONE, 8u32);
    let ty_bool: u32 = mir_add_type(IR_TY_BOOL, IR_NONE, 1u32);
    let ty_slice: u32 = mir_add_type(IR_TY_SLICE, ty_i64, 16u32);

    // Function 0: exercises constant folding, div-by-zero guard, algebraic identities (x+0, x*8 -> x<<3),
    // dead branch pruning (if true / while false), and unreachable stmt drop after Return.
    let f0: u32 = mir_add_func(1001u64, ty_i64, 1u32, 0u64, 1u32);
    let px: u32 = mir_add_local(f0, ty_i64, 1u8, 2001u64);
    let ltmp: u32 = mir_add_local(f0, ty_i64, 0u8, 2002u64);

    // (2 + 3) * 4 -> folds to 20 across 2 passes
    let e_fold: u32 = mir_expr_binop(ty_i64, IR_OP_MUL,
        mir_expr_binop(ty_i64, IR_OP_ADD, mir_expr_int(ty_i64, 2i64), mir_expr_int(ty_i64, 3i64)),
        mir_expr_int(ty_i64, 4i64));
    let s_let1: u32 = mir_stmt(IR_STMT_LET, ltmp, e_fold, IR_NONE, IR_NONE);

    // div-by-zero MUST NOT fold!
    let e_div0: u32 = mir_expr_binop(ty_i64, IR_OP_DIV, mir_expr_int(ty_i64, 10i64), mir_expr_int(ty_i64, 0i64));
    let s_div0: u32 = mir_stmt(IR_STMT_EXPR, 0u32, e_div0, IR_NONE, IR_NONE);

    // shift >= 64 MUST NOT fold!
    let e_shbig: u32 = mir_expr_binop(ty_i64, IR_OP_SHL, mir_expr_int(ty_i64, 1i64), mir_expr_int(ty_i64, 64i64));
    let s_shbig: u32 = mir_stmt(IR_STMT_EXPR, 0u32, e_shbig, IR_NONE, IR_NONE);

    // (x + 0) * 8 -> algebraic x + 0 => x, then x * 8 => x << 3
    let e_alg: u32 = mir_expr_binop(ty_i64, IR_OP_MUL,
        mir_expr_binop(ty_i64, IR_OP_ADD, mir_expr_local(ty_i64, px), mir_expr_int(ty_i64, 0i64)),
        mir_expr_int(ty_i64, 8i64));
    let s_alg: u32 = mir_stmt(IR_STMT_SET, ltmp, e_alg, IR_NONE, IR_NONE);

    // Proof-elided index expression
    let e_idx: u32 = mir_expr_index(ty_i64, mir_expr_local(ty_slice, px), mir_expr_int(ty_i64, 0i64), 1u8);
    let s_idx: u32 = mir_stmt(IR_STMT_EXPR, 0u32, e_idx, IR_NONE, IR_NONE);

    // while false { let dead = 99; }
    let s_wbody: u32 = mir_stmt(IR_STMT_LET, ltmp, mir_expr_int(ty_i64, 99i64), IR_NONE, IR_NONE);
    let s_while: u32 = mir_stmt(IR_STMT_WHILE, 0u32, mir_expr_bool(0u8), s_wbody, IR_NONE);

    // if (5 > 2) { return x; dead_after_ret; } else { return 0; }
    let s_dead_ret: u32 = mir_stmt(IR_STMT_RETURN, 0u32, mir_expr_int(ty_i64, 777i64), IR_NONE, IR_NONE);
    let s_then_ret: u32 = mir_stmt(IR_STMT_RETURN, 0u32, mir_expr_local(ty_i64, px), IR_NONE, IR_NONE);
    mir_link_stmt(s_then_ret, s_dead_ret);
    let s_else_ret: u32 = mir_stmt(IR_STMT_RETURN, 0u32, mir_expr_int(ty_i64, 0i64), IR_NONE, IR_NONE);
    let s_if: u32 = mir_stmt(IR_STMT_IF, 0u32,
        mir_expr_binop(ty_bool, IR_OP_GT, mir_expr_int(ty_i64, 5i64), mir_expr_int(ty_i64, 2i64)),
        s_then_ret, s_else_ret);
    let s_after_if: u32 = mir_stmt(IR_STMT_RETURN, 0u32, mir_expr_int(ty_i64, 888i64), IR_NONE, IR_NONE);

    mir_link_stmt(s_let1, s_div0);
    mir_link_stmt(s_div0, s_shbig);
    mir_link_stmt(s_shbig, s_alg);
    mir_link_stmt(s_alg, s_idx);
    mir_link_stmt(s_idx, s_while);
    mir_link_stmt(s_while, s_if);
    mir_link_stmt(s_if, s_after_if);
    mir_set_func_body(f0, s_let1);

    let sig0: u64 = mir_sig_digest(f0);
    let body0: u64 = mir_body_digest(f0);

    let st1: IrOptStats = mir_optimize();
    let sig1: u64 = mir_sig_digest(f0);
    let body1: u64 = mir_body_digest(f0);

    // Second pass must be 100% idempotent (0 changes).
    let st2: IrOptStats = mir_optimize();

    // Flipping check_elided must NOT alter sig digest, MUST alter body digest!
    mir_set_check_elided(e_idx, 0u8);
    let sig2: u64 = mir_sig_digest(f0);
    let body2: u64 = mir_body_digest(f0);

    println("FOLD={} ALG={} PRUNED={} DROPPED={} PASSES={} P2={}",
        st1.folded_exprs, st1.algebraic_opts, st1.pruned_branches, st1.dropped_stmts, st1.passes, st2.total_changes);
    println("E_FOLD_KIND={} E_FOLD_VAL={} E_DIV0_KIND={} E_SHBIG_KIND={} E_ALG_OP={} E_ALG_RVAL={} IDX_ELIDED={}",
        mir_expr_kind(e_fold), mir_expr_ival(e_fold), mir_expr_kind(e_div0), mir_expr_kind(e_shbig),
        mir_expr_op(e_alg), mir_expr_ival(mir_expr_rhs(e_alg)), mir_expr_check_elided(e_idx));
    println("SIG_EQ1={} SIG_EQ2={} BODY_CHG1={} BODY_CHG2={}",
        sig0 == sig1, sig1 == sig2, body0 != body1, body1 != body2);
    return 0;
}
`

func TestIRPureKuda(t *testing.T) {
	irSrc, err := os.ReadFile("ir.kd")
	if err != nil {
		t.Fatal(err)
	}

	// 1. Watch-Out lint: 0 findings on pure kudac/ir.kd!
	rep, err := lint.LintKDSource("kudac/ir.kd", irSrc, lint.Options{})
	if err != nil {
		t.Fatalf("lint.LintKDSource: %v", err)
	}
	if len(rep.Findings) != 0 {
		t.Fatalf("kudac/ir.kd lint findings: %+v", rep.Findings)
	}

	// 2. Compile ir.kd standalone via frontend (0 diagnostics).
	if _, diags, err := frontend.Compile("kudac/ir.kd", irSrc); err != nil {
		t.Fatalf("frontend.Compile(ir.kd): %v\n%s", err, frontend.RenderDiagnostics(irSrc, diags))
	}

	// 3. Compile ir.kd + live test driver -> C23 -> ftlc -O3 -Wall -Wextra -Werror --facts.
	combined := append(append([]byte(nil), irSrc...), []byte("\n"+irDriverKD)...)
	mod, diags, err := frontend.Compile("kudac/ir_driver.kd", combined)
	if err != nil {
		t.Fatalf("frontend.Compile(ir_driver): %v\n%s", err, frontend.RenderDiagnostics(combined, diags))
	}
	cRes, err := c23.Emit(mod, c23.Options{EmitMainWrapper: true, EnableDCE: false})
	if err != nil {
		t.Fatalf("c23.Emit: %v", err)
	}
	if strings.Contains(cRes.Source, "kd_fs_") || strings.Contains(cRes.Source, "memfs") {
		t.Fatalf("pure kudac/ir.kd unexpectedly pulled OS/FS/memfs runtime")
	}

	ftlc, err := c23.FindFTLC()
	if err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	tmp := t.TempDir()
	cPath := filepath.Join(tmp, "ir_driver.c")
	binPath := filepath.Join(tmp, "ir_driver")
	factsPath := filepath.Join(tmp, "facts.json")
	if err := os.WriteFile(cPath, []byte(cRes.Source), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(ftlc, "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--cache=off", "--facts="+factsPath, cPath, "-o", binPath).CombinedOutput()
	if err != nil {
		t.Fatalf("ftlc failed: %v\n%s", err, string(out))
	}

	// 4. Verify allocates: null and syscall: null on ALL non-main pure MIR/opt functions.
	rawFacts, err := os.ReadFile(factsPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Functions []struct {
			Name      string          `json:"name"`
			Runtime   bool            `json:"runtime"`
			Allocates any             `json:"allocates"`
			Syscall   json.RawMessage `json:"syscall"`
		} `json:"functions"`
	}
	if err := json.Unmarshal(rawFacts, &doc); err != nil {
		t.Fatal(err)
	}
	byName, err := buildSyscallMapFromRaw(rawFacts)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, fn := range doc.Functions {
		if fn.Runtime || strings.HasPrefix(fn.Name, "kd_") || strings.Contains(fn.Name, "main") {
			continue
		}
		checked++
		if fn.Allocates != nil {
			t.Fatalf("pure MIR function %s allocates: %v", fn.Name, fn.Allocates)
		}
		assertPurePassNoAmbientSyscalls(t, fn.Name, fn.Syscall, byName)
	}
	if checked < 6 {
		t.Fatalf("expected >= 6 pure MIR/opt funcs in ftlc --facts, got %d", checked)
	}
	t.Logf("ftlc --facts: checked=%d pure funcs, zero_alloc=%d/%d, zero_syscall=%d/%d", checked, checked, checked, checked, checked)

	// 5. Execute live binary and assert exact optimizer + Merkle digest invariants.
	runOut, err := exec.Command(binPath).CombinedOutput()
	if err != nil {
		t.Fatalf("ir_driver exec failed: %v\n%s", err, string(runOut))
	}
	stdout := string(runOut)
	t.Logf("ir_driver output:\n%s", stdout)
	for _, want := range []string{
		"FOLD=3 ALG=2 PRUNED=2 DROPPED=4 PASSES=2 P2=0",
		"P2=0",
		"E_FOLD_KIND=1 E_FOLD_VAL=20",
		"E_DIV0_KIND=4",
		"E_SHBIG_KIND=4",
		"E_ALG_OP=9 E_ALG_RVAL=3",
		"SIG_EQ1=true SIG_EQ2=true BODY_CHG1=true BODY_CHG2=true",
	} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("missing %q in output:\n%s", want, stdout)
		}
	}
}
