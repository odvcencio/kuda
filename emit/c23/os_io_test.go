package c23

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func buildOSIOTestModule(tmpFile, missingFile string, includeEntropy bool) *ir.Module {
	mod := ir.NewModule("phase9a_os_io")
	mod.SourceFile = "phase9a_os_io.kd"

	optStr := ir.OptionalOf(ir.TyStr)
	resSliceU8 := ir.ResultOf(ir.TySliceU8, nil)
	resUsize := ir.ResultOf(ir.TyUsize, nil)

	locals := []ir.Local{
		{ID: 0, Name: "argc", Type: ir.TyUsize},
		{ID: 1, Name: "arg1", Type: ir.TyStr},
		{ID: 2, Name: "oob", Type: ir.TyStr},
		{ID: 3, Name: "ev_set", Type: optStr},
		{ID: 4, Name: "ev_unset", Type: optStr},
		{ID: 5, Name: "ar", Type: ir.TyArena},
		{ID: 6, Name: "wres", Type: resUsize},
		{ID: 7, Name: "rres", Type: resSliceU8},
		{ID: 8, Name: "mres", Type: resSliceU8},
		{ID: 9, Name: "text", Type: ir.TyStr},
		{ID: 10, Name: "l1", Type: ir.TyStr},
		{ID: 11, Name: "l2", Type: ir.TyStr},
		{ID: 12, Name: "l3", Type: ir.TyStr},
		{ID: 13, Name: "sub", Type: ir.TyStr},
		{ID: 14, Name: "stdin_b", Type: ir.TySliceU8},
		{ID: 15, Name: "stdin_s", Type: ir.TyStr},
		{ID: 16, Name: "t_mono", Type: ir.TyDuration},
		{ID: 17, Name: "t_wall", Type: ir.TyI64},
		{ID: 18, Name: "r1", Type: ir.TyU64},
		{ID: 19, Name: "r2", Type: ir.TyU64},
		{ID: 20, Name: "raw_b", Type: ir.TySliceU8},
	}

	payload := "alpha_hit\r\nbeta_skip\ngamma_tail"
	body := []ir.Stmt{
		// CLI args (argc >= 2, argv(1) == "needle", argv(99) == "").
		&ir.LocalSet{LocalID: 0, Val: &ir.Call{FuncName: "os::argc", Ty: ir.TyUsize}},
		assertStmt(&ir.Binary{Op: ">=", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 2}, Ty: ir.TyBool}, 1),
		&ir.LocalSet{LocalID: 1, Val: &ir.Call{FuncName: "os::argv", Args: []ir.Expr{&ir.ConstInt{Ty: ir.TyUsize, Val: 1}}, Ty: ir.TyStr}},
		assertStmt(strEqExpr(&ir.LocalGet{LocalID: 1, Ty: ir.TyStr}, &ir.ConstStr{Val: "needle"}), 2),
		&ir.LocalSet{LocalID: 2, Val: &ir.Call{FuncName: "os::argv", Args: []ir.Expr{&ir.ConstInt{Ty: ir.TyUsize, Val: 99}}, Ty: ir.TyStr}},
		assertStmt(strEqExpr(&ir.LocalGet{LocalID: 2, Ty: ir.TyStr}, &ir.ConstStr{Val: ""}), 3),

		// Env var set and unset.
		&ir.LocalSet{LocalID: 3, Val: &ir.Call{FuncName: "os::env", Args: []ir.Expr{&ir.ConstStr{Val: "KD_PHASE9A_SET"}}, Ty: optStr}},
		assertStmt(&ir.Call{FuncName: "is_some", Args: []ir.Expr{&ir.LocalGet{LocalID: 3, Ty: optStr}}, Ty: ir.TyBool}, 4),
		assertStmt(strEqExpr(&ir.Call{FuncName: "unwrap_or", Args: []ir.Expr{&ir.LocalGet{LocalID: 3, Ty: optStr}, &ir.ConstStr{Val: ""}}, Ty: ir.TyStr}, &ir.ConstStr{Val: "kuda_env_ok"}), 5),
		&ir.LocalSet{LocalID: 4, Val: &ir.Call{FuncName: "os::env", Args: []ir.Expr{&ir.ConstStr{Val: "KD_PHASE9A_UNSET"}}, Ty: optStr}},
		assertStmt(&ir.Call{FuncName: "is_none", Args: []ir.Expr{&ir.LocalGet{LocalID: 4, Ty: optStr}}, Ty: ir.TyBool}, 6),

		// fs::exists (false before write), fs::write_file, fs::exists (true after write).
		assertStmt(&ir.Unary{Op: "!", Operand: &ir.Call{FuncName: "fs::exists", Args: []ir.Expr{&ir.ConstStr{Val: missingFile}}, Ty: ir.TyBool}, Ty: ir.TyBool}, 7),
		&ir.LocalSet{LocalID: 20, Val: &ir.Call{FuncName: "str.as_bytes", Args: []ir.Expr{&ir.ConstStr{Val: payload}}, Ty: ir.TySliceU8}},
		&ir.LocalSet{LocalID: 6, Val: &ir.Call{FuncName: "fs::write_file", Args: []ir.Expr{&ir.ConstStr{Val: tmpFile}, &ir.LocalGet{LocalID: 20, Ty: ir.TySliceU8}}, Ty: resUsize}},
		assertStmt(&ir.Binary{Op: "==", Left: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 6, Ty: resUsize}, Field: "err", Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 0}, Ty: ir.TyBool}, 8),
		assertStmt(&ir.Binary{Op: "==", Left: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 6, Ty: resUsize}, Field: "val", Ty: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: uint64(len(payload))}, Ty: ir.TyBool}, 9),
		assertStmt(&ir.Call{FuncName: "fs::exists", Args: []ir.Expr{&ir.ConstStr{Val: tmpFile}}, Ty: ir.TyBool}, 10),

		// Lexical arena: fs::read_file (ok + missing), str::from_bytes, str::split_line, str::slice, str::contains, io::read_stdin.
		&ir.ArenaBlock{
			LocalID:  5,
			Name:     "ar",
			Capacity: &ir.ConstInt{Ty: ir.TyBytes, Val: 4096},
			Body: []ir.Stmt{
				&ir.LocalSet{LocalID: 8, Val: &ir.Call{FuncName: "fs::read_file", Args: []ir.Expr{&ir.LocalGet{LocalID: 5, Ty: ir.TyArena}, &ir.ConstStr{Val: missingFile}}, Ty: resSliceU8}},
				assertStmt(&ir.Binary{Op: "!=", Left: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 8, Ty: resSliceU8}, Field: "err", Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 0}, Ty: ir.TyBool}, 11),

				&ir.LocalSet{LocalID: 7, Val: &ir.Call{FuncName: "fs::read_file", Args: []ir.Expr{&ir.LocalGet{LocalID: 5, Ty: ir.TyArena}, &ir.ConstStr{Val: tmpFile}}, Ty: resSliceU8}},
				assertStmt(&ir.Binary{Op: "==", Left: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 7, Ty: resSliceU8}, Field: "err", Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 0}, Ty: ir.TyBool}, 12),
				&ir.LocalSet{LocalID: 9, Val: &ir.Call{FuncName: "str::from_bytes", Args: []ir.Expr{&ir.FieldGet{Base: &ir.LocalGet{LocalID: 7, Ty: resSliceU8}, Field: "val", Ty: ir.TySliceU8}}, Ty: ir.TyStr}},

				&ir.LocalSet{LocalID: 10, Val: &ir.Call{FuncName: "str::split_line", Args: []ir.Expr{&ir.LocalGet{LocalID: 9, Ty: ir.TyStr}, &ir.ConstInt{Ty: ir.TyUsize, Val: 0}}, Ty: ir.TyStr}},
				&ir.LocalSet{LocalID: 11, Val: &ir.Call{FuncName: "str::split_line", Args: []ir.Expr{&ir.LocalGet{LocalID: 9, Ty: ir.TyStr}, &ir.ConstInt{Ty: ir.TyUsize, Val: 11}}, Ty: ir.TyStr}},
				&ir.LocalSet{LocalID: 12, Val: &ir.Call{FuncName: "str::split_line", Args: []ir.Expr{&ir.LocalGet{LocalID: 9, Ty: ir.TyStr}, &ir.ConstInt{Ty: ir.TyUsize, Val: 21}}, Ty: ir.TyStr}},
				assertStmt(strEqExpr(&ir.LocalGet{LocalID: 10, Ty: ir.TyStr}, &ir.ConstStr{Val: "alpha_hit"}), 13),
				assertStmt(strEqExpr(&ir.LocalGet{LocalID: 11, Ty: ir.TyStr}, &ir.ConstStr{Val: "beta_skip"}), 14),
				assertStmt(strEqExpr(&ir.LocalGet{LocalID: 12, Ty: ir.TyStr}, &ir.ConstStr{Val: "gamma_tail"}), 15),
				assertStmt(strEqExpr(&ir.Call{FuncName: "str::split_line", Args: []ir.Expr{&ir.LocalGet{LocalID: 9, Ty: ir.TyStr}, &ir.ConstInt{Ty: ir.TyUsize, Val: 999}}, Ty: ir.TyStr}, &ir.ConstStr{Val: ""}), 16),

				&ir.LocalSet{LocalID: 13, Val: &ir.Call{FuncName: "str::slice", Args: []ir.Expr{&ir.LocalGet{LocalID: 10, Ty: ir.TyStr}, &ir.ConstInt{Ty: ir.TyUsize, Val: 0}, &ir.ConstInt{Ty: ir.TyUsize, Val: 5}}, Ty: ir.TyStr}},
				assertStmt(strEqExpr(&ir.LocalGet{LocalID: 13, Ty: ir.TyStr}, &ir.ConstStr{Val: "alpha"}), 17),
				// Clamped upper bound and inverted range.
				assertStmt(strEqExpr(&ir.Call{FuncName: "str::slice", Args: []ir.Expr{&ir.LocalGet{LocalID: 10, Ty: ir.TyStr}, &ir.ConstInt{Ty: ir.TyUsize, Val: 6}, &ir.ConstInt{Ty: ir.TyUsize, Val: 99}}, Ty: ir.TyStr}, &ir.ConstStr{Val: "hit"}), 18),
				assertStmt(strEqExpr(&ir.Call{FuncName: "str::slice", Args: []ir.Expr{&ir.LocalGet{LocalID: 10, Ty: ir.TyStr}, &ir.ConstInt{Ty: ir.TyUsize, Val: 5}, &ir.ConstInt{Ty: ir.TyUsize, Val: 2}}, Ty: ir.TyStr}, &ir.ConstStr{Val: ""}), 19),
				assertStmt(&ir.Unary{Op: "!", Operand: &ir.Call{FuncName: "str::contains", Args: []ir.Expr{&ir.LocalGet{LocalID: 10, Ty: ir.TyStr}, &ir.LocalGet{LocalID: 1, Ty: ir.TyStr}}, Ty: ir.TyBool}, Ty: ir.TyBool}, 20),
				assertStmt(&ir.Call{FuncName: "str::contains", Args: []ir.Expr{&ir.LocalGet{LocalID: 10, Ty: ir.TyStr}, &ir.ConstStr{Val: "hit"}}, Ty: ir.TyBool}, 24),
				&ir.LocalSet{LocalID: 14, Val: &ir.Call{FuncName: "io::read_stdin", Args: []ir.Expr{&ir.LocalGet{LocalID: 5, Ty: ir.TyArena}}, Ty: ir.TySliceU8}},
				&ir.LocalSet{LocalID: 15, Val: &ir.Call{FuncName: "str::from_bytes", Args: []ir.Expr{&ir.LocalGet{LocalID: 14, Ty: ir.TySliceU8}}, Ty: ir.TyStr}},

				// Multi-arg `{}` format printing.
				&ir.Eval{Expr: &ir.Call{
					FuncName: "println",
					Args: []ir.Expr{
						&ir.ConstStr{Val: "{}:{}: {}"},
						&ir.ConstStr{Val: "sample.kd"},
						&ir.ConstInt{Ty: ir.TyUsize, Val: 1},
						&ir.LocalGet{LocalID: 10, Ty: ir.TyStr},
					},
					Ty: ir.TyVoid,
				}},
				&ir.Eval{Expr: &ir.Call{
					FuncName: "println",
					Args: []ir.Expr{
						&ir.ConstStr{Val: "types={} {} {} {} {{ok}}"},
						&ir.ConstInt{Ty: ir.TyI64, Val: int64ToU64(-7)},
						&ir.ConstBool{Val: true},
						&ir.ConstFloat{Ty: ir.TyF64, Val: 2.5},
						&ir.LocalGet{LocalID: 15, Ty: ir.TyStr},
					},
					Ty: ir.TyVoid,
				}},
			},
		},
	}

	if includeEntropy {
		body = append(body,
			&ir.LocalSet{LocalID: 16, Val: &ir.Call{FuncName: "clock::mono_ns", Ty: ir.TyDuration}},
			assertStmt(&ir.Binary{Op: ">", Left: &ir.LocalGet{LocalID: 16, Ty: ir.TyDuration}, Right: &ir.ConstInt{Ty: ir.TyDuration, Val: 0}, Ty: ir.TyBool}, 21),
			&ir.LocalSet{LocalID: 17, Val: &ir.Call{FuncName: "clock::wall_ns", Ty: ir.TyI64}},
			assertStmt(&ir.Binary{Op: ">", Left: &ir.LocalGet{LocalID: 17, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 1_000_000_000_000_000_000}, Ty: ir.TyBool}, 22),
			&ir.LocalSet{LocalID: 18, Val: &ir.Call{FuncName: "rand::u64", Ty: ir.TyU64}},
			&ir.LocalSet{LocalID: 19, Val: &ir.Call{FuncName: "rand::u64", Ty: ir.TyU64}},
			assertStmt(&ir.Binary{Op: "!=", Left: &ir.LocalGet{LocalID: 18, Ty: ir.TyU64}, Right: &ir.LocalGet{LocalID: 19, Ty: ir.TyU64}, Ty: ir.TyBool}, 23),
			&ir.Eval{Expr: &ir.Call{
				FuncName: "eprintln",
				Args:     []ir.Expr{&ir.ConstStr{Val: "err={}"}, &ir.ConstInt{Ty: ir.TyI32, Val: 42}},
				Ty:       ir.TyVoid,
			}},
		)
	}

	body = append(body,
		&ir.Eval{Expr: &ir.Call{FuncName: "println", Args: []ir.Expr{&ir.ConstStr{Val: "OS_IO_OK"}}, Ty: ir.TyVoid}},
		&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}},
	)

	mod.Funcs = []*ir.Func{
		{
			Name:        "main",
			ExportName:  "main",
			Pub:         true,
			Targets:     ir.TargetC23,
			Ret:         ir.TyI32,
			AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
			Locals:      locals,
			Body:        body,
		},
	}
	return mod
}

