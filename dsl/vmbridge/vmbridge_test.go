package vmbridge_test

import (
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/odvcencio/kuda/dsl/vmbridge"
)

// sampleScoringVM builds a multi-function register VM workload representative of
// rule-engine / scripting hot loops:
//   - mix_step(h, x): pure straight-line SplitMix/XOR/shift/mul leaf helper (Plan 9 .s kernel!)
//   - score_buf(seed, rounds, buf): multi-block CFG loop reading/updating buf[i],
//     calling mix_step, branching on threshold, exercising safe div/mod + bitwise + cmp.
func sampleScoringVM(gasBudget int) *vmbridge.Program {
	return &vmbridge.Program{
		Name:      "arbiter_vm",
		GasBudget: gasBudget,
		Funcs: []*vmbridge.Func{
			{
				Name:    "mix_step",
				Params:  2,
				NumRegs: 6,
				Entry:   0,
				Blocks: []*vmbridge.Block{
					{
						ID: 0,
						Ops: []vmbridge.Instr{
							{Op: vmbridge.OpXor, Dst: 2, A: 0, B: 1},
							{Op: vmbridge.OpConst, Dst: 3, Imm: 0x9e3779b1},
							{Op: vmbridge.OpMul, Dst: 2, A: 2, B: 3},
							{Op: vmbridge.OpConst, Dst: 4, Imm: 13},
							{Op: vmbridge.OpShr, Dst: 5, A: 2, B: 4},
							{Op: vmbridge.OpXor, Dst: 2, A: 2, B: 5},
							{Op: vmbridge.OpConst, Dst: 4, Imm: 7},
							{Op: vmbridge.OpShl, Dst: 5, A: 2, B: 4},
							{Op: vmbridge.OpAdd, Dst: 2, A: 2, B: 5},
							{Op: vmbridge.OpRet, A: 2},
						},
					},
				},
			},
			{
				Name:    "safe_ratio",
				Params:  2,
				NumRegs: 4,
				Entry:   0,
				Blocks: []*vmbridge.Block{
					{
						ID: 0,
						Ops: []vmbridge.Instr{
							{Op: vmbridge.OpDiv, Dst: 2, A: 0, B: 1},
							{Op: vmbridge.OpMod, Dst: 3, A: 0, B: 1},
							{Op: vmbridge.OpAdd, Dst: 2, A: 2, B: 3},
							{Op: vmbridge.OpRet, A: 2},
						},
					},
				},
			},
			{
				Name:    "score_buf",
				Params:  2,
				NumRegs: 12,
				UsesBuf: true,
				Entry:   0,
				Blocks: []*vmbridge.Block{
					{
						ID: 0, // init: r2=acc=p0, r3=i=0, r4=1, r5=mask=7, r6=zero=0
						Ops: []vmbridge.Instr{
							{Op: vmbridge.OpLoad, Dst: 2, A: 0},
							{Op: vmbridge.OpConst, Dst: 3, Imm: 0},
							{Op: vmbridge.OpConst, Dst: 4, Imm: 1},
							{Op: vmbridge.OpConst, Dst: 5, Imm: 7},
							{Op: vmbridge.OpConst, Dst: 6, Imm: 0},
							{Op: vmbridge.OpJmp, Target: 1},
						},
					},
					{
						ID: 1, // loop header: if i < rounds goto 2 else goto 4
						Ops: []vmbridge.Instr{
							{Op: vmbridge.OpCmpLt, Dst: 7, A: 3, B: 1},
							{Op: vmbridge.OpBrIf, A: 7, Target: 2, Else: 4},
						},
					},
					{
						ID: 2, // body: slot = i & 7; cur = buf[slot]; acc = mix_step(acc, cur + i); buf[slot] = acc
						Ops: []vmbridge.Instr{
							{Op: vmbridge.OpAnd, Dst: 8, A: 3, B: 5},
							{Op: vmbridge.OpBufGet, Dst: 9, A: 8},
							{Op: vmbridge.OpAdd, Dst: 10, A: 9, B: 3},
							{Op: vmbridge.OpCall, Dst: 2, Callee: "mix_step", Args: []int{2, 10}},
							{Op: vmbridge.OpBufSet, A: 8, B: 2},
							{Op: vmbridge.OpAdd, Dst: 3, A: 3, B: 4},
							{Op: vmbridge.OpAnd, Dst: 11, A: 2, B: 4},
							{Op: vmbridge.OpBrIf, A: 11, Target: 3, Else: 1},
						},
					},
					{
						ID: 3, // extra mixing branch when low bit set
						Ops: []vmbridge.Instr{
							{Op: vmbridge.OpOr, Dst: 2, A: 2, B: 5},
							{Op: vmbridge.OpSub, Dst: 2, A: 2, B: 4},
							{Op: vmbridge.OpJmp, Target: 1},
						},
					},
					{
						ID: 4, // exit
						Ops: []vmbridge.Instr{
							{Op: vmbridge.OpRet, A: 2},
						},
					},
				},
			},
		},
	}
}

