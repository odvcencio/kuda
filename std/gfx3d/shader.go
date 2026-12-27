package gfx3d

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"unsafe"
)

// ShaderTarget identifies a GPU shader dialect emitted by std/gfx3d.
type ShaderTarget string

const (
	TargetWGSL      ShaderTarget = "wgsl"      // WebGPU (browser & desktop wgpu)
	TargetGLSL300ES ShaderTarget = "glsl300es" // WebGL2 / GLES 3.00
	TargetGLSL450   ShaderTarget = "glsl450"   // Vulkan / Desktop GL 4.50
	TargetMSL       ShaderTarget = "msl"       // Apple Metal (macOS / iOS)
)

// AllShaderTargets returns every supported shader target in deterministic order.
func AllShaderTargets() []ShaderTarget {
	return []ShaderTarget{TargetWGSL, TargetGLSL300ES, TargetGLSL450, TargetMSL}
}

// ShaderModuleFlag selects opt-in tree-shaken shader subsystems (Selena module pattern).
type ShaderModuleFlag uint32

const (
	ModLighting         ShaderModuleFlag = 1 << iota // GGX PBR directional + hemisphere IBL lighting
	ModCinema                                        // ACES Filmic tonemapping + vignette / film grain
	ModInstancing                                    // browser instance transform at locations 3..6
	ModInstanceColor                                 // optional RGBA at location 7, requires ModInstancing
	ModBaseColorTexture                              // WGSL material group 1: 2D view at binding 1, sampler at 2
	ModSkinning                                      // WGSL frame group 0: vertex influences at 1, joint matrices at 2
	ModFresnel                                       // WGSL two-sided Fresnel tint, opacity and optional glint
	ModORMTexture                                    // WGSL linear occlusion, roughness and metalness at group 1 binding 3
)

// ShaderType describes a uniform or storage field type with exact std140/std430/Metal sizing.
type ShaderType uint8

const (
	STFloat ShaderType = iota + 1
	STInt
	STUint
	STVec2f
	STVec3f // std140/std430/Metal: align 16, size 12 (std140 tail pad) / 16 (Metal float3)
	STVec4f
	STMat3f // 3 x vec4f columns = 48 B, align 16 across std140/std430/Metal
	STMat4f // 4 x vec4f columns = 64 B, align 16 across std140/std430/Metal
)

func (t ShaderType) wgslType() string {
	switch t {
	case STFloat:
		return "f32"
	case STInt:
		return "i32"
	case STUint:
		return "u32"
	case STVec2f:
		return "vec2<f32>"
	case STVec3f:
		return "vec3<f32>"
	case STVec4f:
		return "vec4<f32>"
	case STMat3f:
		return "mat3x3<f32>"
	case STMat4f:
		return "mat4x4<f32>"
	default:
		return "f32"
	}
}

func (t ShaderType) glslType() string {
	switch t {
	case STFloat:
		return "float"
	case STInt:
		return "int"
	case STUint:
		return "uint"
	case STVec2f:
		return "vec2"
	case STVec3f:
		return "vec3"
	case STVec4f:
		return "vec4"
	case STMat3f:
		return "mat3"
	case STMat4f:
		return "mat4"
	default:
		return "float"
	}
}

func (t ShaderType) mslType() string {
	switch t {
	case STFloat:
		return "float"
	case STInt:
		return "int"
	case STUint:
		return "uint"
	case STVec2f:
		return "float2"
	case STVec3f:
		return "float3"
	case STVec4f:
		return "float4"
	case STMat3f:
		return "float3x3"
	case STMat4f:
		return "float4x4"
	default:
		return "float"
	}
}

// sizeAlign returns (size, align) for one backend layout rule ("std140", "std430", "metal").
// Mirrors Selena's mslSizeAlign / GLSL std140 matrix column-stride invariants:
//   - Metal float3 has size=16, align=16 (distinct from packed_float3 size=12, align=4)
//   - mat3 / float3x3 occupies 3 x 16-byte columns = 48 B, align 16
//   - mat4 / float4x4 occupies 4 x 16-byte columns = 64 B, align 16
func (t ShaderType) sizeAlign(rule string) (size, align uint32) {
	switch t {
	case STFloat, STInt, STUint:
		return 4, 4
	case STVec2f:
		return 8, 8
	case STVec3f:
		if rule == "metal" {
			return 16, 16
		}
		return 12, 16
	case STVec4f:
		return 16, 16
	case STMat3f:
		return 48, 16
	case STMat4f:
		return 64, 16
	default:
		return 4, 4
	}
}

func alignUpU32(v, a uint32) uint32 {
	if a <= 1 {
		return v
	}
	return (v + a - 1) &^ (a - 1)
}

// UniformField declares one member of a GPU uniform struct.
type UniformField struct {
	Name   string     `json:"name"`
	Type   ShaderType `json:"type"`
	Count  uint32     `json:"count,omitempty"` // 0 or 1 for scalar/non-array
	Offset uint32     `json:"offset"`
}

// UniformBlockSpec declares a cross-backend uniform struct checked for std140/std430/Metal parity.
type UniformBlockSpec struct {
	Name    string         `json:"name"`
	Binding uint32         `json:"binding"`
	Group   uint32         `json:"group"`
	Fields  []UniformField `json:"fields"`
	Size    uint32         `json:"size"`
	Align   uint32         `json:"align"`
}

// LayoutReport records computed field offsets across std140, std430, and Metal.
type LayoutReport struct {
	BlockName   string            `json:"block_name"`
	Std140Size  uint32            `json:"std140_size"`
	Std430Size  uint32            `json:"std430_size"`
	MetalSize   uint32            `json:"metal_size"`
	Offsets     map[string]uint32 `json:"offsets"`
	ZeroDriftOK bool              `json:"zero_drift_ok"`
}

