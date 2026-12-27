package scene3d

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"
	"testing"

	"github.com/odvcencio/kuda/std/gfx3d"
)

func TestBrowserPlanV2MixedInstances(t *testing.T) {
	s := BuildDefaultDemoScene()
	for i := range s.Objects {
		s.Objects[i].Material.PBR.BaseColor.W = .5
	}
	tinted := instanceRow(4, .5)
	tr := instanceRow(7, 1)[:InstanceTransformStrideFloats]
	for _, err := range []error{
		s.SetInstances(0, tinted),
		s.SetInstanceTransforms(1, tr),
		s.SetInstances(2, nil),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	s.Objects[0].Mesh.Vertices = s.Objects[0].Mesh.Vertices[:4]
	plan, err := BuildBrowserPlanV2(s, indexedTestSurface(), map[ObjectID][]int{0: {0, 1, 2, 2, 3, 0}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateInstances(0, 0, instanceRow(-4, 1)); err != nil {
		t.Fatal(err)
	}
	frame, err := plan.Frame(1, 1)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := gfx3d.DecodeAndValidateGPUFrameV2(frame, plan.Manifest, gfx3d.DefaultDeviceLimits())
	if err != nil {
		t.Fatal(err)
	}
	var instances, uniforms, materials []byte
	for _, r := range decoded.Records {
		if r.Opcode != gfx3d.GpuOpWriteBuffer {
			continue
		}
		switch r.Words[0] {
		case instancesV2:
			instances = r.Data
		case uniformsV2:
			uniforms = r.Data
		case materialsV2:
			materials = r.Data
		}
	}
	if len(instances) != 3*80 {
		t.Fatalf("missing mixed instance upload, got %d bytes", len(instances))
	}
	checkInstanceData(t, instances[:80], identityInstance[:])
	checkInstanceData(t, instances[80:160], tinted)
	checkInstanceData(t, instances[160:], append(tr, 1, 1, 1, 1))
	if string(plan.shader) != instancePlan(t, s).WGSL {
		t.Fatal("v2 did not select the mixed WGSL shader")
	}
	f32 := func(data []byte) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(data)) }
	for _, draw := range []struct {
		obj, row int
		alpha    float32
	}{{0, 1, .25}, {1, 2, .5}, {3, 0, .5}} {
		off := draw.obj * uniformStrideV2
		got := f32(materials[off+12:]) * f32(uniforms[off+120:]) * f32(instances[draw.row*80+76:])
		if got != draw.alpha {
			t.Errorf("object %d opacity = %g, want %g", draw.obj, got, draw.alpha)
		}
	}
}

func TestBrowserPlanV2InstanceLimits(t *testing.T) {
	s := BuildDefaultDemoScene()
	if err := s.SetInstanceTransforms(0, identityInstance[:16]); err != nil {
		t.Fatal(err)
	}
	for _, capacities := range []map[ObjectID]int{
		{-1: 1}, {4: 1}, {1: 1}, {0: 0}, {0: -1}, {0: math.MaxInt},
	} {
		if _, err := BuildBrowserPlanV2WithInstanceCapacity(s, indexedTestSurface(), nil, capacities); err == nil {
			t.Fatalf("invalid reservation accepted: %v", capacities)
		}
	}
	plan, err := BuildBrowserPlanV2(s, indexedTestSurface(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(plan.shader) != instancePlan(t, s).WGSL || len(plan.instances) != 2*64 {
		t.Fatal("expected one identity and one 64-byte matrix without color")
	}
	before := bytes.Clone(plan.instances)
	ranges := slices.Clone(plan.ranges)
	for _, err := range []error{
		plan.SetInstances(0, make([]float32, 80)),
		plan.SetInstanceTransforms(0, make([]float32, 32)),
		plan.SetInstanceTransforms(1, identityInstance[:16]),
		plan.UpdateInstanceTransforms(0, 0, identityInstance[:15]),
		plan.UpdateInstanceTransforms(0, 1, identityInstance[:16]),
		plan.UpdateInstanceTransforms(0, math.MaxInt, nil),
		plan.UpdateInstanceTransforms(0, -1, nil),
		plan.UpdateInstances(-1, 0, nil),
		plan.UpdateInstances(4, 0, nil),
		plan.SetInstanceTransforms(0, instanceRow(float32(math.Inf(1)), 1)[:16]),
	} {
		if err == nil {
			t.Error("invalid instance edit accepted")
		}
	}
	if !bytes.Equal(before, plan.instances) || !slices.Equal(ranges, plan.ranges) {
		t.Fatal("rejected edits changed stream data or dirty ranges")
	}
}

func TestBrowserPlanV2EmptyAndReplacedInstances(t *testing.T) {
	s := BuildDefaultDemoScene()
	s.Objects = s.Objects[:1]
	if err := s.SetInstances(0, nil); err != nil {
		t.Fatal(err)
	}
	p, err := BuildBrowserPlanV2(s, indexedTestSurface(), nil)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := p.Frame(1, 1)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := gfx3d.DecodeAndValidateGPUFrameV2(frame, p.Manifest, gfx3d.DefaultDeviceLimits())
	if err != nil || decoded.Draws != 0 || len(p.instances) != 0 {
		t.Fatalf("empty stream produced a draw or buffer: %v", err)
	}
	p, err = BuildBrowserPlanV2WithInstanceCapacity(s, indexedTestSurface(), nil, map[ObjectID]int{0: 4})
	if err != nil {
		t.Fatal(err)
	}
	data := make([]float32, 80) // four RGBA rows or five matrices
	if p.SetInstanceTransforms(0, data) == nil {
		t.Fatal("changed input layout")
	}
	if err := p.SetInstances(0, data); err != nil {
		t.Fatal(err)
	}
	data[0] = 9
	if _, err := p.Frame(1, 1); err != nil {
		t.Fatal(err)
	}
	for _, index := range []int{2, 1} {
		if err := p.UpdateInstances(0, index, instanceRow(float32(index), .75)); err != nil {
			t.Fatal(err)
		}
	}
	if p.ranges[0].instanceCount != 4 || p.ranges[0].dirtyStart != 80 || p.ranges[0].dirtyEnd != 240 {
		t.Fatal("adjacent edits did not produce a single two-row upload")
	}
	if p.UpdateInstances(0, 2, append(instanceRow(9, .25), instanceRow(8, float32(math.NaN()))...)) == nil {
		t.Fatal("non-finite edit accepted")
	}
	checkInstanceData(t, p.instances[:80], make([]float32, 20))
	checkInstanceData(t, p.instances[160:240], instanceRow(2, .75))
}
