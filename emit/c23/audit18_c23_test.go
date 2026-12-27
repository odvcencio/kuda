package c23_test

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func TestAudit18ArenaUnderflowHostedAndFreestanding(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// 1. Hosted runtime arena boundary test via BuildCSource (ftlc).
	hostedMod := ir.NewModule("arena_hosted")
	hostedEmitted, err := c23.Emit(hostedMod, c23.Options{EmitMainWrapper: false, EnableDCE: false})
	if err != nil {
		t.Fatalf("c23.Emit(hosted): %v", err)
	}
	const hostedMain = `
int main(void) {
    uint8_t buf[32];
    kd_arena_t a = kd_arena_init(buf, 17u);
    a.off = 17u;
    if (kd_arena_alloc(&a, 1u, 16u) != NULL) return 1;
    if (kd_arena_alloc(&a, 0u, 16u) != NULL) return 2;
    if (kd_arena_alloc(&a, 1u, SIZE_MAX) != NULL) return 3;
    a = kd_arena_init(buf, 16u);
    if (kd_arena_alloc(&a, 16u, 16u) == NULL) return 4;
    if (kd_arena_alloc(&a, 1u, 16u) != NULL) return 5;
    a = kd_arena_init(buf, 16u);
    a.off = 1u;
    if (kd_arena_alloc(&a, 1u, 16u) != NULL) return 6;
    return 0;
}
`
	if _, err := c23.FindFTLC(); err == nil {
		rr, err := c23.BuildCSource(ctx, hostedEmitted.Source+"\n"+hostedMain, c23.BuildOptions{
			OutputPath: filepath.Join(t.TempDir(), "arena_hosted_ftlc"),
			OptLevel:   "-O3",
		})
		if err != nil {
			t.Fatalf("BuildCSource(arena_hosted): %v", err)
		}
		if err := exec.CommandContext(ctx, rr.BinaryPath).Run(); err != nil {
			t.Fatalf("arena_hosted failed: %v", err)
		}
		t.Logf("hosted arena boundary (ftlc): size=%d B zero_alloc=%v", rr.BinarySize, rr.AllZeroAlloc)
	}

	// 2. Freestanding runtime arena boundary test (same checked arithmetic, zero libc).
	fsBytes, err := c23.EmitFreestandingC23(ir.NewModule("arena_fs"), c23.FreestandingOptions{
		EntryFunc:     "main",
		EmitStartStub: false,
	})
	if err != nil {
		t.Fatalf("EmitFreestandingC23: %v", err)
	}
	fsSrc := string(fsBytes)
	if !strings.Contains(fsSrc, "pad > a->cap || a->off > a->cap - pad") {
		t.Fatalf("freestanding kd_arena_alloc missing checked alignment guard")
	}
	if _, err := c23.FindFTLC(); err == nil {
		rr, err := c23.BuildCSource(ctx, fsSrc+"\n"+hostedMain, c23.BuildOptions{
			OutputPath: filepath.Join(t.TempDir(), "arena_fs_ftlc"),
			OptLevel:   "-O3",
		})
		if err != nil {
			t.Fatalf("BuildCSource(arena_fs): %v", err)
		}
		if err := exec.CommandContext(ctx, rr.BinaryPath).Run(); err != nil {
			t.Fatalf("arena_fs failed: %v", err)
		}
		t.Logf("freestanding arena boundary (ftlc): size=%d B zero_alloc=%v", rr.BinarySize, rr.AllZeroAlloc)
	}
}