// ComputeUniformLayout computes member offsets for rule ("std140", "std430", or "metal").
func ComputeUniformLayout(spec UniformBlockSpec, rule string) (offsets map[string]uint32, totalSize, maxAlign uint32, err error) {
	if err := CheckShaderIdentifier(spec.Name); err != nil {
		return nil, 0, 0, fmt.Errorf("uniform block name: %w", err)
	}
	offsets = make(map[string]uint32, len(spec.Fields))
	var cursor uint32
	maxAlign = 1
	if rule == "std140" {
		maxAlign = 16
	}
	for _, f := range spec.Fields {
		if err := CheckShaderIdentifier(f.Name); err != nil {
			return nil, 0, 0, fmt.Errorf("uniform field %s.%s: %w", spec.Name, f.Name, err)
		}
		if _, dup := offsets[f.Name]; dup {
			return nil, 0, 0, fmt.Errorf("duplicate uniform field %s.%s", spec.Name, f.Name)
		}
		sz, al := f.Type.sizeAlign(rule)
		cnt := f.Count
		if cnt == 0 {
			cnt = 1
		}
		if rule == "std140" && cnt > 1 {
			al = 16
			sz = alignUpU32(sz, 16)
		}
		cursor = alignUpU32(cursor, al)
		offsets[f.Name] = cursor
		cursor += sz * cnt
		if al > maxAlign {
			maxAlign = al
		}
	}
	totalSize = alignUpU32(cursor, maxAlign)
	return offsets, totalSize, maxAlign, nil
}

// VerifyUniformParity verifies zero offset drift across std140, std430, and Metal MSL,
// plus checks any declared explicit Field.Offset and block Size locks against CPU structs.
func VerifyUniformParity(spec UniformBlockSpec) (LayoutReport, error) {
	off140, sz140, _, err := ComputeUniformLayout(spec, "std140")
	if err != nil {
		return LayoutReport{}, err
	}
	off430, sz430, _, err := ComputeUniformLayout(spec, "std430")
	if err != nil {
		return LayoutReport{}, err
	}
	offMtl, szMtl, _, err := ComputeUniformLayout(spec, "metal")
	if err != nil {
		return LayoutReport{}, err
	}

	rep := LayoutReport{
		BlockName:  spec.Name,
		Std140Size: sz140,
		Std430Size: sz430,
		MetalSize:  szMtl,
		Offsets:    off140,
	}

	for _, f := range spec.Fields {
		o1, o2, o3 := off140[f.Name], off430[f.Name], offMtl[f.Name]
		if o1 != o2 || o1 != o3 {
			return rep, fmt.Errorf("layout drift in %s.%s: std140=%d std430=%d metal=%d (use vec4f or explicit tail padding)",
				spec.Name, f.Name, o1, o2, o3)
		}
		if f.Offset != 0 && f.Offset != o1 {
			return rep, fmt.Errorf("CPU/GPU offset mismatch in %s.%s: declared=%d computed=%d",
				spec.Name, f.Name, f.Offset, o1)
		}
	}
	if sz140 != szMtl {
		return rep, fmt.Errorf("struct tail size drift in %s: std140=%d metal=%d (add explicit vec4f/scalar tail padding)",
			spec.Name, sz140, szMtl)
	}
	if spec.Size != 0 && spec.Size != sz140 {
		return rep, fmt.Errorf("CPU/GPU struct size mismatch in %s: declared=%d computed=%d",
			spec.Name, spec.Size, sz140)
	}
	rep.ZeroDriftOK = true
	return rep, nil
}

// CanonicalUniformSlabSpec returns the uniform block spec locked byte-for-byte to Go UniformSlab (128 B).
func CanonicalUniformSlabSpec() UniformBlockSpec {
	return UniformBlockSpec{
		Name:    "FrameUniforms",
		Group:   0,
		Binding: 0,
		Size:    uint32(unsafe.Sizeof(UniformSlab{})),
		Align:   16,
		Fields: []UniformField{
			{Name: "model_matrix", Type: STMat4f, Offset: uint32(unsafe.Offsetof(UniformSlab{}.ModelMatrix))},
			{Name: "normal_matrix", Type: STMat3f, Offset: uint32(unsafe.Offsetof(UniformSlab{}.NormalMatrix))},
			{Name: "material_params", Type: STVec4f, Offset: uint32(unsafe.Offsetof(UniformSlab{}.MaterialParams))},
		},
	}
}

// CanonicalMaterialPBRSpec returns the uniform block spec locked byte-for-byte to Go MaterialPBR (64 B).
func CanonicalMaterialPBRSpec() UniformBlockSpec {
	return UniformBlockSpec{
		Name:    "MaterialUniforms",
		Group:   1,
		Binding: 0,
		Size:    uint32(unsafe.Sizeof(MaterialPBR{})),
		Align:   16,
		Fields: []UniformField{
			{Name: "base_color", Type: STVec4f, Offset: uint32(unsafe.Offsetof(MaterialPBR{}.BaseColor))},
			{Name: "roughness", Type: STFloat, Offset: uint32(unsafe.Offsetof(MaterialPBR{}.Roughness))},
			{Name: "metalness", Type: STFloat, Offset: uint32(unsafe.Offsetof(MaterialPBR{}.Metalness))},
			{Name: "ior", Type: STFloat, Offset: uint32(unsafe.Offsetof(MaterialPBR{}.IOR))},
			{Name: "transmission", Type: STFloat, Offset: uint32(unsafe.Offsetof(MaterialPBR{}.Transmission))},
			{Name: "emissive", Type: STVec4f, Offset: uint32(unsafe.Offsetof(MaterialPBR{}.Emissive))},
			{Name: "clearcoat", Type: STFloat, Offset: uint32(unsafe.Offsetof(MaterialPBR{}.Clearcoat))},
			{Name: "clearcoat_roughness", Type: STFloat, Offset: uint32(unsafe.Offsetof(MaterialPBR{}.ClearcoatRoughness))},
			{Name: "sheen", Type: STFloat, Offset: uint32(unsafe.Offsetof(MaterialPBR{}.Sheen))},
			{Name: "alpha_cutoff", Type: STFloat, Offset: uint32(unsafe.Offsetof(MaterialPBR{}.AlphaCutoff))},
		},
	}
}

