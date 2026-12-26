package scene3d

import (
	"unsafe"

	"github.com/odvcencio/kuda/std/gfx3d"
)

// Vertex is the interleaved 32-byte GPU vertex layout matching std/gfx3d shaders:
//
//	@location(0) position: vec3<f32> (offset  0)
//	@location(1) normal:   vec3<f32> (offset 12)
//	@location(2) uv:       vec2<f32> (offset 24)
type Vertex struct {
	Pos    [3]float32
	Normal [3]float32
	UV     [2]float32
}

// Compile-time layout lock matching Vulkan vertex input attribute offsets.
const (
	_ = uint(unsafe.Sizeof(Vertex{}) - 32)
	_ = uint(32 - unsafe.Sizeof(Vertex{}))
	_ = uint(unsafe.Offsetof(Vertex{}.Normal) - 12)
	_ = uint(12 - unsafe.Offsetof(Vertex{}.Normal))
	_ = uint(unsafe.Offsetof(Vertex{}.UV) - 24)
	_ = uint(24 - unsafe.Offsetof(Vertex{}.UV))
)

// Mesh holds CPU-side triangle-list vertex geometry and local AABB bounds.
type Mesh struct {
	Name      string
	Vertices  []Vertex
	BoundsMin gfx3d.Vec3f
	BoundsMax gfx3d.Vec3f
}

// TriangleCount returns the number of triangles in the mesh.
func (m Mesh) TriangleCount() int {
	return len(m.Vertices) / 3
}

func computeBounds(verts []Vertex) (minV, maxV gfx3d.Vec3f) {
	if len(verts) == 0 {
		return gfx3d.Vec3f{}, gfx3d.Vec3f{}
	}
	minV = gfx3d.Vec3f{X: verts[0].Pos[0], Y: verts[0].Pos[1], Z: verts[0].Pos[2]}
	maxV = minV
	for _, v := range verts[1:] {
		if v.Pos[0] < minV.X {
			minV.X = v.Pos[0]
		}
		if v.Pos[1] < minV.Y {
			minV.Y = v.Pos[1]
		}
		if v.Pos[2] < minV.Z {
			minV.Z = v.Pos[2]
		}
		if v.Pos[0] > maxV.X {
			maxV.X = v.Pos[0]
		}
		if v.Pos[1] > maxV.Y {
			maxV.Y = v.Pos[1]
		}
		if v.Pos[2] > maxV.Z {
			maxV.Z = v.Pos[2]
		}
	}
	return minV, maxV
}

func pushQuad(dst *[]Vertex, p0, p1, p2, p3, n gfx3d.Vec3f) {
	*dst = append(*dst,
		Vertex{Pos: [3]float32{p0.X, p0.Y, p0.Z}, Normal: [3]float32{n.X, n.Y, n.Z}, UV: [2]float32{0, 0}},
		Vertex{Pos: [3]float32{p1.X, p1.Y, p1.Z}, Normal: [3]float32{n.X, n.Y, n.Z}, UV: [2]float32{1, 0}},
		Vertex{Pos: [3]float32{p2.X, p2.Y, p2.Z}, Normal: [3]float32{n.X, n.Y, n.Z}, UV: [2]float32{1, 1}},
		Vertex{Pos: [3]float32{p0.X, p0.Y, p0.Z}, Normal: [3]float32{n.X, n.Y, n.Z}, UV: [2]float32{0, 0}},
		Vertex{Pos: [3]float32{p2.X, p2.Y, p2.Z}, Normal: [3]float32{n.X, n.Y, n.Z}, UV: [2]float32{1, 1}},
		Vertex{Pos: [3]float32{p3.X, p3.Y, p3.Z}, Normal: [3]float32{n.X, n.Y, n.Z}, UV: [2]float32{0, 1}},
	)
}

// CubeMesh builds a unit-centered axis-aligned box with flat outward face normals (36 verts).
func CubeMesh(name string, sx, sy, sz float32) Mesh {
	hx, hy, hz := sx*0.5, sy*0.5, sz*0.5
	v := make([]Vertex, 0, 36)
	// +Z front
	pushQuad(&v, gfx3d.Vec3f{X: -hx, Y: -hy, Z: hz}, gfx3d.Vec3f{X: hx, Y: -hy, Z: hz}, gfx3d.Vec3f{X: hx, Y: hy, Z: hz}, gfx3d.Vec3f{X: -hx, Y: hy, Z: hz}, gfx3d.Vec3f{X: 0, Y: 0, Z: 1})
	// -Z back
	pushQuad(&v, gfx3d.Vec3f{X: hx, Y: -hy, Z: -hz}, gfx3d.Vec3f{X: -hx, Y: -hy, Z: -hz}, gfx3d.Vec3f{X: -hx, Y: hy, Z: -hz}, gfx3d.Vec3f{X: hx, Y: hy, Z: -hz}, gfx3d.Vec3f{X: 0, Y: 0, Z: -1})
	// +X right
	pushQuad(&v, gfx3d.Vec3f{X: hx, Y: -hy, Z: hz}, gfx3d.Vec3f{X: hx, Y: -hy, Z: -hz}, gfx3d.Vec3f{X: hx, Y: hy, Z: -hz}, gfx3d.Vec3f{X: hx, Y: hy, Z: hz}, gfx3d.Vec3f{X: 1, Y: 0, Z: 0})
	// -X left
	pushQuad(&v, gfx3d.Vec3f{X: -hx, Y: -hy, Z: -hz}, gfx3d.Vec3f{X: -hx, Y: -hy, Z: hz}, gfx3d.Vec3f{X: -hx, Y: hy, Z: hz}, gfx3d.Vec3f{X: -hx, Y: hy, Z: -hz}, gfx3d.Vec3f{X: -1, Y: 0, Z: 0})
	// +Y top
	pushQuad(&v, gfx3d.Vec3f{X: -hx, Y: hy, Z: hz}, gfx3d.Vec3f{X: hx, Y: hy, Z: hz}, gfx3d.Vec3f{X: hx, Y: hy, Z: -hz}, gfx3d.Vec3f{X: -hx, Y: hy, Z: -hz}, gfx3d.Vec3f{X: 0, Y: 1, Z: 0})
	// -Y bottom
	pushQuad(&v, gfx3d.Vec3f{X: -hx, Y: -hy, Z: -hz}, gfx3d.Vec3f{X: hx, Y: -hy, Z: -hz}, gfx3d.Vec3f{X: hx, Y: -hy, Z: hz}, gfx3d.Vec3f{X: -hx, Y: -hy, Z: hz}, gfx3d.Vec3f{X: 0, Y: -1, Z: 0})
	lo, hi := computeBounds(v)
	return Mesh{Name: name, Vertices: v, BoundsMin: lo, BoundsMax: hi}
}

