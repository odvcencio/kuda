package scene3d

import (
	"fmt"
	"math"

	"github.com/odvcencio/kuda/std/gfx3d"
)

// ObjectID uniquely identifies a retained mesh instance in a Scene.
type ObjectID int

// Object binds a mesh, material, and scene-graph transform node.
type Object struct {
	ID        ObjectID
	Name      string
	NodeID    int32
	Mesh      Mesh
	Material  Material
	Visible   bool
	SpinRate  float32 // optional Y-axis radians/sec for Step(dt)
	instances instanceStream
}

// Scene is Kuda's standalone retained 3D scene graph backed by std/gfx3d's
// zero-GC SIMD/AVX2 frame engine. It has zero dependency on std/web.
type Scene struct {
	Graph      gfx3d.SceneGraph
	Camera     Camera
	Lights     []Light
	Objects    []Object
	ClearColor [4]float32
	Time       float32
	Frame      uint32
	Arena      *gfx3d.SceneArena
	LastVis    uint32
}

// NewScene constructs an empty Scene with a default camera, dark slate clear color,
// and optional lazily-initialized gfx3d.SceneArena.
func NewScene() *Scene {
	return &Scene{
		Camera:     DefaultCamera(1.0),
		ClearColor: [4]float32{0.05, 0.07, 0.11, 1.0},
	}
}

// EnsureArena initializes std/gfx3d's 16,384-instance SIMD arena on demand so
// lightweight single-object scenes avoid allocating it until Step runs.
func (s *Scene) EnsureArena() *gfx3d.SceneArena {
	if s.Arena == nil {
		s.Arena = gfx3d.NewArena()
		s.Arena.Init(gfx3d.DefaultSeed)
	}
	return s.Arena
}

// SetCamera replaces the active scene camera.
func (s *Scene) SetCamera(cam Camera) {
	s.Camera = cam
}

// AddLight registers a light source on the scene.
func (s *Scene) AddLight(l Light) {
	s.Lights = append(s.Lights, l)
}

// AddMesh registers a mesh instance at the given local transform and returns its ObjectID.
func (s *Scene) AddMesh(name string, parent ObjectID, tr gfx3d.Transform, mesh Mesh, mat Material) (ObjectID, error) {
	parentNode := int32(-1)
	if parent >= 0 {
		if int(parent) >= len(s.Objects) {
			return -1, fmt.Errorf("scene3d: object %q invalid parent %d", name, parent)
		}
		parentNode = s.Objects[parent].NodeID
	}
	nodeID, err := s.Graph.AddNode(name, parentNode, tr, uint16(len(s.Objects)), uint16(len(s.Objects)))
	if err != nil {
		return -1, err
	}
	id := ObjectID(len(s.Objects))
	s.Objects = append(s.Objects, Object{
		ID:       id,
		Name:     name,
		NodeID:   nodeID,
		Mesh:     mesh,
		Material: mat,
		Visible:  true,
	})
	s.Graph.UpdateWorldMatrices()
	return id, nil
}

// SetTransform updates the local TRS transform of an object and refreshes world matrices.
func (s *Scene) SetTransform(id ObjectID, tr gfx3d.Transform) error {
	if id < 0 || int(id) >= len(s.Objects) {
		return fmt.Errorf("scene3d: invalid object id %d", id)
	}
	s.Graph.Nodes[s.Objects[id].NodeID].Local = tr
	s.Graph.UpdateWorldMatrices()
	return nil
}

// Step advances animation timers, refreshes the retained scene graph, and runs
// std/gfx3d's zero-GC BVH/skeletal/draw-plan frame engine (AVX2 Plan 9 .s or PureGo).
func (s *Scene) Step(dt float32) uint32 {
	s.Time += dt
	for i := range s.Objects {
		rate := s.Objects[i].SpinRate
		if rate != 0 {
			ni := s.Objects[i].NodeID
			half := 0.5 * float64(s.Time*rate)
			s.Graph.Nodes[ni].Local.Rotation = gfx3d.Quat{
				Y: float32(math.Sin(half)),
				W: float32(math.Cos(half)),
			}
		}
	}
	s.Graph.UpdateWorldMatrices()
	arena := s.EnsureArena()
	s.LastVis = arena.StepFrame(s.Frame)
	s.Frame++
	return s.LastVis
}

// QuatY returns a unit quaternion representing rotation around +Y by angle radians.
func QuatY(angle float32) gfx3d.Quat {
	h := 0.5 * float64(angle)
	return gfx3d.Quat{Y: float32(math.Sin(h)), W: float32(math.Cos(h))}
}