// Cross-dialect reserved keywords (WGSL + GLSL 300 es/450 + Metal MSL) rejected BEFORE emission.
// Mirrors Selena's pre-emission collision gate so authored names never silently break one backend.
var reservedShaderKeywords = map[string]string{
	// Shared control/types
	"const": "wgsl/glsl/msl", "let": "wgsl", "var": "wgsl", "fn": "wgsl",
	"struct": "wgsl/glsl/msl", "return": "wgsl/glsl/msl", "if": "wgsl/glsl/msl",
	"else": "wgsl/glsl/msl", "for": "wgsl/glsl/msl", "while": "wgsl/glsl/msl",
	"switch": "wgsl/glsl/msl", "case": "wgsl/glsl/msl", "default": "wgsl/glsl/msl",
	"break": "wgsl/glsl/msl", "continue": "wgsl/glsl/msl", "discard": "wgsl/glsl/msl",
	"true": "wgsl/glsl/msl", "false": "wgsl/glsl/msl", "uniform": "wgsl/glsl",
	"storage": "wgsl", "workgroup": "wgsl", "private": "wgsl", "function": "wgsl",
	// GLSL ES 3.00 / 4.50 reserved words & stage/precision keywords
	"in": "glsl", "out": "glsl", "inout": "glsl", "attribute": "glsl", "varying": "glsl",
	"precision": "glsl", "highp": "glsl", "mediump": "glsl", "lowp": "glsl",
	"layout": "glsl", "flat": "glsl", "smooth": "glsl", "centroid": "glsl",
	"sample": "glsl/msl", "patch": "glsl", "shared": "glsl", "coherent": "glsl",
	"volatile": "glsl/msl", "restrict": "glsl", "readonly": "glsl", "writeonly": "glsl",
	"input": "glsl", "output": "glsl", "filter": "glsl", "active": "glsl",
	"common": "glsl", "partition": "glsl", "buffer": "glsl/msl",
	"texture": "wgsl/msl", "sampler": "wgsl/msl",
	// Metal / C++ reserved words
	"kernel": "msl", "vertex": "msl", "fragment": "msl", "device": "msl",
	"constant": "msl", "thread": "msl", "threadgroup": "msl", "metal": "msl",
	"class": "msl", "template": "msl", "typename": "msl", "namespace": "msl",
	"public": "msl", "protected": "msl", "inline": "msl", "static": "msl",
	"virtual": "msl", "operator": "msl", "new": "msl", "delete": "msl",
	"this": "msl", "nullptr": "msl", "register": "msl", "signed": "msl",
	"unsigned": "msl", "half": "msl", "float": "glsl/msl", "double": "glsl/msl",
	"int": "glsl/msl", "uint": "glsl/msl", "bool": "wgsl/glsl/msl",
	"vec2": "glsl", "vec3": "glsl", "vec4": "glsl", "mat3": "glsl", "mat4": "glsl",
	"float2": "msl", "float3": "msl", "float4": "msl", "float3x3": "msl", "float4x4": "msl",
	// WGSL reserved future keywords
	"alias": "wgsl", "override": "wgsl", "target": "wgsl", "ref": "wgsl",
	"self": "wgsl", "super": "wgsl", "match": "wgsl", "mod": "wgsl",
	"loop": "wgsl", "mut": "wgsl", "move": "wgsl", "where": "wgsl",
	"type": "wgsl", "trait": "wgsl", "impl": "wgsl", "async": "wgsl",
	"await": "wgsl", "ptr": "wgsl", "array": "wgsl/msl",
}

// CheckShaderIdentifier rejects empty names, invalid characters, and WGSL/GLSL/MSL reserved keywords.
func CheckShaderIdentifier(name string) error {
	if name == "" {
		return fmt.Errorf("empty shader identifier")
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if (i == 0 && !isLetter) || (!isLetter && !isDigit) {
			return fmt.Errorf("invalid shader identifier %q", name)
		}
	}
	if strings.HasPrefix(name, "gl_") || strings.HasPrefix(name, "kd_") {
		return fmt.Errorf("identifier %q uses reserved prefix", name)
	}
	if where, bad := reservedShaderKeywords[name]; bad {
		return fmt.Errorf("identifier %q collides with reserved keyword in %s", name, where)
	}
	return nil
}

// ShaderProgram is the compiler-independent, author-once raster shader spec.
type ShaderProgram struct {
	Name        string             `json:"name"`
	Uniforms    []UniformBlockSpec `json:"uniforms"`
	Modules     ShaderModuleFlag   `json:"modules,omitempty"`
	SpecularMRT bool               `json:"specular_mrt,omitempty"`
	TintColor   Vec4f              `json:"tint_color"`
}

// DefaultPBRShaderProgram returns the canonical GoSX-compatible PBR shader program
// locked to UniformSlab (128 B) and MaterialPBR (64 B).
func DefaultPBRShaderProgram(name string, modules ShaderModuleFlag, specularMRT bool) ShaderProgram {
	if name == "" {
		name = "kuda_pbr"
	}
	return ShaderProgram{
		Name:        name,
		Uniforms:    []UniformBlockSpec{CanonicalUniformSlabSpec(), CanonicalMaterialPBRSpec()},
		Modules:     modules,
		SpecularMRT: specularMRT,
		TintColor:   Vec4f{X: 1, Y: 1, Z: 1, W: 1},
	}
}

