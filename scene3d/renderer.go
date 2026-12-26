package scene3d

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"time"

	"github.com/odvcencio/kuda/std/gfx3d"
)

// Backend selects the rendering backend for a Scene.
type Backend string

const (
	BackendAuto    Backend = "auto"    // Vulkan on Linux -> Metal on macOS -> Mock fallback
	BackendVulkan  Backend = "vulkan"  // Direct native Vulkan 1.3 (CGO_ENABLED=0)
	BackendMetal   Backend = "metal"   // Apple Metal (macOS / iOS)
	BackendBrowser Backend = "browser" // WebGPU/WebGL2 Plan 9 /gpu stream + WASM
	BackendMock    Backend = "mock"    // Hermetic deterministic GPU-free verifier
)

// SurfaceKind identifies a native windowing surface handle for swapchain presentation.
type SurfaceKind uint8

const (
	SurfaceOffscreen SurfaceKind = iota
	SurfaceWayland
	SurfaceX11
	SurfaceWin32
	SurfaceCAMetalLayer
)

// SurfaceHandle abstracts a native OS window handle (e.g. from scry / gosx-native).
type SurfaceHandle struct {
	Kind    SurfaceKind
	Display uintptr
	Window  uintptr
	Width   int
	Height  int
}

// ErrVulkanUnavailable is returned on platforms or environments without libvulkan.so.1.
var ErrVulkanUnavailable = errors.New("scene3d: native Vulkan backend unavailable")

// ErrMetalUnavailable is returned on non-Darwin platforms without Apple Metal.
var ErrMetalUnavailable = errors.New("scene3d: native Metal backend unavailable")

// RenderOptions configures one offscreen or surface render invocation.
type RenderOptions struct {
	Backend Backend
	Width   int
	Height  int
	Surface SurfaceHandle
}

// RenderFrame captures pixels, device telemetry, and deterministic hashes from one render.
type RenderFrame struct {
	Backend     Backend
	DeviceName  string
	DriverInfo  string
	Width       int
	Height      int
	Pixels      []byte // RGBA8, length = Width * Height * 4
	FrameTimeMs float64
	DrawCalls   int
	Triangles   int
	LitPixels   int
	SHA256      string
}

// Render executes one frame of s on the requested backend.
func Render(s *Scene, opts RenderOptions) (*RenderFrame, error) {
	if s == nil {
		return nil, errors.New("scene3d: nil scene")
	}
	w, h := opts.Width, opts.Height
	if w <= 0 {
		w = 256
	}
	if h <= 0 {
		h = 256
	}
	backend := opts.Backend
	if backend == "" {
		backend = BackendAuto
	}
	switch backend {
	case BackendAuto:
		if VulkanAvailable() {
			return renderVulkanOffscreen(s, w, h)
		}
		if f, err := renderMetalOffscreen(s, w, h); err == nil {
			return f, nil
		}
		return renderMockOffscreen(s, w, h)
	case BackendVulkan:
		return renderVulkanOffscreen(s, w, h)
	case BackendMetal:
		return renderMetalOffscreen(s, w, h)
	case BackendBrowser:
		return renderBrowserPlanFrame(s, w, h)
	case BackendMock:
		return renderMockOffscreen(s, w, h)
	default:
		return nil, fmt.Errorf("scene3d: unknown backend %q", backend)
	}
}

// RenderToRGBA renders s using BackendAuto and returns the RGBA8 pixel buffer plus telemetry.
func (s *Scene) RenderToRGBA(width, height int) (*RenderFrame, error) {
	return Render(s, RenderOptions{Backend: BackendAuto, Width: width, Height: height})
}

// CountLitPixels counts pixels whose RGB differs from the clear color by more than tol (0..255).
func CountLitPixels(pixels []byte, clear [4]float32, tol int) int {
	cr := int(math.Round(float64(clear[0]) * 255.0))
	cg := int(math.Round(float64(clear[1]) * 255.0))
	cb := int(math.Round(float64(clear[2]) * 255.0))
	lit := 0
	for i := 0; i+3 < len(pixels); i += 4 {
		dr := int(pixels[i]) - cr
		if dr < 0 {
			dr = -dr
		}
		dg := int(pixels[i+1]) - cg
		if dg < 0 {
			dg = -dg
		}
		db := int(pixels[i+2]) - cb
		if db < 0 {
			db = -db
		}
		if dr > tol || dg > tol || db > tol {
			lit++
		}
	}
	return lit
}

