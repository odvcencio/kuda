package scene3d

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	jsbridge "github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/ir"
)

func findNode() string {
	for _, env := range []string{"KUDA_NODE", "NODE"} {
		if p := strings.TrimSpace(os.Getenv(env)); p != "" {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	}
	if p, err := exec.LookPath("node"); err == nil {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		matches, _ := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin", "node"))
		sort.Slice(matches, func(i, j int) bool {
			return compareNodeSemver(filepath.Base(filepath.Dir(filepath.Dir(matches[i]))),
				filepath.Base(filepath.Dir(filepath.Dir(matches[j])))) > 0
		})
		for _, cand := range matches {
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return cand
			}
		}
	}
	return ""
}

func compareNodeSemver(a, b string) int {
	pa := strings.Split(strings.TrimPrefix(a, "v"), ".")
	pb := strings.Split(strings.TrimPrefix(b, "v"), ".")
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var ai, bi int
		if i < len(pa) {
			ai, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			bi, _ = strconv.Atoi(pb[i])
		}
		if ai != bi {
			if ai < bi {
				return -1
			}
			return 1
		}
	}
	return strings.Compare(a, b)
}

func TestScene3DNoStdWebImport(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps: %v\n%s", err, string(out))
	}
	for _, dep := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.Contains(dep, "kuda/std/web") || strings.Contains(dep, "gotreesitter") || strings.Contains(dep, "grammargen") || strings.Contains(dep, "kuda/emit/") {
			t.Fatalf("scene3d must stay independent of std/web, parsers, and emitters; found dep %q", dep)
		}
	}
}

func TestSceneStepAndMockBackend(t *testing.T) {
	s := BuildDefaultDemoScene()
	vis := s.Step(1.0 / 60.0)
	if vis == 0 {
		t.Fatal("expected non-zero visible instances from std/gfx3d arena")
	}
	f, err := Render(s, RenderOptions{Backend: BackendMock, Width: 128, Height: 128})
	if err != nil {
		t.Fatalf("mock render: %v", err)
	}
	if f.DrawCalls != 4 || f.Triangles == 0 || f.LitPixels != 0 {
		t.Fatalf("unexpected mock frame: %+v", f)
	}
}

func TestMetalSpecLayoutParity(t *testing.T) {
	s := BuildDefaultDemoScene()
	plan, err := BuildMetalPlan(s)
	if err != nil {
		t.Fatalf("BuildMetalPlan: %v", err)
	}
	if !strings.Contains(plan.MSLSource, "fragment float4 fs_main") || len(plan.Bindings) != 2 {
		t.Fatalf("unexpected Metal plan: bindings=%d hash=%s", len(plan.Bindings), plan.ShaderHash)
	}
	for _, b := range plan.Bindings {
		if !b.ZeroDriftOK || b.StorageMode != "MTLResourceStorageModeShared" {
			t.Fatalf("bad Metal binding: %+v", b)
		}
	}
	if plan.Bindings[0].ByteSize != 128 || plan.Bindings[1].ByteSize != 64 {
		t.Fatalf("unexpected Metal uniform sizes: %+v", plan.Bindings)
	}
}

func TestNativeVulkanOffscreenRenderOnChi1(t *testing.T) {
	if !VulkanAvailable() {
		t.Skip("Vulkan backend unavailable on this host/target")
	}
	devs, err := ListVulkanDevices()
	if err != nil {
		t.Fatalf("ListVulkanDevices: %v", err)
	}
	if len(devs) == 0 {
		t.Fatal("expected at least one physical Vulkan device")
	}

	s := BuildDefaultDemoScene()
	f1, err := Render(s, RenderOptions{Backend: BackendVulkan, Width: 256, Height: 256})
	if err != nil {
		t.Fatalf("first Vulkan render: %v", err)
	}
	t.Logf("VULKAN_RENDER device=%q driver=%q time=%.2fms draws=%d tris=%d lit=%d/%d sha256=%s",
		f1.DeviceName, f1.DriverInfo, f1.FrameTimeMs, f1.DrawCalls, f1.Triangles, f1.LitPixels, 256*256, f1.SHA256)

	if f1.LitPixels < 4000 {
		t.Fatalf("expected substantial lit 3D geometry coverage on 256x256 framebuffer, got %d lit pixels", f1.LitPixels)
	}
	// Verify distinct lit colors (ground + cobalt hero + gold pyramid + emerald beacon).
	uniqueRGB := make(map[uint32]struct{})
	for i := 0; i < len(f1.Pixels); i += 4 {
		rgb := uint32(f1.Pixels[i])<<16 | uint32(f1.Pixels[i+1])<<8 | uint32(f1.Pixels[i+2])
		uniqueRGB[rgb] = struct{}{}
	}
	if len(uniqueRGB) < 16 {
		t.Fatalf("expected shaded gradient diversity across lit geometry, got only %d distinct RGB colors", len(uniqueRGB))
	}

	// Verify deterministic pixel output across identical second render.
	f2, err := Render(s, RenderOptions{Backend: BackendVulkan, Width: 256, Height: 256})
	if err != nil {
		t.Fatalf("second Vulkan render: %v", err)
	}
	if f1.SHA256 != f2.SHA256 {
		t.Fatalf("non-deterministic Vulkan framebuffer: %s != %s", f1.SHA256, f2.SHA256)
	}

	// Verify PPM export.
	ppm := filepath.Join(t.TempDir(), "frame.ppm")
	if err := WritePPM(ppm, f1.Width, f1.Height, f1.Pixels); err != nil {
		t.Fatalf("WritePPM: %v", err)
	}
	info, err := os.Stat(ppm)
	if err != nil || info.Size() < int64(256*256*3) {
		t.Fatalf("unexpected PPM file: err=%v info=%v", err, info)
	}
}