func TestOSFSIOClockRandAndFmtPrintln(t *testing.T) {
	if _, err := FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}

	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "input.txt")
	missingFile := filepath.Join(tmpDir, "does_not_exist.txt")
	binPath := filepath.Join(tmpDir, "os_io_bin")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// 1. Full live binary with entropy (clock::mono_ns, clock::wall_ns, rand::u64) + piped stdin + real env + real argv.
	mod := buildOSIOTestModule(tmpFile, missingFile, true)
	br, err := Build(ctx, mod, BuildOptions{
		OutputPath:        binPath,
		VerifyAssertFacts: true,
	})
	if err != nil {
		csrc := ""
		if br != nil {
			csrc = br.CSource
		}
		t.Fatalf("Build failed: %v\nC:\n%s", err, csrc)
	}
	if !strings.Contains(br.CSource, "KD_NEED_OS_IO") || !strings.Contains(br.CSource, "KD_NEED_STR_OPS") {
		t.Fatalf("expected KD_NEED_OS_IO and KD_NEED_STR_OPS in emitted C")
	}
	if strings.Contains(br.CSource, "KD_NEED_PLAN9_NS") {
		t.Fatalf("OS/IO module must NOT emit KD_NEED_PLAN9_NS")
	}
	if !br.AllZeroAlloc {
		t.Fatalf("expected AllZeroAlloc=true, facts=%s", string(br.FactsRaw))
	}

	cmd := exec.CommandContext(ctx, binPath, "needle")
	cmd.Stdin = strings.NewReader("stdin_data")
	cmd.Env = append(os.Environ(), "KD_PHASE9A_SET=kuda_env_ok")
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("run failed: %v stdout=%q stderr=%q", err, outBuf.String(), errBuf.String())
	}
	wantOut := "sample.kd:1: alpha_hit\ntypes=-7 true 2.500000 stdin_data {ok}\nOS_IO_OK\n"
	if outBuf.String() != wantOut {
		t.Fatalf("stdout=%q, want %q", outBuf.String(), wantOut)
	}
	if errBuf.String() != "err=42\n" {
		t.Fatalf("stderr=%q, want %q", errBuf.String(), "err=42\n")
	}

	// 2. Deterministic twin verified with `ftlc --diff-opt` (-O0 == -O3).
	detMod := buildOSIOTestModule(filepath.Join(tmpDir, "det.txt"), missingFile, false)
	t.Setenv("KD_PHASE9A_SET", "kuda_env_ok")
	diffRes, err := DiffOpt(ctx, detMod, BuildOptions{}, "needle")
	if err != nil || !diffRes.Agreed {
		t.Fatalf("DiffOpt failed: err=%v res=%+v", err, diffRes)
	}
	t.Logf("phase9a_os_io: static_elf=%d B compile=%s zero_alloc=%v diff_opt=%q",
		br.BinarySize, br.CompileTime.Round(time.Millisecond), br.AllZeroAlloc, diffRes.Output)
}

