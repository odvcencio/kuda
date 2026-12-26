package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/odvcencio/kuda/scene3d"
)

type sceneRenderReport struct {
	Backend      string  `json:"backend"`
	Device       string  `json:"device"`
	DriverInfo   string  `json:"driver_info,omitempty"`
	Width        int     `json:"width"`
	Height       int     `json:"height"`
	FrameTimeMs  float64 `json:"frame_time_ms"`
	DrawCalls    int     `json:"draw_calls"`
	Triangles    int     `json:"triangles"`
	LitPixels    int     `json:"lit_pixels"`
	TotalPixels  int     `json:"total_pixels"`
	LitPct       float64 `json:"lit_pct"`
	SHA256       string  `json:"sha256"`
	Output       string  `json:"output,omitempty"`
	ShaderBundle string  `json:"shader_bundle_hash,omitempty"`
	FrameGraph   string  `json:"frame_graph_digest,omitempty"`
	Gather       string  `json:"gather_backend,omitempty"`
}

func cmdSceneRender(args []string) error {
	fs := flag.NewFlagSet("scene-render", flag.ContinueOnError)
	backendStr := fs.String("backend", "auto", "render backend: auto, vulkan, metal, browser, mock")
	width := fs.Int("width", 256, "viewport width in pixels")
	height := fs.Int("height", 256, "viewport height in pixels")
	outPath := fs.String("o", "", "output PPM image path (or bundle directory for --backend=browser)")
	asJSON := fs.Bool("json", false, "emit machine-readable JSON telemetry")

	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected positional argument %q", fs.Arg(0))
	}
	if *width <= 0 || *height <= 0 {
		return fmt.Errorf("width and height must be positive (got %dx%d)", *width, *height)
	}

	var backend scene3d.Backend
	switch strings.ToLower(strings.TrimSpace(*backendStr)) {
	case "auto":
		backend = scene3d.BackendAuto
	case "vulkan":
		backend = scene3d.BackendVulkan
	case "metal":
		backend = scene3d.BackendMetal
	case "browser":
		backend = scene3d.BackendBrowser
	case "mock":
		backend = scene3d.BackendMock
	default:
		return fmt.Errorf("unknown --backend=%q (expected auto, vulkan, metal, browser, or mock)", *backendStr)
	}

	scene := scene3d.BuildDefaultDemoScene()

	frame, err := scene3d.Render(scene, scene3d.RenderOptions{
		Backend: backend,
		Width:   *width,
		Height:  *height,
	})
	if err != nil {
		return err
	}

	totalPixels := frame.Width * frame.Height
	rep := sceneRenderReport{
		Backend:     string(frame.Backend),
		Device:      frame.DeviceName,
		DriverInfo:  frame.DriverInfo,
		Width:       frame.Width,
		Height:      frame.Height,
		FrameTimeMs: frame.FrameTimeMs,
		DrawCalls:   frame.DrawCalls,
		Triangles:   frame.Triangles,
		LitPixels:   frame.LitPixels,
		TotalPixels: totalPixels,
		LitPct:      100.0 * float64(frame.LitPixels) / float64(totalPixels),
		SHA256:      frame.SHA256,
		Output:      *outPath,
	}

	if frame.Backend == scene3d.BackendBrowser {
		plan, err := scene3d.BuildBrowserPlan(scene, *width, *height)
		if err != nil {
			return err
		}
		rep.ShaderBundle = plan.ShaderBundleHash
		rep.FrameGraph = plan.FrameGraphDigest
		rep.Gather = plan.GatherBackend
		if *outPath != "" {
			if err := os.MkdirAll(*outPath, 0o755); err != nil {
				return fmt.Errorf("mkdir %s: %w", *outPath, err)
			}
			manifest, err := json.MarshalIndent(map[string]any{
				"schema":             "kuda.scene3d.browser.v1",
				"width":              plan.Width,
				"height":             plan.Height,
				"draw_calls":         plan.DrawCalls,
				"triangles":          plan.Triangles,
				"shader_bundle_hash": plan.ShaderBundleHash,
				"frame_graph_digest": plan.FrameGraphDigest,
				"gather_backend":     plan.GatherBackend,
				"vertex_bytes":       len(plan.VertexBytes),
				"uniform_bytes":      len(plan.UniformBytes),
				"material_bytes":     len(plan.MaterialBytes),
				"command_bytes":      len(plan.CommandStream),
				"command_sha256":     frame.SHA256,
			}, "", "  ")
			if err != nil {
				return err
			}
			files := map[string][]byte{
				"scene.wgsl":       []byte(plan.WGSL),
				"scene.vert.glsl":  []byte(plan.GLSL300ESVertex),
				"scene.frag.glsl":  []byte(plan.GLSL300ESFragment),
				"gather.frag.glsl": []byte(plan.GatherShader),
				"vertices.bin":     plan.VertexBytes,
				"uniforms.bin":     plan.UniformBytes,
				"materials.bin":    plan.MaterialBytes,
				"cmd.bin":          plan.CommandStream,
				"manifest.json":    append(manifest, '\n'),
			}
			for name, data := range files {
				if err := os.WriteFile(filepath.Join(*outPath, name), data, 0o644); err != nil {
					return fmt.Errorf("write %s: %w", name, err)
				}
			}
		}
	} else if *outPath != "" {
		if err := os.MkdirAll(filepath.Dir(*outPath), 0o755); err != nil {
			return fmt.Errorf("mkdir %s: %w", filepath.Dir(*outPath), err)
		}
		if err := scene3d.WritePPM(*outPath, frame.Width, frame.Height, frame.Pixels); err != nil {
			return err
		}
	}

	if *asJSON {
		raw, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}

	fmt.Printf("scene-render backend=%s %dx%d frame=%.2f ms draws=%d tris=%d\n",
		rep.Backend, rep.Width, rep.Height, rep.FrameTimeMs, rep.DrawCalls, rep.Triangles)
	fmt.Printf("  device:  %s\n", rep.Device)
	if rep.DriverInfo != "" {
		fmt.Printf("  driver:  %s\n", rep.DriverInfo)
	}
	if frame.Backend == scene3d.BackendBrowser {
		fmt.Printf("  gather:  %s fg=%s shader=%s\n", rep.Gather, rep.FrameGraph[:12], rep.ShaderBundle[:12])
	} else {
		fmt.Printf("  pixels:  lit=%d/%d (%.1f%%)\n", rep.LitPixels, rep.TotalPixels, rep.LitPct)
	}
	fmt.Printf("  sha256:  %s\n", rep.SHA256)
	if rep.Output != "" {
		fmt.Printf("  output:  %s\n", rep.Output)
	}
	return nil
}
