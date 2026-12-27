package ir

import (
	"math"
	"slices"
	"testing"
)

func TestDiskWriteBudgets(t *testing.T) {
	var funcs []*Func
	for _, tc := range []struct {
		attr    string
		limit   uint64
		present bool
	}{
		{"budget(threads=4)", 0, false},
		{"budget(disk_write=0)", 0, true},
		{"@budget(arena=1MiB, disk_write = 1_024 B)", 1024, true},
		{"budget(disk_write=1KiB)", 1024, true},
		{"budget(disk_write=2KB)", 2000, true},
		{"budget(disk_write=18446744073709551615)", math.MaxUint64, true},
		{"budget(disk_write=18446744073709551615GiB)", 0, true},
		{"budget(disk_write=-1)", 0, true},
	} {
		fn := &Func{Attrs: []string{"other", tc.attr}}
		funcs = append(funcs, fn)
		if got, ok := DiskWriteBudget(fn.Attrs); got != tc.limit || ok != tc.present {
			t.Errorf("%s = %d,%t", tc.attr, got, ok)
		}
	}
	if got := DiskWriteBudgets(funcs); !slices.Equal(got, []uint64{0, 1024, 2000, math.MaxUint64}) {
		t.Fatalf("distinct ceilings: %v", got)
	}
}
