package verify

import (
	"math"

	"github.com/odvcencio/kuda/ir"
)

// The length of a clipped view increases with the upper bound and the
// parent length, and decreases with the lower bound. Use the two extreme
// corners of the interval box. A nominal difference hi-lo can exceed the
// amount of storage left in the parent, even for two constant endpoints.
func clippedLength(lo, hi, parent Interval) Interval {
	endpoint := func(iv Interval) Interval {
		if !iv.Known || iv.Lo < 0 {
			// Negative offsets convert to large unsigned indices. This
			// range also covers clipping to the end of any valid slice.
			return rangeInterval(0, math.MaxInt64)
		}
		return iv
	}
	lo, hi, parent = endpoint(lo), endpoint(hi), endpoint(parent)
	length := func(a, b, n int64) int64 {
		start, end := ir.SliceBounds(uint64(a), uint64(b), uint64(n))
		return int64(end - start)
	}
	return rangeInterval(length(lo.Hi, hi.Lo, parent.Lo), length(lo.Lo, hi.Hi, parent.Hi))
}
