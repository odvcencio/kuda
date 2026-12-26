// Package gfx3d is Kuda (δ&)'s zero-GC, GPU/SIMD-enabled 3D rendering standard library.
//
// It unifies GoSX's scene3d frame engine, Selena's multi-target raster shader emitter
// (zero-drift std140/std430/Metal layouts, reserved-keyword gates, opt-in lighting/cinema
// modules, SpecularMRT), and Elio's compute pipeline (6-rule WebGL2 gather fragment lowering
// with automatic wasm32+simd128 / ftlc -O3 fallback and multi-pass FrameGraph resource
// aliasing) over Plan 9 `/gpu` binary command streams.
//
// Runtime structs in this package have zero parser, grammargen, or gotreesitter imports.
package gfx3d

import (
	"math"
	"unsafe"
)

// Vec3f is a tightly packed 3-component float32 vector (12 bytes, 4-byte align).
// Inside std140/Metal uniform structs prefer Vec4f or explicit tail padding; see shader.go.
type Vec3f struct {
	X, Y, Z float32
}

// Vec4f is a std140/std430/Metal-aligned 4-component float32 vector (16 bytes, 16-byte align).
type Vec4f struct {
	X, Y, Z, W float32
}

// Quat is a unit quaternion stored as (X, Y, Z, W) (16 bytes).
type Quat struct {
	X, Y, Z, W float32
}

// Mat4f is a column-major 4x4 float32 matrix (64 bytes, std140/std430/Metal exact).
type Mat4f [16]float32

// Transform represents local TRS state for a scene graph node.
type Transform struct {
	Translation Vec3f
	Rotation    Quat
	Scale       Vec3f
}

// IdentityTransform returns the identity TRS transform.
func IdentityTransform() Transform {
	return Transform{
		Rotation: Quat{W: 1},
		Scale:    Vec3f{X: 1, Y: 1, Z: 1},
	}
}

// IdentityMat4 returns the 4x4 identity matrix.
func IdentityMat4() Mat4f {
	return Mat4f{
		1, 0, 0, 0,
		0, 1, 0, 0,
		0, 0, 1, 0,
		0, 0, 0, 1,
	}
}

// Camera holds perspective parameters for WebGPU [0,1] clip-depth projection.
type Camera struct {
	Eye    Vec3f
	Target Vec3f
	Up     Vec3f
	FovY   float32 // vertical field of view in radians
	Aspect float32
	Near   float32
	Far    float32
}

// Frustum holds 6 normalized Gribb-Hartmann planes (dot(n, p) + d >= 0 is inside)
// plus precomputed |n| planes for branchless AABB signed-extent testing.
type Frustum struct {
	Planes    [6]Vec4f
	AbsPlanes [6]Vec4f
	ViewRow2  Vec4f
}

// BVHNode matches GoSX gpu-bvh-wgpu.ts & std140/std430 32-byte layout.
type BVHNode struct {
	MinX, MinY, MinZ, Meta0 float32
	MaxX, MaxY, MaxZ, Meta1 float32
}

// MaterialPBR is a std140/std430/Metal-exact 64-byte PBR material uniform record.
type MaterialPBR struct {
	BaseColor          Vec4f   // offset  0: linear rgb + opacity
	Roughness          float32 // offset 16
	Metalness          float32 // offset 20
	IOR                float32 // offset 24
	Transmission       float32 // offset 28
	Emissive           Vec4f   // offset 32: emissive rgb + strength
	Clearcoat          float32 // offset 48
	ClearcoatRoughness float32 // offset 52
	Sheen              float32 // offset 56
	AlphaCutoff        float32 // offset 60
}

// UniformSlab is a std140/std430/Metal-exact 128-byte per-draw dynamic uniform block.
type UniformSlab struct {
	ModelMatrix    Mat4f       // offset   0 (64 B)
	NormalMatrix   [12]float32 // offset  64 (48 B): 3x vec4f (float3x3 column-major padded)
	MaterialParams Vec4f       // offset 112 (16 B): roughness, metalness, opacity, depth
}

