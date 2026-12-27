package ir

import (
	"math"
	"slices"
	"strconv"
	"strings"
)

// ParseByteCount reads folded byte counts and the byte units used in MIR
// attributes. Reject an overflowing product instead of wrapping the ceiling.
func ParseByteCount(raw string) (uint64, bool) {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "_", "")
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	n, err := strconv.ParseUint(s[:i], 10, 64)
	if err != nil {
		return 0, false
	}
	var scale uint64
	switch strings.ToLower(strings.TrimSpace(s[i:])) {
	case "", "b":
		scale = 1
	case "kb":
		scale = 1000
	case "mb":
		scale = 1000000
	case "gb":
		scale = 1000000000
	case "kib":
		scale = 1 << 10
	case "mib":
		scale = 1 << 20
	case "gib":
		scale = 1 << 30
	default:
		return 0, false
	}
	if n > math.MaxUint64/scale {
		return 0, false
	}
	return n * scale, true
}

// DiskWriteBudget distinguishes a zero-byte ceiling from an absent attribute.
// The frontend folds named constants and repeated keys before emitting MIR.
func DiskWriteBudget(attrs []string) (limit uint64, present bool) {
	for _, raw := range attrs {
		s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "@"))
		if !strings.HasPrefix(s, "budget(") || !strings.HasSuffix(s, ")") {
			continue
		}
		for part := range strings.SplitSeq(s[len("budget("):len(s)-1], ",") {
			k, v, ok := strings.Cut(part, "=")
			if !ok {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(k)) {
			case "disk_write", "disk_write_bytes":
				// A malformed ceiling in hand-built MIR must not enable writes.
				limit, _ = ParseByteCount(v)
				present = true
			}
		}
	}
	return
}

// DiskWriteBudgets enumerates the distinct counters needed by backends that
// can have multiple overlapping calls to budgeted functions.
func DiskWriteBudgets(funcs []*Func) []uint64 {
	var limits []uint64
	for _, fn := range funcs {
		if limit, ok := DiskWriteBudget(fn.Attrs); ok {
			limits = append(limits, limit)
		}
	}
	slices.Sort(limits)
	return slices.Compact(limits)
}
