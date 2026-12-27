package scene3d

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	jsbridge "github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/std/gfx3d"
)

func instanceRow(x, alpha float32) []float32 {
	return []float32{
		0, 0, -2, 0, 0, 3, 0, 0, 4, 0, 0, 0, x, 1, -5, 1,
		0.125, 0.25, 0.5, alpha,
	}
}

func instancePlan(t *testing.T, s *Scene) *BrowserPlan {
	t.Helper()
	p, err := BuildBrowserPlan(s, 320, 180)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func checkInstanceData(t *testing.T, got []byte, want []float32) {
	t.Helper()
	if len(got) != len(want)*4 {
		t.Fatalf("got %d instance bytes, want %d", len(got), len(want)*4)
	}
	for i, v := range want {
		if f := math.Float32frombits(binary.LittleEndian.Uint32(got[4*i:])); f != v {
			t.Errorf("instance float %d = %g, want %g", i, f, v)
		}
	}
}

func TestBrowserInstancesReplaceAndUpdate(t *testing.T) {
	s := BuildDefaultDemoScene()
	s.Objects = s.Objects[:1]
	ordinary := instancePlan(t, s)
	data := append(instanceRow(-1, 1), instanceRow(2, .5)...)
	if err := s.SetInstances(0, data); err != nil {
		t.Fatal(err)
	}
	clear(data)
	before := instancePlan(t, s)
	update := instanceRow(9, .125)
	if err := s.UpdateInstances(0, 1, update); err != nil {
		t.Fatal(err)
	}
	clear(update)
	after := instancePlan(t, s)
	checkInstanceData(t, before.InstanceBytes, append(instanceRow(-1, 1), instanceRow(2, .5)...))
	checkInstanceData(t, after.InstanceBytes, append(instanceRow(-1, 1), instanceRow(9, .125)...))
	if !bytes.Equal(before.CommandStream, after.CommandStream) || before.ShaderBundleHash != after.ShaderBundleHash {
		t.Fatal("data-only update changed commands or shaders")
	}
	if err := s.SetInstances(0, instanceRow(4, .25)); err != nil {
		t.Fatal(err)
	}
	checkInstanceData(t, instancePlan(t, s).InstanceBytes, instanceRow(4, .25))
	if err := s.SetInstances(0, nil); err != nil {
		t.Fatal(err)
	}
	empty := instancePlan(t, s)
	if empty.DrawCalls != 0 || empty.Triangles != 0 || len(empty.VertexBytes)+len(empty.UniformBytes)+len(empty.MaterialBytes)+len(empty.InstanceBytes) != 0 {
		t.Fatal("an empty stream submitted geometry")
	}
	if err := s.ResetInstances(0); err != nil {
		t.Fatal(err)
	}
	reset := instancePlan(t, s)
	if len(reset.InstanceBytes) != 0 || reset.DrawCalls != 1 ||
		!bytes.Equal(reset.CommandStream, ordinary.CommandStream) || reset.ShaderBundleHash != ordinary.ShaderBundleHash {
		t.Fatal("reset did not restore an ordinary draw")
	}
}

func TestBrowserInstancesRejectInvalidData(t *testing.T) {
	s := BuildDefaultDemoScene()
	s.Objects = s.Objects[:1]
	data := instanceRow(3, .5)
	if err := s.UpdateInstances(0, 0, data); err == nil {
		t.Fatal("patch accepted on an ordinary mesh")
	}
	if err := s.SetInstances(0, data); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateInstances(0, 1, nil); err != nil {
		t.Fatalf("empty update at end: %v", err)
	}
	for name, err := range map[string]error{
		"negative object":     s.SetInstances(-1, data),
		"missing object":      s.UpdateInstances(1, 0, data),
		"missing reset":       s.ResetInstances(1),
		"short row":           s.SetInstances(0, data[:19]),
		"short patch":         s.UpdateInstances(0, 0, data[:1]),
		"invalid translation": s.SetInstances(0, instanceRow(float32(math.Inf(1)), 1)),
		"invalid alpha":       s.UpdateInstances(0, 0, instanceRow(1, float32(math.NaN()))),
		"negative start":      s.UpdateInstances(0, -1, data),
		"overflow start":      s.UpdateInstances(0, math.MaxInt, data),
		"past end":            s.UpdateInstances(0, 1, data),
		"too many":            s.UpdateInstances(0, 0, append(instanceRow(2, 1), data...)),
	} {
		if err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	checkInstanceData(t, instancePlan(t, s).InstanceBytes, data)
}

func TestBrowserInstancesMixedDraws(t *testing.T) {
	s := BuildDefaultDemoScene()
	ordinary := instancePlan(t, s)
	for id, data := range map[ObjectID][]float32{
		0: append(instanceRow(2, .25), instanceRow(5, .75)...),
		2: nil,
		3: instanceRow(-2, .5),
	} {
		if err := s.SetInstances(id, data); err != nil {
			t.Fatal(err)
		}
	}
	s.Objects[3].Visible = false
	p := instancePlan(t, s)
	identity := []float32{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 1, 1, 1, 1}
	checkInstanceData(t, p.InstanceBytes, append(append(instanceRow(2, .25), instanceRow(5, .75)...), identity...))
	if p.DrawCalls != 2 || p.Triangles != 2*2+12 || len(p.VertexBytes) != (6+36)*32 ||
		p.ShaderBundleHash == ordinary.ShaderBundleHash || p.FrameGraphDigest == ordinary.FrameGraphDigest {
		t.Fatalf("mixed plan: %d draws, %d triangles, %d vertex bytes", p.DrawCalls, p.Triangles, len(p.VertexBytes))
	}
	var gpu gfx3d.MockGPU
	if _, err := gpu.Execute(p.CommandStream); err != nil {
		t.Fatal(err)
	}
	want := []gfx3d.MockGPURecord{
		{Op: "set_bind_group", Arg0: 0, Arg1: 8},
		{Op: "set_bind_group", Arg0: 1, Arg1: 9},
		{Op: "set_vertex_buffer", Arg0: 0, Arg1: 4, Arg3: 6 * 32},
		{Op: "set_vertex_buffer", Arg0: 1, Arg1: 5, Arg3: 160},
		{Op: "draw", Arg0: 6, Arg1: 2},
		{Op: "set_bind_group", Arg0: 0, Arg1: 10},
		{Op: "set_bind_group", Arg0: 1, Arg1: 11},
		{Op: "set_vertex_buffer", Arg0: 0, Arg1: 4, Arg2: 6 * 32, Arg3: 36 * 32},
		{Op: "set_vertex_buffer", Arg0: 1, Arg1: 5, Arg2: 160, Arg3: 80},
		{Op: "draw", Arg0: 36, Arg1: 1},
	}
	if len(gpu.Records) != len(want)+4 || !slices.Equal(gpu.Records[2:len(gpu.Records)-2], want) || gpu.Submissions != 1 {
		t.Fatalf("unexpected GPU stream: %+v", gpu.Records)
	}
	if len(p.UniformBytes) < 256+128 || len(p.MaterialBytes) < 256+64 ||
		!bytes.Equal(p.UniformBytes[256:256+128], ordinary.UniformBytes[128:256]) ||
		!bytes.Equal(p.MaterialBytes[256:256+64], ordinary.MaterialBytes[64:128]) {
		t.Fatal("second draw did not bind its own aligned frame and material")
	}
	s.Objects[0].Visible = false
	hidden := instancePlan(t, s)
	if len(hidden.InstanceBytes) != 0 || hidden.DrawCalls != 1 || hidden.ShaderBundleHash != ordinary.ShaderBundleHash {
		t.Fatal("hidden or empty stream selected the instanced pipeline")
	}
}

func TestBrowserInstancesMixedOpacity(t *testing.T) {
	s := BuildDefaultDemoScene()
	s.Objects = s.Objects[:3]
	s.Objects[0].Material.PBR.BaseColor.W = .5
	s.Objects[1].Material.PBR.BaseColor.W = .75
	s.Objects[2].Material.PBR.BaseColor.W = .25
	ordinary := instancePlan(t, s)
	if err := s.SetInstanceTransforms(1, instanceRow(2, 1)[:16]); err != nil {
		t.Fatal(err)
	}
	if err := s.SetInstances(2, instanceRow(-2, .5)); err != nil {
		t.Fatal(err)
	}
	read := func(b []byte, offset int) float32 {
		return math.Float32frombits(binary.LittleEndian.Uint32(b[offset:]))
	}
	check := func(p *BrowserPlan, stride int, want ...float32) {
		t.Helper()
		if p.InstanceStrideBytes != stride || p.DrawCalls != len(want) {
			t.Fatalf("unexpected layout: stride %d, draws %d", p.InstanceStrideBytes, p.DrawCalls)
		}
		for i, opacity := range want {
			frame := read(p.UniformBytes, i*BrowserUniformStride+120)
			base := read(p.MaterialBytes, i*BrowserUniformStride+12)
			tint := float32(1)
			if stride == 80 {
				tint = read(p.InstanceBytes, i*stride+76)
			}
			if frame*base*tint != opacity {
				t.Errorf("draw %d: frame %g * material %g * tint %g, want %g", i, frame, base, tint, opacity)
			}
		}
	}
	check(instancePlan(t, s), 80, .5, .75, .125)
	s.Objects[2].Visible = false
	check(instancePlan(t, s), 64, .5, .75)
	s.Objects[2].Visible = true
	for _, id := range []ObjectID{1, 2} {
		if err := s.ResetInstances(id); err != nil {
			t.Fatal(err)
		}
	}
	reset := instancePlan(t, s)
	if !bytes.Equal(reset.UniformBytes, ordinary.UniformBytes) || !bytes.Equal(reset.MaterialBytes, ordinary.MaterialBytes) ||
		!bytes.Equal(reset.CommandStream, ordinary.CommandStream) || reset.ShaderBundleHash != ordinary.ShaderBundleHash {
		t.Fatal("reset changed the ordinary pipeline or its packed records")
	}
}

func TestBrowserInstancesShaders(t *testing.T) {
	s := BuildDefaultDemoScene()
	if err := s.SetInstances(0, instanceRow(2, .5)); err != nil {
		t.Fatal(err)
	}
	p := instancePlan(t, s)
	for _, check := range []struct{ source, want string }{
		{p.WGSL, "u_frameuniforms.model_matrix * instance_transform * vec4<f32>(inp.position, 1.0)"},
		{p.WGSL, "out.instance_color = inp.instance_color"},
		{p.WGSL, "tint * inp.instance_color.rgb"},
		{p.WGSL, "u_frameuniforms.material_params.z * inp.instance_color.a"},
		{p.GLSL300ESVertex, "u_frameuniforms.model_matrix * instance_transform * vec4(in_position, 1.0)"},
		{p.GLSL300ESVertex, "v_instance_color = in_instance_color"},
		{p.GLSL300ESFragment, "tint * v_instance_color.rgb"},
		{p.GLSL300ESFragment, "u_frameuniforms.material_params.z * v_instance_color.a"},
	} {
		if !strings.Contains(check.source, check.want) {
			t.Errorf("missing shader operation %q", check.want)
		}
	}
	validateBrowserShaders(t, p)
}

// Run the generated bridge over real WASM memory with a recording GPU device.
// A fresh Fid slab in the documented allocation order needs no command patching.
func TestBrowserInstancesBridge(t *testing.T) {
	t.Run("colored", func(t *testing.T) { testInstanceBridge(t, true) })
	t.Run("transforms", func(t *testing.T) { testInstanceBridge(t, false) })
}

func testInstanceBridge(t *testing.T, colored bool) {
	node := findNode()
	if node == "" {
		t.Skip("node unavailable")
	}
	s := BuildDefaultDemoScene()
	s.Objects = s.Objects[:2]
	var err error
	if colored {
		err = s.SetInstances(0, append(instanceRow(-2, .5), instanceRow(3, 1)...))
	} else {
		err = s.SetInstanceTransforms(0, append(instanceRow(-2, .5)[:16:16], instanceRow(3, 1)[:16]...))
	}
	if err != nil {
		t.Fatal(err)
	}
	p := instancePlan(t, s)
	mod := ir.NewModule("instances")
	mod.Caps = append(mod.Caps, &ir.CapDecl{Name: "GpuTree", MountPath: "/gpu"})
	source, err := jsbridge.EmitCapBridge(mod, true)
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "bridge.mjs"), source, 0600); err != nil {
		t.Fatal(err)
	}
	input, err := json.Marshal(map[string]any{
		"colored": colored,
		"shader":  p.WGSL, "pipeline": p.PipelineDescriptor(2, 8, 16, true),
		"buffers": [][]byte{p.VertexBytes, p.InstanceBytes, p.UniformBytes, p.MaterialBytes},
		"groups":  p.BindGroupDescriptors(3, 6, 7), "commands": p.CommandStream,
	})
	if err != nil {
		t.Fatal(err)
	}
	const runner = `
import assert from "node:assert/strict";
import fs from "node:fs";
import {createCapBridge} from "./bridge.mjs";
const plan = JSON.parse(fs.readFileSync(0, "utf8"));
const stride = plan.colored ? 80 : 64;
const memory = new WebAssembly.Memory({initial: 2});
let bytes = new Uint8Array(memory.buffer);
let words = new Uint32Array(memory.buffer);
const draws = [], writes = [], groups = [], slots = [];
let submits = 0;
const dev = {
  createTexture: () => ({createView: () => ({})}),
  createShaderModule: ({code}) => ({code}),
  createComputePipeline({compute}) {
    assert.equal(compute.entryPoint, "cs_main");
    return {};
  },
  createRenderPipeline({vertex, fragment}) {
    assert.equal(vertex.module.code, plan.shader);
    assert.equal(vertex.entryPoint, "vs_main");
    assert.equal(fragment.entryPoint, "fs_main");
    assert.equal(fragment.targets[0].blend.color.srcFactor, "src-alpha");
    assert.equal(fragment.targets[0].format, "rgba8unorm");
    const [mesh, batch] = vertex.buffers;
    assert.deepEqual([mesh.stepMode,mesh.arrayStride,batch.stepMode,batch.arrayStride], ["vertex",32,"instance",stride]);
    assert.deepEqual(mesh.attributes.map(a => a.offset), [0,12,24]);
    const locations = plan.colored ? [3,4,5,6,7] : [3,4,5,6];
    assert.deepEqual(batch.attributes, locations.map((shaderLocation,i) => ({shaderLocation,offset:16*i,format:"float32x4"})));
    return {getBindGroupLayout: i => i};
  },
  createBuffer: ({size}) => ({size}),
  createBindGroup: ({layout,entries}) => ({layout,...entries[0].resource}),
  queue: {
    writeBuffer(buf,off,mem,ptr,len) {
      assert.equal(mem,memory.buffer);
      assert.equal(buf.size,len);
      writes.push(buf);
    },
    submit() { submits++; }
  },
  createCommandEncoder: () => ({
    beginRenderPass: () => ({
      setPipeline(p) { assert.ok(p.getBindGroupLayout); },
      setBindGroup(i,b) {
        assert.equal(b.layout,i);
        assert.equal(b.buffer,writes[2+i]);
        assert.equal(b.offset,256*draws.length);
        assert.equal(b.size,i ? 64 : 128);
        groups.push(i);
      },
      setVertexBuffer(i,b,off,len) {
        assert.equal(b,writes[i]);
        slots.push([i,off,len]);
      },
      draw(...d) { draws.push(d); },
      end() {}
    }),
    finish: () => ({})
  })
};
const bridge = createCapBridge({memory,gpuDevice:dev});
const gpu = bridge.imports.p9_gpu;
const open = (kind, d) => { words.set(d, 16); return gpu.open(0,kind,64,d.length*4); };
bytes.set(Buffer.from("vs_main"),8);
bytes.set(Buffer.from("fs_main"),16);
bytes.set(Buffer.from(plan.shader),1024);
assert.equal(open(20,[0,1]),1);
assert.equal(open(17,[1024,Buffer.byteLength(plan.shader)]),2);
assert.equal(open(18,plan.pipeline.slice(0,-1)),0);
const checkEntries = () => {
  for (const [name,slot] of [["vs_main",1],["fs_main",2],["cs_main",1]]) {
    const d = name === "cs_main" ? [2,0,0,7] : plan.pipeline.slice();
    const last = bytes.length - name.length;
    bytes.set(Buffer.from(name),last);
    for (const ptr of [last + 1,bytes.length,0xffffffff]) {
      d[slot] = ptr;
      assert.equal(open(18,d),0);
    }
    d[slot] = last;
    assert.equal(open(18,d),3);
    assert.equal(gpu.close(3),0);
  }
};
checkEntries();
memory.grow(1);
bytes = new Uint8Array(memory.buffer);
words = new Uint32Array(memory.buffer);
checkEntries();
assert.equal(open(18,plan.pipeline),3);
for (const [i,b64] of plan.buffers.entries()) {
  const buf = Buffer.from(b64,"base64");
  bytes.set(buf,1024);
  const fd = open(16,[buf.length,i<2 ? 0x28 : 0x48]);
  assert.equal(gpu.write(fd,1024,buf.length,0),buf.length);
}
for (const g of plan.groups) open(19,g);
const cmd = Buffer.from(plan.commands,"base64");
bytes.set(cmd,1024);
gpu.write(bridge.mountGPU(dev,[]),1024,cmd.length,0);
assert.deepEqual(draws,[[6,2,0,0],[36,1,0,0]]);
assert.deepEqual(slots,[[0,0,192],[1,0,2*stride],[0,192,1152],[1,2*stride,stride]]);
assert.deepEqual(groups,[0,1,0,1]);
assert.equal(writes.length,4);
assert.equal(submits,1);
`
	cmd := exec.Command(node, "--input-type=module", "-e", runner)
	cmd.Dir, cmd.Stdin = tmp, bytes.NewReader(input)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("instance bridge: %v\n%s", err, out)
	}
}