// DrawCmd is a 16-byte GPU draw descriptor emitted by Kernel 3's radix-sorted draw plan.
type DrawCmd struct {
	InstanceID           uint32
	UniformByteOffset    uint32
	PipelineMaterialPack uint32
	BlendPass            uint32
}

// SceneFrameStats summarizes one frame's culling and state-switch telemetry (48 B).
type SceneFrameStats struct {
	VisibleCount     uint32
	PipelineSwitches uint32
	MaterialSwitches uint32
	Pad0             uint32
	WorldMin         Vec4f
	WorldMax         Vec4f
}

// Dot3BatchArgs matches Dot3BatchArgs in c23/gopkg_kernels.c (56 B on 64-bit).
type Dot3BatchArgs struct {
	Out   *float32
	X     *float32
	Y     *float32
	Z     *float32
	Count uintptr
	KX    float32
	KY    float32
	KZ    float32
	KW    float32
}

// NormalArgs matches NormalArgs in c23/gopkg_kernels.c (32 B on 64-bit).
type NormalArgs struct {
	NormalMats *float32
	SkinMats   *float32
	JointCount uintptr
	One        float32
	Zero       float32
}

// Bidirectional compile-time std140/std430/Metal byte-layout identity proofs.
const (
	_ = uint(unsafe.Sizeof(Vec3f{}) - 12)
	_ = uint(12 - unsafe.Sizeof(Vec3f{}))
	_ = uint(unsafe.Sizeof(Vec4f{}) - 16)
	_ = uint(16 - unsafe.Sizeof(Vec4f{}))
	_ = uint(unsafe.Sizeof(Quat{}) - 16)
	_ = uint(16 - unsafe.Sizeof(Quat{}))
	_ = uint(unsafe.Sizeof(Mat4f{}) - 64)
	_ = uint(64 - unsafe.Sizeof(Mat4f{}))

	_ = uint(unsafe.Sizeof(BVHNode{}) - 32)
	_ = uint(32 - unsafe.Sizeof(BVHNode{}))
	_ = uint(unsafe.Offsetof(BVHNode{}.MaxX) - 16)
	_ = uint(16 - unsafe.Offsetof(BVHNode{}.MaxX))

	_ = uint(unsafe.Sizeof(MaterialPBR{}) - 64)
	_ = uint(64 - unsafe.Sizeof(MaterialPBR{}))
	_ = uint(unsafe.Offsetof(MaterialPBR{}.Roughness) - 16)
	_ = uint(16 - unsafe.Offsetof(MaterialPBR{}.Roughness))
	_ = uint(unsafe.Offsetof(MaterialPBR{}.Emissive) - 32)
	_ = uint(32 - unsafe.Offsetof(MaterialPBR{}.Emissive))
	_ = uint(unsafe.Offsetof(MaterialPBR{}.Clearcoat) - 48)
	_ = uint(48 - unsafe.Offsetof(MaterialPBR{}.Clearcoat))

	_ = uint(unsafe.Sizeof(UniformSlab{}) - 128)
	_ = uint(128 - unsafe.Sizeof(UniformSlab{}))
	_ = uint(unsafe.Offsetof(UniformSlab{}.NormalMatrix) - 64)
	_ = uint(64 - unsafe.Offsetof(UniformSlab{}.NormalMatrix))
	_ = uint(unsafe.Offsetof(UniformSlab{}.MaterialParams) - 112)
	_ = uint(112 - unsafe.Offsetof(UniformSlab{}.MaterialParams))

	_ = uint(unsafe.Sizeof(DrawCmd{}) - 16)
	_ = uint(16 - unsafe.Sizeof(DrawCmd{}))

	_ = uint(unsafe.Sizeof(SceneFrameStats{}) - 48)
	_ = uint(48 - unsafe.Sizeof(SceneFrameStats{}))
	_ = uint(unsafe.Offsetof(SceneFrameStats{}.WorldMin) - 16)
	_ = uint(16 - unsafe.Offsetof(SceneFrameStats{}.WorldMin))
	_ = uint(unsafe.Offsetof(SceneFrameStats{}.WorldMax) - 32)
	_ = uint(32 - unsafe.Offsetof(SceneFrameStats{}.WorldMax))
)

