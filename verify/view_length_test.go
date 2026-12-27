package verify

import (
	"math"
	"testing"

	"github.com/odvcencio/kuda/ir"
)

func TestClippedLengthEnclosesEveryView(t *testing.T) {
	// Include ranges that cross zero. A negative offset converts to
	// unsigned before clipping.
	var bounds []Interval
	for a := int64(-2); a <= 5; a++ {
		for b := a; b <= 5; b++ {
			bounds = append(bounds, rangeInterval(a, b))
		}
	}
	for _, parent := range bounds {
		if parent.Lo < 0 {
			continue
		}
		for _, lo := range bounds {
			for _, hi := range bounds {
				got := clippedLength(lo, hi, parent)
				low, high := int64(math.MaxInt64), int64(0)
				for n := parent.Lo; n <= parent.Hi; n++ {
					for i := lo.Lo; i <= lo.Hi; i++ {
						for j := hi.Lo; j <= hi.Hi; j++ {
							start, end := ir.SliceBounds(uint64(i), uint64(j), uint64(n))
							low, high = min(low, int64(end-start)), max(high, int64(end-start))
						}
					}
				}
				if !got.Known || got.Lo > low || got.Hi < high || got.Lo < 0 || got.Hi > parent.Hi {
					t.Fatalf("parent %s[%s..%s]: got %s, must contain [%d,%d]", parent, lo, hi, got, low, high)
				}
				if lo.Lo >= 0 && hi.Lo >= 0 && (got.Lo != low || got.Hi != high) {
					t.Fatalf("parent %s[%s..%s]: got %s, want [%d,%d]", parent, lo, hi, got, low, high)
				}
			}
		}
	}
}
