package scene3d

import (
	"fmt"
	"math"

	"github.com/odvcencio/kuda/std/gfx3d"
)

// WriteRibbon writes camera-facing triangles for a head-first world-space
// path. Reserve six vertices per segment. Widths are full widths in pixels
// at viewportHeight. U runs from head (0) to tail (1) by sample index and
// V runs across the strip. A zero endpoint width tapers to a point.
//
// It returns the active vertex count and clears the unused tail for fixed
// topology updates. Invalid inputs leave dst untouched.
func (c Camera) WriteRibbon(dst []Vertex, points []gfx3d.Vec3f, viewportHeight uint32, headWidth, tailWidth float32) (int, error) {
	if len(dst)%6 != 0 || len(points) > len(dst)/6+1 {
		return 0, fmt.Errorf("scene3d: ribbon needs six vertices per segment")
	}
	if viewportHeight == 0 || !(headWidth >= 0 && tailWidth >= 0 && max(headWidth, tailWidth) <= math.MaxFloat32) {
		return 0, fmt.Errorf("scene3d: invalid ribbon dimensions")
	}
	forward := c.Target.Sub(c.Eye).Normalize()
	right := forward.Cross(c.Up).Normalize()
	up := right.Cross(forward)
	if !(up.Dot(up) > 0 && c.Near > 0 && c.Near < c.Far && c.Far <= math.MaxFloat32 && c.FovY > 0 && float64(c.FovY) < math.Pi) {
		return 0, fmt.Errorf("scene3d: invalid ribbon camera")
	}
	near, far := float64(c.Near), float64(c.Far)
	scale := math.Tan(float64(c.FovY)/2) / float64(viewportHeight)
	limit := math.MaxFloat32 - math.Sqrt2*scale*far*float64(max(headWidth, tailWidth))
	for i, p := range points {
		if !(math.Abs(float64(p.X)) <= limit && math.Abs(float64(p.Y)) <= limit && math.Abs(float64(p.Z)) <= limit) {
			return 0, fmt.Errorf("scene3d: invalid ribbon point %d", i)
		}
	}
	normal := [3]float32{-forward.X, -forward.Y, -forward.Z}
	view := func(p gfx3d.Vec3f) (float64, float64, float64) {
		x := float64(p.X) - float64(c.Eye.X)
		y := float64(p.Y) - float64(c.Eye.Y)
		z := float64(p.Z) - float64(c.Eye.Z)
		dot := func(v gfx3d.Vec3f) float64 {
			return x*float64(v.X) + y*float64(v.Y) + z*float64(v.Z)
		}
		return dot(right), dot(up), dot(forward)
	}
	n := 0
	var bx, by, bz, lastX, lastY, lastDX, lastDY float64
	connected := false
	for i, b := range points {
		ax, ay, az := bx, by, bz
		bx, by, bz = view(b)
		if i == 0 {
			continue
		}
		a := points[i-1]
		join := connected
		connected = false
		if max(az, bz) < near || min(az, bz) > far {
			continue
		}
		// Clip before dividing by depth. The projected tangent is
		// proportional to (b.xy*a.z - a.xy*b.z) even across the eye.
		start, end := min(far, max(near, az)), min(far, max(near, bz))
		t0, t1 := 0.0, 1.0
		if az != bz {
			t0, t1 = (start-az)/(bz-az), (end-az)/(bz-az)
		}
		// Round both products before subtracting. Fusing only one leaves
		// a spurious tangent for points on the same viewing ray.
		dx := float64(bx*az) - float64(ax*bz)
		dy := float64(by*az) - float64(ay*bz)
		length := math.Sqrt(dx*dx + dy*dy)
		if length == 0 || t0 >= t1 {
			continue
		}
		sx, sy := -dy/length, dx/length
		// A unit screen-space perpendicular keeps the width constant
		// even when the segment is oblique or well off the optical axis.
		edges := func(t, depth, nx, ny float64) (Vertex, Vertex) {
			u := (float64(i-1) + t) / float64(len(points)-1)
			half := (float64(headWidth)*(1-u) + float64(tailWidth)*u) * scale * depth
			left := Vertex{Normal: normal, UV: [2]float32{float32(u), 0}}
			rightEdge := Vertex{Normal: normal, UV: [2]float32{float32(u), 1}}
			axis := func(a, b, r, v float32) (float32, float32) {
				center := float64(a)*(1-t) + float64(b)*t
				offset := (nx*float64(r) + ny*float64(v)) * half
				return float32(center + offset), float32(center - offset)
			}
			left.Pos[0], rightEdge.Pos[0] = axis(a.X, b.X, right.X, up.X)
			left.Pos[1], rightEdge.Pos[1] = axis(a.Y, b.Y, right.Y, up.Y)
			left.Pos[2], rightEdge.Pos[2] = axis(a.Z, b.Z, right.Z, up.Z)
			return left, rightEdge
		}
		// Share the bisector at bends. Split at reversals instead of
		// stretching a join or twisting the triangles across the path.
		// Classify the turn before normalizing. Dividing perpendicular
		// tangents by different lengths can round their dot product below
		// zero. Round both products independently to preserve cancellation.
		join = join && t0 == 0 && float64(lastDX*dx)+float64(lastDY*dy) >= 0
		x, y := sx, sy
		if join {
			// Project the miter onto each segment normal at unit length.
			// Splitting turns beyond 90 degrees bounds its length by sqrt(2).
			cos := max(0, lastX*sx+lastY*sy)
			x, y = (sx+lastX)/(1+cos), (sy+lastY)/(1+cos)
		}
		l0, r0 := edges(t0, start, x, y)
		l1, r1 := edges(t1, end, sx, sy)
		if join {
			dst[n-1], dst[n-2], dst[n-4] = l0, r0, r0
		}
		dst[n], dst[n+1], dst[n+2] = l0, r0, r1
		dst[n+3], dst[n+4], dst[n+5] = l0, r1, l1
		n += 6
		lastX, lastY, lastDX, lastDY, connected = sx, sy, dx, dy, t1 == 1
	}
	clear(dst[n:])
	return n, nil
}
