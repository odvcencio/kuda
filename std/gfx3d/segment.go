package gfx3d

import "math"

// ClosestSegmentPoints returns a closest pair p on [a,b] and q on [c,d].
// Coincident endpoints define a point. For parallel segments with overlapping
// projections it chooses the lexicographically first pair (X, then Y, then Z).
// Swapping the segments swaps p and q. Nonfinite coordinates or an
// unrepresentable relative scale return two zero points and false.
func ClosestSegmentPoints(a, b, c, d [3]float64) (p, q [3]float64, ok bool) {
	if !vec3d(a).finite() || !vec3d(b).finite() || !vec3d(c).finite() || !vec3d(d).finite() {
		return p, q, false
	}
	// Always project in the same order, including on ties.
	if segmentBefore(b, a) {
		a, b = b, a
	}
	if segmentBefore(d, c) {
		c, d = d, c
	}
	if a == c {
		return a, c, true
	}
	swapped := segmentBefore(c, a)
	if swapped {
		a, b, c, d = c, d, a, b
	}

	link, start, span := vec3d(b).sub(a), vec3d(c).sub(a), vec3d(d).sub(c)
	// Opposite finite coordinates can overflow on subtraction.
	if !link.finite() || !start.finite() || !span.finite() {
		link = vec3d(b).scale(.5).sub(vec3d(a).scale(.5))
		start = vec3d(c).scale(.5).sub(vec3d(a).scale(.5))
		span = vec3d(d).scale(.5).sub(vec3d(c).scale(.5))
	}
	// Keep cross products and their squares in range. A common power
	// of two preserves the parameters without rounding ordinary inputs.
	size := max(segmentSize(link), segmentSize(start), segmentSize(span))
	if size < 0x1p-200 || size > 0x1p200 {
		_, exp := math.Frexp(size)
		scale := math.Ldexp(.5, exp)
		link, start, span = link.div(scale), start.div(scale), span.div(scale)
	}
	if a != b && link.dot(link) == 0 || c != d && span.dot(span) == 0 {
		return p, q, false
	}
	t, u := segmentParameters(link, start, span)
	p, q = segmentPoint(a, b, t), segmentPoint(c, d, u)
	if swapped {
		p, q = q, p
	}
	return p, q, true
}

func segmentBefore(a, b vec3d) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

func segmentSize(v vec3d) float64 {
	return max(math.Abs(v[0]), math.Abs(v[1]), math.Abs(v[2]))
}

func segmentPoint(a, b vec3d, t float64) vec3d {
	if t == 0 {
		return a
	}
	if t == 1 {
		return b
	}
	if delta := b.sub(a); delta.finite() {
		return a.add(delta.scale(t))
	}
	return a.scale(1 - t).add(b.scale(t))
}

// Work on [0,link] and [start,start+span]. Project the first segment
// onto the plane normal to the second. If its nearest point lies past
// an end cap, minimize against that fixed cap instead. For parallel
// axes, start at the origin so the swivel keeps its planted tip.
func segmentParameters(link, start, span vec3d) (t, u float64) {
	n := link.cross(span)
	if d := n.dot(n); d >= 0x1p-1022 {
		t = min(1, max(0, start.cross(span).dot(n)/d))
	} else if n != (vec3d{}) {
		// Nearly parallel links can still cross even when squaring
		// their normal underflows. Cancel one factor before dividing.
		size := segmentSize(n)
		unit := n.div(size)
		t = min(1, max(0, start.cross(span).dot(unit)/unit.dot(unit)/size))
	}
	along := link.scale(t).sub(start).dot(span)
	length2 := span.dot(span)
	q := start
	switch {
	case along <= 0:
	case along >= length2:
		q, u = start.add(span), 1
	default:
		return t, along / length2
	}
	if d := link.dot(link); d > 0 {
		t = min(1, max(0, q.dot(link)/d))
	}
	return t, u
}
