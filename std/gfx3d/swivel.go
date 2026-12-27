package gfx3d

import (
	"math"

	"github.com/odvcencio/kuda/std/sci/detmath"
)

// SwivelOutsideCapsule turns a posed chain about the world axis root→end
// to clear the entire mid→end segment. Include the link's thickness in
// obstacle.Radius. The root, end and both link lengths stay fixed.
//
// The inclusive right-handed bounds are radians in [-π, π]. The search
// starts nearest zero and prefers positive turns on equal distances.
// Contact within 1e-10 of the radius, relative to the radius, is clear.
// Coincident joints, invalid inputs or failure to verify a clear turn
// within 48 advances per direction return the identity, zero and false.
func SwivelOutsideCapsule(root, mid, end [3]float64, obstacle Capsule, minAngle, maxAngle float64) (delta Quat64, angle float64, ok bool) {
	id := Quat64{W: 1}
	axis := vec3d(end).sub(root)
	link := vec3d(mid).sub(end)
	start := vec3d(obstacle.Start).sub(end)
	span := vec3d(obstacle.End).sub(obstacle.Start)
	length := axis.length()
	scale := max(link.length(), start.length(), span.length(), obstacle.Radius)
	if !(minAngle >= -math.Pi && minAngle <= maxAngle && maxAngle <= math.Pi &&
		obstacle.Radius >= 0 && length > 0 && length <= math.MaxFloat64 &&
		scale > 0 && scale <= math.MaxFloat64) || root == mid || mid == end {
		return id, 0, false
	}

	// Work relative to the fixed tip, in units that keep the squared
	// distances and the quadratic discriminant in range.
	s := swivelArc{axis.div(length), link.div(scale), start.div(scale), span.div(scale), obstacle.Radius / scale}
	if s.link.dot(s.link) == 0 || (obstacle.Radius > 0 && s.radius*s.radius == 0) {
		return id, 0, false
	}
	first := max(minAngle, min(0, maxAngle))
	delta, angle, ok = s.seek(first, maxAngle, 1)
	if ok && angle == first {
		return delta, angle, true
	}
	if ok {
		minAngle = max(minAngle, -angle)
	}
	if minAngle < first {
		if q, a, found := s.seek(first, minAngle, -1); found && (!ok || -a < angle) {
			return q, a, true
		}
	}
	return delta, angle, ok
}

type swivelArc struct {
	axis, link, start, span vec3d
	radius                  float64
}

// closest returns points on [0,link] and [start,start+span]. Project the
// first segment onto the plane normal to the capsule axis. If its nearest
// point lies past a cap, minimize against that fixed cap instead.
func (s *swivelArc) closest(link vec3d) (p, q vec3d) {
	n := link.cross(s.span)
	if d := n.dot(n); d > 0 {
		t := s.start.cross(s.span).dot(n) / d
		p = link.scale(min(1, max(0, t)))
	}
	along := p.sub(s.start).dot(s.span)
	length2 := s.span.dot(s.span)
	switch {
	case along <= 0:
		q = s.start
	case along >= length2:
		q = s.start.add(s.span)
	default:
		return p, s.start.add(s.span.scale(along / length2))
	}
	return link.scale(min(1, max(0, q.dot(link)/link.dot(link)))), q
}

func (s *swivelArc) seek(angle, bound, sign float64) (Quat64, float64, bool) {
	limit := s.radius * (1 - 1e-10)
	const advances = 48
	for i := 0; i <= advances; i++ {
		q := Quat64{W: 1}
		if angle != 0 {
			q = Quat64FromAxisAngle(s.axis, angle)
		}
		p, center := s.closest(s.link.rotate(q))
		diff := p.sub(center)
		d2 := diff.dot(diff)
		if d2 >= float64(limit*limit) {
			return q, angle, true
		}
		if angle == bound || i == advances {
			break
		}

		// While this particular link point is inside the sphere at center,
		// no turn can clear the capsule. Advance to its first exit, then
		// check the entire segment again. With t = tan(step/2), the exit
		// satisfies (2a-h)t² - 2bt - h = 0. Use the root without cancellation.
		tangent := s.axis.cross(p)
		a := tangent.dot(s.axis.cross(center))
		b := sign * tangent.dot(center)
		h := (float64(s.radius*s.radius) - d2) * .5
		g := 2*a - h
		d := float64(b*b) + float64(g*h)
		if d < 0 || tangent == (vec3d{}) {
			break
		}
		y, x := b+math.Sqrt(d), g
		if b <= 0 {
			y, x = h, math.Sqrt(d)-b
		}
		step := 2 * detmath.Atan2(y, x)
		if step >= math.Abs(bound-angle) {
			angle = bound
		} else {
			angle += sign * step
		}
	}
	return Quat64{W: 1}, 0, false
}
