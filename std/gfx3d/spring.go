// Integration based on GoSX motion/animgraph/spring.go, Copyright (c) 2026 M31 Labs.
// See ../sci/detmath/LICENSE-GOSX.

package gfx3d

import "math"

// SpringParams describes a fixed-length segment. Stiffness is the pull
// toward the animated direction per second. Drag removes a fraction of
// the tip's motion per 1/60 second. Force adds world units per second.
// Radius is the contact radius of the tip.
type SpringParams struct {
	Length, Stiffness, Drag, Radius float64
	Force                           [3]float64
}

// SpringSphere is a world-space obstacle tested against the tip only.
type SpringSphere struct {
	Center [3]float64
	Radius float64
}

// SpringTip holds world-space Verlet history for one joint. The zero value
// is ready to use. Copy it to checkpoint a simulation.
type SpringTip struct {
	root, current, previous vec3d
	length                  float64
}

// Reset discards velocity and position before a teleport or seek.
func (s *SpringTip) Reset() {
	if s != nil {
		*s = SpringTip{}
	}
}

// Step returns the world-space tip from a moving root and animated world
// direction. Advance by a fixed dt in seconds. The first call, a changed
// length or a move with dt zero initializes at rest with no velocity.
// Zero dt at the same root can preview new contacts without advancing history.
//
// Length and rest magnitude must be at least 1e-6. Drag is in [0,1].
// Negative time, stiffness or radii, nonfinite data and unrepresentable
// results return zero and false. Infeasible contacts return the unconstrained
// tip and false. A failed step never changes history.
func (s *SpringTip) Step(root, rest [3]float64, p SpringParams, colliders []SpringSphere, dt float64) (tip [3]float64, ok bool) {
	a, force := vec3d(root), vec3d(p.Force)
	dir, valid := vec3d(rest).turnDirection()
	if s == nil || !valid || !a.finite() || !force.finite() ||
		!(dt >= 0 && dt <= math.MaxFloat64 && p.Length >= directionEpsilon && p.Length <= math.MaxFloat64 &&
			p.Drag >= 0 && p.Drag <= 1 && p.Stiffness >= 0 && p.Stiffness <= math.MaxFloat64 &&
			p.Radius >= 0 && p.Radius <= math.MaxFloat64) {
		return tip, false
	}
	for _, c := range colliders {
		r := c.Radius + p.Radius
		if !(c.Radius >= 0 && r*r <= math.MaxFloat64) || !vec3d(c.Center).sub(a).finite() {
			return tip, false
		}
	}

	init := s.length != p.Length || dt == 0 && a != s.root
	var next vec3d
	switch {
	case init:
		next = a.add(dir.scale(p.Length))
		if p.Stiffness > 0 && force != (vec3d{}) {
			next = next.add(force.div(1 + float64(60*p.Stiffness)))
		}
	case dt == 0:
		offset := s.current.sub(a)
		preview, ok := springContacts(a, offset, p, colliders)
		if preview == offset {
			return s.current, ok
		}
		return a.add(preview), ok
	default:
		velocity := s.current.sub(s.previous).scale(springDecay(p.Drag, dt))
		next = s.current.add(velocity).add(dir.scale(float64(p.Stiffness*p.Length) * dt)).add(force.scale(dt))
	}

	offset := next.sub(a)
	d := offset.length()
	if !(d < math.Inf(1)) {
		return tip, false
	}
	if d < 1e-9 {
		offset = dir.scale(p.Length)
	} else {
		offset = offset.scale(p.Length / d)
	}
	offset, ok = springContacts(a, offset, p, colliders)
	next = a.add(offset)
	if !next.finite() || next == a {
		return tip, false
	}
	if !ok {
		return next, false
	}
	prev := s.current
	if init {
		prev = next
	}
	*s = SpringTip{root: a, current: next, previous: prev, length: p.Length}
	return next, true
}

func (v vec3d) finite() bool {
	return math.Abs(v[0]) <= math.MaxFloat64 && math.Abs(v[1]) <= math.MaxFloat64 && math.Abs(v[2]) <= math.MaxFloat64
}

