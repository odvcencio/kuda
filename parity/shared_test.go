package parity

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

// Exercise the same source and expected bits as the binary targets.
// Both frontend paths and strict interpretation must agree before and
// after optimization. A rejected or unmodeled case is a test failure.
func TestSharedSemantics(t *testing.T) {
	for _, tc := range corpus(t) {
		t.Run(tc.name, func(t *testing.T) {
			src := []byte(tc.source())
			t.Run("incremental", func(t *testing.T) {
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, "sample.kd"), src, 0600); err != nil {
					t.Fatal(err)
				}
				idx, res, err := check.CheckPath(dir)
				if err != nil {
					t.Fatal(err)
				}
				defer idx.Layer.Close()
				if len(res.Diagnostics) != 0 {
					t.Fatalf("checker rejected %s: %+v", tc.name, res.Diagnostics[0].Diag)
				}
			})
			for _, mode := range []string{"unoptimized", "optimized", "proof"} {
				t.Run(mode, func(t *testing.T) {
					mod, ds, err := frontend.Compile("sample.kd", src)
					if err != nil {
						t.Fatalf("%v: %s", err, frontend.RenderDiagnostics(src, ds))
					}
					if mode == "proof" {
						if _, err := verify.OptimizeWithContractProofs(mod); err != nil {
							t.Fatal(err)
						}
					}
					if mode != "unoptimized" {
						ir.OptimizeModule(mod)
					}
					args := []verify.MiriValue{{Kind: verify.MiriInt, Int: 3, Ty: ir.TyI64}}
					result, err := verify.EvalMIRI(mod, "Probe", args, verify.MiriConfig{
						MaxSteps: 200_000, StrictOverflow: true, StrictAliasing: true, CheckEnumDiscrim: true,
					})
					if err != nil {
						t.Fatal(err)
					}
					if !result.OK {
						t.Fatalf("interpreter: %v", result.Violations)
					}
					var got uint64
					v := result.Value
					if v.Ty.String() != tc.kind || v.Ty.IsFloat() != (v.Kind == verify.MiriFloat) {
						t.Fatalf("result type %s, want %s", v.Ty, tc.kind)
					}
					switch v.Kind {
					case verify.MiriInt:
						got = uint64(v.Int)
					case verify.MiriUint:
						got = v.Uint
					case verify.MiriFloat:
						if tc.kind == "f32" {
							got = uint64(math.Float32bits(float32(v.Float)))
						} else {
							got = math.Float64bits(v.Float)
						}
					default:
						t.Fatalf("unexpected result %v", v)
					}
					if got != tc.bits {
						t.Fatalf("bits 0x%x, want 0x%x", got, tc.bits)
					}
				})
			}
		})
	}
}
