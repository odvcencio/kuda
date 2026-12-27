package abi_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter"
	lean "github.com/odvcencio/gotreesitter/grammars/lean"
	"github.com/odvcencio/kuda/emit/abi"
	"github.com/odvcencio/kuda/ir"
)

func buildSampleModule() *ir.Module {
	mod := ir.NewModule("order_wire")
	mod.Enums = append(mod.Enums, &ir.EnumDef{
		Name: "Side",
		Pub:  true,
		Repr: ir.TypeU8,
		Variants: []ir.EnumVariant{
			{Name: "Buy", Discriminant: 0},
			{Name: "Sell", Discriminant: 1},
		},
	})
	// @wire packed header (exact 16 bytes, zero implicit padding, unaligned offset check!)
	mod.Structs = append(mod.Structs, &ir.StructDef{
		Name:     "PacketHdr",
		Pub:      true,
		Repr:     ir.ReprWire,
		WireSize: 16,
		Fields: []ir.FieldLayout{
			{Name: "version", Type: ir.TyU8},
			{Name: "kind", Type: ir.TyU8},
			{Name: "seq", Type: ir.TyU16BE},
			{Name: "ts_ms", Type: ir.TyU32LE},
			{Name: "order_id", Type: ir.TyU64LE},
		},
	})
	// @repr(c) aligned tick struct
	mod.Structs = append(mod.Structs, &ir.StructDef{
		Name: "TradeTick",
		Pub:  true,
		Repr: ir.ReprC,
		Fields: []ir.FieldLayout{
			{Name: "price", Type: ir.TyMoney},
			{Name: "qty", Type: ir.TyI32},
			{Name: "side", Type: ir.Type{Kind: ir.TypeEnum, Name: "Side", Repr: ir.TypeU8}},
			{Name: "px_f64", Type: ir.TyF64},
		},
	})

	// Pure exported scalar function eligible for OptEquivCertificate AND foldable by OptimizeModule.
	mod.Funcs = append(mod.Funcs, &ir.Func{
		Name:       "compute_fee",
		ExportName: "compute_fee",
		Pub:        true,
		Params: []ir.Local{
			{ID: 0, Name: "amount", Type: ir.TyI64, IsParam: true},
			{ID: 1, Name: "rate", Type: ir.TyI64, IsParam: true},
		},
		Ret: ir.TyI64,
		Body: []ir.Stmt{
			&ir.If{
				Cond: &ir.Binary{Op: "<=", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 0}, Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI64, Val: 0}}},
			},
			// Includes constant-foldable (10 * 100) == 1000 so ir.OptimizeModule records real folds!
			&ir.Return{Val: &ir.Binary{
				Op: "/", Ty: ir.TyI64,
				Left:  &ir.Binary{Op: "*", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyI64}, Right: &ir.LocalGet{LocalID: 1, Ty: ir.TyI64}, Ty: ir.TyI64},
				Right: &ir.Binary{Op: "*", Left: &ir.ConstInt{Ty: ir.TyI64, Val: 10}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 100}, Ty: ir.TyI64},
			}},
		},
	})
	mod.Funcs = append(mod.Funcs, &ir.Func{
		Name:       "clamp_qty",
		ExportName: "clamp_qty",
		Pub:        true,
		Params: []ir.Local{
			{ID: 0, Name: "q", Type: ir.TyI32, IsParam: true},
			{ID: 1, Name: "hi", Type: ir.TyI32, IsParam: true},
		},
		Ret: ir.TyI32,
		Body: []ir.Stmt{
			&ir.If{
				Cond: &ir.Binary{Op: "<", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 0}, Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}}},
			},
			&ir.If{
				Cond: &ir.Binary{Op: ">", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyI32}, Right: &ir.LocalGet{LocalID: 1, Ty: ir.TyI32}, Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.Return{Val: &ir.LocalGet{LocalID: 1, Ty: ir.TyI32}}},
			},
			&ir.Return{Val: &ir.LocalGet{LocalID: 0, Ty: ir.TyI32}},
		},
	})
	return mod
}

func findCCompiler() (bin string, args []string) {
	if home, err := os.UserHomeDir(); err == nil {
		p := filepath.Join(home, ".local", "bin", "ftlc")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, []string{"-std=gnu23", "-fsyntax-only"}
		}
	}
	if p, err := exec.LookPath("clang"); err == nil {
		return p, []string{"-std=c23", "-fsyntax-only"}
	}
	if p, err := exec.LookPath("gcc"); err == nil {
		return p, []string{"-std=c2x", "-fsyntax-only"}
	}
	return "", nil
}