func TestVMBridgeFourWayParityAndLint(t *testing.T) {
	prog := sampleScoringVM(4096)
	vectors := []vmbridge.TestVector{
		{Func: "mix_step", Args: []int64{42, 7}},
		{Func: "mix_step", Args: []int64{0, -12345}},
		{Func: "safe_ratio", Args: []int64{97, 5}},
		{Func: "safe_ratio", Args: []int64{97, 0}}, // zero-divisor safe parity
		{Func: "score_buf", Args: []int64{1337, 1}, Buf: []int64{1, 2, 3, 4, 5, 6, 7, 8}},
		{Func: "score_buf", Args: []int64{1337, 64}, Buf: []int64{10, 20, 30, 40, 50, 60, 70, 80}},
		{Func: "score_buf", Args: []int64{0, 256}, Buf: []int64{3, 1, 4, 1, 5, 9, 2, 6}},
		{Func: "score_buf", Args: []int64{77, 8}, Buf: []int64{}}, // empty slice / OOB safety
	}

	rep, err := vmbridge.VerifyParity(prog, vectors)
	if err != nil {
		t.Fatalf("VerifyParity failed: %v", err)
	}
	if !rep.MatchedAll || !rep.C23ZeroAlloc || rep.GoPkgAsmKernels != 2 {
		t.Fatalf("unexpected parity report (expected 2 sibling Plan 9 .s kernels): %+v", rep)
	}
	t.Logf("4-WAY PARITY OK (full CFG VM): vectors=%d gopkg_asm_kernels=%d gopkg_text=%d B fallback=%q c23_bin=%d B c23_zero_alloc=%v wasm=%d B wasm_exec=%v",
		rep.Vectors, rep.GoPkgAsmKernels, rep.GoPkgTextBytes, rep.GoPkgFallback, rep.C23BinaryBytes, rep.C23ZeroAlloc, rep.WASMBytes, rep.WASMExecuted)

	// Also prove pure leaf VM functions emit verified Plan 9 .s native kernels directly!
	leafProg := &vmbridge.Program{
		Name:      "arbiter_leaf_vm",
		GasBudget: 256,
		Funcs:     prog.Funcs[:2], // mix_step + safe_ratio
	}
	leafRep, err := vmbridge.VerifyParity(leafProg, vectors[:4])
	if err != nil {
		t.Fatalf("VerifyParity leaf failed: %v", err)
	}
	if !leafRep.MatchedAll || !leafRep.C23ZeroAlloc || leafRep.GoPkgAsmKernels != 2 {
		t.Fatalf("expected 2 Plan 9 .s asm kernels on leaf VM, got %+v", leafRep)
	}
	t.Logf("4-WAY PARITY OK (leaf Plan 9 .s): asm_kernels=%d text=%d B c23_bin=%d B zero_alloc=%v wasm=%d B wasm_exec=%v",
		leafRep.GoPkgAsmKernels, leafRep.GoPkgTextBytes, leafRep.C23BinaryBytes, leafRep.C23ZeroAlloc, leafRep.WASMBytes, leafRep.WASMExecuted)

	// Verify GasBudget exhaustion fails cleanly.
	tiny := sampleScoringVM(10)
	if _, _, err := vmbridge.Eval(tiny, "score_buf", []int64{1, 100}, make([]int64, 8)); !errors.Is(err, vmbridge.ErrGasExhausted) {
		t.Fatalf("expected ErrGasExhausted on tiny budget, got %v", err)
	}
}