// Add returns a + b.
func (a Vec3f) Add(b Vec3f) Vec3f { return Vec3f{a.X + b.X, a.Y + b.Y, a.Z + b.Z} }

// Sub returns a - b.
func (a Vec3f) Sub(b Vec3f) Vec3f { return Vec3f{a.X - b.X, a.Y - b.Y, a.Z - b.Z} }

// Dot returns the scalar dot product a . b.
func (a Vec3f) Dot(b Vec3f) float32 { return (a.X*b.X + a.Y*b.Y) + a.Z*b.Z }

// Cross returns the right-handed cross product a x b.
func (a Vec3f) Cross(b Vec3f) Vec3f {
	return Vec3f{
		X: a.Y*b.Z - a.Z*b.Y,
		Y: a.Z*b.X - a.X*b.Z,
		Z: a.X*b.Y - a.Y*b.X,
	}
}

// Normalize returns a unit-length copy of a (or zero if degenerate).
func (a Vec3f) Normalize() Vec3f {
	sq := (a.X*a.X + a.Y*a.Y) + a.Z*a.Z
	if sq <= 0 {
		return Vec3f{}
	}
	inv := float32(1.0) / gosxSqrtf(sq)
	return Vec3f{a.X * inv, a.Y * inv, a.Z * inv}
}

// ToMat4 converts a TRS transform to a column-major 4x4 matrix matching GoSX sceneTRSToMat4Into.
func (tr Transform) ToMat4() Mat4f {
	q := tr.Rotation
	invLen := float32(1.0) / gosxSqrtf(((q.X*q.X+q.Y*q.Y)+q.Z*q.Z)+q.W*q.W)
	qx, qy, qz, qw := q.X*invLen, q.Y*invLen, q.Z*invLen, q.W*invLen
	x2, y2, z2 := qx+qx, qy+qy, qz+qz
	xx, xy, xz := qx*x2, qx*y2, qx*z2
	yy, yz, zz := qy*y2, qy*z2, qz*z2
	wx, wy, wz := qw*x2, qw*y2, qw*z2
	sx, sy, sz := tr.Scale.X, tr.Scale.Y, tr.Scale.Z
	return Mat4f{
		(1.0 - (yy + zz)) * sx, (xy + wz) * sx, (xz - wy) * sx, 0,
		(xy - wz) * sy, (1.0 - (xx + zz)) * sy, (yz + wx) * sy, 0,
		(xz + wy) * sz, (yz - wx) * sz, (1.0 - (xx + yy)) * sz, 0,
		tr.Translation.X, tr.Translation.Y, tr.Translation.Z, 1,
	}
}

// Mul returns a * b (column-major).
func (a Mat4f) Mul(b Mat4f) Mat4f {
	var out Mat4f
	mat4MulSlice(out[:], a[:], b[:])
	return out
}

// ExtractFrustum derives a WebGPU [0,1] clip-depth View-Projection matrix and
// its 6 normalized Gribb-Hartmann frustum planes.
func (c Camera) ExtractFrustum() (vp Mat4f, fr Frustum) {
	f := c.Target.Sub(c.Eye).Normalize()
	s := f.Cross(c.Up).Normalize()
	u := s.Cross(f)
	view := Mat4f{
		s.X, u.X, -f.X, 0,
		s.Y, u.Y, -f.Y, 0,
		s.Z, u.Z, -f.Z, 0,
		-s.Dot(c.Eye), -u.Dot(c.Eye), f.Dot(c.Eye), 1,
	}
	fr.ViewRow2 = Vec4f{view[2], view[6], view[10], view[14]}

	focal := float32(1.0 / math.Tan(float64(c.FovY)*0.5))
	var proj Mat4f
	proj[0] = focal / c.Aspect
	proj[5] = focal
	proj[10] = c.Far / (c.Near - c.Far)
	proj[11] = -1.0
	proj[14] = (c.Near * c.Far) / (c.Near - c.Far)
	vp = proj.Mul(view)

	r0 := Vec4f{vp[0], vp[4], vp[8], vp[12]}
	r1 := Vec4f{vp[1], vp[5], vp[9], vp[13]}
	r2 := Vec4f{vp[2], vp[6], vp[10], vp[14]}
	r3 := Vec4f{vp[3], vp[7], vp[11], vp[15]}

	raw := [6]Vec4f{
		{r3.X + r0.X, r3.Y + r0.Y, r3.Z + r0.Z, r3.W + r0.W},
		{r3.X - r0.X, r3.Y - r0.Y, r3.Z - r0.Z, r3.W - r0.W},
		{r3.X + r1.X, r3.Y + r1.Y, r3.Z + r1.Z, r3.W + r1.W},
		{r3.X - r1.X, r3.Y - r1.Y, r3.Z - r1.Z, r3.W - r1.W},
		r2,
		{r3.X - r2.X, r3.Y - r2.Y, r3.Z - r2.Z, r3.W - r2.W},
	}
	for p := 0; p < 6; p++ {
		pl := raw[p]
		inv := float32(1.0) / gosxSqrtf((pl.X*pl.X+pl.Y*pl.Y)+pl.Z*pl.Z)
		n := Vec4f{pl.X * inv, pl.Y * inv, pl.Z * inv, pl.W * inv}
		fr.Planes[p] = n
		fr.AbsPlanes[p] = Vec4f{gosxAbsf(n.X), gosxAbsf(n.Y), gosxAbsf(n.Z), 0}
	}
	return vp, fr
}

