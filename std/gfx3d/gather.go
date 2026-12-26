package gfx3d

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// GatherTexFormat specifies a WebGL2 float color attachment format for gather lowering.
type GatherTexFormat string

const (
	GatherRGBA32F GatherTexFormat = "RGBA32F" // 16 bytes/pixel
	GatherRGBA16F GatherTexFormat = "RGBA16F" // 8 bytes/pixel
)

// GatherOutput describes one texture attachment written by a gather-compatible kernel.
type GatherOutput struct {
	Name   string          `json:"name"`
	Type   ShaderType      `json:"type"` // STFloat, STVec2f, or STVec4f
	Format GatherTexFormat `json:"format,omitempty"`
	Expr   string          `json:"expr"` // GLSL ES 3.00 expression evaluated using linear index `kd_gid`
}

// ComputeKernelIR describes a Kuda compute kernel for Elio's 6-rule WebGL2 gather analysis.
type ComputeKernelIR struct {
	Name          string           `json:"name"`
	WorkgroupSize uint32           `json:"workgroup_size"`
	Uniforms      []UniformField   `json:"uniforms,omitempty"`
	Reads         []string         `json:"reads,omitempty"`
	Outputs       []GatherOutput   `json:"outputs"`
	UsesSharedMem bool             `json:"uses_shared_mem,omitempty"`
	UsesBarriers  bool             `json:"uses_barriers,omitempty"`
	UsesAtomics   bool             `json:"uses_atomics,omitempty"`
	WritesNonGID  bool             `json:"writes_non_gid,omitempty"` // true if writing index != gid.x
	HasAliasedRW  bool             `json:"has_aliased_rw,omitempty"` // true if any output is also read
}

// GatherDiagnostic identifies a specific violated Elio gather-profile rule.
type GatherDiagnostic struct {
	Rule    int    `json:"rule"` // 1..6
	Message string `json:"message"`
}

func (d GatherDiagnostic) String() string {
	return fmt.Sprintf("gather rule %d: %s", d.Rule, d.Message)
}

// GatherLayout describes how a WebGL2 host binds textures and uniforms for a gather pass,
// or specifies the Kuda CPU fallback when a kernel fails CheckGather.
type GatherLayout struct {
	Kernel          string             `json:"kernel"`
	Qualifies       bool               `json:"qualifies"`
	Backend         string             `json:"backend"` // "webgl2-gather-fragment" or "kuda-cpu-wasm32-simd128"
	BytesPerPixel   int                `json:"bytes_per_pixel"`
	ReadTextures    []string           `json:"read_textures,omitempty"`
	OutputTargets   []string           `json:"output_targets,omitempty"`
	FragmentShader  string             `json:"fragment_shader,omitempty"`
	SHA256          string             `json:"sha256,omitempty"`
	Diagnostics     []GatherDiagnostic `json:"diagnostics,omitempty"`
}

// CheckGather enforces Elio's 6-rule gather profile:
//  1. No workgroup/shared memory
//  2. No barriers
//  3. No atomics
//  4. gid.x-only writes, no read-write aliasing of any output buffer
//  5. <= 4 outputs of f32/vec2/vec4 totaling <= 32 bytes/pixel (RGBA32F/RGBA16F)
//  6. std140-safe uniform fields with zero WGSL/GLSL/MSL reserved keyword collisions
func CheckGather(k ComputeKernelIR) (diags []GatherDiagnostic, bytesPerPixel int) {
	if err := CheckShaderIdentifier(k.Name); err != nil {
		diags = append(diags, GatherDiagnostic{Rule: 6, Message: fmt.Sprintf("kernel name: %v", err)})
	}
	if k.UsesSharedMem {
		diags = append(diags, GatherDiagnostic{Rule: 1, Message: "uses workgroup/shared memory (route to Kuda wasm32+simd128 / ftlc -O3)"})
	}
	if k.UsesBarriers {
		diags = append(diags, GatherDiagnostic{Rule: 2, Message: "uses workgroup/storage barrier (route to Kuda wasm32+simd128 / ftlc -O3)"})
	}
	if k.UsesAtomics {
		diags = append(diags, GatherDiagnostic{Rule: 3, Message: "uses atomic operations (route to Kuda wasm32+simd128 / ftlc -O3)"})
	}
	if k.WritesNonGID {
		diags = append(diags, GatherDiagnostic{Rule: 4, Message: "writes non-gid.x scatter index (not a gather kernel)"})
	}

	readSet := make(map[string]bool, len(k.Reads))
	for _, r := range k.Reads {
		if err := CheckShaderIdentifier(r); err != nil {
			diags = append(diags, GatherDiagnostic{Rule: 6, Message: fmt.Sprintf("read buffer %q: %v", r, err)})
		}
		readSet[r] = true
	}
	if k.HasAliasedRW {
		diags = append(diags, GatherDiagnostic{Rule: 4, Message: "read-write aliasing of output buffer forbidden in WebGL2 feedback loop"})
	}
	if len(k.Outputs) == 0 || len(k.Outputs) > 4 {
		diags = append(diags, GatherDiagnostic{Rule: 5, Message: fmt.Sprintf("expected 1..4 outputs, got %d", len(k.Outputs))})
	}
	for _, o := range k.Outputs {
		if err := CheckShaderIdentifier(o.Name); err != nil {
			diags = append(diags, GatherDiagnostic{Rule: 6, Message: fmt.Sprintf("output %q: %v", o.Name, err)})
		}
		if readSet[o.Name] {
			diags = append(diags, GatherDiagnostic{Rule: 4, Message: fmt.Sprintf("output %q is also read (WebGL2 forbids feedback aliasing)", o.Name)})
		}
		switch o.Type {
		case STFloat, STVec2f, STVec4f:
		default:
			diags = append(diags, GatherDiagnostic{Rule: 5, Message: fmt.Sprintf("output %q type %s not allowed (must be f32, vec2, or vec4)", o.Name, o.Type.glslType())})
		}
		if o.Format == GatherRGBA16F {
			bytesPerPixel += 8
		} else {
			bytesPerPixel += 16
		}
	}
	if bytesPerPixel > 32 {
		diags = append(diags, GatherDiagnostic{Rule: 5, Message: fmt.Sprintf("total output bandwidth %d bytes/pixel exceeds WebGL2 32-byte limit", bytesPerPixel)})
	}
	if len(k.Uniforms) > 0 {
		spec := UniformBlockSpec{Name: "GatherUniforms", Fields: k.Uniforms}
		if _, err := VerifyUniformParity(spec); err != nil {
			diags = append(diags, GatherDiagnostic{Rule: 6, Message: err.Error()})
		}
	}
	return diags, bytesPerPixel
}