// WritePPM writes an RGBA8 framebuffer as a binary P6 PPM image file.
func WritePPM(path string, width, height int, rgba []byte) error {
	if width <= 0 || height <= 0 || len(rgba) < width*height*4 {
		return fmt.Errorf("scene3d: invalid RGBA buffer (%dx%d, len=%d)", width, height, len(rgba))
	}
	hdr := fmt.Sprintf("P6\n%d %d\n255\n", width, height)
	out := make([]byte, len(hdr)+width*height*3)
	copy(out, hdr)
	di := len(hdr)
	for i := 0; i < width*height*4; i += 4 {
		out[di] = rgba[i]
		out[di+1] = rgba[i+1]
		out[di+2] = rgba[i+2]
		di += 3
	}
	return os.WriteFile(path, out, 0o644)
}

func finalizeFrame(f *RenderFrame, clear [4]float32) *RenderFrame {
	f.LitPixels = CountLitPixels(f.Pixels, clear, 8)
	sum := sha256.Sum256(f.Pixels)
	f.SHA256 = hex.EncodeToString(sum[:])
	return f
}

func packRGBA8(c [4]float32) uint32 {
	clamp := func(x float32) uint32 {
		if x <= 0 {
			return 0
		}
		if x >= 1 {
			return 255
		}
		return uint32(math.Round(float64(x) * 255.0))
	}
	return clamp(c[0]) | (clamp(c[1]) << 8) | (clamp(c[2]) << 16) | (clamp(c[3]) << 24)
}

// renderMockOffscreen verifies the Plan 9 /gpu command stream hermetically without hardware.
func renderMockOffscreen(s *Scene, width, height int) (*RenderFrame, error) {
	t0 := time.Now()
	s.Graph.UpdateWorldMatrices()
	vp, _ := s.Camera.ViewProjection(float32(width) / float32(height))
	var enc gfx3d.GPUCommandEncoder
	enc.BeginRenderPass(1, 0, packRGBA8(s.ClearColor))
	enc.SetPipeline(2)
	draws, tris := 0, 0
	for _, obj := range s.Objects {
		if !obj.Visible || len(obj.Mesh.Vertices) == 0 {
			continue
		}
		_ = s.buildFrameUniform(obj, vp)
		enc.SetBindGroup(0, 3)
		enc.SetVertexBuffer(0, 4, 0, uint32(len(obj.Mesh.Vertices)*32))
		enc.Draw(uint32(len(obj.Mesh.Vertices)), 1, 0, 0)
		draws++
		tris += obj.Mesh.TriangleCount()
	}
	enc.EndPass()
	enc.Submit()

	var mock gfx3d.MockGPU
	if _, err := mock.Execute(enc.Bytes()); err != nil {
		return nil, err
	}
	stream := enc.Bytes()
	pixels := make([]byte, width*height*4)
	cr := byte(math.Round(float64(s.ClearColor[0]) * 255.0))
	cg := byte(math.Round(float64(s.ClearColor[1]) * 255.0))
	cb := byte(math.Round(float64(s.ClearColor[2]) * 255.0))
	for i := 0; i < len(pixels); i += 4 {
		pixels[i], pixels[i+1], pixels[i+2], pixels[i+3] = cr, cg, cb, 255
	}
	f := &RenderFrame{
		Backend:     BackendMock,
		DeviceName:  "MockGPU (Plan 9 /gpu command verifier)",
		DriverInfo:  fmt.Sprintf("stream_bytes=%d ops=%d", len(stream), len(mock.Records)),
		Width:       width,
		Height:      height,
		Pixels:      pixels,
		FrameTimeMs: float64(time.Since(t0).Microseconds()) / 1000.0,
		DrawCalls:   draws,
		Triangles:   tris,
	}
	return finalizeFrame(f, s.ClearColor), nil
}

func renderBrowserPlanFrame(s *Scene, width, height int) (*RenderFrame, error) {
	t0 := time.Now()
	plan, err := BuildBrowserPlan(s, width, height)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(plan.CommandStream)
	f := &RenderFrame{
		Backend:     BackendBrowser,
		DeviceName:  "Browser WebGPU/WebGL2 Plan 9 /gpu",
		DriverInfo:  fmt.Sprintf("wgsl=%dB glsl300es_frag=%dB cmd=%dB fg=%s", len(plan.WGSL), len(plan.GLSL300ESFragment), len(plan.CommandStream), plan.FrameGraphDigest[:12]),
		Width:       width,
		Height:      height,
		FrameTimeMs: float64(time.Since(t0).Microseconds()) / 1000.0,
		DrawCalls:   plan.DrawCalls,
		Triangles:   plan.Triangles,
		SHA256:      hex.EncodeToString(sum[:]),
	}
	return f, nil
}
