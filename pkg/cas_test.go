package pkg

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/odvcencio/kuda/ir"
)

func buildSynthetic20FuncModule() *ir.Module {
	mod := ir.NewModule("cas_bench")
	for i := 0; i < 19; i++ {
		name := fmt.Sprintf("helper_%02d", i)
		mod.Funcs = append(mod.Funcs, &ir.Func{
			Name: name,
			Pub:  false,
			Ret:  ir.TyI64,
			Params: []ir.Local{
				{ID: 0, Name: "x", RawName: "x", Type: ir.TyI64, IsParam: true},
			},
			Body: []ir.Stmt{
				&ir.Return{Val: &ir.Binary{
					Op:    "+",
					Left:  &ir.LocalGet{LocalID: 0, Ty: ir.TyI64},
					Right: &ir.ConstInt{Ty: ir.TyI64, Val: uint64(i + 1)},
					Ty:    ir.TyI64,
				}},
			},
		})
	}
	// Caller invoking helper_00 — editing helper_00's body (same sig) must NOT invalidate main!
	mod.Funcs = append(mod.Funcs, &ir.Func{
		Name: "main",
		Pub:  true,
		Ret:  ir.TyI64,
		Body: []ir.Stmt{
			&ir.Return{Val: &ir.Call{
				FuncName: "helper_00",
				Args:     []ir.Expr{&ir.ConstInt{Ty: ir.TyI64, Val: 41}},
				Ty:       ir.TyI64,
			}},
		},
	})
	return mod
}

func TestFuncCASHitsMissesIsolationAndPrune(t *testing.T) {
	storeDir := t.TempDir()
	store, err := NewFuncCASStore(storeDir)
	if err != nil {
		t.Fatalf("NewFuncCASStore: %v", err)
	}

	mod := buildSynthetic20FuncModule()
	called := make(map[string]int)
	compileFn := func(fn *ir.Func) ([]byte, error) {
		called[fn.Name]++
		return []byte(fmt.Sprintf("obj:%s:%s", fn.Name, FuncCASKey(fn, "c23", "-O3")[:16])), nil
	}

	// 1. Cold run: 20 misses, 0 hits.
	out1, st1, err := CompileModuleWithFuncCAS(mod, store, "c23", "-O3", compileFn)
	if err != nil {
		t.Fatalf("cold CompileModuleWithFuncCAS: %v", err)
	}
	if st1.TotalFuncs != 20 || st1.CacheHits != 0 || st1.CacheMisses != 20 {
		t.Fatalf("cold stats = %+v, want total=20 hits=0 misses=20", st1)
	}

	// 2. Warm no-edit run (fresh store handle proving disk persistence): 20 hits, 0 misses.
	store2, err := NewFuncCASStore(storeDir)
	if err != nil {
		t.Fatalf("reopen NewFuncCASStore: %v", err)
	}
	called = make(map[string]int)
	out2, st2, err := CompileModuleWithFuncCAS(mod, store2, "c23", "-O3", compileFn)
	if err != nil {
		t.Fatalf("warm CompileModuleWithFuncCAS: %v", err)
	}
	if st2.CacheHits != 20 || st2.CacheMisses != 0 || len(called) != 0 {
		t.Fatalf("warm stats = %+v called=%v, want hits=20 misses=0", st2, called)
	}
	for k, v1 := range out1 {
		if !bytes.Equal(v1, out2[k]) {
			t.Fatalf("warm output mismatch for %s", k)
		}
	}

	// 3. Edit a single private helper's body -> 19 hits, 1 miss (main stays cached!).
	mod.Funcs[0].Body = []ir.Stmt{
		&ir.Return{Val: &ir.Binary{
			Op:    "+",
			Left:  &ir.LocalGet{LocalID: 0, Ty: ir.TyI64},
			Right: &ir.ConstInt{Ty: ir.TyI64, Val: 999},
			Ty:    ir.TyI64,
		}},
	}
	called = make(map[string]int)
	out3, st3, err := CompileModuleWithFuncCAS(mod, store2, "c23", "-O3", compileFn)
	if err != nil {
		t.Fatalf("single-edit CompileModuleWithFuncCAS: %v", err)
	}
	if st3.CacheHits != 19 || st3.CacheMisses != 1 || called["helper_00"] != 1 || len(called) != 1 {
		t.Fatalf("single-edit stats = %+v called=%v, want hits=19 misses=1 only helper_00", st3, called)
	}
	if bytes.Equal(out3["helper_00"], out1["helper_00"]) {
		t.Fatalf("expected helper_00 artifact to update after body edit")
	}
	if !bytes.Equal(out3["main"], out1["main"]) {
		t.Fatalf("expected caller main artifact to stay unchanged after private callee body edit")
	}
	if st3.Elapsed >= 50*time.Millisecond {
		t.Fatalf("unexpectedly slow single-edit CAS rebuild: %v", st3.Elapsed)
	}

	// 4. Changing target/flags isolates cache cleanly (0 false hits).
	called = make(map[string]int)
	_, st4, err := CompileModuleWithFuncCAS(mod, store2, "wasm32", "-O2", compileFn)
	if err != nil {
		t.Fatalf("wasm32 CompileModuleWithFuncCAS: %v", err)
	}
	if st4.CacheHits != 0 || st4.CacheMisses != 20 {
		t.Fatalf("target-switch stats = %+v, want hits=0 misses=20", st4)
	}

	// 5. Stats & Prune + invalid key rejection.
	beforeStats, err := store2.Stats()
	if err != nil || beforeStats.Entries != 41 {
		t.Fatalf("beforeStats = %+v (err=%v), want 41 entries (20 c23 + 1 edit + 20 wasm32)", beforeStats, err)
	}
	removed, err := store2.Prune(10)
	if err != nil || removed != 31 {
		t.Fatalf("Prune(10) = (%d, %v), want (31, nil)", removed, err)
	}
	afterStats, err := store2.Stats()
	if err != nil || afterStats.Entries != 10 {
		t.Fatalf("afterStats = %+v (err=%v), want 10 entries", afterStats, err)
	}
	if err := store2.Put("../escape", []byte("nope")); err == nil {
		t.Fatalf("expected Put to reject path traversal key")
	}
	if _, ok := store2.Get("not-a-hex-key"); ok {
		t.Fatalf("expected Get to reject invalid key")
	}

	t.Logf("FuncCAS verified: cold=%v warm=%v single_edit=%v (hits=%d/%d) pruned=%d->%d",
		st1.Elapsed, st2.Elapsed, st3.Elapsed, st3.CacheHits, st3.TotalFuncs, beforeStats.Entries, afterStats.Entries)
}