// normalMat3Padded extracts the upper-left 3x3 cofactor/normal matrix from a column-major
// Mat4f, falling back to upper-left 3x3 when singular, padded into 3x vec4f (48 B).
func normalMat3Padded(m gfx3d.Mat4f) [12]float32 {
	a00, a01, a02 := m[0], m[4], m[8]
	a10, a11, a12 := m[1], m[5], m[9]
	a20, a21, a22 := m[2], m[6], m[10]

	c00 := a11*a22 - a12*a21
	c01 := a12*a20 - a10*a22
	c02 := a10*a21 - a11*a20
	det := a00*c00 + a01*c01 + a02*c02
	if math.Abs(float64(det)) < 1e-8 {
		return [12]float32{
			a00, a10, a20, 0,
			a01, a11, a21, 0,
			a02, a12, a22, 0,
		}
	}
	inv := float32(1.0 / float64(det))
	// Inverse transpose = cofactor matrix / determinant. Pack columns,
	// including the sign of mirrored scales, at a 16-byte stride.
	c10 := a02*a21 - a01*a22
	c11 := a00*a22 - a02*a20
	c12 := a01*a20 - a00*a21
	c20 := a01*a12 - a02*a11
	c21 := a02*a10 - a00*a12
	c22 := a00*a11 - a01*a10
	return [12]float32{
		c00 * inv, c10 * inv, c20 * inv, 0,
		c01 * inv, c11 * inv, c21 * inv, 0,
		c02 * inv, c12 * inv, c22 * inv, 0,
	}
}

// buildFrameUniform builds the std140/std430/Metal-exact 128 B UniformSlab for an object.
// UniformSlab.ModelMatrix carries VP * Model because std/gfx3d shaders compute
// `clip_pos = u_frameuniforms.model_matrix * vec4(position, 1.0)`.
func (s *Scene) buildFrameUniform(obj Object, vp gfx3d.Mat4f) gfx3d.UniformSlab {
	world := s.Graph.Nodes[obj.NodeID].World
	return gfx3d.UniformSlab{
		ModelMatrix:  vp.Mul(world),
		NormalMatrix: normalMat3Padded(world),
		MaterialParams: gfx3d.Vec4f{
			X: obj.Material.PBR.Roughness,
			Y: obj.Material.PBR.Metalness,
			Z: obj.Material.PBR.BaseColor.W,
			W: 1.0,
		},
	}
}

// BuildDefaultDemoScene constructs a rich multi-object lit 3D scene suitable for
// verifying real Vulkan 1.3 rendering, Metal parity, and WebGPU/WebGL2 browser output.
func BuildDefaultDemoScene() *Scene {
	s := NewScene()
	s.AddLight(DirectionalLight("key", gfx3d.Vec3f{X: 0.45, Y: 0.80, Z: 0.38}, gfx3d.Vec3f{X: 1.0, Y: 0.98, Z: 0.94}, 1.0))
	s.AddLight(HemisphereLight("hemi", gfx3d.Vec3f{X: 0.52, Y: 0.68, Z: 0.92}, 0.45))

	// Ground plane.
	_, _ = s.AddMesh("ground", -1, gfx3d.Transform{
		Translation: gfx3d.Vec3f{X: 0, Y: -0.95, Z: 0},
		Rotation:    gfx3d.Quat{W: 1},
		Scale:       gfx3d.Vec3f{X: 1, Y: 1, Z: 1},
	}, PlaneMesh("ground_plane", 7.0, 7.0), MatteMaterial("slate_floor", 0.22, 0.27, 0.36, 0.82))

	// Hero metallic cobalt cube.
	hero, _ := s.AddMesh("hero_cube", -1, gfx3d.Transform{
		Translation: gfx3d.Vec3f{X: -0.35, Y: 0.05, Z: 0.0},
		Rotation:    QuatY(0.55),
		Scale:       gfx3d.Vec3f{X: 1, Y: 1, Z: 1},
	}, CubeMesh("hero_cube_mesh", 1.55, 1.55, 1.55), MetallicMaterial("cobalt_metal", 0.24, 0.58, 0.96, 0.28, 0.65, 0.5))
	s.Objects[hero].SpinRate = 0.7

	// Warm gold pyramid floating beside hero.
	pyr, _ := s.AddMesh("gold_pyramid", -1, gfx3d.Transform{
		Translation: gfx3d.Vec3f{X: 1.45, Y: -0.1, Z: 0.55},
		Rotation:    QuatY(-0.35),
		Scale:       gfx3d.Vec3f{X: 1, Y: 1, Z: 1},
	}, PyramidMesh("pyramid_mesh", 1.25, 1.65), MetallicMaterial("warm_gold", 0.96, 0.68, 0.20, 0.24, 0.88, 0.3))
	s.Objects[pyr].SpinRate = -0.9

	// Emissive emerald octahedron perched above hero.
	gem, _ := s.AddMesh("beacon_gem", hero, gfx3d.Transform{
		Translation: gfx3d.Vec3f{X: 0.0, Y: 1.38, Z: 0.0},
		Rotation:    gfx3d.Quat{W: 1},
		Scale:       gfx3d.Vec3f{X: 1, Y: 1, Z: 1},
	}, OctahedronMesh("gem_mesh", 0.48), EmissiveMaterial("emerald_glow", 0.16, 0.94, 0.62, 0.85))
	s.Objects[gem].SpinRate = 1.4

	s.Graph.UpdateWorldMatrices()
	return s
}

// DefaultShaderProgram returns the canonical std/gfx3d PBR shader used across
// Vulkan (GLSL 450 SPIR-V), Metal (MSL), WebGPU (WGSL), and WebGL2 (GLSL 300 es).
func DefaultShaderProgram() gfx3d.ShaderProgram {
	return gfx3d.DefaultPBRShaderProgram("kuda_scene3d", gfx3d.ModLighting|gfx3d.ModCinema, false)
}