func TestAudit18OversizedArenaNoSilentShrink(t *testing.T) {
	// 512 KiB arena must emit [524288], never silently shrink to 4096.
	mod := ir.NewModule("big_arena")
	arTy := ir.TyArena
	mod.Funcs = []*ir.Func{
		{
			Name:   "main",
			Pub:    true,
			Ret:    ir.TyI32,
			Locals: []ir.Local{{ID: 0, Name: "a", Type: arTy}},
			Body: []ir.Stmt{
				&ir.ArenaBlock{
					LocalID:  0,
					Name:     "a",
					Capacity: &ir.ConstInt{Ty: ir.TyUsize, Val: 524288},
					Body: []ir.Stmt{
						&ir.If{
							Cond: &ir.Binary{
								Op:    "==",
								Left:  &ir.Call{FuncName: "arena::remaining", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: arTy}}, Ty: ir.TyUsize},
								Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 524288},
								Ty:    ir.TyBool,
							},
							Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}}},
						},
					},
				},
				&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 1}},
			},
		},
	}
	emitted, err := c23.Emit(mod, c23.DefaultOptions())
	if err != nil {
		t.Fatalf("c23.Emit(512KiB arena): %v", err)
	}
	if !strings.Contains(emitted.Source, "[524288]") {
		t.Fatalf("expected 524288-byte arena buffer in emitted C, got:\n%s", emitted.Source)
	}
	if _, err := c23.FindFTLC(); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		rr, err := c23.Run(ctx, mod, c23.BuildOptions{
			OutputPath: filepath.Join(t.TempDir(), "big_arena"),
			OptLevel:   "-O3",
		})
		if err != nil || rr.ExitCode != 0 {
			t.Fatalf("512KiB arena run failed: err=%v exit=%d", err, rr.ExitCode)
		}
		t.Logf("512KiB arena (ftlc): size=%d B zero_alloc=%v", rr.Build.BinarySize, rr.Build.AllZeroAlloc)
	}

	// Non-constant and > 4 MiB capacities must fail closed instead of silently shrinking.
	for _, tc := range []struct {
		name string
		capE ir.Expr
	}{
		{"zero", &ir.ConstInt{Ty: ir.TyUsize, Val: 0}},
		{"over_4MiB", &ir.ConstInt{Ty: ir.TyUsize, Val: 5 * 1024 * 1024}},
		{"non_const", &ir.LocalGet{LocalID: 1, Ty: ir.TyUsize}},
	} {
		bad := ir.NewModule("bad_arena_" + tc.name)
		bad.Funcs = []*ir.Func{{
			Name:   "main",
			Pub:    true,
			Ret:    ir.TyI32,
			Locals: []ir.Local{{ID: 0, Name: "a", Type: arTy}, {ID: 1, Name: "n", Type: ir.TyUsize}},
			Body:   []ir.Stmt{&ir.ArenaBlock{LocalID: 0, Name: "a", Capacity: tc.capE}},
		}}
		if _, err := c23.Emit(bad, c23.DefaultOptions()); err == nil {
			t.Fatalf("expected Emit error for %s arena capacity", tc.name)
		}
	}
}

