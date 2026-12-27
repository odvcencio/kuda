//go:build !wasm

package scene3d

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/lint"
	"github.com/odvcencio/kuda/std/gfx3d"
	"github.com/odvcencio/kuda/std/netplay"
)

func TestStudio3DNetplay(t *testing.T) {
	kdPath := filepath.Join("..", "examples", "studio_3d_netplay.kd")
	src, err := os.ReadFile(kdPath)
	if err != nil {
		t.Fatalf("read %s: %v", kdPath, err)
	}

	// 1. Strict Watch-Out lint (KD7001-KD7004): 0 errors, 0 warnings.
	lrep, err := lint.LintKDSource(kdPath, src, lint.Options{
		Strict:              true,
		CheckArchInvariants: true,
	})
	if err != nil {
		t.Fatalf("lint.LintKDSource: %v", err)
	}
	if len(lrep.Findings) != 0 {
		t.Fatalf("studio_3d_netplay.kd lint findings: %+v", lrep.Findings)
	}

	// 2. check.CheckPath: 0 diagnostics.
	_, cres, err := check.CheckPath(kdPath)
	if err != nil {
		t.Fatalf("check.CheckPath: %v", err)
	}
	if cres == nil || len(cres.Diagnostics) > 0 {
		t.Fatalf("check.CheckPath diagnostics: %+v", cres)
	}

	// 3. frontend.Compile: 0 diagnostics.
	mod, diags, err := frontend.Compile(kdPath, src)
	if err != nil {
		t.Fatalf("frontend.Compile: %v\n%s", err, frontend.RenderDiagnostics(src, diags))
	}
	if len(diags) != 0 {
		t.Fatalf("unexpected frontend diagnostics:\n%s", frontend.RenderDiagnostics(src, diags))
	}

	// 4. Validate @step(hz=60, rollback=8) invariants via std/netplay.
	audit, err := netplay.ValidateStepFunc(mod, "StepWorldHash")
	if err != nil {
		t.Fatalf("ValidateStepFunc: %v", err)
	}
	if !audit.Valid || !audit.UsesEmpty || !audit.FlatState || !audit.NoPanic || audit.Hz != 60 || audit.RollbackFrames != 8 {
		t.Fatalf("StepWorldHash failed rollback audit: %+v", audit)
	}

	// 5. Compile to native C23 (ftlc -O3 --facts, zero_alloc=true) and run 60-frame match!
	const testSeed uint64 = 0x4B5544415F334431
	cRes, err := c23.Emit(mod, c23.Options{EmitMainWrapper: false, EnableDCE: true})
	if err != nil {
		t.Fatalf("c23.Emit: %v", err)
	}
	if strings.Contains(cRes.Source, "kd_fs_") || strings.Contains(cRes.Source, "memfs") {
		var hits []string
		for _, ln := range strings.Split(cRes.Source, "\n") {
			if strings.Contains(ln, "kd_fs_") || strings.Contains(ln, "memfs") {
				hits = append(hits, ln)
			}
		}
		t.Fatalf("pure studio_3d_netplay simulation unexpectedly pulled OS/FS/memfs runtime (%d lines): %v", len(hits), hits[:min(len(hits), 5)])
	}
	fnRun := cRes.FuncNames["RunMatch60"]
	fnQuery := cRes.FuncNames["SimArenaQuery"]
	if fnRun == "" || fnQuery == "" {
		t.Fatalf("missing emitted C23 symbols: %v", cRes.FuncNames)
	}

	tmp := t.TempDir()
	ftlc, err := c23.FindFTLC()
	if err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	cDriver := cRes.Source + "\n#include <stdio.h>\n#include <stdint.h>\nint main(void) {\n" +
		"  uint64_t seed = 0x4B5544415F334431ULL;\n" +
		"  uint64_t h = " + fnRun + "(seed);\n" +
		"  int32_t px = (int32_t)(uint32_t)" + fnQuery + "(seed, 60U, 1U);\n" +
		"  int32_t py = (int32_t)(uint32_t)" + fnQuery + "(seed, 60U, 2U);\n" +
		"  int32_t pz = (int32_t)(uint32_t)" + fnQuery + "(seed, 60U, 3U);\n" +
		"  uint32_t af = (uint32_t)" + fnQuery + "(seed, 60U, 4U);\n" +
		"  printf(\"%llu,%d,%d,%d,%u\\n\", (unsigned long long)h, px, py, pz, af);\n" +
		"  return 0;\n}\n"
	cPath := filepath.Join(tmp, "studio_3d.c")
	binPath := filepath.Join(tmp, "studio_3d")
	factsPath := filepath.Join(tmp, "facts.json")
	_ = os.WriteFile(cPath, []byte(cDriver), 0o600)
	if out, err := exec.Command(ftlc, "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--cache=off", "--facts="+factsPath, cPath, "-o", binPath).CombinedOutput(); err != nil {
		t.Fatalf("ftlc failed: %v\n%s", err, string(out))
	}

	// Verify allocates: null and syscall: null on all pure simulation funcs.
	rawFacts, _ := os.ReadFile(factsPath)
	var doc struct {
		Functions []struct {
			Name      string `json:"name"`
			Runtime   bool   `json:"runtime"`
			Allocates any    `json:"allocates"`
			Syscall   any    `json:"syscall"`
		} `json:"functions"`
	}
	if err := json.Unmarshal(rawFacts, &doc); err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, fn := range doc.Functions {
		if fn.Runtime || strings.HasPrefix(fn.Name, "kd_") || fn.Name == "main" {
			continue
		}
		checked++
		if fn.Allocates != nil {
			t.Fatalf("native func %s allocates: %v", fn.Name, fn.Allocates)
		}
		if fn.Syscall != nil {
			t.Fatalf("native func %s syscalls: %v", fn.Name, fn.Syscall)
		}
	}
	if checked == 0 {
		t.Fatal("expected at least 1 pure simulation function in ftlc --facts")
	}

	nOut, err := exec.Command(binPath).CombinedOutput()
	if err != nil {
		t.Fatalf("native exec failed: %v\n%s", err, string(nOut))
	}
	nativeVals := strings.TrimSpace(string(nOut))

	// 6. Compile exact same IR -> freestanding zero-import wasm32 and run live in Node!
	wasmBytes, err := wasm32.Emit(mod)
	if err != nil {
		t.Fatalf("wasm32.Emit: %v", err)
	}
	node := findNode()
	if node == "" {
		t.Skip("node unavailable")
	}
	wp := filepath.Join(tmp, "studio_3d.wasm")
	_ = os.WriteFile(wp, wasmBytes, 0o600)
	js := `
const fs = require("node:fs");
const m = new WebAssembly.Module(fs.readFileSync(process.argv[1]));
const imps = WebAssembly.Module.imports(m);
if (imps.length !== 0) throw new Error("expected 0 imports, got " + JSON.stringify(imps));
const e = new WebAssembly.Instance(m, {}).exports;
const seed = BigInt("0x4B5544415F334431");
const h = BigInt.asUintN(64, e.RunMatch60(seed));
const px = Number(BigInt.asIntN(32, e.SimArenaQuery(seed, 60, 1)));
const py = Number(BigInt.asIntN(32, e.SimArenaQuery(seed, 60, 2)));
const pz = Number(BigInt.asIntN(32, e.SimArenaQuery(seed, 60, 3)));
const af = Number(BigInt.asUintN(32, e.SimArenaQuery(seed, 60, 4)));
console.log([h.toString(), px, py, pz, af].join(","));
`
	wOut, err := exec.Command(node, "-e", js, wp).CombinedOutput()
	if err != nil {
		t.Fatalf("node wasm32 exec failed: %v\n%s", err, string(wOut))
	}
	wasmVals := strings.TrimSpace(string(wOut))

	if nativeVals != wasmVals {
		t.Fatalf("60-frame native vs WASM32 parity mismatch:\n  native=%s\n  wasm32=%s", nativeVals, wasmVals)
	}
	t.Logf("STUDIO_3D_PARITY_OK seed=0x%x wasm=%dB zero_alloc=%d/%d native==wasm32=%s",
		testSeed, len(wasmBytes), checked, checked, nativeVals)

	// 7. Feed the resulting 3D Q16.16 UniformSlab pose directly into scene3d's render pipeline!
	parts := strings.Split(nativeVals, ",")
	if len(parts) != 5 {
		t.Fatalf("unexpected simulation tuple: %q", nativeVals)
	}
	pxQ16, _ := strconv.Atoi(parts[1])
	pyQ16, _ := strconv.Atoi(parts[2])
	pzQ16, _ := strconv.Atoi(parts[3])

	sc := BuildDefaultDemoScene()
	_ = sc.SetTransform(1, gfx3d.Transform{
		Translation: gfx3d.Vec3f{
			X: float32(pxQ16) / 65536.0,
			Y: float32(pyQ16) / 65536.0,
			Z: float32(pzQ16) / 65536.0,
		},
		Rotation: QuatY(0.55),
		Scale:    gfx3d.Vec3f{X: 1, Y: 1, Z: 1},
	})
	frame, err := sc.RenderToRGBA(128, 128)
	if err != nil {
		t.Fatalf("scene3d.RenderToRGBA: %v", err)
	}
	if len(frame.Pixels) != 128*128*4 || frame.DrawCalls == 0 || frame.Triangles == 0 {
		t.Fatalf("unexpected rendered frame: %+v", frame)
	}
	if frame.Backend == BackendVulkan && frame.LitPixels < 500 {
		t.Fatalf("expected lit geometry coverage on live Vulkan, got %d", frame.LitPixels)
	}
	t.Logf("STUDIO_3D_RENDER_OK backend=%s device=%q draws=%d tris=%d lit=%d/%d sha256=%s",
		frame.Backend, frame.DeviceName, frame.DrawCalls, frame.Triangles, frame.LitPixels, 128*128, frame.SHA256[:16])
}
