// Based on GoSX client/runtime/scene3d/ik.ts, Copyright (c) 2026 M31 Labs.
// See ../sci/detmath/LICENSE-GOSX.

package gfx3d

import "math"

// Capsule encloses the finite world-space segment Start to End and its
// spherical ends. Coincident endpoints describe a sphere.
type Capsule struct {
	Start, End [3]float64
	Radius     float64
}

// SolveTwoBoneOutsideCapsule is SolveTwoBone with clearance for the end
// joint. It applies clearance after blending the reach and clamping its
// length. A zero radius disables clearance. A zero weight only moves an
// end inside the capsule, without pulling it toward the target.
//
// Invalid inputs, an already clear zero-weight end or an obstacle covering
// the entire reachable shell return identity rotations and false.
func SolveTwoBoneOutsideCapsule(root, mid, end [3]float64, goal TwoBoneTarget, obstacle Capsule) (rootDelta, midDelta Quat64, ok bool) {
	id := Quat64{W: 1}
	start := vec3d(obstacle.Start).sub(root)
	axis := vec3d(obstacle.End).sub(obstacle.Start)
	length := axis.length()
	if !(obstacle.Radius >= 0 && obstacle.Radius <= math.MaxFloat64 && start.length() < math.Inf(1) && length < math.Inf(1)) {
		return id, id, false
	}
	if obstacle.Radius == 0 {
		return SolveTwoBone(root, mid, end, goal)
	}
	if length > 0 {
		axis = axis.div(length)
	}
	c := reachCapsule{start, axis, length, obstacle.Radius}
	if goal.Weight == 0 && c.clear(vec3d(end).sub(root)) {
		return id, id, false
	}
	return solveTwoBone(root, mid, end, goal, &c)
}

// Work in the root frame, retaining world axes.
type reachCapsule struct {
	start, axis    vec3d
	length, radius float64
}

func (c *reachCapsule) delta(point vec3d) vec3d {
	v := point.sub(c.start)
	t := v.dot(c.axis)
	if t <= 0 {
		return v
	}
	if t >= c.length {
		return v.sub(c.axis.scale(c.length))
	}
	// Keep the radial direction perpendicular even close to the axis.
	return c.axis.cross(v).cross(c.axis)
}

func (c *reachCapsule) clear(point vec3d) bool { return c.delta(point).length() >= c.radius }

// A point on the centerline has no unique normal. Follow the pole or the
// animated bend, then choose a stable perpendicular for a collinear chain.
func perpendicularTo(axis, preferred vec3d) vec3d {
	v := preferred
	if axis != (vec3d{}) {
		v = axis.cross(preferred).cross(axis)
	}
	if d := v.length(); d > 1e-12 {
		return v.div(d)
	}
	v = vec3d{-axis[1], axis[0], 0}
	if math.Abs(axis[2]) > .9 {
		v = vec3d{0, -axis[2], axis[1]}
	}
	return v.div(v.length())
}

func (c *reachCapsule) resolve(u vec3d, d, low, high float64, preferred vec3d) (vec3d, float64, bool) {
	point := u.scale(d)
	normal := c.delta(point)
	gap := normal.length()
	if gap >= c.radius {
		return u, d, true
	}

	// First try the nearest surface point. On the axis, use a radial
	// direction even at an end cap so we cannot step into the cylinder.
	var projected vec3d
	if gap > 1e-12 {
		projected = point.add(normal.scale(c.radius/gap - 1))
	} else {
		center := point.sub(normal)
		normal = perpendicularTo(c.axis, preferred)
		projected = center.add(normal.scale(c.radius))
	}
	distance := projected.length()
	if distance >= low && distance <= high {
		return projected.div(distance), distance, true
	}
	// At full extension, slide around the reach sphere on the near side
	// instead of snapping the elbow back. Match the browser's sine search.
	tangent := normal.reject(u)
	if t := tangent.length(); t > directionEpsilon {
		tangent = tangent.div(t)
		if c.clear(tangent.scale(d)) {
			along := func(s float64) vec3d {
				return u.scale(math.Sqrt(1 - float64(s*s))).add(tangent.scale(s))
			}
			in, out := 0., 1.
			for range 12 {
				m := (in + out) * .5
				if c.clear(along(m).scale(d)) {
					out = m
				} else {
					in = m
				}
			}
			return along(out), d, true
		}
	}
	// Keep the direction if the arm can retract or extend out of contact.
	for _, out := range [...]float64{low, high} {
		if !c.clear(u.scale(out)) {
			continue
		}
		in := d
		for range 10 {
			m := (in + out) * .5
			if c.clear(u.scale(m)) {
				out = m
			} else {
				in = m
			}
		}
		return u, out, true
	}

	// The whole ray is blocked. The farthest point from a convex segment
	// lies at full reach away from its closest point to the root. This
	// also proves infeasibility when no point can clear the capsule.
	out := c.delta(vec3d{})
	far := out.length()
	if far+high < c.radius {
		return vec3d{}, 0, false
	}
	if far > 1e-12 {
		out = out.div(far)
	} else {
		out = perpendicularTo(c.axis, preferred)
	}
	in := u
	for range 16 {
		m := in.add(out)
		if l := m.length(); l > 1e-12 {
			m = m.div(l)
		} else {
			m = perpendicularTo(in, preferred)
		}
		if c.clear(m.scale(high)) {
			out = m
		} else {
			in = m
		}
	}
	return out, high, true
}