// FragmentVariant holds an additive SpecularMRT fragment output variant (Selena pattern).
type FragmentVariant struct {
	Source   string `json:"source,omitempty"`   // WGSL / MSL combined module
	Fragment string `json:"fragment,omitempty"` // GLSL / GLSL-ES fragment stage
}

// ShaderArtifact is a sealed, zero-parser-import runtime shader artifact (mirrors selena/result).
type ShaderArtifact struct {
	Target      ShaderTarget     `json:"target"`
	Source      string           `json:"source,omitempty"`   // WGSL / MSL
	Vertex      string           `json:"vertex,omitempty"`   // GLSL 300 es / 450
	Fragment    string           `json:"fragment,omitempty"` // GLSL 300 es / 450
	SpecularMRT *FragmentVariant `json:"specular_mrt,omitempty"`
	SHA256      string           `json:"sha256"`
}

// ShaderBundle holds all emitted targets, verified uniform layout reports, and a bundle seal.
type ShaderBundle struct {
	Name        string                          `json:"name"`
	Modules     []string                        `json:"modules,omitempty"`
	SpecularMRT bool                            `json:"specular_mrt,omitempty"`
	Layouts     []LayoutReport                  `json:"layouts"`
	Artifacts   map[ShaderTarget]ShaderArtifact `json:"artifacts"`
	BundleHash  string                          `json:"bundle_hash"`
}

// CompileShader validates reserved keywords, verifies std140/std430/Metal uniform layout
// parity, checks vertex->fragment stage-link signatures, and emits WGSL, GLSL 300 es,
// GLSL 450, and MSL artifacts sealed with SHA-256.
func CompileShader(prog ShaderProgram, targets ...ShaderTarget) (*ShaderBundle, error) {
	if err := CheckShaderIdentifier(prog.Name); err != nil {
		return nil, fmt.Errorf("shader name: %w", err)
	}
	if len(targets) == 0 {
		targets = AllShaderTargets()
	}
	if prog.Modules&ModSkinning != 0 {
		var err error
		prog.Uniforms, err = skinningUniforms(prog.Uniforms)
		if err != nil {
			return nil, err
		}
	}
	if prog.Modules&ModFresnel != 0 {
		var err error
		prog.Uniforms, err = fresnelUniforms(prog.Uniforms, prog.Modules&ModSkinning != 0)
		if err != nil {
			return nil, err
		}
	}

	layouts := make([]LayoutReport, 0, len(prog.Uniforms))
	for _, u := range prog.Uniforms {
		if prog.Modules&ModORMTexture != 0 && u.Group == 1 && u.Binding == 3 {
			return nil, fmt.Errorf("uniform %s conflicts with ORM texture binding 3", u.Name)
		}
		if prog.Modules&ModBaseColorTexture != 0 && u.Group == 1 && (u.Binding == 1 || u.Binding == 2) {
			return nil, fmt.Errorf("uniform %s conflicts with base color texture binding %d", u.Name, u.Binding)
		}
		rep, err := VerifyUniformParity(u)
		if err != nil {
			return nil, err
		}
		layouts = append(layouts, rep)
	}

	var mods []string
	if prog.Modules&ModLighting != 0 {
		mods = append(mods, "lighting")
	}
	if prog.Modules&ModCinema != 0 {
		mods = append(mods, "cinema")
	}
	if prog.Modules&ModInstancing != 0 {
		mods = append(mods, "instancing")
	}
	if prog.Modules&ModInstanceColor != 0 {
		if prog.Modules&ModInstancing == 0 {
			return nil, fmt.Errorf("instance color requires instancing")
		}
		mods = append(mods, "instance_color")
	}
	if prog.Modules&ModBaseColorTexture != 0 {
		mods = append(mods, "base_color_texture")
	}
	if prog.Modules&ModSkinning != 0 {
		mods = append(mods, "skinning")
	}
	if prog.Modules&ModFresnel != 0 {
		mods = append(mods, "fresnel")
	}
	if prog.Modules&ModORMTexture != 0 {
		if prog.Modules&ModBaseColorTexture == 0 || prog.Modules&ModLighting == 0 {
			return nil, fmt.Errorf("ORM requires lighting and the base color sampler")
		}
		mods = append(mods, "orm_texture")
	}

	bundle := &ShaderBundle{
		Name:        prog.Name,
		Modules:     mods,
		SpecularMRT: prog.SpecularMRT,
		Layouts:     layouts,
		Artifacts:   make(map[ShaderTarget]ShaderArtifact, len(targets)),
	}

	hasLighting := prog.Modules&ModLighting != 0
	hasCinema := prog.Modules&ModCinema != 0

	for _, tgt := range targets {
		if prog.Modules&ModFresnel != 0 && tgt != TargetWGSL {
			return nil, fmt.Errorf("Fresnel requires WGSL, got %q", tgt)
		}
		if prog.Modules&ModSkinning != 0 && tgt != TargetWGSL {
			return nil, fmt.Errorf("skinning requires WGSL, got %q", tgt)
		}
		if prog.Modules&ModBaseColorTexture != 0 && tgt != TargetWGSL {
			return nil, fmt.Errorf("base color textures require WGSL, got %q", tgt)
		}
		if prog.Modules&ModInstancing != 0 && tgt != TargetWGSL && tgt != TargetGLSL300ES {
			return nil, fmt.Errorf("instancing requires WGSL or GLSL 300 es, got %q", tgt)
		}
		var art ShaderArtifact
		art.Target = tgt
		switch tgt {
		case TargetWGSL:
			art.Source = emitWGSL(prog, hasLighting, hasCinema, false)
			if prog.SpecularMRT {
				art.SpecularMRT = &FragmentVariant{Source: emitWGSL(prog, hasLighting, hasCinema, true)}
			}
		case TargetGLSL300ES:
			art.Vertex = emitGLSLVertex(prog, true)
			art.Fragment = emitGLSLFragment(prog, true, hasLighting, hasCinema, false)
			if prog.SpecularMRT {
				art.SpecularMRT = &FragmentVariant{Fragment: emitGLSLFragment(prog, true, hasLighting, hasCinema, true)}
			}
		case TargetGLSL450:
			art.Vertex = emitGLSLVertex(prog, false)
			art.Fragment = emitGLSLFragment(prog, false, hasLighting, hasCinema, false)
			if prog.SpecularMRT {
				art.SpecularMRT = &FragmentVariant{Fragment: emitGLSLFragment(prog, false, hasLighting, hasCinema, true)}
			}
		case TargetMSL:
			art.Source = emitMSL(prog, hasLighting, hasCinema, false)
			if prog.SpecularMRT {
				art.SpecularMRT = &FragmentVariant{Source: emitMSL(prog, hasLighting, hasCinema, true)}
			}
		default:
			return nil, fmt.Errorf("unsupported shader target %q", tgt)
		}
		h := sha256.New()
		h.Write([]byte(art.Target))
		h.Write([]byte{0})
		h.Write([]byte(art.Source))
		h.Write([]byte{0})
		h.Write([]byte(art.Vertex))
		h.Write([]byte{0})
		h.Write([]byte(art.Fragment))
		if art.SpecularMRT != nil {
			h.Write([]byte{0})
			h.Write([]byte(art.SpecularMRT.Source))
			h.Write([]byte{0})
			h.Write([]byte(art.SpecularMRT.Fragment))
		}
		art.SHA256 = hex.EncodeToString(h.Sum(nil))
		bundle.Artifacts[tgt] = art
	}

	keys := make([]string, 0, len(bundle.Artifacts))
	for k := range bundle.Artifacts {
		keys = append(keys, string(k))
	}
	sort.Strings(keys)
	bh := sha256.New()
	bh.Write([]byte(prog.Name))
	for _, k := range keys {
		bh.Write([]byte(k))
		bh.Write([]byte(bundle.Artifacts[ShaderTarget(k)].SHA256))
	}
	bundle.BundleHash = hex.EncodeToString(bh.Sum(nil))
	return bundle, nil
}

