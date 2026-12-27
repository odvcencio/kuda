package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildGoPkgEmbeddedCalls(t *testing.T) {
	for _, tc := range []struct {
		name, qualifier string
		pure, project   bool
	}{
		{"alias", "scalar", true, false},
		{"plain", "math", true, false},
		{"external-alias", "scalar", true, false},
		{"dual", "scalar", false, false},
		{"local-math", "scalar", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			write := func(name, data string) {
				t.Helper()
				path := filepath.Join(root, name)
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			src := "pkg spectatorgeom\nimport std.math"
			if tc.qualifier != "math" {
				src += " as " + tc.qualifier
			}
			src += "\nimport std.core as bounds\n"
			if tc.name == "external-alias" {
				src += "import geometry as math\n"
			}
			if tc.project {
				write("kuda.toml", "[package]\nname = \"spectatorgeom\"\n")
				write("math/local.kd", "pkg spectatorgeom.math\nfunc Atan2F64(y: f64, x: f64) -> f64 { return x + y }\n")
				src += "import spectatorgeom.math\n"
			} else {
				// A standalone file does not opt in to unrelated sibling sources.
				write("unrelated.kd", "pkg other\nfunc Broken(\n")
			}
			src += strings.ReplaceAll(`func Facing(y: f64, x: f64) -> f64 { return scalar.Atan2F64(y, x) }
func Facing32(y: f32, x: f32) -> f32 { return scalar.Atan2F32(y, x) }
func Limit(n: i64) -> i64 { return bounds.ClampI64(n, 1, 30) }
`, "scalar.", tc.qualifier+".")
			if tc.qualifier == "math" {
				src += "func Radius(x: f64) -> f64 { return math.sqrt(x) }\n"
			} else {
				src += "func Radius(x: f64) -> f64 { return sqrt(x) }\n"
			}
			if tc.project {
				src += "func Local() -> f64 { return math.Atan2F64(2.0, 5.0) }\n"
			}
			write("spectatorgeom.kd", src)
			out := filepath.Join(root, "out")
			args := []string{"--target=gopkg", "--no-cache", "--module=example.org/spectatorgeom", "-o", out}
			if tc.pure {
				args = append(args, "--purego")
			}
			if err := cmdBuild(append(args, filepath.Join(root, "spectatorgeom.kd"))); err != nil {
				t.Fatal(err)
			}
			write("out/angles_test.go", angleDriver)
			if tc.project {
				write("out/local_test.go", "package spectatorgeom\nimport \"testing\"\nfunc TestLocal(t *testing.T) { if Local() != 7 { t.Fatal(Local()) } }\n")
			}
			cmd := exec.Command("go", "test", "-count=1", ".")
			cmd.Dir = out
			cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
			if log, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("generated Go package: %v\n%s", err, log)
			}
			code, err := os.ReadFile(filepath.Join(out, "spectatorgeom_mir_purego.go"))
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(code, []byte("SinCosF64")) || bytes.Contains(code, []byte("math.Atan2(")) {
				t.Fatal("expected only reachable Kuda math implementations")
			}
		})
	}
}

func TestBuildGoPkgEmbeddedErrors(t *testing.T) {
	for _, tc := range []struct{ qualifier, symbol string }{
		{"scalar", "Atan2F64"},
		{"scalar", "atan_unit"},
		{"scalar", "MissingF64"},
		{"math", "MissingF64"},
	} {
		call := tc.qualifier + "." + tc.symbol + "(x)"
		t.Run(call, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "invalid.kd")
			imp := "std.math"
			if tc.qualifier != "math" {
				imp += " as " + tc.qualifier
			}
			src := "pkg invalid\nimport " + imp + "\nfunc F(x: f64) -> f64 { return " + call + " }\n"
			if err := os.WriteFile(file, []byte(src), 0600); err != nil {
				t.Fatal(err)
			}
			err := cmdBuild([]string{"--target=gopkg", "--purego", "-o", filepath.Join(dir, "out"), file})
			if err == nil || !strings.Contains(err.Error(), tc.symbol) {
				t.Fatalf("expected diagnostic for %s, got %v", call, err)
			}
		})
	}
}

const angleDriver = `package spectatorgeom
import (
    "math"
    "testing"
)
func TestAngles(t *testing.T) {
    for _, p := range [][2]float64{{3, 4}, {-3, -4}, {4, -3}, {-4, 3}, {1, 0}, {math.Inf(1), math.Inf(1)}} {
        got, want := Facing(p[0], p[1]), math.Atan2(p[0], p[1])
        if !(math.Abs(got-want) < 1e-14) || Facing32(float32(p[0]), float32(p[1])) != float32(want) {
            t.Fatalf("facing %v = %g, want %g", p, got, want)
        }
    }
    if !math.Signbit(Facing(math.Copysign(0,-1), 1)) || !math.IsNaN(Facing(math.NaN(), 1)) {
        t.Fatal("signed zero or NaN lost")
    }
    if Limit(-1) != 1 || Limit(15) != 15 || Limit(31) != 30 || Radius(9) != 3 {
        t.Fatal("second import or builtin failed")
    }
}
`
