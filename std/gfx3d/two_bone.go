// Based on GoSX client/runtime/scene3d/ik.ts, Copyright (c) 2026 M31 Labs.
// See ../sci/detmath/LICENSE-GOSX.

package gfx3d

import (
	"math"

	"github.com/odvcencio/kuda/std/sci/detmath"
)

// TwoBoneTarget specifies a reach in world space. Weight blends the
// animated end point toward Target before solving, up to full weight 1.
// Pole points to the side where the elbow or knee should bend. A nil
// pole keeps the animated bend. FadePole eases that bend toward the pole
// by the same weight, avoiding a sudden twist during a partial reach.
type TwoBoneTarget struct {
	Target   [3]float64
	Pole     *[3]float64
	Weight   float64
	FadePole bool
}

// SolveTwoBone returns world rotation deltas for a rigid two-link chain.
// Apply the root delta first, then apply the middle delta in the updated
// world pose. The solver keeps the original lengths and clamps the reach
// just inside the folded and straight limits (1e-4 world units). Nonpositive
// weights, degenerate chains and invalid inputs return two identities and false.
func SolveTwoBone(root, mid, end [3]float64, goal TwoBoneTarget) (rootDelta, midDelta Quat64, ok bool) {
	return solveTwoBone(root, mid, end, goal, nil)
}

func solveTwoBone(root, mid, end [3]float64, goal TwoBoneTarget, obstacle *reachCapsule) (rootDelta, midDelta Quat64, ok bool) {
	id := Quat64{W: 1}
	if !(goal.Weight > 0 || obstacle != nil && goal.Weight == 0) || math.IsInf(goal.Weight, 0) {
		return id, id, false
	}
	w := min(goal.Weight, 1)
	a, b, c := vec3d(root), vec3d(mid), vec3d(end)
	upper, lower := b.sub(a), c.sub(b)
	l1, l2 := upper.length(), lower.length()
	const margin = 1e-4
	low, high := math.Abs(l1-l2)+margin, l1+l2-margin
	if !(high > low) || math.IsInf(high, 0) {
		return id, id, false
	}
	reach := c.add(vec3d(goal.Target).sub(c).scale(w)).sub(a)
	d := reach.length()
	if obstacle != nil && d < directionEpsilon && !obstacle.clear(reach) {
		// A folded end inside the obstacle still needs a way out.
		reach, d = upper.scale(low/l1), low
	}
	if !(d >= directionEpsilon) || math.IsInf(d, 0) {
		return id, id, false
	}
	u := reach.div(d)
	d = min(high, max(low, d))
	var v vec3d
	if goal.Pole != nil {
		v = vec3d(*goal.Pole).sub(a)
		if !(v.dot(v) < math.Inf(1)) {
			return id, id, false
		}
	}
	if obstacle != nil {
		preferred := upper
		if goal.Pole != nil && v.length() >= directionEpsilon {
			preferred = v
		}
		u, d, ok = obstacle.resolve(u, d, low, high, preferred)
		if !ok {
			return id, id, false
		}
	}
	if goal.Pole == nil {
		v = upper
		line := c.sub(a)
		if length := line.length(); length > 0 {
			v = v.reject(line.div(length))
		}
	}
	v = v.reject(u)
	length := v.length()
	if length < directionEpsilon {
		// A pole on the target line leaves the bend unspecified. Keep the
		// animated side, then choose a perpendicular even along the Z axis.
		v = upper.reject(u)
		length = v.length()
		if length < directionEpsilon {
			v = vec3d{-u[1], u[0], 0}
			length = v.length()
			if length < directionEpsilon {
				v = vec3d{0, -u[2], u[1]}
				length = v.length()
			}
		}
	}
	v = v.div(length)
	if goal.FadePole && goal.Pole != nil && w < 1 {
		prior := upper.reject(u)
		if length := prior.length(); length > directionEpsilon {
			prior = prior.div(length)
			tangent := u.cross(prior)
			s, c := tangent.dot(v), prior.dot(v)
			// Pick the positive half-turn when tiny changes in a pole on
			// the opposite side could otherwise flip the elbow.
			if c < 0 && math.Abs(s) < directionEpsilon {
				s = 0
			}
			angle := detmath.Atan2(s, c) * w
			v = prior.scale(detmath.Cos(angle)).add(tangent.scale(detmath.Sin(angle)))
		}
	}
	// The law of cosines gives the new upper segment in the bend plane.
	cosine := (float64(l1*l1) + float64(d*d) - float64(l2*l2)) / (2 * l1 * d)
	cosine = max(-1, min(1, cosine))
	sine := math.Sqrt(1 - float64(cosine*cosine))
	next := u.scale(cosine).add(v.scale(sine)).scale(l1)
	first := Quat64FromTo(upper, next, 1)
	// Both segments inherit the root delta. Rotate only the lower one
	// about the new pivot to finish the reach.
	remaining := u.scale(d).sub(upper.rotate(first))
	return first, Quat64FromTo(lower.rotate(first), remaining, 1), true
}

func (v vec3d) reject(unit vec3d) vec3d { return v.sub(unit.scale(v.dot(unit))) }

func (v vec3d) rotate(q Quat64) vec3d {
	u := vec3d{q.X, q.Y, q.Z}
	t := u.cross(v).scale(2)
	return v.add(t.scale(q.W)).add(u.cross(t))
}