func emitWGSL(prog ShaderProgram, lighting, cinema, mrt bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "// Generated by github.com/odvcencio/kuda/std/gfx3d (program: %s)\n", prog.Name)
	for _, u := range prog.Uniforms {
		fmt.Fprintf(&b, "struct %s {\n", u.Name)
		for _, f := range u.Fields {
			ty := f.Type.wgslType()
			if f.Count > 1 {
				ty = fmt.Sprintf("array<%s, %d>", ty, f.Count)
			}
			fmt.Fprintf(&b, "  %s: %s,\n", f.Name, ty)
		}
		b.WriteString("};\n")
		varName := "u_" + strings.ToLower(u.Name)
		fmt.Fprintf(&b, "@group(%d) @binding(%d) var<uniform> %s: %s;\n\n", u.Group, u.Binding, varName, u.Name)
	}
	textured := prog.Modules&ModBaseColorTexture != 0
	orm := prog.Modules&ModORMTexture != 0
	fresnel := prog.Modules&ModFresnel != 0
	if fresnel {
		b.WriteString(fresnelUnitWGSL)
	}
	skinned := prog.Modules&ModSkinning != 0
	if skinned {
		b.WriteString(skinningBindingsWGSL)
	}
	if textured {
		b.WriteString("@group(1) @binding(1) var base_color_texture: texture_2d<f32>;\n")
		b.WriteString("@group(1) @binding(2) var base_color_sampler: sampler;\n\n")
	}
	if orm {
		b.WriteString("@group(1) @binding(3) var orm_texture: texture_2d<f32>;\n\n")
	}
	b.WriteString(`struct VertexInput {
  @location(0) position: vec3<f32>,
  @location(1) normal: vec3<f32>,
  @location(2) uv: vec2<f32>,
`)
	instanced := prog.Modules&ModInstancing != 0
	colored := prog.Modules&ModInstanceColor != 0
	if skinned {
		b.WriteString("  @builtin(vertex_index) vertex_index: u32,\n")
	}
	if instanced {
		b.WriteString(`  @location(3) col0: vec4<f32>,
  @location(4) col1: vec4<f32>,
  @location(5) col2: vec4<f32>,
  @location(6) col3: vec4<f32>,
`)
	}
	if colored {
		b.WriteString("  @location(7) instance_color: vec4<f32>,\n")
	}
	b.WriteString(`};

struct VertexOutput {
  @builtin(position) clip_pos: vec4<f32>,
  @location(0) world_normal: vec3<f32>,
  @location(1) uv: vec2<f32>,
`)
	if colored {
		b.WriteString("  @location(2) instance_color: vec4<f32>,\n")
	}
	if fresnel {
		b.WriteString("  @location(3) eye_vector: vec3<f32>,\n")
	}
	b.WriteString("};\n\n@vertex\n")
	if skinned {
		b.WriteString("fn vs_main(raw: VertexInput) -> VertexOutput {\n")
		b.WriteString(skinningVertexWGSL)
	} else {
		b.WriteString("fn vs_main(inp: VertexInput) -> VertexOutput {\n")
	}
	b.WriteString("  var out: VertexOutput;\n")
	normal := "inp.normal"
	position := "vec4<f32>(inp.position, 1.0)"
	if instanced {
		// The cofactor matrix is the inverse transpose up to the determinant.
		// Normalization removes its magnitude, but mirrored axes need its sign.
		b.WriteString(`  let instance_transform = mat4x4<f32>(inp.col0, inp.col1, inp.col2, inp.col3);
  let x = inp.col0.xyz;
  let y = inp.col1.xyz;
  let z = inp.col2.xyz;
  let cof = mat3x3<f32>(cross(y, z), cross(z, x), cross(x, y));
  let det = dot(x, cof[0]);
  var n = inp.normal;
  if (det != 0.0) {
    n = (cof * n) * sign(det);
  }
`)
		normal = "n"
		position = "instance_transform * " + position
	}
	fmt.Fprintf(&b, "  out.clip_pos = u_frameuniforms.model_matrix * %s;\n", position)
	if fresnel {
		fmt.Fprintf(&b, "  out.world_normal = kd_unit(u_frameuniforms.normal_matrix * %s, vec3<f32>(0.0, 1.0, 0.0));\n", normal)
		fmt.Fprintf(&b, "  out.eye_vector = u_frameuniforms.eye_position.xyz - (u_frameuniforms.world_matrix * %s).xyz;\n", position)
	} else {
		fmt.Fprintf(&b, "  out.world_normal = normalize(u_frameuniforms.normal_matrix * %s);\n", normal)
	}
	if colored {
		b.WriteString("  out.instance_color = inp.instance_color;\n")
	}
	b.WriteString(`  out.uv = inp.uv;
  return out;
}
`)
	if lighting {
		param, ambient := "", "hemi"
		if orm {
			// Ambient occlusion affects only the indirect contribution.
			param, ambient = ", occlusion: f32", "hemi * occlusion"
		}
		fmt.Fprintf(&b, `
fn kd_eval_lighting(n: vec3<f32>, base: vec3<f32>, rough: f32, metal: f32%s) -> vec3<f32> {
  let ldir = normalize(vec3<f32>(0.45, 0.80, 0.38));
  let ndl = max(dot(n, ldir), 0.0);
  let hemi = 0.25 + 0.20 * n.y;
  let spec_pow = mix(64.0, 4.0, rough);
  let hvec = normalize(ldir + vec3<f32>(0.0, 0.0, 1.0));
  let spec = pow(max(dot(n, hvec), 0.0), spec_pow) * mix(0.04, 1.0, metal);
  return base * (%s + ndl * 0.85) + vec3<f32>(spec);
}
`, param, ambient)
	}
	if cinema {
		b.WriteString(`
fn kd_cinema_aces(c: vec3<f32>, uv: vec2<f32>) -> vec3<f32> {
  let a = c * (2.51 * c + vec3<f32>(0.03));
  let d = c * (2.43 * c + vec3<f32>(0.59)) + vec3<f32>(0.14);
  let mapped = clamp(a / d, vec3<f32>(0.0), vec3<f32>(1.0));
  let v = uv - vec2<f32>(0.5);
  let vig = clamp(1.0 - dot(v, v) * 0.45, 0.55, 1.0);
  return mapped * vig;
}
`)
	}
	if mrt {
		b.WriteString("\nstruct FragMRT {\n  @location(0) color0: vec4<f32>,\n  @location(1) specular1: vec4<f32>,\n};\n\n@fragment\nfn fs_main(inp: VertexOutput) -> FragMRT {\n")
	} else {
		b.WriteString("\n@fragment\nfn fs_main(inp: VertexOutput) -> @location(0) vec4<f32> {\n")
	}
	fmt.Fprintf(&b, "  let tint = vec3<f32>(%.4f, %.4f, %.4f);\n", prog.TintColor.X, prog.TintColor.Y, prog.TintColor.Z)
	base := "u_materialuniforms.base_color"
	if textured {
		b.WriteString("  let albedo = u_materialuniforms.base_color * textureSample(base_color_texture, base_color_sampler, inp.uv);\n")
		base = "albedo"
	}
	litNormal, normalY := "normalize(inp.world_normal)", "inp.world_normal.y"
	if fresnel {
		fmt.Fprintf(&b, "  var surface_color = %s;\n", base)
		b.WriteString(fresnelFragmentWGSL)
		base, litNormal, normalY = "surface_color", "n_view", "n_view.y"
	}
	rgb, alpha := base+".rgb * tint", base+".a * u_frameuniforms.material_params.z"
	if colored {
		rgb += " * inp.instance_color.rgb"
		alpha += " * inp.instance_color.a"
	}
	fmt.Fprintf(&b, "  var rgb = %s;\n", rgb)
	if orm {
		b.WriteString("  let orm = textureSample(orm_texture, base_color_sampler, inp.uv).rgb;\n")
		fmt.Fprintf(&b, "  rgb = kd_eval_lighting(%s, rgb, u_materialuniforms.roughness * orm.g, u_materialuniforms.metalness * orm.b, orm.r);\n", litNormal)
	} else if lighting {
		fmt.Fprintf(&b, "  rgb = kd_eval_lighting(%s, rgb, u_materialuniforms.roughness, u_materialuniforms.metalness);\n", litNormal)
	} else {
		fmt.Fprintf(&b, "  rgb = rgb * (0.4 + 0.6 * max(%s, 0.0));\n", normalY)
	}
	if fresnel {
		b.WriteString("  rgb = rgb + glint.rgb;\n")
	}
	b.WriteString("  rgb = rgb + u_materialuniforms.emissive.rgb * u_materialuniforms.emissive.a;\n")
	if cinema {
		b.WriteString("  rgb = kd_cinema_aces(rgb, inp.uv);\n")
	}
	fmt.Fprintf(&b, "  let alpha = %s;\n", alpha)
	if mrt {
		b.WriteString("  var out: FragMRT;\n  out.color0 = vec4<f32>(rgb, alpha);\n  out.specular1 = vec4<f32>(vec3<f32>(u_materialuniforms.clearcoat), alpha);\n  return out;\n}\n")
	} else {
		b.WriteString("  return vec4<f32>(rgb, alpha);\n}\n")
	}
	return b.String()
}