func TestVMBridgeRegressionGuards(t *testing.T) {
	// 1. Retroactive OpConst + dead OpConst after terminator must NOT fold.
	foldProg := &vmbridge.Program{
		Name:      "fold_guard",
		GasBudget: 128,
		Funcs: []*vmbridge.Func{
			{
				Name:    "use_before_const",
				Params:  1,
				NumRegs: 4,
				Entry:   0,
				Blocks: []*vmbridge.Block{{
					ID: 0,
					Ops: []vmbridge.Instr{
						{Op: vmbridge.OpAdd, Dst: 3, A: 0, B: 2},
						{Op: vmbridge.OpConst, Dst: 2, Imm: 99},
						{Op: vmbridge.OpRet, A: 3},
					},
				}},
			},
			{
				Name:    "dead_const_after_jmp",
				Params:  0,
				NumRegs: 2,
				Entry:   0,
				Blocks: []*vmbridge.Block{
					{ID: 0, Ops: []vmbridge.Instr{
						{Op: vmbridge.OpConst, Dst: 0, Imm: 10},
						{Op: vmbridge.OpJmp, Target: 1},
						{Op: vmbridge.OpConst, Dst: 1, Imm: 99},
					}},
					{ID: 1, Ops: []vmbridge.Instr{
						{Op: vmbridge.OpAdd, Dst: 0, A: 0, B: 1},
						{Op: vmbridge.OpRet, A: 0},
					}},
				},
			},
		},
	}
	if rep, err := vmbridge.VerifyParity(foldProg, []vmbridge.TestVector{
		{Func: "use_before_const", Args: []int64{42}},
		{Func: "dead_const_after_jmp"},
	}); err != nil || !rep.MatchedAll {
		t.Fatalf("fold_guard parity failed: rep=%+v err=%v", rep, err)
	}

	// 2. Self-loop register read-before-write must persist across iterations.
	selfLoopProg := &vmbridge.Program{
		Name:      "self_loop_guard",
		GasBudget: 256,
		Funcs: []*vmbridge.Func{{
			Name:    "acc_self_loop",
			Params:  1, // p0 = loop count
			NumRegs: 5, // r0=count, r1=acc (self-loop persistent), r2=1, r3=7, r4=cond
			Entry:   0,
			Blocks: []*vmbridge.Block{
				{ID: 0, Ops: []vmbridge.Instr{
					{Op: vmbridge.OpConst, Dst: 2, Imm: 1},
					{Op: vmbridge.OpConst, Dst: 3, Imm: 7},
					{Op: vmbridge.OpJmp, Target: 1},
				}},
				{ID: 1, Ops: []vmbridge.Instr{
					{Op: vmbridge.OpAdd, Dst: 1, A: 1, B: 3},
					{Op: vmbridge.OpSub, Dst: 0, A: 0, B: 2},
					{Op: vmbridge.OpCmpGt, Dst: 4, A: 0, B: 2},
					{Op: vmbridge.OpBrIf, A: 4, Target: 1, Else: 2},
				}},
				{ID: 2, Ops: []vmbridge.Instr{
					{Op: vmbridge.OpRet, A: 1},
				}},
			},
		}},
	}
	if rep, err := vmbridge.VerifyParity(selfLoopProg, []vmbridge.TestVector{
		{Func: "acc_self_loop", Args: []int64{1}},
		{Func: "acc_self_loop", Args: []int64{11}},
	}); err != nil || !rep.MatchedAll {
		t.Fatalf("self_loop_guard parity failed: rep=%+v err=%v", rep, err)
	}

	// 3. Wrapping i64 arithmetic (add/sub/mul overflow + shl/shr edge shifts) across all 4 targets.
	wrapProg := &vmbridge.Program{
		Name:      "wrap_guard",
		GasBudget: 128,
		Funcs: []*vmbridge.Func{{
			Name:    "wrap_arith",
			Params:  2,
			NumRegs: 6,
			Entry:   0,
			Blocks: []*vmbridge.Block{{
				ID: 0,
				Ops: []vmbridge.Instr{
					{Op: vmbridge.OpAdd, Dst: 2, A: 0, B: 1},
					{Op: vmbridge.OpSub, Dst: 3, A: 0, B: 1},
					{Op: vmbridge.OpMul, Dst: 4, A: 0, B: 1},
					{Op: vmbridge.OpShl, Dst: 5, A: 2, B: 1},
					{Op: vmbridge.OpXor, Dst: 2, A: 3, B: 4},
					{Op: vmbridge.OpXor, Dst: 2, A: 2, B: 5},
					{Op: vmbridge.OpShr, Dst: 3, A: 0, B: 1},
					{Op: vmbridge.OpXor, Dst: 2, A: 2, B: 3},
					{Op: vmbridge.OpRet, A: 2},
				},
			}},
		}},
	}
	if rep, err := vmbridge.VerifyParity(wrapProg, []vmbridge.TestVector{
		{Func: "wrap_arith", Args: []int64{math.MaxInt64, 1}},
		{Func: "wrap_arith", Args: []int64{math.MinInt64, -1}},
		{Func: "wrap_arith", Args: []int64{math.MinInt64, 65}},
		{Func: "wrap_arith", Args: []int64{-7, -1}},
	}); err != nil || !rep.MatchedAll {
		t.Fatalf("wrap_guard parity failed: rep=%+v err=%v", rep, err)
	}

	// 4. Negative Block.ID rejected.
	negBlk := &vmbridge.Program{
		Name: "neg_blk",
		Funcs: []*vmbridge.Func{{
			Name:    "f",
			NumRegs: 1,
			Entry:   -1,
			Blocks:  []*vmbridge.Block{{ID: -1, Ops: []vmbridge.Instr{{Op: vmbridge.OpRet, A: 0}}}},
		}},
	}
	if err := negBlk.Validate(); err == nil {
		t.Fatalf("expected error on negative Block.ID")
	}

	// 5. Direct and mutual recursion rejected.
	selfRec := &vmbridge.Program{
		Name: "self_rec",
		Funcs: []*vmbridge.Func{{
			Name:    "loop_fn",
			NumRegs: 1,
			Entry:   0,
			Blocks:  []*vmbridge.Block{{ID: 0, Ops: []vmbridge.Instr{{Op: vmbridge.OpCall, Dst: 0, Callee: "loop_fn"}, {Op: vmbridge.OpRet, A: 0}}}},
		}},
	}
	if err := selfRec.Validate(); err == nil {
		t.Fatalf("expected error on direct recursion")
	}
	mutRec := &vmbridge.Program{
		Name: "mut_rec",
		Funcs: []*vmbridge.Func{
			{Name: "alpha", NumRegs: 1, Entry: 0, Blocks: []*vmbridge.Block{{ID: 0, Ops: []vmbridge.Instr{{Op: vmbridge.OpCall, Dst: 0, Callee: "beta"}, {Op: vmbridge.OpRet, A: 0}}}}},
			{Name: "beta", NumRegs: 1, Entry: 0, Blocks: []*vmbridge.Block{{ID: 0, Ops: []vmbridge.Instr{{Op: vmbridge.OpCall, Dst: 0, Callee: "alpha"}, {Op: vmbridge.OpRet, A: 0}}}}},
		},
	}
	if err := mutRec.Validate(); err == nil {
		t.Fatalf("expected error on mutual recursion")
	}

	// 6. Identifier collisions, reserved names, and prog.Uses validation.
	mkSimple := func(name string, uses []string, fns ...string) *vmbridge.Program {
		p := &vmbridge.Program{Name: name, Uses: uses}
		for _, fn := range fns {
			p.Funcs = append(p.Funcs, &vmbridge.Func{
				Name:    fn,
				NumRegs: 1,
				Entry:   0,
				Blocks:  []*vmbridge.Block{{ID: 0, Ops: []vmbridge.Instr{{Op: vmbridge.OpRet, A: 0}}}},
			})
		}
		return p
	}
	for _, tc := range []struct {
		label string
		prog  *vmbridge.Program
		ok    bool
	}{
		{"dash_underscore_collision", mkSimple("ok", nil, "foo-bar", "foo_bar"), false},
		{"case_collision", mkSimple("ok", nil, "Mix", "mix"), false},
		{"reserved_func", mkSimple("ok", nil, "func"), false},
		{"reserved_r0", mkSimple("ok", nil, "r0"), false},
		{"reserved_p0", mkSimple("ok", nil, "p0"), false},
		{"reserved_buf", mkSimple("ok", nil, "buf"), false},
		{"reserved_main", mkSimple("ok", nil, "main"), false},
		{"reserved_helper", mkSimple("ok", nil, "vm_safe_div"), false},
		{"reserved_pkg", mkSimple("return", nil, "ok_fn"), false},
		{"bad_uses_inject", mkSimple("ok", []string{"/fs:ro { func evil() }"}, "ok_fn"), false},
		{"bad_uses_rel", mkSimple("ok", []string{"fs"}, "ok_fn"), false},
		{"bad_uses_dotdot", mkSimple("ok", []string{"/a/../b:ro"}, "ok_fn"), false},
		{"bad_uses_mode", mkSimple("ok", []string{"/fs:exec"}, "ok_fn"), false},
		{"dup_uses", mkSimple("ok", []string{"/fs:ro", "/fs:ro"}, "ok_fn"), false},
		{"valid_uses", mkSimple("ok", []string{"/fs/rules:ro"}, "ok_fn"), true},
	} {
		err := tc.prog.Validate()
		if tc.ok && err != nil {
			t.Fatalf("%s: unexpected Validate error: %v", tc.label, err)
		}
		if !tc.ok && err == nil {
			t.Fatalf("%s: expected Validate error, got nil", tc.label)
		}
	}
}