func TestBrowserInstanceTransforms(t *testing.T) {
	s := BuildDefaultDemoScene()
	s.Objects = s.Objects[:1]
	// 80 floats are either five transforms or four transform/color pairs.
	var rows []float32
	for i := range 5 {
		rows = append(rows, instanceRow(float32(i), 1)[:16]...)
	}
	if err := s.SetInstanceTransforms(0, rows); err != nil {
		t.Fatal(err)
	}
	before := instancePlan(t, s)
	if before.InstanceStrideBytes != 64 || before.Triangles != 10 ||
		strings.Contains(before.WGSL+before.GLSL300ESVertex+before.GLSL300ESFragment, "instance_color") ||
		!strings.Contains(before.WGSL, "instance_transform * vec4<f32>") || !strings.Contains(before.GLSL300ESVertex, "instance_transform * vec4(") {
		t.Fatal("expected five transform-only instances, without the color attribute")
	}
	validateBrowserShaders(t, before)
	for _, err := range []error{
		s.SetInstanceTransforms(0, rows[:15]),
		s.UpdateInstanceTransforms(0, 0, rows[:17]),
		s.UpdateInstanceTransforms(0, 4, rows[:32]),
		s.UpdateInstanceTransforms(0, math.MaxInt, rows[:16]),
		s.UpdateInstanceTransforms(0, 1, instanceRow(float32(math.NaN()), 1)[:16]),
		s.UpdateInstances(0, 0, make([]float32, 80)),
	} {
		if err == nil {
			t.Fatal("invalid transform patch accepted")
		}
	}
	checkInstanceData(t, instancePlan(t, s).InstanceBytes, rows)
	patch := instanceRow(8, 1)[:16]
	if err := s.UpdateInstanceTransforms(0, 3, patch); err != nil {
		t.Fatal(err)
	}
	copy(rows[3*16:], patch)
	clear(patch)
	checkInstanceData(t, instancePlan(t, s).InstanceBytes, rows)
	if err := s.SetInstances(0, rows); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateInstanceTransforms(0, 0, rows); err == nil {
		t.Fatal("transform update accepted on colored batch")
	}
	colored := instancePlan(t, s)
	if colored.InstanceStrideBytes != 80 || colored.Triangles != 8 || before.ShaderBundleHash == colored.ShaderBundleHash {
		t.Fatal("same 80 floats did not select four colored instances")
	}
	if err := s.SetInstanceTransforms(0, nil); err != nil {
		t.Fatal(err)
	}
	if p := instancePlan(t, s); p.DrawCalls != 0 || p.InstanceStrideBytes != 0 {
		t.Fatal("empty transform stream submitted geometry")
	}
}