// Compute (1-drag)^(60*dt) with the same binary64 operations on all hosts.
// Whole ticks use successive squares. Fractional bits use successive roots.
func springDecay(drag, dt float64) float64 {
	base := 1 - drag
	if base == 0 || base == 1 {
		return base
	}
	// Round before Modf subtracts the integer part. Fusing that subtract
	// with 60*dt can leave a fractional tick even at exactly 60 Hz.
	whole, part := math.Modf(float64(60 * dt))
	if whole >= 1<<63 {
		return 0
	}
	decay := 1.0
	for n, x := uint64(whole), base; n != 0; n, x = n>>1, x*x {
		if n&1 != 0 {
			decay *= x
		}
	}
	for part > 0 {
		x := math.Sqrt(base)
		part *= 2
		if part >= 1 {
			decay *= x
			part--
		}
		if x == base { // Remaining roots are within one ulp of unity.
			break
		}
		base = x
	}
	return decay
}

// On the sphere of possible tip positions, each obstacle excludes a cap.
// The nearest clear direction is either on one boundary circle or at the
// intersection of two. This avoids iterative push-outs that can undo one
// another. Use a small per-joint collider list.
func springContacts(root, offset vec3d, p SpringParams, colliders []SpringSphere) (vec3d, bool) {
	clear := func(v vec3d) bool {
		for _, c := range colliders {
			d := v.sub(vec3d(c.Center).sub(root))
			r := (p.Radius + c.Radius) * (1 - 1e-12)
			if !(d.dot(d) >= r*r) {
				return false
			}
		}
		return true
	}
	if clear(offset) {
		return offset, true
	}
	direction := offset.div(p.Length)
	best, score := offset, math.Inf(-1)
	consider := func(v vec3d) {
		if dot := v.dot(direction); dot > score {
			if candidate := v.scale(p.Length); clear(candidate) {
				best, score = candidate, dot
			}
		}
	}
	for i, c := range colliders {
		axis, x, radius2, ok := c.boundary(root, p)
		if !ok {
			continue
		}
		radial := axis.cross(direction).cross(axis)
		if radial.length() < 1e-12 {
			// An axial hit has no preferred side.
			radial = vec3d{0, -axis[2], axis[1]}
			if math.Abs(axis[0]) > .9 {
				radial = vec3d{axis[2], 0, -axis[0]}
			}
		}
		center := axis.scale(x)
		consider(center.add(radial.scale(math.Sqrt(radius2) / radial.length())))
		for _, other := range colliders[:i] {
			n, b, _, ok := other.boundary(root, p)
			if !ok {
				continue
			}
			z := axis.cross(n)
			sine := z.length()
			if sine <= 4*0x1p-52 {
				continue
			}
			z = z.div(sine)
			y := (b - center.dot(n)) / sine
			height2 := radius2 - float64(y*y)
			if height2 < -1e-14 {
				continue
			}
			mid := center.add(z.cross(axis).scale(y))
			dz := z.scale(math.Sqrt(max(0, height2)))
			consider(mid.add(dz))
			consider(mid.sub(dz))
		}
	}
	return best, score > math.Inf(-1)
}

// A unit direction on the contact circle has projection x along the axis
// from the root to the obstacle center (law of cosines).
func (c SpringSphere) boundary(root vec3d, p SpringParams) (axis vec3d, x, radius2 float64, ok bool) {
	v := vec3d(c.Center).sub(root)
	d, l, r := v.length(), p.Length, c.Radius+p.Radius
	if d == 0 || d > l+r || d < math.Abs(l-r) {
		return vec3d{}, 0, 0, false
	}
	// Calculate 1-x directly so a tiny obstacle still has a nonzero
	// contact circle when x rounds to 1.
	diff := math.Abs(d - l)
	h := max(0, min(2, float64(((r-diff)/l)*((r+diff)/(2*d)))))
	return v.div(d), 1 - h, float64(h * (2 - h)), true
}