func emitGLSLUniforms(b *strings.Builder, prog ShaderProgram, es bool) {
	for _, u := range prog.Uniforms {
		if es {
			fmt.Fprintf(b, "layout(std140) uniform %s {\n", u.Name)
		} else {
			fmt.Fprintf(b, "layout(std140, set = %d, binding = %d) uniform %s {\n", u.Group, u.Binding, u.Name)
		}
		for _, f := range u.Fields {
			arr := ""
			if f.Count > 1 {
				arr = fmt.Sprintf("[%d]", f.Count)
			}
			fmt.Fprintf(b, "  %s %s%s;\n", f.Type.glslType(), f.Name, arr)
		}
		fmt.Fprintf(b, "} u_%s;\n\n", strings.ToLower(u.Name))
	}
}

func emitGLSLVertex(prog ShaderProgram, es bool) string {
	var b strings.Builder
	if es {
		b.WriteString("#version 300 es\nprecision highp float;\n\n")
	} else {
		b.WriteString("#version 450\n\n")
	}
	emitGLSLUniforms(&b, prog, es)
	if es {
		b.WriteString(`layout(location = 0) in vec3 in_position;
layout(location = 1) in vec3 in_normal;
layout(location = 2) in vec2 in_uv;

out vec3 v_world_normal;
out vec2 v_uv;
`)
	} else {
		b.WriteString(`layout(location = 0) in vec3 in_position;
layout(location = 1) in vec3 in_normal;
layout(location = 2) in vec2 in_uv;

layout(location = 0) out vec3 v_world_normal;
layout(location = 1) out vec2 v_uv;
`)
	}
	if prog.Modules&ModInstancing != 0 {
		b.WriteString(`layout(location = 3) in vec4 in_col0;
layout(location = 4) in vec4 in_col1;
layout(location = 5) in vec4 in_col2;
layout(location = 6) in vec4 in_col3;
`)
		if prog.Modules&ModInstanceColor != 0 {
			b.WriteString("layout(location = 7) in vec4 in_instance_color;\nout vec4 v_instance_color;\n")
		}
		b.WriteString(`
void main() {
  mat4 instance_transform = mat4(in_col0, in_col1, in_col2, in_col3);
  vec3 x = in_col0.xyz;
  vec3 y = in_col1.xyz;
  vec3 z = in_col2.xyz;
  mat3 cof = mat3(cross(y, z), cross(z, x), cross(x, y));
  float det = dot(x, cof[0]);
  vec3 n = in_normal;
  if (det != 0.0) {
    n = (cof * n) * sign(det);
  }
  gl_Position = u_frameuniforms.model_matrix * instance_transform * vec4(in_position, 1.0);
  v_world_normal = normalize(u_frameuniforms.normal_matrix * n);
`)
		if prog.Modules&ModInstanceColor != 0 {
			b.WriteString("  v_instance_color = in_instance_color;\n")
		}
	} else {
		b.WriteString(`
void main() {
  gl_Position = u_frameuniforms.model_matrix * vec4(in_position, 1.0);
  v_world_normal = normalize(u_frameuniforms.normal_matrix * in_normal);
`)
	}
	b.WriteString(`  v_uv = in_uv;
}
`)
	return b.String()
}