func TestBrowserWebGPUAndWebGL2ParityInNode(t *testing.T) {
	s := BuildDefaultDemoScene()
	plan, err := BuildBrowserPlan(s, 256, 256)
	if err != nil {
		t.Fatalf("BuildBrowserPlan: %v", err)
	}
	if plan.DrawCalls != 4 || plan.Triangles == 0 || plan.GatherBackend != "webgl2-gather-fragment" {
		t.Fatalf("unexpected browser plan: draws=%d tris=%d gather=%s", plan.DrawCalls, plan.Triangles, plan.GatherBackend)
	}
	if len(plan.UniformBytes) != 4*128 || len(plan.MaterialBytes) != 4*64 {
		t.Fatalf("unexpected uniform/material sizes: u=%d m=%d", len(plan.UniformBytes), len(plan.MaterialBytes))
	}

	validateBrowserShaders(t, plan)
	testBrowserBridge(t, plan)
}

func validateBrowserShaders(t *testing.T, plan *BrowserPlan) {
	t.Helper()
	tmp := t.TempDir()
	if naga, err := exec.LookPath("naga"); err == nil {
		wp := filepath.Join(tmp, "scene.wgsl")
		_ = os.WriteFile(wp, []byte(plan.WGSL), 0o600)
		if out, err := exec.Command(naga, wp).CombinedOutput(); err != nil {
			t.Fatalf("naga rejected browser WGSL: %v\n%s", err, string(out))
		}
	}
	if glslang, err := exec.LookPath("glslangValidator"); err == nil {
		for name, src := range map[string]string{"es.vert": plan.GLSL300ESVertex, "es.frag": plan.GLSL300ESFragment, "gather.frag": plan.GatherShader} {
			if err := os.WriteFile(filepath.Join(tmp, name), []byte(src), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if out, err := exec.Command(glslang, "-l", filepath.Join(tmp, "es.vert"), filepath.Join(tmp, "es.frag")).CombinedOutput(); err != nil {
			t.Fatalf("glslangValidator rejected linked shaders: %v\n%s", err, out)
		}
		if out, err := exec.Command(glslang, "-S", "frag", filepath.Join(tmp, "gather.frag")).CombinedOutput(); err != nil {
			t.Fatalf("glslangValidator rejected gather shader: %v\n%s", err, out)
		}
	}
}

func testBrowserBridge(t *testing.T, plan *BrowserPlan) {
	t.Helper()
	tmp := t.TempDir()
	node := findNode()
	if node == "" {
		t.Skip("node unavailable")
	}
	mod := ir.NewModule("scene3d_browser_test")
	mod.Caps = append(mod.Caps, &ir.CapDecl{Name: "GpuTree", MountPath: "/gpu"})
	bridgeJS, err := jsbridge.EmitCapBridge(mod, true)
	if err != nil {
		t.Fatalf("EmitCapBridge: %v", err)
	}
	bridgePath := filepath.Join(tmp, "bridge.mjs")
	cmdPath := filepath.Join(tmp, "cmd.bin")
	vboPath := filepath.Join(tmp, "vbo.bin")
	uboPath := filepath.Join(tmp, "ubo.bin")
	_ = os.WriteFile(bridgePath, bridgeJS, 0o600)
	_ = os.WriteFile(cmdPath, plan.CommandStream, 0o600)
	_ = os.WriteFile(vboPath, plan.VertexBytes, 0o600)
	_ = os.WriteFile(uboPath, plan.UniformBytes, 0o600)

	runner := fmt.Sprintf(`
import fs from "node:fs";
import { createCapBridge } from %q;
const cmdBytes = fs.readFileSync(%q);
const vboBytes = fs.readFileSync(%q);
const uboBytes = fs.readFileSync(%q);
const log = { writes: 0, draws: 0, submits: 0, destroyed: 0, verts: 0 };
const dev = {
  queue: {
    writeBuffer(_buf, _off, ab, _ptr, len) {
      if (!(ab instanceof ArrayBuffer)) throw new Error("not zero-copy ArrayBuffer");
      log.writes++;
    },
    submit(cmds) { log.submits += cmds.length; },
  },
  createBuffer() { return { destroy() { log.destroyed++; } }; },
  createTexture() { return { createView() { return { destroy() { log.destroyed++; } }; } }; },
  createCommandEncoder() {
    return {
      beginRenderPass() {
        return {
          setPipeline() {}, setBindGroup() {}, setVertexBuffer() {},
          draw(v) { log.draws++; log.verts += v; },
          end() {},
        };
      },
      finish() { return {}; },
    };
  },
};
const mem = new WebAssembly.Memory({ initial: 2 });
const u8 = new Uint8Array(mem.buffer);
const dv = new DataView(mem.buffer);
const br = createCapBridge({ memory: mem, gpuDevice: dev });
// Open contiguous Fid slots: view=1, dev=2, vbo=3, ubo=4
dv.setUint32(16, 0, true); dv.setUint32(20, 1, true);
const fView = br.imports.p9_gpu.open(0, 20, 16, 8);
const fDev  = br.mountGPU(dev, []);
dv.setUint32(32, vboBytes.byteLength, true); dv.setUint32(36, 0x28, true);
const fVBO  = br.imports.p9_gpu.open(0, 16, 32, 8);
dv.setUint32(48, uboBytes.byteLength, true); dv.setUint32(52, 0x48, true);
const fUBO  = br.imports.p9_gpu.open(0, 16, 48, 8);
u8.set(vboBytes, 1024);
br.imports.p9_gpu.write(fVBO, 1024, vboBytes.byteLength, 0);
u8.set(uboBytes, 16384);
br.imports.p9_gpu.write(fUBO, 16384, uboBytes.byteLength, 0);
// Patch stream viewFid & vertex bufFid for the 4 draws.
const cmdOff = 32768;
u8.set(cmdBytes, cmdOff);
dv.setUint32(cmdOff + 4, fView, true); // BeginRenderPass.viewFid at word 1
// Header words: BeginRenderPass(3) + SetPipeline(2) + SetBindGroup(2) = 7 words.
// Each draw: SetVertexBuffer(4) + Draw(5) = 9 words; bufFid is at +1.
for (let d = 0; d < %d; d++) {
  dv.setUint32(cmdOff + (7 + d * 9 + 1) * 4, fVBO, true);
}
const ops = br.imports.p9_gpu.write(fDev, cmdOff, cmdBytes.byteLength, 0);
if (log.draws !== %d || log.verts !== %d || log.writes !== 2 || log.submits !== 1) {
  throw new Error("unexpected browser gpu log: ops=" + ops + " " + JSON.stringify(log));
}
br.imports.p9_gpu.close(fUBO);
br.imports.p9_gpu.close(fVBO);
br.imports.p9_gpu.close(fView);
br.imports.p9_gpu.close(fDev);
if (br.stats().activeHandles !== 0 || log.destroyed !== 3) {
  throw new Error("Fid leak: " + JSON.stringify(br.stats()) + " destroyed=" + log.destroyed);
}
console.log("BROWSER_PARITY_OK draws=" + log.draws + " verts=" + log.verts + " ops=" + ops);
`, bridgePath, cmdPath, vboPath, uboPath, plan.DrawCalls, plan.DrawCalls, len(plan.VertexBytes)/32)
	rp := filepath.Join(tmp, "run_browser.mjs")
	_ = os.WriteFile(rp, []byte(runner), 0o600)
	out, err := exec.Command(node, rp).CombinedOutput()
	if err != nil {
		t.Fatalf("node browser parity failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "BROWSER_PARITY_OK") {
		t.Fatalf("unexpected node output: %s", string(out))
	}
}