func TestEmitABIPolyglotAllTargetsAndDeterminism(t *testing.T) {
	mod := buildSampleModule()
	b1, err := abi.Emit(mod, abi.AllTargets())
	if err != nil {
		t.Fatalf("Emit #1: %v", err)
	}
	b2, err := abi.Emit(mod, abi.AllTargets())
	if err != nil {
		t.Fatalf("Emit #2: %v", err)
	}
	if b1.WireLayouts != 2 || b1.ExportedFuncs != 2 {
		t.Fatalf("unexpected counts: wire=%d funcs=%d", b1.WireLayouts, b1.ExportedFuncs)
	}
	for name, d1 := range b1.Files {
		if !bytes.Equal(d1, b2.Files[name]) || b1.SHA256[name] != b2.SHA256[name] {
			t.Fatalf("non-deterministic output for %s", name)
		}
	}

	tmp := t.TempDir()

	// 1. Verify C23 .h compiles cleanly and ALL _Static_asserts pass!
	hPath := filepath.Join(tmp, "order_wire.h")
	hSrc := string(b1.Files["order_wire.h"])
	if err := os.WriteFile(hPath, []byte(hSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"_Static_assert(sizeof(PacketHdr) == 16", "_Static_assert(offsetof(PacketHdr, order_id) == 8", "_Static_assert(sizeof(TradeTick) == 24", "extern int64_t compute_fee("} {
		if !strings.Contains(hSrc, want) {
			t.Fatalf("C header missing %q:\n%s", want, hSrc)
		}
	}
	if cc, ccArgs := findCCompiler(); cc != "" {
		cDriver := filepath.Join(tmp, "check.c")
		_ = os.WriteFile(cDriver, []byte("#include \"order_wire.h\"\nint main(void) { return 0; }\n"), 0o600)
		args := append(append([]string(nil), ccArgs...), cDriver)
		if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s failed on order_wire.h: %v\n%s\nHDR:\n%s", cc, err, string(out), hSrc)
		}
		// Also double-check with gcc/clang if ftlc was primary.
		if gcc, err := exec.LookPath("gcc"); err == nil && gcc != cc {
			if out, err := exec.Command(gcc, "-std=c2x", "-Wall", "-Wextra", "-Werror", "-fsyntax-only", cDriver).CombinedOutput(); err != nil {
				t.Fatalf("gcc rejected order_wire.h: %v\n%s\nHDR:\n%s", err, string(out), hSrc)
			}
		}
	}

	// 2. Verify TypeScript .d.ts exact offsets & bigint/number signatures.
	dts := string(b1.Files["order_wire.d.ts"])
	for _, want := range []string{
		"export declare const PacketHdr_SIZE: 16;",
		"readonly order_id: 8;",
		"compute_fee(amount: bigint, rate: bigint): bigint;",
		"clamp_qty(q: number, hi: number): number;",
		"export declare function instantiateorder_wire(",
	} {
		if !strings.Contains(dts, want) {
			t.Fatalf(".d.ts missing %q:\n%s", want, dts)
		}
	}

	// 3. Verify Python .pyi parses cleanly via python3 ast.parse + exact offsets.
	pyi := string(b1.Files["order_wire.pyi"])
	for _, want := range []string{
		"PacketHdr_SIZE: Final[int] = 16",
		"PacketHdr_OFFSET_ORDER_ID: Final[int] = 8",
		"_pack_: int = 1",
		"def compute_fee(amount: int, rate: int) -> int: ...",
	} {
		if !strings.Contains(pyi, want) {
			t.Fatalf(".pyi missing %q:\n%s", want, pyi)
		}
	}
	if py, err := exec.LookPath("python3"); err == nil {
		pyPath := filepath.Join(tmp, "order_wire.pyi")
		_ = os.WriteFile(pyPath, []byte(pyi), 0o600)
		if out, err := exec.Command(py, "-c", "import ast, sys; ast.parse(open(sys.argv[1]).read())", pyPath).CombinedOutput(); err != nil {
			t.Fatalf("python3 ast.parse failed on .pyi: %v\n%s\nPYI:\n%s", err, string(out), pyi)
		}
	}

	// 4. Verify Lean 4 .lean parses with 0 CST errors / 0 MISSING / 0 unknown_token.
	leanSrc := string(b1.Files["order_wire.lean"])
	lang := lean.Language()
	parser := gotreesitter.NewParser(lang)
	tree, err := parser.Parse([]byte(leanSrc))
	if err != nil {
		t.Fatalf("Lean 4 parse error: %v", err)
	}
	defer tree.Release()
	root := tree.RootNode()
	sexpr := root.SExpr(lang)
	if root.HasError() || strings.Contains(sexpr, "MISSING") || strings.Contains(sexpr, "(unknown_token") {
		t.Fatalf("Lean 4 CST error:\nSRC:\n%s\nCST:\n%s", leanSrc, sexpr)
	}
}