func TestFuncCASKeyIncludesProofElisionAndHostExprs(t *testing.T) {
	makeIdxFn := func(elided bool, pm, lh string) *ir.Func {
		return &ir.Func{
			Name: "idx",
			Ret:  ir.TyI64,
			Body: []ir.Stmt{
				&ir.Return{Val: &ir.IndexGet{
					Base:            &ir.LocalGet{LocalID: 0, Ty: ir.TySliceU8},
					Index:           &ir.ConstInt{Ty: ir.TyUsize, Val: 0},
					Ty:              ir.TyI64,
					CheckElided:     elided,
					ProofMethod:     pm,
					LeanTheoremHash: lh,
				}},
			},
		}
	}
	kBase := FuncCASKey(makeIdxFn(false, "", ""), "c23", "-O3")
	kElided := FuncCASKey(makeIdxFn(true, "dbm", "sha256:aaa"), "c23", "-O3")
	kOtherHash := FuncCASKey(makeIdxFn(true, "dbm", "sha256:bbb"), "c23", "-O3")
	if kBase == kElided || kElided == kOtherHash {
		t.Fatalf("FuncCASKey must distinguish CheckElided/LeanTheoremHash: base=%s elided=%s other=%s", kBase, kElided, kOtherHash)
	}

	makeBinFn := func(elided bool) *ir.Func {
		return &ir.Func{
			Name: "div",
			Ret:  ir.TyI64,
			Body: []ir.Stmt{
				&ir.Return{Val: &ir.Binary{
					Op:          "/",
					Left:        &ir.ConstInt{Ty: ir.TyI64, Val: 10},
					Right:       &ir.LocalGet{LocalID: 0, Ty: ir.TyI64},
					Ty:          ir.TyI64,
					CheckElided: elided,
				}},
			},
		}
	}
	if FuncCASKey(makeBinFn(false), "wasm32", "-O2") == FuncCASKey(makeBinFn(true), "wasm32", "-O2") {
		t.Fatalf("FuncCASKey must distinguish Binary.CheckElided")
	}

	makeHostFn := func(prop string) *ir.Func {
		return &ir.Func{
			Name: "jsget",
			Ret:  ir.TyAny,
			Body: []ir.Stmt{
				&ir.HostSetProp{ObjLocalID: 0, Prop: prop, Val: &ir.ConstInt{Ty: ir.TyI64, Val: 1}},
				&ir.Return{Val: &ir.HostGetProp{Obj: &ir.LocalGet{LocalID: 0, Ty: ir.TyAny}, Prop: prop, Ty: ir.TyAny}},
			},
		}
	}
	if FuncCASKey(makeHostFn("foo"), "js", "") == FuncCASKey(makeHostFn("bar"), "js", "") {
		t.Fatalf("FuncCASKey must distinguish HostSetProp/HostGetProp property names")
	}
}
