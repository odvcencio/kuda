// Package scene3d provides Kuda's standalone, retained 3D scene engine targeting
// native GPUs directly (Vulkan 1.3 SPIR-V on Linux, Apple Metal MSL on macOS,
// zero WebView, zero JS engine) as well as browsers (WebGPU/WebGL2 via
// freestanding wasm32+simd128 and Plan 9 /gpu binary command streams).
//
// scene3d builds on github.com/odvcencio/kuda/std/gfx3d and has zero
// dependency on std/web.
package scene3d

import (
	"math"

	"github.com/odvcencio/kuda/std/gfx3d"
)

// Camera wraps perspective camera parameters for WebGPU [0,1] and Vulkan clip depth.
type Camera struct {
	gfx3d.Camera
}

// DefaultCamera returns a right-handed perspective camera framed on the origin.
func DefaultCamera(aspect float32) Camera {
	if aspect <= 0 {
		aspect = 1.0
	}
	return Camera{
		Camera: gfx3d.Camera{
			Eye:    gfx3d.Vec3f{X: 3.1, Y: 2.35, Z: 4.15},
			Target: gfx3d.Vec3f{X: 0, Y: 0.25, Z: 0},
			Up:     gfx3d.Vec3f{X: 0, Y: 1, Z: 0},
			FovY:   float32(46.0 * math.Pi / 180.0),
			Aspect: aspect,
			Near:   0.1,
			Far:    100.0,
		},
	}
}

// LookAt updates camera Eye, Target, and Up vectors.
func (c *Camera) LookAt(eye, target, up gfx3d.Vec3f) {
	c.Eye = eye
	c.Target = target
	c.Up = up
}

// ViewProjection returns the WebGPU [0,1] view-projection matrix and its 6 frustum planes.
func (c Camera) ViewProjection(aspect float32) (gfx3d.Mat4f, gfx3d.Frustum) {
	cc := c.Camera
	if aspect > 0 {
		cc.Aspect = aspect
	}
	if cc.Aspect <= 0 {
		cc.Aspect = 1.0
	}
	return cc.ExtractFrustum()
}

// VulkanViewProjection returns the [0,1] view-projection matrix with Y flipped
// for Vulkan NDC (where +Y points down in framebuffer space).
func (c Camera) VulkanViewProjection(aspect float32) (gfx3d.Mat4f, gfx3d.Frustum) {
	vp, fr := c.ViewProjection(aspect)
	vp[1] = -vp[1]
	vp[5] = -vp[5]
	vp[9] = -vp[9]
	vp[13] = -vp[13]
	return vp, fr
}