func emitGLSLFragment(prog ShaderProgram, es, lighting, cinema, mrt bool) string {
	var b strings.Builder
	if es {
		b.WriteString("#version 300 es\nprecision highp float;\n\n")
	} else {
		b.WriteString("#version 450\n\n")
	}
	emitGLSLUniforms(&b, prog, es)
	if es {
		b.WriteString("in vec3 v_world_normal;\n")
		b.WriteString("in vec2 v_uv;\n\n")
	} else {
		b.WriteString("layout(location = 0) in vec3 v_world_normal;\n")
		b.WriteString("layout(location = 1) in vec2 v_uv;\n\n")
	}
	colored := prog.Modules&ModInstanceColor != 0
	if colored {
		b.WriteString("in vec4 v_instance_color;\n")
	}
	b.WriteString("layout(location = 0) out vec4 frag_color0;\n")
	if mrt {
		b.WriteString("layout(location = 1) out vec4 frag_specular1;\n")
	}
	if lighting {
		b.WriteString(`
vec3 kd_eval_lighting(vec3 n, vec3 base, float rough, float metal) {
  vec3 ldir = normalize(vec3(0.45, 0.80, 0.38));
  float ndl = max(dot(n, ldir), 0.0);
  float hemi = 0.25 + 0.20 * n.y;
  float spec_pow = mix(64.0, 4.0, rough);
  vec3 hvec = normalize(ldir + vec3(0.0, 0.0, 1.0));
  float spec = pow(max(dot(n, hvec), 0.0), spec_pow) * mix(0.04, 1.0, metal);
  return base * (hemi + ndl * 0.85) + vec3(spec);
}
`)
	}
	if cinema {
		b.WriteString(`
vec3 kd_cinema_aces(vec3 c, vec2 uv) {
  vec3 a = c * (2.51 * c + vec3(0.03));
  vec3 d = c * (2.43 * c + vec3(0.59)) + vec3(0.14);
  vec3 mapped = clamp(a / d, vec3(0.0), vec3(1.0));
  vec2 v = uv - vec2(0.5);
  float vig = clamp(1.0 - dot(v, v) * 0.45, 0.55, 1.0);
  return mapped * vig;
}
`)
	}
	b.WriteString("\nvoid main() {\n")
	fmt.Fprintf(&b, "  vec3 tint = vec3(%.4f, %.4f, %.4f);\n", prog.TintColor.X, prog.TintColor.Y, prog.TintColor.Z)
	if colored {
		b.WriteString("  vec3 rgb = u_materialuniforms.base_color.rgb * tint * v_instance_color.rgb;\n")
	} else {
		b.WriteString("  vec3 rgb = u_materialuniforms.base_color.rgb * tint;\n")
	}
	if lighting {
		b.WriteString("  rgb = kd_eval_lighting(normalize(v_world_normal), rgb, u_materialuniforms.roughness, u_materialuniforms.metalness);\n")
	} else {
		b.WriteString("  rgb = rgb * (0.4 + 0.6 * max(v_world_normal.y, 0.0));\n")
	}
	b.WriteString("  rgb = rgb + u_materialuniforms.emissive.rgb * u_materialuniforms.emissive.a;\n")
	if cinema {
		b.WriteString("  rgb = kd_cinema_aces(rgb, v_uv);\n")
	}
	if colored {
		b.WriteString("  float alpha = u_materialuniforms.base_color.a * u_frameuniforms.material_params.z * v_instance_color.a;\n")
	} else {
		b.WriteString("  float alpha = u_materialuniforms.base_color.a * u_frameuniforms.material_params.z;\n")
	}
	b.WriteString("  frag_color0 = vec4(rgb, alpha);\n")
	if mrt {
		b.WriteString("  frag_specular1 = vec4(vec3(u_materialuniforms.clearcoat), alpha);\n")
	}
	b.WriteString("}\n")
	return b.String()
}