func TestAudit18ArraySwapAndNarrowMulUBFreeAllCompilers(t *testing.T) {
	const src = `
pkg swap_and_mul

struct Box {
    arr: [2]i64,
}

pub fn main() -> i32 {
    let mut a: [2]i64 = [1, 2];
    a = [a[1], a[0]];
    if a[0] != 2 || a[1] != 1 { return 1; }

    let mut b: Box = Box.{ arr: [10, 20] };
    b.arr = [b.arr[1], b.arr[0]];
    if b.arr[0] != 20 || b.arr[1] != 10 { return 2; }

    let x: u16 = 65535u16;
    let y: u16 = 65535u16;
    let prod: u16 = x * y;
    if prod != 1u16 { return 3; }

    let sx: i16 = -32768i16;
    let sprod: i16 = sx * 2i16;
    if sprod != 0i16 { return 4; }

    println("SWAP_MUL_OK");
    return 0;
}
`
	mod, diags, err := frontend.Compile("swap_and_mul.kd", []byte(src))
	if err != nil {
		t.Fatalf("frontend.Compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}
	info := c23.DetectToolchains()
	tmpDir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	for _, tc := range []struct {
		kind c23.CompilerKind
		path string
	}{
		{c23.CompilerFTLC, info.FTLC},
		{c23.CompilerZig, info.Zig},
		{c23.CompilerClang, info.Clang},
		{c23.CompilerGCC, info.GCC},
	} {
		if tc.path == "" {
			continue
		}
		outPath := filepath.Join(tmpDir, "swap_mul_"+string(tc.kind))
		res, err := c23.BuildNative(ctx, mod, c23.NativeBuildOptions{
			Platform:   c23.Platform{OS: "linux", Arch: "amd64"},
			Compiler:   tc.kind,
			OutputPath: outPath,
			EmitFacts:  tc.kind == c23.CompilerFTLC,
			Static:     tc.kind == c23.CompilerFTLC || tc.kind == c23.CompilerZig,
		})
		if err != nil {
			t.Fatalf("BuildNative(%s) failed: %v", tc.kind, err)
		}
		if tc.kind == c23.CompilerFTLC && !res.ZeroAlloc {
			t.Fatalf("ftlc expected ZeroAlloc=true")
		}
		cmd := exec.CommandContext(ctx, outPath)
		var outBuf bytes.Buffer
		cmd.Stdout = &outBuf
		if err := cmd.Run(); err != nil {
			t.Fatalf("%s run failed: %v stdout=%q", tc.kind, err, outBuf.String())
		}
		if outBuf.String() != "SWAP_MUL_OK\n" {
			t.Fatalf("%s stdout=%q, want SWAP_MUL_OK\\n", tc.kind, outBuf.String())
		}
		t.Logf("swap_mul %-5s: size=%d B zero_alloc=%v", tc.kind, res.SizeBytes, res.ZeroAlloc)
	}
}

func TestAudit18ErrorUnionTagWidthValidation(t *testing.T) {
	// Tag 256 must auto-select uint32_t and NEVER truncate to 0 (Ok).
	code, err := c23.EmitErrorUnionC23(c23.ErrorUnionCSpec{
		Name:     "WideErr",
		OkCType:  "int64_t",
		Variants: []c23.ErrorVariantCSpec{{Name: "High", Tag: 256}},
	})
	if err != nil {
		t.Fatalf("EmitErrorUnionC23(tag=256): %v", err)
	}
	if !strings.Contains(code, "uint32_t tag;") {
		t.Fatalf("expected uint32_t tag for tag=256, got:\n%s", code)
	}

	// Tag 0, duplicate tags, and explicit uint8_t overflow must fail closed.
	if _, err := c23.EmitErrorUnionC23(c23.ErrorUnionCSpec{
		Name: "ZeroTag", Variants: []c23.ErrorVariantCSpec{{Name: "Bad", Tag: 0}},
	}); err == nil {
		t.Fatalf("expected error for reserved tag 0")
	}
	if _, err := c23.EmitErrorUnionC23(c23.ErrorUnionCSpec{
		Name: "DupTag", Variants: []c23.ErrorVariantCSpec{{Name: "A", Tag: 1}, {Name: "B", Tag: 1}},
	}); err == nil {
		t.Fatalf("expected error for duplicate tag")
	}
	if _, err := c23.EmitErrorUnionC23(c23.ErrorUnionCSpec{
		Name: "OverflowTag", TagCType: "uint8_t", Variants: []c23.ErrorVariantCSpec{{Name: "High", Tag: 256}},
	}); err == nil {
		t.Fatalf("expected error for uint8_t tag overflow")
	}

	if _, err := c23.FindFTLC(); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		src := "#include <stdint.h>\n#include <stdbool.h>\n" + code + `
int main(void) {
    WideErr e = WideErr_err_High();
    if (WideErr_is_ok(&e)) return 1;
    if (e.tag != 256u) return 2;
    WideErr o = WideErr_ok(99);
    if (!WideErr_is_ok(&o) || WideErr_unwrap_or(&o, -1) != 99) return 3;
    return 0;
}
`
		rr, err := c23.BuildCSource(ctx, src, c23.BuildOptions{
			OutputPath: filepath.Join(t.TempDir(), "wide_err"),
			OptLevel:   "-O3",
		})
		if err != nil {
			t.Fatalf("BuildCSource(wide_err): %v", err)
		}
		if err := exec.CommandContext(ctx, rr.BinaryPath).Run(); err != nil {
			t.Fatalf("wide_err run failed: %v", err)
		}
	}
}

func TestAudit18CheckElidedEmittedAndTraps(t *testing.T) {
	makeMod := func(elided bool, idxVal uint64, divVal uint64) *ir.Module {
		mod := ir.NewModule("elide_mod")
		slTy := ir.SliceOf(ir.TyI64, true)
		arrTy := ir.ArrayOf(ir.TyI64, 3)
		mod.Funcs = []*ir.Func{{
			Name: "main",
			Pub:  true,
			Ret:  ir.TyI32,
			Locals: []ir.Local{
				{ID: 0, Name: "arr", Type: arrTy},
				{ID: 1, Name: "sl", Type: slTy},
				{ID: 2, Name: "i", Type: ir.TyUsize},
				{ID: 3, Name: "d", Type: ir.TyI64},
				{ID: 4, Name: "v", Type: ir.TyI64},
			},
			Body: []ir.Stmt{
				&ir.LocalSet{LocalID: 0, Val: &ir.ArrayLit{
					Elems: []ir.Expr{
						&ir.ConstInt{Ty: ir.TyI64, Val: 10},
						&ir.ConstInt{Ty: ir.TyI64, Val: 20},
						&ir.ConstInt{Ty: ir.TyI64, Val: 30},
					},
					Ty: arrTy,
				}},
				&ir.LocalSet{LocalID: 1, Val: &ir.LocalGet{LocalID: 0, Ty: arrTy}},
				&ir.LocalSet{LocalID: 2, Val: &ir.ConstInt{Ty: ir.TyUsize, Val: idxVal}},
				&ir.LocalSet{LocalID: 3, Val: &ir.ConstInt{Ty: ir.TyI64, Val: divVal}},
				&ir.IndexSet{
					Base:        &ir.LocalGet{LocalID: 1, Ty: slTy},
					Index:       &ir.LocalGet{LocalID: 2, Ty: ir.TyUsize},
					Val:         &ir.ConstInt{Ty: ir.TyI64, Val: 42},
					CheckElided: elided,
				},
				&ir.LocalSet{LocalID: 4, Val: &ir.Binary{
					Op:          "/",
					Left:        &ir.IndexGet{Base: &ir.LocalGet{LocalID: 1, Ty: slTy}, Index: &ir.LocalGet{LocalID: 2, Ty: ir.TyUsize}, Ty: ir.TyI64, CheckElided: elided},
					Right:       &ir.LocalGet{LocalID: 3, Ty: ir.TyI64},
					Ty:          ir.TyI64,
					CheckElided: elided,
				}},
				&ir.If{
					Cond: &ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: 4, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 21}, Ty: ir.TyBool},
					Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}}},
				},
				&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 1}},
			},
		}}
		return mod
	}

	checkedC, err := c23.Emit(makeMod(false, 1, 2), c23.DefaultOptions())
	if err != nil {
		t.Fatalf("Emit(checked): %v", err)
	}
	if !strings.Contains(checkedC.Source, "kd_trap(2)") || !strings.Contains(checkedC.Source, "kd_trap(3)") {
		t.Fatalf("expected kd_trap(2) and kd_trap(3) in unchecked emitted C")
	}

	elidedC, err := c23.Emit(makeMod(true, 1, 2), c23.DefaultOptions())
	if err != nil {
		t.Fatalf("Emit(elided): %v", err)
	}
	if strings.Contains(elidedC.Source, "kd_trap(2)") || strings.Contains(elidedC.Source, "kd_trap(3)") {
		t.Fatalf("expected CheckElided=true to omit kd_trap(2) and kd_trap(3)")
	}

	if _, err := c23.FindFTLC(); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		for _, tc := range []struct {
			name     string
			elided   bool
			idx, div uint64
			wantExit int
		}{
			{"checked_ok", false, 1, 2, 0},
			{"elided_ok", true, 1, 2, 0},
			{"checked_oob_traps", false, 9, 2, 2},
			{"checked_div0_traps", false, 1, 0, 3},
		} {
			rr, err := c23.Run(ctx, makeMod(tc.elided, tc.idx, tc.div), c23.BuildOptions{
				OutputPath: filepath.Join(t.TempDir(), tc.name),
				OptLevel:   "-O3",
			})
			if err != nil && tc.wantExit == 0 {
				t.Fatalf("%s failed: %v", tc.name, err)
			}
			if rr.ExitCode != tc.wantExit {
				t.Fatalf("%s exit=%d, want %d", tc.name, rr.ExitCode, tc.wantExit)
			}
			t.Logf("%s: exit=%d size=%d B zero_alloc=%v", tc.name, rr.ExitCode, rr.Build.BinarySize, rr.Build.AllZeroAlloc)
		}
	}
}
