package gfx3d

import (
	"fmt"
	"slices"
)

// WebGPUState supplies the pipeline information that cannot be inferred from
// strides or shader entry points. The manifest owns a sealed copy.
type WebGPUState struct {
	VertexBuffers []WebGPUVertexLayout // one layout per VertexStrides entry
	BindGroups    [][]WebGPUBinding    // indexed by group, empty for automatic layout
	DepthCompare  uint32               // CompareDisabled selects an unconditional test
	DepthWrite    bool
	Blend         []string // per color target: "", "alpha", "premultiplied" or "additive"
	CullMode      string   // "", "none", "front" or "back"
}

type WebGPUVertexLayout struct {
	Instance   bool
	Attributes []WebGPUVertexAttribute
}

// WebGPUVertexAttribute uses WebGPU format names and a byte offset.
type WebGPUVertexAttribute struct {
	Location, Offset uint32
	Format           string
}

// WebGPUBinding uses a GpuBinding kind and WebGPU shader visibility bits.
// Texture views and samplers in explicit layouts are sampled 2D floats and
// filtering samplers. Use automatic layout for other shader-reflected types.
type WebGPUBinding struct {
	Binding, Kind, Visibility uint32
	Dynamic                   bool
}

const (
	WebGPUVertex uint32 = 1 << iota
	WebGPUFragment
	WebGPUCompute
)

func (s *WebGPUState) clone() *WebGPUState {
	if s == nil {
		return nil
	}
	c := *s
	c.VertexBuffers = slices.Clone(s.VertexBuffers)
	for i, v := range s.VertexBuffers {
		c.VertexBuffers[i].Attributes = slices.Clone(v.Attributes)
	}
	c.BindGroups = slices.Clone(s.BindGroups)
	for i, g := range s.BindGroups {
		c.BindGroups[i] = slices.Clone(g)
	}
	c.Blend = slices.Clone(s.Blend)
	return &c
}

// Restrict the manifest to portable WebGPU vertex formats.
func vertexFormatSize(f string) uint32 {
	switch f {
	case "uint8x2", "sint8x2", "unorm8x2", "snorm8x2":
		return 2
	case "float32", "uint32", "sint32", "float16x2", "uint16x2", "sint16x2", "unorm16x2", "snorm16x2", "uint8x4", "sint8x4", "unorm8x4", "snorm8x4":
		return 4
	case "float32x2", "uint32x2", "sint32x2", "float16x4", "uint16x4", "sint16x4", "unorm16x4", "snorm16x4":
		return 8
	case "float32x3", "uint32x3", "sint32x3":
		return 12
	case "float32x4", "uint32x4", "sint32x4":
		return 16
	}
	return 0
}

func (p PipelineDescriptor) validateWebGPU() error {
	s := p.WebGPU
	if p.Kind == 1 && (p.ComputeEntry == "" || len(p.VertexStrides)+len(p.ColorFormats) != 0 || p.DepthFormat != 0 || s.CullMode != "") {
		return fmt.Errorf("invalid compute state")
	}
	if p.Kind == 0 && (p.VertexEntry == "" || len(p.ColorFormats) != 0 && p.FragmentEntry == "") {
		return fmt.Errorf("missing render entry point")
	}
	if len(s.VertexBuffers) != len(p.VertexStrides) {
		return fmt.Errorf("missing vertex layout or stride")
	}
	locations := map[uint32]bool{}
	for i, buf := range s.VertexBuffers {
		if len(buf.Attributes) == 0 {
			return fmt.Errorf("empty vertex layout")
		}
		for _, a := range buf.Attributes {
			n := vertexFormatSize(a.Format)
			if n == 0 || a.Offset%min(n, 4) != 0 || !inGPU(a.Offset, n, p.VertexStrides[i]) || locations[a.Location] {
				return fmt.Errorf("invalid vertex attribute at location %d", a.Location)
			}
			locations[a.Location] = true
		}
	}
	if s.DepthCompare > CompareAlways || p.DepthFormat == 0 && (s.DepthCompare != 0 || s.DepthWrite) {
		return fmt.Errorf("invalid depth state")
	}
	if s.CullMode != "" && s.CullMode != "none" && s.CullMode != "back" && s.CullMode != "front" {
		return fmt.Errorf("invalid cull mode")
	}
	if len(s.Blend) != 0 && len(s.Blend) != len(p.ColorFormats) {
		return fmt.Errorf("wrong blend target count")
	}
	for i, mode := range s.Blend {
		if mode != "" && (p.ColorFormats[i] == GpuFormatR32Uint || mode != "alpha" && mode != "premultiplied" && mode != "additive") {
			return fmt.Errorf("invalid blend mode")
		}
	}
	if len(s.BindGroups) == 0 {
		return nil
	}
	stages := WebGPUVertex | WebGPUFragment
	if p.Kind == 1 {
		stages = WebGPUCompute
	}
	buffers := map[[2]uint32]bool{}
	for i, g := range s.BindGroups {
		for j, e := range g {
			if j != 0 && e.Binding <= g[j-1].Binding || e.Visibility == 0 || e.Visibility&^stages != 0 || e.Dynamic && e.Kind != GpuBindingUniform ||
				e.Kind < GpuBindingUniform || e.Kind > GpuBindingSampler || e.Kind == GpuBindingStorage && e.Visibility&WebGPUVertex != 0 {
				return fmt.Errorf("invalid layout at group %d binding %d", i, e.Binding)
			}
			if e.Kind <= GpuBindingStorage {
				buffers[[2]uint32{uint32(i), e.Binding}] = true
			}
		}
	}
	for _, size := range p.MinBindingSizes {
		if !buffers[[2]uint32{size.Group, size.Binding}] {
			return fmt.Errorf("minimum size for missing buffer binding")
		}
	}
	return nil
}

func (s *WebGPUState) seal(put func(uint32), str func(string)) {
	flag := func(b bool) {
		if b {
			put(1)
		} else {
			put(0)
		}
	}
	put(uint32(len(s.VertexBuffers)))
	for _, v := range s.VertexBuffers {
		flag(v.Instance)
		put(uint32(len(v.Attributes)))
		for _, a := range v.Attributes {
			put(a.Location)
			put(a.Offset)
			str(a.Format)
		}
	}
	put(uint32(len(s.BindGroups)))
	for _, g := range s.BindGroups {
		put(uint32(len(g)))
		for _, e := range g {
			put(e.Binding)
			put(e.Kind)
			put(e.Visibility)
			flag(e.Dynamic)
		}
	}
	put(s.DepthCompare)
	flag(s.DepthWrite)
	put(uint32(len(s.Blend)))
	for _, mode := range s.Blend {
		str(mode)
	}
	str(s.CullMode)
}