// PlaneMesh builds a horizontal XZ ground plane facing +Y (6 verts).
func PlaneMesh(name string, width, depth float32) Mesh {
	hx, hz := width*0.5, depth*0.5
	v := make([]Vertex, 0, 6)
	pushQuad(&v, gfx3d.Vec3f{X: -hx, Y: 0, Z: hz}, gfx3d.Vec3f{X: hx, Y: 0, Z: hz}, gfx3d.Vec3f{X: hx, Y: 0, Z: -hz}, gfx3d.Vec3f{X: -hx, Y: 0, Z: -hz}, gfx3d.Vec3f{X: 0, Y: 1, Z: 0})
	lo, hi := computeBounds(v)
	return Mesh{Name: name, Vertices: v, BoundsMin: lo, BoundsMax: hi}
}

// PyramidMesh builds a flat-shaded square pyramid centered on XZ with base at y=-h/2 (18 verts).
func PyramidMesh(name string, base, height float32) Mesh {
	hb, hh := base*0.5, height*0.5
	apex := gfx3d.Vec3f{X: 0, Y: hh, Z: 0}
	c0 := gfx3d.Vec3f{X: -hb, Y: -hh, Z: hb}
	c1 := gfx3d.Vec3f{X: hb, Y: -hh, Z: hb}
	c2 := gfx3d.Vec3f{X: hb, Y: -hh, Z: -hb}
	c3 := gfx3d.Vec3f{X: -hb, Y: -hh, Z: -hb}
	v := make([]Vertex, 0, 18)
	tri := func(a, b, c gfx3d.Vec3f) {
		n := b.Sub(a).Cross(c.Sub(a)).Normalize()
		na := [3]float32{n.X, n.Y, n.Z}
		v = append(v,
			Vertex{Pos: [3]float32{a.X, a.Y, a.Z}, Normal: na, UV: [2]float32{0, 0}},
			Vertex{Pos: [3]float32{b.X, b.Y, b.Z}, Normal: na, UV: [2]float32{1, 0}},
			Vertex{Pos: [3]float32{c.X, c.Y, c.Z}, Normal: na, UV: [2]float32{0.5, 1}},
		)
	}
	tri(c0, c1, apex)
	tri(c1, c2, apex)
	tri(c2, c3, apex)
	tri(c3, c0, apex)
	pushQuad(&v, c3, c2, c1, c0, gfx3d.Vec3f{X: 0, Y: -1, Z: 0})
	lo, hi := computeBounds(v)
	return Mesh{Name: name, Vertices: v, BoundsMin: lo, BoundsMax: hi}
}

// OctahedronMesh builds a flat-shaded octahedron (24 verts).
func OctahedronMesh(name string, radius float32) Mesh {
	px := gfx3d.Vec3f{X: radius, Y: 0, Z: 0}
	nx := gfx3d.Vec3f{X: -radius, Y: 0, Z: 0}
	py := gfx3d.Vec3f{X: 0, Y: radius, Z: 0}
	ny := gfx3d.Vec3f{X: 0, Y: -radius, Z: 0}
	pz := gfx3d.Vec3f{X: 0, Y: 0, Z: radius}
	nz := gfx3d.Vec3f{X: 0, Y: 0, Z: -radius}
	v := make([]Vertex, 0, 24)
	tri := func(a, b, c gfx3d.Vec3f) {
		n := b.Sub(a).Cross(c.Sub(a)).Normalize()
		na := [3]float32{n.X, n.Y, n.Z}
		v = append(v,
			Vertex{Pos: [3]float32{a.X, a.Y, a.Z}, Normal: na, UV: [2]float32{0, 0}},
			Vertex{Pos: [3]float32{b.X, b.Y, b.Z}, Normal: na, UV: [2]float32{1, 0}},
			Vertex{Pos: [3]float32{c.X, c.Y, c.Z}, Normal: na, UV: [2]float32{0.5, 1}},
		)
	}
	tri(pz, px, py)
	tri(px, nz, py)
	tri(nz, nx, py)
	tri(nx, pz, py)
	tri(px, pz, ny)
	tri(nz, px, ny)
	tri(nx, nz, ny)
	tri(pz, nx, ny)
	lo, hi := computeBounds(v)
	return Mesh{Name: name, Vertices: v, BoundsMin: lo, BoundsMax: hi}
}
