package verify

import (
	"strings"
	"testing"

	"github.com/odvcencio/kuda/ir"
)

func TestSnapshotBudgetReservesSiblings(t *testing.T) {
	// A reference back to the first slot must not repeatedly allocate
	// 64 additional nodes while the remaining siblings are still pending.
	vm := &miriVM{
		cfg:       MiriConfig{MaxSteps: 100},
		allocs:    make(map[uint64]*miriAlloc),
		liveGens:  map[uint64]bool{0: true},
		nextAlloc: 1,
		nextTag:   1,
	}
	a := vm.newAlloc(64, 0, true)
	a.slots = make([]MiriValue, 64)
	a.slots[0] = MiriValue{
		Kind: MiriSlice, Ty: ir.SliceOf(ir.TyI64, false),
		AllocID: a.id, SliceLen: a.size, BorrowTag: a.borrows[0].tag,
	}
	got, ok := vm.snapshot(&ir.Func{Name: "loop"}, a.slots[0], 0, 0)
	if ok || got.Items != nil || vm.steps != 2 || len(vm.viols) != 1 ||
		!strings.Contains(vm.viols[0].Message, "remaining step budget") {
		t.Fatalf("copied=%t steps=%d violations=%v", ok, vm.steps, vm.viols)
	}
}
