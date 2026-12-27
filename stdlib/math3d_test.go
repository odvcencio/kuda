package stdlib_test

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/lint"
)

func findNodePortable() string {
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
			return matches[i] > matches[j]
		})
		if len(matches) > 0 {
			return matches[0]
		}
	}
	return ""
}

func TestStdlibMath3DC23AndWasm32BitExactParity(t *testing.T) {
	ftlc := findFTLC()
	if ftlc == "" {
		t.Skip("ftlc not found")
	}
	node := findNodePortable()
	if node == "" {
		t.Skip("node not found")
	}

	math3dBytes, err := os.ReadFile("math3d.kd")
	if err != nil {
		t.Fatalf("read math3d.kd: %v", err)
	}
	// 1. Strict Watch-Out lint check (0 errors / 0 warnings).
	lrep, err := lint.LintKDSource("stdlib/math3d.kd", math3dBytes, lint.Options{
		Strict:              true,
		CheckArchInvariants: true,
	})
	if err != nil {
		t.Fatalf("lint.LintKDSource: %v", err)
	}
	if len(lrep.Findings) != 0 {
		t.Fatalf("expected 0 lint findings on math3d.kd, got %+v", lrep.Findings)
	}

	// 2. Append pure scalar test wrappers to exercise all math3d functions cleanly across C23 and WASM32.
	driverKD := string(math3dBytes) + `
pub fn test_quat_rot_x() -> f32 {
    // 90 deg rotation around Z: (0, 0, sin(45), cos(45)) applied to (1, 0, 0) => (0, 1, 0)
    let s: f32 = 0.70710678f32;
    let q: Quat = quat_norm(Quat.{ x: 0.0f32, y: 0.0f32, z: s, w: s });
    let r: Vec3f = quat_rotate_vec3(q, Vec3f.{ x: 1.0f32, y: 0.0f32, z: 0.0f32 });
    return r.x;
}

pub fn test_quat_rot_y() -> f32 {
    let s: f32 = 0.70710678f32;
    let q: Quat = quat_norm(Quat.{ x: 0.0f32, y: 0.0f32, z: s, w: s });
    let r: Vec3f = quat_rotate_vec3(q, Vec3f.{ x: 1.0f32, y: 0.0f32, z: 0.0f32 });
    return r.y;
}

pub fn test_mat4_trs_x() -> f32 {
    let t: Mat4f = mat4_translate(10.0f32, 20.0f32, 30.0f32);
    let sc: Mat4f = mat4_scale(2.0f32, 3.0f32, 4.0f32);
    let m: Mat4f = mat4_mul(t, sc);
    let p: Vec3f = mat4_transform_vec3(m, Vec3f.{ x: 1.0f32, y: 2.0f32, z: 3.0f32 });
    return p.x;
}

pub fn test_mat4_persp_m23() -> f32 {
    let p: Mat4f = mat4_perspective(1.0f32, 1.7777778f32, 0.1f32, 100.0f32);
    return p.m23;
}

pub fn test_ray_hit() -> i32 {
    let box_v: AABB3f = AABB3f.{ min_x: -1.0f32, min_y: -1.0f32, min_z: -1.0f32, max_x: 1.0f32, max_y: 1.0f32, max_z: 1.0f32 };
    let hit: bool = ray_aabb_hit(Vec3f.{ x: 0.0f32, y: 0.0f32, z: -5.0f32 }, Vec3f.{ x: 100000.0f32, y: 100000.0f32, z: 1.0f32 }, box_v);
    if hit { return 1; }
    return 0;
}

pub fn test_ray_miss() -> i32 {
    let box_v: AABB3f = AABB3f.{ min_x: -1.0f32, min_y: -1.0f32, min_z: -1.0f32, max_x: 1.0f32, max_y: 1.0f32, max_z: 1.0f32 };
    let hit: bool = ray_aabb_hit(Vec3f.{ x: 5.0f32, y: 5.0f32, z: -5.0f32 }, Vec3f.{ x: 100000.0f32, y: 100000.0f32, z: 1.0f32 }, box_v);
    if hit { return 1; }
    return 0;
}

pub fn test_spring_pos() -> f32 {
    let mut pos: f32 = 0.0f32;
    let mut vel: f32 = 0.0f32;
    let dt: f32 = 0.016f32;
    for _i in 0..60 {
        let next: f32 = spring_step_f32(pos, vel, 10.0f32, 8.0f32, dt);
        vel = (next - pos) / dt;
        pos = next;
    }
    return pos;
}

pub fn test_fx_dot() -> i64 {
    return fx_vec3_dot(
        Vec3Fx.{ x: 65536 * 2, y: 65536 * 3, z: 65536 * -4 },
        Vec3Fx.{ x: 65536 * 5, y: 65536 * -1, z: 65536 * 2 },
    );
}

pub fn test_fx_dist2() -> i64 {
    return fx_vec3_dist2(
        Vec3Fx.{ x: 0, y: 0, z: 0 },
        Vec3Fx.{ x: 65536 * 3, y: 65536 * 4, z: 0 },
    );
}

pub fn test_fx_sqrt_val(x: i64) -> i64 {
    return fx_sqrt(x);
}

pub fn test_fx_sin_val(a: i64) -> i64 {
    return fx_sin(a);
}

pub fn test_fx_cos_val(a: i64) -> i64 {
    return fx_cos(a);
}
`
	mod, diags, err := frontend.Compile("stdlib/math3d_test_wrap.kd", []byte(driverKD))
	if err != nil || len(diags) > 0 {
		t.Fatalf("frontend.Compile(math3d) failed: err=%v diags=%s", err, frontend.RenderDiagnostics([]byte(driverKD), diags))
	}

	tmp := t.TempDir()

	// 3. Backend A: C23 via ftlc -O3 --facts (zero_alloc=true!)
	cRes, err := c23.Emit(mod, c23.Options{})
	if err != nil {
		t.Fatalf("c23.Emit failed: %v", err)
	}
	cDriver := `
#include <stdio.h>
int main(void) {
    printf("%.6f %.6f %.6f %.6f %d %d %.6f %ld %ld %ld %ld %ld %ld %ld %ld %ld\n",
        (double)std_math3d_test_quat_rot_x(),
        (double)std_math3d_test_quat_rot_y(),
        (double)std_math3d_test_mat4_trs_x(),
        (double)std_math3d_test_mat4_persp_m23(),
        std_math3d_test_ray_hit(),
        std_math3d_test_ray_miss(),
        (double)std_math3d_test_spring_pos(),
        (long)std_math3d_test_fx_dot(),
        (long)std_math3d_test_fx_dist2(),
        (long)std_math3d_test_fx_sqrt_val(65536LL * 2),
        (long)std_math3d_test_fx_sqrt_val(65536LL * 9),
        (long)std_math3d_test_fx_sin_val(0),
        (long)std_math3d_test_fx_sin_val(102944),
        (long)std_math3d_test_fx_cos_val(0),
        (long)std_math3d_test_fx_sin_val(51472),
        (long)std_math3d_test_fx_cos_val(51472));
    return 0;
}
`
	cp := filepath.Join(tmp, "math3d.c")
	bp := filepath.Join(tmp, "math3d_bin")
	fp := filepath.Join(tmp, "facts.json")
	if err := os.WriteFile(cp, []byte(cRes.Source+"\n"+cDriver), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(ftlc, "--cache=off", "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--facts="+fp, cp, "-o", bp).CombinedOutput(); err != nil {
		t.Fatalf("ftlc compile failed: %v\n%s", err, string(out))
	}
	fraw, err := os.ReadFile(fp)
	if err != nil {
		t.Fatal(err)
	}
	var facts struct {
		Functions []struct {
			Name      string `json:"name"`
			Runtime   bool   `json:"runtime"`
			Allocates any    `json:"allocates"`
		} `json:"functions"`
	}
	if err := json.Unmarshal(fraw, &facts); err != nil {
		t.Fatal(err)
	}
	for _, fn := range facts.Functions {
		if !fn.Runtime && fn.Allocates != nil {
			t.Fatalf("ftlc --facts found heap allocation in %s: %v", fn.Name, fn.Allocates)
		}
	}
	cOut, err := exec.Command(bp).CombinedOutput()
	if err != nil {
		t.Fatalf("math3d native run failed: %v\n%s", err, string(cOut))
	}

	// 4. Backend B: freestanding 0-import WASM32 live in Node!
	art, err := wasm32.EmitArtifact(mod)
	if err != nil {
		t.Fatalf("wasm32.EmitArtifact(math3d) failed: %v", err)
	}
	wp := filepath.Join(tmp, "math3d.wasm")
	if err := os.WriteFile(wp, art.Bytes, 0o600); err != nil {
		t.Fatal(err)
	}
	js := `
import fs from "node:fs";
const bytes = fs.readFileSync(process.argv[2]);
const { instance } = await WebAssembly.instantiate(bytes, {});
const ex = instance.exports;
console.log([
  ex.test_quat_rot_x().toFixed(6),
  ex.test_quat_rot_y().toFixed(6),
  ex.test_mat4_trs_x().toFixed(6),
  ex.test_mat4_persp_m23().toFixed(6),
  ex.test_ray_hit(),
  ex.test_ray_miss(),
  ex.test_spring_pos().toFixed(6),
  ex.test_fx_dot().toString(),
  ex.test_fx_dist2().toString(),
  ex.test_fx_sqrt_val(65536n * 2n).toString(),
  ex.test_fx_sqrt_val(65536n * 9n).toString(),
  ex.test_fx_sin_val(0n).toString(),
  ex.test_fx_sin_val(102944n).toString(),
  ex.test_fx_cos_val(0n).toString(),
  ex.test_fx_sin_val(51472n).toString(),
  ex.test_fx_cos_val(51472n).toString(),
].join(" "));
`
	jp := filepath.Join(tmp, "run.mjs")
	if err := os.WriteFile(jp, []byte(js), 0o600); err != nil {
		t.Fatal(err)
	}
	wOut, err := exec.Command(node, jp, wp).CombinedOutput()
	if err != nil {
		t.Fatalf("node wasm32 math3d failed: %v\n%s", err, string(wOut))
	}

	cFields := strings.Fields(string(bytes.TrimSpace(cOut)))
	wFields := strings.Fields(string(bytes.TrimSpace(wOut)))
	if len(cFields) != 16 || len(wFields) != 16 {
		t.Fatalf("unexpected field counts: c=%v w=%v", cFields, wFields)
	}

	parseF := func(s string) float64 {
		v, _ := strconv.ParseFloat(s, 64)
		return v
	}
	// Check float32 accuracy.
	if math.Abs(parseF(cFields[0])) > 1e-4 || math.Abs(parseF(cFields[1])-1.0) > 1e-4 {
		t.Fatalf("quat 90deg rot inaccurate: (%s, %s)", cFields[0], cFields[1])
	}
	if math.Abs(parseF(cFields[2])-12.0) > 1e-4 {
		t.Fatalf("mat4 TRS expected x=12, got %s", cFields[2])
	}
	if math.Abs(parseF(cFields[3])+1.0) > 1e-4 {
		t.Fatalf("mat4 perspective m23 expected -1, got %s", cFields[3])
	}
	if cFields[4] != "1" || cFields[5] != "0" {
		t.Fatalf("ray_aabb hit/miss mismatch: %s %s", cFields[4], cFields[5])
	}
	if parseF(cFields[6]) < 9.5 || parseF(cFields[6]) > 10.1 {
		t.Fatalf("spring did not converge near 10: %s", cFields[6])
	}

	// CRITICAL: Bit-for-bit identical Q16.16 fixed-point results between native C23 and browser WASM32!
	for i := 7; i < 16; i++ {
		if cFields[i] != wFields[i] {
			t.Fatalf("Q16.16 rollback drift at field %d: C23=%s WASM32=%s", i, cFields[i], wFields[i])
		}
	}
	// Sanity-check mathematical accuracy of fixed-point ops.
	if cFields[7] != strconv.Itoa(-1*65536) { // 2*5 + 3*(-1) + (-4)*2 = 10 - 3 - 8 = -1
		t.Fatalf("fx_dot expected -65536, got %s", cFields[7])
	}
	if cFields[8] != strconv.Itoa(25*65536) { // 3^2 + 4^2 = 25
		t.Fatalf("fx_dist2 expected %d, got %s", 25*65536, cFields[8])
	}
	if cFields[10] != strconv.Itoa(3*65536) {
		t.Fatalf("fx_sqrt(9) expected %d, got %s", 3*65536, cFields[10])
	}
	if math.Abs(parseF(cFields[9])/65536.0-math.Sqrt2) > 1e-4 {
		t.Fatalf("fx_sqrt(2) inaccurate: %s", cFields[9])
	}
	if math.Abs(parseF(cFields[12])/65536.0-1.0) > 1e-3 || math.Abs(parseF(cFields[14])/65536.0-math.Sqrt(0.5)) > 1e-3 {
		t.Fatalf("fx_sin inaccurate: sin(pi/2)=%s sin(pi/4)=%s", cFields[12], cFields[14])
	}

	t.Logf("MATH3D OK: lint=0 diags=0 ftlc_zero_alloc=true wasm32=%dB C23==WASM32 Q16.16 bit-exact (0 ULP): fx=%v",
		len(art.Bytes), cFields[7:])
}
