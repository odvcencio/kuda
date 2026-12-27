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

func TestFixedArrayStructLitAndMethodAllCompilers(t *testing.T) {
	const src = `
pkg struct_array_lit

const N: usize = 4;
const M: usize = 24;

struct Buf {
    items: [N]i64,
}

struct BigBuf {
    tag: i64,
    items: [M]i64,
}

fn (self: &Buf) sum() -> i64 {
    let mut acc: i64 = 0;
    let mut i: usize = 0;
    while i < N {
        acc = acc + self.items[i];
        i = i + 1;
    }
    return acc;
}

fn (self: &BigBuf) sum() -> i64 {
    let mut acc: i64 = self.tag;
    let mut i: usize = 0;
    while i < M {
        acc = acc + self.items[i];
        i = i + 1;
    }
    return acc;
}

pub fn main() -> i32 {
    let xs: [N]i64 = [10, 20, 30, 40];
    let b: Buf = Buf.{ items: xs };
    let b2: Buf = Buf.{ items: b.items };
    let mut c: Buf = Buf.{ items: [0, 0, 0, 0] };
    c.items = xs;
    let s1: i64 = b.sum();
    let s2: i64 = b2.sum();
    let s3: i64 = c.sum();
    c.items = [1, 2, 3, 4];
    let s4: i64 = c.sum();

    let big: [M]i64 = [
        1, 2, 3, 4, 5, 6, 7, 8,
        9, 10, 11, 12, 13, 14, 15, 16,
        17, 18, 19, 20, 21, 22, 23, 24,
    ];
    let bb: BigBuf = BigBuf.{ tag: 7, items: big };
    let s5: i64 = bb.sum();

    println("SUM={},{},{},{},{}", s1, s2, s3, s4, s5);
    if s1 == 100 && s2 == 100 && s3 == 100 && s4 == 10 && s5 == 307 {
        return 0;
    }
    return 1;
}
`
	mod, diags, err := frontend.Compile("struct_array_lit.kd", []byte(src))
	if err != nil {
		t.Fatalf("frontend.Compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}
	stats := ir.OptimizeModule(mod)
	t.Logf("ir.OptimizeModule stats: %+v", stats)

	emitted, err := c23.Emit(mod, c23.DefaultOptions())
	if err != nil {
		t.Fatalf("c23.Emit failed: %v", err)
	}
	if !strings.Contains(emitted.Source, "memcpy(") {
		t.Fatalf("expected large fixed-array struct literal / FieldSet to emit memcpy, got:\n%s", emitted.Source)
	}

	info := c23.DetectToolchains()
	compilers := []struct {
		kind c23.CompilerKind
		path string
	}{
		{c23.CompilerFTLC, info.FTLC},
		{c23.CompilerZig, info.Zig},
		{c23.CompilerClang, info.Clang},
		{c23.CompilerGCC, info.GCC},
	}

	tmpDir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	const wantOut = "SUM=100,100,100,10,307\n"
	built := 0
	for _, tc := range compilers {
		if tc.path == "" {
			t.Logf("skip %s: not installed", tc.kind)
			continue
		}
		outPath := filepath.Join(tmpDir, "struct_array_lit_"+string(tc.kind))
		res, err := c23.BuildNative(ctx, mod, c23.NativeBuildOptions{
			Platform:   c23.Platform{OS: "linux", Arch: "amd64"},
			Compiler:   tc.kind,
			OutputPath: outPath,
			EmitFacts:  tc.kind == c23.CompilerFTLC,
			Static:     tc.kind == c23.CompilerFTLC || tc.kind == c23.CompilerZig,
		})
		if err != nil {
			t.Fatalf("BuildNative(%s) failed: %v\nemitted C:\n%s", tc.kind, err, emitted.Source)
		}
		if tc.kind == c23.CompilerFTLC && !res.ZeroAlloc {
			t.Fatalf("ftlc expected ZeroAlloc=true, facts=%s", string(res.FactsJSON))
		}

		cmd := exec.CommandContext(ctx, outPath)
		var outBuf, errBuf bytes.Buffer
		cmd.Stdout = &outBuf
		cmd.Stderr = &errBuf
		if err := cmd.Run(); err != nil {
			t.Fatalf("%s run failed: %v stdout=%q stderr=%q", tc.kind, err, outBuf.String(), errBuf.String())
		}
		if outBuf.String() != wantOut {
			t.Fatalf("%s stdout=%q, want %q", tc.kind, outBuf.String(), wantOut)
		}
		built++
		t.Logf("linux/amd64 %-5s: size=%d B compile=%s zero_alloc=%v sha=%s",
			tc.kind, res.SizeBytes, res.Duration.Round(time.Millisecond), res.ZeroAlloc, res.SHA256[:12])
	}
	if built == 0 {
		t.Skip("no C23 compilers available on host")
	}
}

func TestFixedArrayStructLitNonPureAndNested(t *testing.T) {
	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	// Construct IR directly to exercise:
	// - StructLit with a large (>16) array field from a local
	// - StructLit with a nested [[2]2]i64 array field from a local
	// - FieldSet with a nested [[2]2]i64 array literal
	mod := ir.NewModule("nested_array_struct")
	mod.SourceFile = "nested_array_struct.kd"

	arr2 := ir.ArrayOf(ir.TyI64, 2)
	arr2x2 := ir.ArrayOf(arr2, 2)
	arr4 := ir.ArrayOf(ir.TyI64, 4)

	sd := &ir.StructDef{
		Name: "Wrap",
		Fields: []ir.FieldLayout{
			{Name: "tag", Type: ir.TyI64},
			{Name: "small", Type: arr4},
			{Name: "mat", Type: arr2x2},
		},
	}
	mod.Structs = []*ir.StructDef{sd}
	if err := sd.ComputeLayout(8, map[string]*ir.StructDef{"Wrap": sd}, nil); err != nil {
		t.Fatalf("ComputeLayout: %v", err)
	}
	wrapTy := ir.Type{Kind: ir.TypeStruct, Name: "Wrap"}

	fn := &ir.Func{
		Name: "main",
		Ret:  ir.TyI32,
		Pub:  true,
		Locals: []ir.Local{
			{ID: 0, Name: "xs", Type: arr4},
			{ID: 1, Name: "m", Type: arr2x2},
			{ID: 2, Name: "w", Type: wrapTy},
			{ID: 3, Name: "acc", Type: ir.TyI64},
		},
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 0, Val: &ir.ArrayLit{
				Elems: []ir.Expr{
					&ir.ConstInt{Ty: ir.TyI64, Val: 10},
					&ir.ConstInt{Ty: ir.TyI64, Val: 20},
					&ir.ConstInt{Ty: ir.TyI64, Val: 30},
					&ir.ConstInt{Ty: ir.TyI64, Val: 40},
				},
				Ty: arr4,
			}},
			&ir.LocalSet{LocalID: 1, Val: &ir.ArrayLit{
				Elems: []ir.Expr{
					&ir.ArrayLit{Elems: []ir.Expr{&ir.ConstInt{Ty: ir.TyI64, Val: 1}, &ir.ConstInt{Ty: ir.TyI64, Val: 2}}, Ty: arr2},
					&ir.ArrayLit{Elems: []ir.Expr{&ir.ConstInt{Ty: ir.TyI64, Val: 3}, &ir.ConstInt{Ty: ir.TyI64, Val: 4}}, Ty: arr2},
				},
				Ty: arr2x2,
			}},
			&ir.LocalSet{LocalID: 2, Val: &ir.StructLit{
				StructName: "Wrap",
				Fields: []ir.StructLitField{
					{Name: "tag", Val: &ir.ConstInt{Ty: ir.TyI64, Val: 5}},
					{Name: "small", Val: &ir.LocalGet{LocalID: 0, Ty: arr4}},
					{Name: "mat", Val: &ir.LocalGet{LocalID: 1, Ty: arr2x2}},
				},
				Ty: wrapTy,
			}},
			&ir.FieldSet{
				Base:  &ir.LocalGet{LocalID: 2, Ty: wrapTy},
				Field: "mat",
				Val: &ir.ArrayLit{
					Elems: []ir.Expr{
						&ir.ArrayLit{Elems: []ir.Expr{&ir.ConstInt{Ty: ir.TyI64, Val: 10}, &ir.ConstInt{Ty: ir.TyI64, Val: 20}}, Ty: arr2},
						&ir.ArrayLit{Elems: []ir.Expr{&ir.ConstInt{Ty: ir.TyI64, Val: 30}, &ir.ConstInt{Ty: ir.TyI64, Val: 40}}, Ty: arr2},
					},
					Ty: arr2x2,
				},
			},
			&ir.LocalSet{LocalID: 3, Val: &ir.Binary{
				Op: "+",
				Left: &ir.Binary{
					Op:    "+",
					Left:  &ir.FieldGet{Base: &ir.LocalGet{LocalID: 2, Ty: wrapTy}, Field: "tag", Ty: ir.TyI64},
					Right: &ir.IndexGet{Base: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 2, Ty: wrapTy}, Field: "small", Ty: arr4}, Index: &ir.ConstInt{Ty: ir.TyUsize, Val: 3}, Ty: ir.TyI64},
					Ty:    ir.TyI64,
				},
				Right: &ir.IndexGet{
					Base: &ir.IndexGet{
						Base:  &ir.FieldGet{Base: &ir.LocalGet{LocalID: 2, Ty: wrapTy}, Field: "mat", Ty: arr2x2},
						Index: &ir.ConstInt{Ty: ir.TyUsize, Val: 1},
						Ty:    arr2,
					},
					Index: &ir.ConstInt{Ty: ir.TyUsize, Val: 1},
					Ty:    ir.TyI64,
				},
				Ty: ir.TyI64,
			}},
			&ir.If{
				Cond: &ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 85}, Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}}},
			},
			&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 1}},
		},
	}
	mod.Funcs = []*ir.Func{fn}

	info := c23.DetectToolchains()
	tmpDir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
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
		outPath := filepath.Join(tmpDir, "nested_"+string(tc.kind))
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
			t.Fatalf("ftlc nested expected ZeroAlloc=true, facts=%s", string(res.FactsJSON))
		}
		if err := exec.CommandContext(ctx, outPath).Run(); err != nil {
			t.Fatalf("%s nested run failed: %v", tc.kind, err)
		}
		t.Logf("nested linux/amd64 %-5s: size=%d B zero_alloc=%v", tc.kind, res.SizeBytes, res.ZeroAlloc)
	}
}