func BenchmarkVMInterpreterVsKudaGoPkg(b *testing.B) {
	prog := sampleScoringVM(10000)
	baseBuf := []int64{10, 20, 30, 40, 50, 60, 70, 80}
	workBuf := make([]int64, len(baseBuf))

	b.Run("GoVMInterpreter_ScoreBuf64", func(b *testing.B) {
		var sink int64
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			copy(workBuf, baseBuf)
			v, _, err := vmbridge.Eval(prog, "score_buf", []int64{1337 + int64(i), 64}, workBuf)
			if err != nil {
				b.Fatal(err)
			}
			sink ^= v
		}
		_ = sink
	})

	b.Run("GoVMInterpreter_MixStep", func(b *testing.B) {
		var sink int64
		args := [2]int64{1337, 0}
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			args[0] = 1337 + int64(i)
			args[1] = int64(i)
			v, _, err := vmbridge.Eval(prog, "mix_step", args[:], nil)
			if err != nil {
				b.Fatal(err)
			}
			sink ^= v
		}
		_ = sink
	})

	// Measure the compiled CGO_ENABLED=0 Kuda GoPkg (full CFG + leaf Plan 9 .s!).
	pkgDir := b.TempDir()
	if _, _, err := vmbridge.CompileGoPkg(prog, pkgDir, "arbitervm", "example.com/arbitervm"); err != nil {
		b.Fatal(err)
	}
	benchSrc := `package arbitervm

import "testing"

func BenchmarkKudaGoPkg_ScoreBuf64(b *testing.B) {
	base := []int64{10, 20, 30, 40, 50, 60, 70, 80}
	buf := make([]int64, len(base))
	var sink int64
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		copy(buf, base)
		sink ^= ScoreBuf(1337+int64(i), 64, buf)
	}
	_ = sink
}
`
	if err := os.WriteFile(filepath.Join(pkgDir, "vm_bench_test.go"), []byte(benchSrc), 0o600); err != nil {
		b.Fatal(err)
	}
	leafDir := b.TempDir()
	leafProg := &vmbridge.Program{Name: "arbiterleaf", GasBudget: 256, Funcs: prog.Funcs[:2]}
	if _, _, err := vmbridge.CompileGoPkg(leafProg, leafDir, "arbiterleaf", "example.com/arbiterleaf"); err != nil {
		b.Fatal(err)
	}
	leafBenchSrc := `package arbiterleaf

import "testing"

func BenchmarkKudaGoPkg_MixStep_Plan9Asm(b *testing.B) {
	var sink int64
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		sink ^= MixStep(1337+int64(i), int64(i))
	}
	_ = sink
}
`
	if err := os.WriteFile(filepath.Join(leafDir, "leaf_bench_test.go"), []byte(leafBenchSrc), 0o600); err != nil {
		b.Fatal(err)
	}
	var once sync.Once
	b.Run("KudaGoPkg_Compiled", func(b *testing.B) {
		once.Do(func() {
			for _, tc := range []struct {
				dir   string
				bench string
			}{
				{pkgDir, "BenchmarkKudaGoPkg_ScoreBuf64"},
				{leafDir, "BenchmarkKudaGoPkg_MixStep_Plan9Asm"},
			} {
				cmd := exec.Command("go", "test", "-run=^$", "-bench="+tc.bench, "-benchmem", "-benchtime=250ms", ".")
				cmd.Dir = tc.dir
				cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
				out, err := cmd.CombinedOutput()
				if err != nil {
					b.Fatalf("%s failed: %v\n%s", tc.bench, err, string(out))
				}
				b.Log("\n" + string(out))
			}
		})
	})
}