func emitMSL(prog ShaderProgram, lighting, cinema, mrt bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "// Generated by github.com/odvcencio/kuda/std/gfx3d (program: %s)\n", prog.Name)
	b.WriteString("#include <metal_stdlib>\nusing namespace metal;\n\n")
	for _, u := range prog.Uniforms {
		fmt.Fprintf(&b, "struct %s {\n", u.Name)
		for _, f := range u.Fields {
			arr := ""
			if f.Count > 1 {
				arr = fmt.Sprintf("[%d]", f.Count)
			}
			fmt.Fprintf(&b, "  %s %s%s;\n", f.Type.mslType(), f.Name, arr)
		}
		b.WriteString("};\n\n")
	}
	b.WriteString(`struct VertexInput {
  float3 position [[attribute(0)]];
  float3 normal [[attribute(1)]];
  float2 uv [[attribute(2)]];
};

struct VertexOutput {
  float4 clip_pos [[position]];
  float3 world_normal;
  float2 uv;
};

vertex VertexOutput vs_main(
  VertexInput inp [[stage_in]],
  constant FrameUniforms& u_frameuniforms [[buffer(0)]]
) {
  VertexOutput out;
  out.clip_pos = u_frameuniforms.model_matrix * float4(inp.position, 1.0f);
  out.world_normal = normalize(u_frameuniforms.normal_matrix * inp.normal);
  out.uv = inp.uv;
  return out;
}
`)
	if lighting {
		b.WriteString(`
static inline float3 kd_eval_lighting(float3 n, float3 base, float rough, float metal) {
  float3 ldir = normalize(float3(0.45f, 0.80f, 0.38f));
  float ndl = max(dot(n, ldir), 0.0f);
  float hemi = 0.25f + 0.20f * n.y;
  float spec_pow = mix(64.0f, 4.0f, rough);
  float3 hvec = normalize(ldir + float3(0.0f, 0.0f, 1.0f));
  float spec = pow(max(dot(n, hvec), 0.0f), spec_pow) * mix(0.04f, 1.0f, metal);
  return base * (hemi + ndl * 0.85f) + float3(spec);
}
`)
	}
	if cinema {
		b.WriteString(`
static inline float3 kd_cinema_aces(float3 c, float2 uv) {
  float3 a = c * (2.51f * c + float3(0.03f));
  float3 d = c * (2.43f * c + float3(0.59f)) + float3(0.14f);
  float3 mapped = clamp(a / d, float3(0.0f), float3(1.0f));
  float2 v = uv - float2(0.5f);
  float vig = clamp(1.0f - dot(v, v) * 0.45f, 0.55f, 1.0f);
  return mapped * vig;
}
`)
	}
	if mrt {
		b.WriteString(`
struct FragMRT {
  float4 color0 [[color(0)]];
  float4 specular1 [[color(1)]];
};

fragment FragMRT fs_main(
  VertexOutput inp [[stage_in]],
  constant FrameUniforms& u_frameuniforms [[buffer(0)]],
  constant MaterialUniforms& u_materialuniforms [[buffer(1)]]
) {
`)
	} else {
		b.WriteString(`
fragment float4 fs_main(
  VertexOutput inp [[stage_in]],
  constant FrameUniforms& u_frameuniforms [[buffer(0)]],
  constant MaterialUniforms& u_materialuniforms [[buffer(1)]]
) {
`)
	}
	fmt.Fprintf(&b, "  float3 tint = float3(%.4ff, %.4ff, %.4ff);\n", prog.TintColor.X, prog.TintColor.Y, prog.TintColor.Z)
	b.WriteString("  float3 rgb = u_materialuniforms.base_color.rgb * tint;\n")
	if lighting {
		b.WriteString("  rgb = kd_eval_lighting(normalize(inp.world_normal), rgb, u_materialuniforms.roughness, u_materialuniforms.metalness);\n")
	} else {
		b.WriteString("  rgb = rgb * (0.4f + 0.6f * max(inp.world_normal.y, 0.0f));\n")
	}
	b.WriteString("  rgb = rgb + u_materialuniforms.emissive.rgb * u_materialuniforms.emissive.a;\n")
	if cinema {
		b.WriteString("  rgb = kd_cinema_aces(rgb, inp.uv);\n")
	}
	b.WriteString("  float alpha = u_materialuniforms.base_color.a * u_frameuniforms.material_params.z;\n")
	if mrt {
		b.WriteString("  return FragMRT{ float4(rgb, alpha), float4(float3(u_materialuniforms.clearcoat), alpha) };\n}\n")
	} else {
		b.WriteString("  return float4(rgb, alpha);\n}\n")
	}
	return b.String()
}