func TestLocalFixedArrayNullZeroInitAllCompilers(t *testing.T) {
	const src = `
pkg array_null_zero_init

struct Pair {
    a: u32,
    b: u32,
}

struct Holder {
    buf: [8]u8,
}

pub fn main() -> i32 {
    let mut buf: [64]u8 = null;
    if buf[0] != 0u8 || buf[63] != 0u8 { return 1; }
    buf[0] = 42u8;
    buf[31] = 99u8;
    buf[63] = 7u8;
    if buf[0] != 42u8 || buf[31] != 99u8 || buf[63] != 7u8 { return 2; }
    buf = null;
    let mut i: usize = 0;
    while i < 64 {
        if buf[i] != 0u8 { return 3; }
        i = i + 1;
    }

    let mut pairs: [4]Pair = null;
    pairs[2] = Pair.{ a: 11u32, b: 22u32 };
    if pairs[2].a != 11u32 || pairs[2].b != 22u32 || pairs[0].a != 0u32 { return 4; }
    pairs = null;
    if pairs[2].a != 0u32 || pairs[2].b != 0u32 { return 5; }

    let mut mat: [2][3]u64 = null;
    mat[1][2] = 123u64;
    if mat[1][2] != 123u64 || mat[0][0] != 0u64 { return 6; }
    mat = null;
    if mat[1][2] != 0u64 { return 7; }

    let mut h: Holder = Holder.{ buf: null };
    h.buf[3] = 55u8;
    if h.buf[3] != 55u8 || h.buf[0] != 0u8 { return 8; }
    h.buf = null;
    if h.buf[3] != 0u8 { return 9; }

    println("ARR_NULL_OK");
    return 0;
}
`
	mod, diags, err := frontend.Compile("array_null_zero_init.kd", []byte(src))
	if err != nil {
		t.Fatalf("frontend.Compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}
	emitted, err := c23.Emit(mod, c23.DefaultOptions())
	if err != nil {
		t.Fatalf("c23.Emit failed: %v", err)
	}
	if strings.Contains(emitted.Source, "NULL, sizeof(") {
		t.Fatalf("unexpected memcpy with NULL in emitted C:\n%s", emitted.Source)
	}
	if !strings.Contains(emitted.Source, "memset(kd_v0_buf_0, 0, sizeof(kd_v0_buf_0));") {
		t.Fatalf("expected memset zero-init for [64]u8 = null in emitted C:\n%s", emitted.Source)
	}
	if !strings.Contains(emitted.Source, ".buf = {0}") {
		t.Fatalf("expected .buf = {0} for StructLit array = null in emitted C:\n%s", emitted.Source)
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
		outPath := filepath.Join(tmpDir, "arr_null_"+string(tc.kind))
		res, err := c23.BuildNative(ctx, mod, c23.NativeBuildOptions{
			Platform:   c23.Platform{OS: "linux", Arch: "amd64"},
			Compiler:   tc.kind,
			OutputPath: outPath,
			EmitFacts:  tc.kind == c23.CompilerFTLC,
			Static:     tc.kind == c23.CompilerFTLC || tc.kind == c23.CompilerZig,
		})
		if err != nil {
			t.Fatalf("BuildNative(%s) failed: %v\nemitted C:\n%s", tc.kind, err, emitted.Source)
		}
		if tc.kind == c23.CompilerFTLC && !res.ZeroAlloc {
			t.Fatalf("ftlc expected ZeroAlloc=true, facts=%s", string(res.FactsJSON))
		}
		cmd := exec.CommandContext(ctx, outPath)
		var outBuf, errBuf bytes.Buffer
		cmd.Stdout = &outBuf
		cmd.Stderr = &errBuf
		if err := cmd.Run(); err != nil {
			t.Fatalf("%s arr_null run failed: %v stdout=%q stderr=%q", tc.kind, err, outBuf.String(), errBuf.String())
		}
		if outBuf.String() != "ARR_NULL_OK\n" {
			t.Fatalf("%s stdout=%q, want %q", tc.kind, outBuf.String(), "ARR_NULL_OK\n")
		}
		t.Logf("arr_null linux/amd64 %-5s: size=%d B zero_alloc=%v sha=%s",
			tc.kind, res.SizeBytes, res.ZeroAlloc, res.SHA256[:12])
	}
}