// LowerGatherKernel validates k against Elio's 6-rule gather profile.
// Qualifying kernels emit a #version 300 es fullscreen fragment shader reading
// `texelFetch(src_tex, ivec2(int(i % src_w), int(i / src_w)), 0)`.
// Non-qualifying kernels cleanly return Qualifies=false with Backend="kuda-cpu-wasm32-simd128".
func LowerGatherKernel(k ComputeKernelIR) GatherLayout {
	diags, bpp := CheckGather(k)
	if len(diags) > 0 {
		return GatherLayout{
			Kernel:        k.Name,
			Qualifies:     false,
			Backend:       "kuda-cpu-wasm32-simd128",
			BytesPerPixel: bpp,
			Diagnostics:   diags,
		}
	}

	var b strings.Builder
	b.WriteString("#version 300 es\nprecision highp float;\nprecision highp int;\n\n")
	b.WriteString("uniform uint kd_out_width;\n")
	for _, r := range k.Reads {
		fmt.Fprintf(&b, "uniform sampler2D %s;\n", r)
		fmt.Fprintf(&b, "uniform uint %s_w;\n", r)
	}
	if len(k.Uniforms) > 0 {
		b.WriteString("\nlayout(std140) uniform GatherUniforms {\n")
		for _, f := range k.Uniforms {
			fmt.Fprintf(&b, "  %s %s;\n", f.Type.glslType(), f.Name)
		}
		b.WriteString("} u_gather;\n")
	}
	b.WriteString("\n")
	outNames := make([]string, 0, len(k.Outputs))
	for i, o := range k.Outputs {
		fmt.Fprintf(&b, "layout(location = %d) out vec4 %s;\n", i, o.Name)
		outNames = append(outNames, o.Name)
	}
	b.WriteString(`
vec4 kd_fetch(sampler2D src_tex, uint src_w, uint i) {
  return texelFetch(src_tex, ivec2(int(i % src_w), int(i / src_w)), 0);
}

void main() {
  uint kd_gid = uint(gl_FragCoord.y) * kd_out_width + uint(gl_FragCoord.x);
`)
	for _, o := range k.Outputs {
		expr := strings.TrimSpace(o.Expr)
		if expr == "" {
			if len(k.Reads) > 0 {
				expr = fmt.Sprintf("kd_fetch(%s, %s_w, kd_gid)", k.Reads[0], k.Reads[0])
			} else {
				expr = "vec4(0.0)"
			}
		}
		switch o.Type {
		case STFloat:
			fmt.Fprintf(&b, "  %s = vec4(%s, 0.0, 0.0, 1.0);\n", o.Name, expr)
		case STVec2f:
			fmt.Fprintf(&b, "  %s = vec4(%s, 0.0, 1.0);\n", o.Name, expr)
		default:
			fmt.Fprintf(&b, "  %s = %s;\n", o.Name, expr)
		}
	}
	b.WriteString("}\n")

	src := b.String()
	sum := sha256.Sum256([]byte(src))
	return GatherLayout{
		Kernel:         k.Name,
		Qualifies:      true,
		Backend:        "webgl2-gather-fragment",
		BytesPerPixel:  bpp,
		ReadTextures:   append([]string(nil), k.Reads...),
		OutputTargets:  outNames,
		FragmentShader: src,
		SHA256:         hex.EncodeToString(sum[:]),
	}
}