// SignedExtent returns the positive-vertex signed distance of AABB (center, halfExtent)
// against frustum plane p. Returns >= 0 when the AABB intersects or lies inside the half-space.
func (fr Frustum) SignedExtent(p int, center, halfExtent Vec3f) float32 {
	pl := fr.Planes[p]
	ap := fr.AbsPlanes[p]
	dc := ((pl.X*center.X + pl.Y*center.Y) + pl.Z*center.Z) + pl.W
	de := (ap.X*halfExtent.X + ap.Y*halfExtent.Y) + ap.Z*halfExtent.Z
	return dc + de
}

func rngNext(state *uint32) uint32 {
	x := *state
	x ^= x << 13
	x ^= x >> 17
	x ^= x << 5
	*state = x
	return x
}

func rngF32(state *uint32) float32 {
	return float32(rngNext(state)>>8) * float32(1.0/16777216.0)
}

func gosxSqrtf(x float32) float32 {
	return float32(math.Sqrt(float64(x)))
}

func gosxAbsf(x float32) float32 {
	if x < 0 {
		return -x
	}
	return x
}

func gosxSinf(x float32) float32 {
	const (
		invTwoPi float32 = 0.159154943
		twoPi    float32 = 6.28318531
		pi       float32 = 3.14159265
		halfPi   float32 = 1.57079633
	)
	q := int32(x * invTwoPi)
	r := x - float32(q)*twoPi
	if r > pi {
		r -= twoPi
	}
	if r < -pi {
		r += twoPi
	}
	if r > halfPi {
		r = pi - r
	} else if r < -halfPi {
		r = -pi - r
	}
	r2 := r * r
	return r * (1.0 + r2*(-0.166666567+r2*(0.008333025-r2*0.000198074)))
}

func gosxCosf(x float32) float32 {
	return gosxSinf(x + 1.57079633)
}

func mat4MulSlice(out, a, b []float32) {
	_ = out[15]
	_ = a[15]
	_ = b[15]
	a0, a1, a2, a3 := a[0], a[1], a[2], a[3]
	a4, a5, a6, a7 := a[4], a[5], a[6], a[7]
	a8, a9, a10, a11 := a[8], a[9], a[10], a[11]
	a12, a13, a14, a15 := a[12], a[13], a[14], a[15]

	for col := 0; col < 4; col++ {
		bo := col * 4
		b0, b1, b2, b3 := b[bo], b[bo+1], b[bo+2], b[bo+3]
		out[bo+0] = (a0*b0 + a4*b1) + (a8*b2 + a12*b3)
		out[bo+1] = (a1*b0 + a5*b1) + (a9*b2 + a13*b3)
		out[bo+2] = (a2*b0 + a6*b1) + (a10*b2 + a14*b3)
		out[bo+3] = (a3*b0 + a7*b1) + (a11*b2 + a15*b3)
	}
}
