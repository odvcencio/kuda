package parity

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/native"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

// These cases reuse the numeric and behavioral corpora. No system toolchain
// is required to run the native suite. A new case in either corpus gets
// unoptimized, optimized and proof-guided runs automatically.
func TestDirectNativeParity(t *testing.T) {
	target, err := native.ParseTarget("host")
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	exercise := func(name, source string, want []byte, exit int) {
		t.Run(name, func(t *testing.T) {
			for _, mode := range []string{"unoptimized", "optimized", "proof"} {
				t.Run(mode, func(t *testing.T) {
					src := []byte(source)
					mod, ds, err := frontend.CompileForTarget(name+".kd", src, ir.TargetNative)
					if err != nil {
						t.Fatalf("%v\n%s", err, frontend.RenderDiagnostics(src, ds))
					}
					if mode == "proof" {
						if _, err = verify.OptimizeWithContractProofs(mod); err != nil {
							t.Fatal(err)
						}
					}
					if mode != "unoptimized" {
						ir.OptimizeModule(mod)
					}
					artifact, err := native.Emit(mod, target)
					if err != nil {
						t.Fatal(err)
					}
					if strings.Contains(source, "par for ") {
						var recorded bool
						for _, fn := range artifact.Receipt.Functions {
							for _, loop := range fn.Codegen.Loops {
								if loop.How == "single-worker" {
									recorded = true
								}
							}
						}
						if !recorded {
							t.Fatal("missing par for schedule in receipt")
						}
					}
					bin := filepath.Join(dir, name+"-"+mode+target.ExeSuffix())
					if err = os.WriteFile(bin, artifact.Image, 0700); err != nil {
						t.Fatal(err)
					}
					ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
					defer cancel()
					cmd := exec.CommandContext(ctx, bin)
					var stderr bytes.Buffer
					cmd.Stderr = &stderr
					out, err := cmd.Output()
					var status *exec.ExitError
					if err != nil && !errors.As(err, &status) {
						t.Fatal(err)
					}
					if cmd.ProcessState.ExitCode() != exit || !bytes.Equal(out, want) || stderr.Len() > 0 {
						t.Fatalf("exit %d stdout %x stderr %q, want exit %d stdout %x", cmd.ProcessState.ExitCode(), out, stderr.String(), exit, want)
					}
				})
			}
		})
	}
	for _, tc := range corpus(t) {
		encode := map[string]string{"i64": "Probe(3) as u64", "f32": "math.f32_bits(Probe(3)) as u64", "f64": "math.f64_bits(Probe(3))"}[tc.kind]
		main := fmt.Sprintf(`
func main() -> i32 {
    let bits: u64 = %s
    var b: [%d]u8
    for i in 0..b.len { b[i] = (bits >> ((i as u64) * 8u64)) as u8 }
    let bytes: []u8 = b[0..b.len]
    print(bytes)
    return b[0] as i32
}
`, encode, tc.width())
		want := binary.LittleEndian.AppendUint64(nil, tc.bits)[:tc.width()]
		exercise(tc.name, tc.source()+main, want, int(want[0]))
	}
	for _, tc := range parityCases {
		src := parityModuleSrc + fmt.Sprintf("\nfunc main() { println(%s(%d)) }\n", tc.name, tc.arg)
		if tc.wantTrap {
			exercise(tc.name, src, nil, 70)
		} else {
			exercise(tc.name, src, fmt.Appendln(nil, tc.want), 0)
		}
	}
}
