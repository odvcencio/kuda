package scene3d

import (
	"fmt"

	"github.com/odvcencio/kuda/std/gfx3d"
)

// MetalBufferBinding describes a UMA storageModeShared buffer binding for Apple Metal.
type MetalBufferBinding struct {
	Index       int
	Label       string
	StorageMode string // "MTLResourceStorageModeShared" (zero-copy Apple Silicon UMA)
	ByteSize    uint32
	ZeroDriftOK bool
}

// MetalPlan packages the std/gfx3d MSL shader and verified uniform layout bindings
// consumed by macOS/iOS native Metal hosts (e.g. CAMetalLayer).
type MetalPlan struct {
	ProgramName string
	MSLSource   string
	ShaderHash  string
	Bindings    []MetalBufferBinding
	Layouts     []gfx3d.LayoutReport
	DrawCalls   int
	Triangles   int
}

// BuildMetalPlan emits the Apple Metal shader and UMA storageModeShared buffer layout
// for s using std/gfx3d's zero-drift parity gate. Works on every OS/arch (pure Go).
func BuildMetalPlan(s *Scene) (*MetalPlan, error) {
	if s == nil {
		return nil, fmt.Errorf("scene3d: nil scene")
	}
	bundle, err := gfx3d.CompileShader(DefaultShaderProgram(), gfx3d.TargetMSL)
	if err != nil {
		return nil, err
	}
	art := bundle.Artifacts[gfx3d.TargetMSL]
	if len(bundle.Layouts) < 2 {
		return nil, fmt.Errorf("scene3d: expected FrameUniforms and MaterialUniforms layouts")
	}
	draws, tris := 0, 0
	for _, obj := range s.Objects {
		if !obj.Visible || len(obj.Mesh.Vertices) == 0 {
			continue
		}
		draws++
		tris += obj.Mesh.TriangleCount()
	}
	return &MetalPlan{
		ProgramName: bundle.Name,
		MSLSource:   art.Source,
		ShaderHash:  art.SHA256,
		Bindings: []MetalBufferBinding{
			{
				Index:       0,
				Label:       "FrameUniforms (UniformSlab)",
				StorageMode: "MTLResourceStorageModeShared",
				ByteSize:    bundle.Layouts[0].MetalSize,
				ZeroDriftOK: bundle.Layouts[0].ZeroDriftOK,
			},
			{
				Index:       1,
				Label:       "MaterialUniforms (MaterialPBR)",
				StorageMode: "MTLResourceStorageModeShared",
				ByteSize:    bundle.Layouts[1].MetalSize,
				ZeroDriftOK: bundle.Layouts[1].ZeroDriftOK,
			},
		},
		Layouts:   bundle.Layouts,
		DrawCalls: draws,
		Triangles: tris,
	}, nil
}