func TestHelloCellStill1280BytesNoOSIO(t *testing.T) {
	if _, err := FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	srcBytes, err := os.ReadFile(filepath.Join("..", "..", "examples", "hello_cell.kd"))
	if err != nil {
		t.Fatalf("read examples/hello_cell.kd: %v", err)
	}
	mod, diags, err := frontend.Compile("hello_cell.kd", srcBytes)
	if err != nil {
		t.Fatalf("frontend.Compile(hello_cell.kd) failed: %v\n%s", err, frontend.RenderDiagnostics(srcBytes, diags))
	}
	emitted, err := Emit(mod, DefaultOptions())
	if err != nil {
		t.Fatalf("Emit(hello_cell.kd): %v", err)
	}
	for _, forbidden := range []string{"KD_NEED_OS_IO", "_kd_argc", "KD_NEED_PLAN9_NS", "KD_NEED_STR_OPS", "KD_NEED_ARENA_OPS", "kd_money_mul_bps", "KUDA_NEED_CONCURRENCY"} {
		if strings.Contains(emitted.Source, forbidden) {
			t.Fatalf("hello_cell.kd must NOT emit %q", forbidden)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	br, err := Build(ctx, mod, BuildOptions{
		OutputPath:        filepath.Join(t.TempDir(), "hello_cell"),
		SourceBytes:       srcBytes,
		VerifyAssertFacts: true,
	})
	if err != nil {
		t.Fatalf("Build(hello_cell.kd): %v", err)
	}
	if br.BinarySize != 1280 {
		t.Fatalf("expected hello_cell.kd exact 1280 B static ELF, got %d B", br.BinarySize)
	}
	if !br.AllZeroAlloc {
		t.Fatalf("expected hello_cell.kd AllZeroAlloc=true")
	}
	t.Logf("hello_cell.kd: static_elf=%d B zero_alloc=%v os_io=false", br.BinarySize, br.AllZeroAlloc)
}

func TestArrayToSliceCoercionAndSliceSub(t *testing.T) {
	if _, err := FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}

	mod := ir.NewModule("arr_slice_coerce")
	mod.SourceFile = "arr_slice_coerce.kd"

	arr6 := ir.ArrayOf(ir.TyI64, 6)
	slI64 := ir.SliceOf(ir.TyI64, false)
	slMutI64 := ir.SliceOf(ir.TyI64, true)
	boxStruct := &ir.StructDef{
		Name:   "SliceBox",
		Repr:   ir.ReprC,
		Fields: []ir.FieldLayout{{Name: "items", Type: slI64}},
	}
	mod.Structs = []*ir.StructDef{boxStruct}

	// In-place insertion sort over []mut i64.
	sortFn := &ir.Func{
		Name:        "sort_i64",
		Pub:         true,
		Targets:     ir.TargetC23,
		Params:      []ir.Local{{ID: 0, Name: "xs", Type: slMutI64, IsParam: true}},
		Ret:         ir.TyVoid,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Locals: []ir.Local{
			{ID: 1, Name: "i", Type: ir.TyUsize, Mutable: true},
			{ID: 2, Name: "j", Type: ir.TyUsize, Mutable: true},
			{ID: 3, Name: "key", Type: ir.TyI64, Mutable: true},
		},
		Body: []ir.Stmt{
			&ir.ForRange{
				ItemID: 1,
				Start:  &ir.ConstInt{Ty: ir.TyUsize, Val: 1},
				End:    &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 0, Ty: slMutI64}},
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: 3, Val: &ir.IndexGet{Base: &ir.LocalGet{LocalID: 0, Ty: slMutI64}, Index: &ir.LocalGet{LocalID: 1, Ty: ir.TyUsize}, Ty: ir.TyI64}},
					&ir.LocalSet{LocalID: 2, Val: &ir.LocalGet{LocalID: 1, Ty: ir.TyUsize}},
					&ir.While{
						Cond: &ir.Binary{
							Op:    "&&",
							Left:  &ir.Binary{Op: ">", Left: &ir.LocalGet{LocalID: 2, Ty: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 0}, Ty: ir.TyBool},
							Right: &ir.Binary{Op: ">", Left: &ir.IndexGet{Base: &ir.LocalGet{LocalID: 0, Ty: slMutI64}, Index: &ir.Binary{Op: "-", Left: &ir.LocalGet{LocalID: 2, Ty: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 1}, Ty: ir.TyUsize}, Ty: ir.TyI64}, Right: &ir.LocalGet{LocalID: 3, Ty: ir.TyI64}, Ty: ir.TyBool},
							Ty:    ir.TyBool,
						},
						Body: []ir.Stmt{
							&ir.IndexSet{
								Base:  &ir.LocalGet{LocalID: 0, Ty: slMutI64},
								Index: &ir.LocalGet{LocalID: 2, Ty: ir.TyUsize},
								Val:   &ir.IndexGet{Base: &ir.LocalGet{LocalID: 0, Ty: slMutI64}, Index: &ir.Binary{Op: "-", Left: &ir.LocalGet{LocalID: 2, Ty: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 1}, Ty: ir.TyUsize}, Ty: ir.TyI64},
							},
							&ir.LocalSet{LocalID: 2, Val: &ir.Binary{Op: "-", Left: &ir.LocalGet{LocalID: 2, Ty: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 1}, Ty: ir.TyUsize}},
						},
					},
					&ir.IndexSet{
						Base:  &ir.LocalGet{LocalID: 0, Ty: slMutI64},
						Index: &ir.LocalGet{LocalID: 2, Ty: ir.TyUsize},
						Val:   &ir.LocalGet{LocalID: 3, Ty: ir.TyI64},
					},
				},
			},
		},
	}

	// Sum over []i64.
	sumFn := &ir.Func{
		Name:        "sum_i64",
		Pub:         true,
		Targets:     ir.TargetC23,
		Params:      []ir.Local{{ID: 0, Name: "xs", Type: slI64, IsParam: true}},
		Ret:         ir.TyI64,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Locals: []ir.Local{
			{ID: 1, Name: "i", Type: ir.TyUsize, Mutable: true},
			{ID: 2, Name: "acc", Type: ir.TyI64, Mutable: true},
		},
		Body: []ir.Stmt{
			&ir.ForRange{
				ItemID: 1,
				Start:  &ir.ConstInt{Ty: ir.TyUsize, Val: 0},
				End:    &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 0, Ty: slI64}},
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: 2, Val: &ir.Binary{
						Op:    "+",
						Left:  &ir.LocalGet{LocalID: 2, Ty: ir.TyI64},
						Right: &ir.IndexGet{Base: &ir.LocalGet{LocalID: 0, Ty: slI64}, Index: &ir.LocalGet{LocalID: 1, Ty: ir.TyUsize}, Ty: ir.TyI64},
						Ty:    ir.TyI64,
					}},
				},
			},
			&ir.Return{Val: &ir.LocalGet{LocalID: 2, Ty: ir.TyI64}},
		},
	}

	mainFn := &ir.Func{
		Name:        "main",
		ExportName:  "main",
		Pub:         true,
		Targets:     ir.TargetC23,
		Ret:         ir.TyI32,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Locals: []ir.Local{
			{ID: 0, Name: "arr", Type: arr6},
			{ID: 1, Name: "view", Type: slI64},
			{ID: 2, Name: "box", Type: ir.StructType("SliceBox")},
			{ID: 3, Name: "sub_sum", Type: ir.TyI64},
			{ID: 4, Name: "all_sum", Type: ir.TyI64},
		},
		Body: []ir.Stmt{
			// [9, 3, 7, 1, 5, 2]
			&ir.LocalSet{LocalID: 0, Val: &ir.ArrayLit{
				Ty: arr6,
				Elems: []ir.Expr{
					&ir.ConstInt{Ty: ir.TyI64, Val: 9},
					&ir.ConstInt{Ty: ir.TyI64, Val: 3},
					&ir.ConstInt{Ty: ir.TyI64, Val: 7},
					&ir.ConstInt{Ty: ir.TyI64, Val: 1},
					&ir.ConstInt{Ty: ir.TyI64, Val: 5},
					&ir.ConstInt{Ty: ir.TyI64, Val: 2},
				},
			}},
			// Direct [6]i64 -> []mut i64 call argument coercion -> [1, 2, 3, 5, 7, 9].
			&ir.Eval{Expr: &ir.Call{FuncName: "sort_i64", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: arr6}}, Ty: ir.TyVoid}},
			assertStmt(&ir.Binary{Op: "==", Left: &ir.IndexGet{Base: &ir.LocalGet{LocalID: 0, Ty: arr6}, Index: &ir.ConstInt{Ty: ir.TyUsize, Val: 0}, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 1}, Ty: ir.TyBool}, 1),
			assertStmt(&ir.Binary{Op: "==", Left: &ir.IndexGet{Base: &ir.LocalGet{LocalID: 0, Ty: arr6}, Index: &ir.ConstInt{Ty: ir.TyUsize, Val: 5}, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 9}, Ty: ir.TyBool}, 2),

			// SliceSub a[1..5] directly on [6]i64 -> [2, 3, 5, 7] => sum = 17.
			&ir.LocalSet{LocalID: 3, Val: &ir.Call{
				FuncName: "sum_i64",
				Args: []ir.Expr{&ir.SliceSub{
					Slice: &ir.LocalGet{LocalID: 0, Ty: arr6},
					Start: &ir.ConstInt{Ty: ir.TyUsize, Val: 1},
					End:   &ir.ConstInt{Ty: ir.TyUsize, Val: 5},
					Ty:    slI64,
				}},
				Ty: ir.TyI64,
			}},
			assertStmt(&ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 17}, Ty: ir.TyBool}, 3),

			// LocalSet + FieldSet + StructLit + direct [6]i64 -> []i64 coercion => sum = 27.
			&ir.LocalSet{LocalID: 1, Val: &ir.LocalGet{LocalID: 0, Ty: arr6}},
			&ir.FieldSet{Base: &ir.Unary{Op: "&mut", Operand: &ir.LocalGet{LocalID: 2, Ty: ir.StructType("SliceBox")}, Ty: ir.PtrOf(ir.StructType("SliceBox"), true)}, Field: "items", Val: &ir.LocalGet{LocalID: 0, Ty: arr6}},
			&ir.LocalSet{LocalID: 4, Val: &ir.Call{FuncName: "sum_i64", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: arr6}}, Ty: ir.TyI64}},
			assertStmt(&ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: 4, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 27}, Ty: ir.TyBool}, 4),
			assertStmt(&ir.Binary{Op: "==", Left: &ir.Call{FuncName: "sum_i64", Args: []ir.Expr{&ir.LocalGet{LocalID: 1, Ty: slI64}}, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 27}, Ty: ir.TyBool}, 5),
			assertStmt(&ir.Binary{Op: "==", Left: &ir.Call{FuncName: "sum_i64", Args: []ir.Expr{&ir.FieldGet{Base: &ir.LocalGet{LocalID: 2, Ty: ir.StructType("SliceBox")}, Field: "items", Ty: slI64}}, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 27}, Ty: ir.TyBool}, 6),
			// Clamped out-of-bounds SliceSub a[4..99] -> [7, 9] => sum = 16.
			assertStmt(&ir.Binary{Op: "==", Left: &ir.Call{
				FuncName: "sum_i64",
				Args: []ir.Expr{&ir.SliceSub{
					Slice: &ir.LocalGet{LocalID: 0, Ty: arr6},
					Start: &ir.ConstInt{Ty: ir.TyUsize, Val: 4},
					End:   &ir.ConstInt{Ty: ir.TyUsize, Val: 99},
					Ty:    slI64,
				}},
				Ty: ir.TyI64,
			}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 16}, Ty: ir.TyBool}, 7),

			// Return via SliceSub on SliceMake + direct LocalSet struct literal coercion check.
			&ir.LocalSet{LocalID: 2, Val: &ir.StructLit{StructName: "SliceBox", Ty: ir.StructType("SliceBox"), Fields: []ir.StructLitField{{Name: "items", Val: &ir.LocalGet{LocalID: 0, Ty: arr6}}}}},
			assertStmt(&ir.Binary{Op: "==", Left: &ir.SliceLen{Slice: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 2, Ty: ir.StructType("SliceBox")}, Field: "items", Ty: slI64}}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 6}, Ty: ir.TyBool}, 8),

			&ir.Eval{Expr: &ir.Call{FuncName: "println", Args: []ir.Expr{&ir.ConstStr{Val: "ARR_SLICE_OK {} {}"}, &ir.LocalGet{LocalID: 3, Ty: ir.TyI64}, &ir.LocalGet{LocalID: 4, Ty: ir.TyI64}}, Ty: ir.TyVoid}},
			&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}},
		},
	}

	mod.Funcs = []*ir.Func{sortFn, sumFn, mainFn}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rr, err := Run(ctx, mod, BuildOptions{VerifyAssertFacts: true})
	if err != nil {
		csrc := ""
		if rr != nil && rr.Build != nil {
			csrc = rr.Build.CSource
		}
		t.Fatalf("Run failed: %v\nC:\n%s", err, csrc)
	}
	if rr.ExitCode != 0 || rr.Stdout != "ARR_SLICE_OK 17 27\n" {
		t.Fatalf("exit=%d stdout=%q stderr=%q", rr.ExitCode, rr.Stdout, rr.Stderr)
	}
	if !rr.Build.AllZeroAlloc {
		t.Fatalf("expected AllZeroAlloc=true, facts=%s", string(rr.Build.FactsRaw))
	}
	diffRes, err := DiffOpt(ctx, mod, BuildOptions{})
	if err != nil || !diffRes.Agreed {
		t.Fatalf("DiffOpt failed: err=%v res=%+v", err, diffRes)
	}
	t.Logf("arr_slice_coerce: static_elf=%d B compile=%s run=%s zero_alloc=%v diff_opt=%q",
		rr.Build.BinarySize, rr.Build.CompileTime.Round(time.Millisecond), rr.Duration.Round(time.Microsecond), rr.Build.AllZeroAlloc, diffRes.Output)
}