func TestBuildOptEquivCertAndTamperDetection(t *testing.T) {
	unopt := buildSampleModule()
	opt := buildSampleModule()
	stats := ir.OptimizeModule(opt)
	if stats.FoldedExprs == 0 {
		t.Fatalf("expected OptimizeModule to fold (10 * 100), got %+v", stats)
	}

	cert, err := abi.BuildOptEquivCert(unopt, opt, stats, 0xC0FFEE)
	if err != nil {
		t.Fatalf("BuildOptEquivCert: %v", err)
	}
	if !cert.Equivalent || cert.VectorsTested != 32 || cert.UnoptDigest != cert.OptDigest || cert.FirstMismatch != "" {
		t.Fatalf("expected equivalent opt cert, got %+v", cert)
	}
	t.Logf("OPT_EQUIV_CERT equivalent=%v vectors=%d folded=%d digest=%s",
		cert.Equivalent, cert.VectorsTested, stats.FoldedExprs, cert.OptDigest[:16])

	// Deliberately mutate a constant inside opt and assert mismatch detection.
	bad := buildSampleModule()
	bad.Funcs[0].Body[1].(*ir.Return).Val.(*ir.Binary).Right = &ir.ConstInt{Ty: ir.TyI64, Val: 999}
	badCert, err := abi.BuildOptEquivCert(unopt, bad, stats, 0xC0FFEE)
	if err != nil {
		t.Fatalf("BuildOptEquivCert (tampered): %v", err)
	}
	if badCert.Equivalent || badCert.UnoptDigest == badCert.OptDigest || badCert.FirstMismatch == "" {
		t.Fatalf("expected tampered cert to fail equivalence, got %+v", badCert)
	}

	// Empty module (0 eligible functions) must NEVER return vacuous Equivalent=true!
	emptyMod := ir.NewModule("empty")
	emptyCert, err := abi.BuildOptEquivCert(emptyMod, emptyMod, ir.OptStats{}, 0xC0FFEE)
	if err != nil {
		t.Fatalf("BuildOptEquivCert (empty): %v", err)
	}
	if emptyCert.Equivalent || emptyCert.VectorsTested != 0 || emptyCert.FirstMismatch == "" {
		t.Fatalf("expected empty cert to reject vacuous equivalence, got %+v", emptyCert)
	}

	// Dropping an eligible export from opt must fail equivalence!
	dropped := buildSampleModule()
	dropped.Funcs = dropped.Funcs[:1]
	droppedCert, err := abi.BuildOptEquivCert(unopt, dropped, ir.OptStats{}, 0xC0FFEE)
	if err != nil {
		t.Fatalf("BuildOptEquivCert (dropped): %v", err)
	}
	if droppedCert.Equivalent || !strings.Contains(droppedCert.FirstMismatch, "clamp_qty") {
		t.Fatalf("expected dropped export to fail equivalence, got %+v", droppedCert)
	}

	// Division/modulo by zero must be modeled as a trap, not silently returning 0!
	divMod := func(replaceWithZero bool) *ir.Module {
		m := ir.NewModule("div_trap")
		var body []ir.Stmt
		if replaceWithZero {
			body = []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI64, Val: 0}}}
		} else {
			body = []ir.Stmt{&ir.Return{Val: &ir.Binary{
				Op:    "/",
				Left:  &ir.LocalGet{LocalID: 0, Ty: ir.TyI64},
				Right: &ir.ConstInt{Ty: ir.TyI64, Val: 0},
				Ty:    ir.TyI64,
			}}}
		}
		m.Funcs = append(m.Funcs, &ir.Func{
			Name:       "div_by_zero",
			ExportName: "div_by_zero",
			Pub:        true,
			Params:     []ir.Local{{ID: 0, Name: "x", Type: ir.TyI64, IsParam: true}},
			Ret:        ir.TyI64,
			Body:       body,
		})
		return m
	}
	trapEq, err := abi.BuildOptEquivCert(divMod(false), divMod(false), ir.OptStats{}, 1)
	if err != nil || !trapEq.Equivalent {
		t.Fatalf("expected matching div_zero traps to be equivalent, got cert=%+v err=%v", trapEq, err)
	}
	trapDiff, err := abi.BuildOptEquivCert(divMod(false), divMod(true), ir.OptStats{}, 1)
	if err != nil || trapDiff.Equivalent || !strings.Contains(trapDiff.FirstMismatch, "TRAP:div_zero") {
		t.Fatalf("expected div_zero trap vs 0 mismatch, got cert=%+v err=%v", trapDiff, err)
	}
}

func TestEmitABIDepIsolation(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps: %v\n%s", err, string(out))
	}
	for _, dep := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.Contains(dep, "memfs") || strings.Contains(dep, "gotreesitter") || strings.Contains(dep, "kuda/verify") {
			t.Fatalf("emit/abi prod package must stay pure (no memfs/gotreesitter/verify), found %q", dep)
		}
	}
}