func TestBrowserInstancesMixedStrides(t *testing.T) {
	s := BuildDefaultDemoScene()
	transforms := append(instanceRow(1, 1)[:16:16], instanceRow(-4, 1)[:16]...)
	if err := s.SetInstanceTransforms(0, transforms); err != nil {
		t.Fatal(err)
	}
	if err := s.SetInstances(2, instanceRow(3, .25)); err != nil {
		t.Fatal(err)
	}
	s.Objects[2].Material.PBR.BaseColor.W = .75
	s.Objects[3].Visible = false
	p := instancePlan(t, s)
	if p.DrawCalls != 3 || p.InstanceStrideBytes != 80 {
		t.Fatal("expected one 80-byte layout for all three draws")
	}
	var want []float32
	for _, first := range []int{0, 16} {
		want = append(want, transforms[first:first+16]...)
		want = append(want, 1, 1, 1, 1)
	}
	want = append(want, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 1, 1, 1, 1)
	want = append(want, instanceRow(3, .25)...)
	checkInstanceData(t, p.InstanceBytes, want)
	// The shader multiplies the material, frame and instance alpha exactly once.
	if binary.LittleEndian.Uint32(p.UniformBytes[512+120:]) != math.Float32bits(1) ||
		binary.LittleEndian.Uint32(p.MaterialBytes[512+12:]) != math.Float32bits(.75) {
		t.Fatal("frame and material alpha disagree")
	}
	s.Objects[2].Visible = false
	p = instancePlan(t, s)
	if p.InstanceStrideBytes != 64 {
		t.Fatal("hidden colors forced the larger stride")
	}
	checkInstanceData(t, p.InstanceBytes, append(transforms, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1))
}
