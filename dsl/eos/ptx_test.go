package eos

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/ptx"
)

func TestPTXTargets(t *testing.T) {
	assembler, _ := exec.LookPath("ptxas")
	for _, target := range strings.Fields("sm_75 sm_80 sm_86 sm_87 sm_88 sm_89 sm_90 sm_90a sm_100 sm_100a sm_100f sm_103 sm_103a sm_103f sm_110 sm_110a sm_110f sm_120 sm_120a sm_120f sm_121 sm_121a sm_121f") {
		t.Run(target, func(t *testing.T) {
			header, err := ptx.Header(target)
			if err != nil {
				t.Fatal(err)
			}
			source := header + q8MatVecPTX
			if strings.IndexFunc(source, func(r rune) bool { return r > 127 }) >= 0 {
				t.Fatal("PTX must be ASCII, including comments")
			}
			if !strings.Contains(source, "\n.target "+target+"\n") || !strings.Contains(source, ".reqntid 32, 1, 1") {
				t.Fatal("missing architecture or single-warp launch constraint")
			}
			if assembler == "" {
				return
			}
			dir := t.TempDir()
			path := filepath.Join(dir, "q8.ptx")
			if err := os.WriteFile(path, []byte(source), 0600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), assembler, "-arch="+target, "-o", filepath.Join(dir, "q8.cubin"), path)
			if out, err := cmd.CombinedOutput(); err != nil {
				if strings.Contains(string(out), "not defined for option 'gpu-name'") {
					t.Skipf("installed assembler lacks %s", target)
				}
				t.Fatalf("ptxas: %v\n%s", err, out)
			}
		})
	}
}

// A 131,073 x 32,768 projection has valid u32 extents. Its last row
// starts at byte 2^32, where a low-half multiplication aliases row zero.
// Check the driver instructions without allocating gigabytes on CI.
func TestQ8LargeMatrixAddresses(t *testing.T) {
	for _, instruction := range []string{
		"mad.wide.u32 %rd1, %r3, %r2, %rd1;",  // row * columns
		"shr.u32 %r11, %r2, 3;",               // columns / 32 * sizeof(float)
		"mad.wide.u32 %rd2, %r3, %r11, %rd2;", // row * scale bytes
		"mul.wide.u32 %rd11, %r3, 4;",         // row * sizeof(float)
	} {
		if !strings.Contains(q8MatVecPTX, instruction) {
			t.Fatalf("missing wide Q8 address calculation %q", instruction)
		}
	}
}

func TestCompileRejectsInvalidCUDATarget(t *testing.T) {
	for _, target := range []string{"sm_999", "sm_80\n.entry unexpected()", "sm_90, debug"} {
		_, err := CompileAll(context.Background(), &Program{}, CompileOptions{CUDATarget: target})
		if err == nil || !strings.Contains(err.Error(), "unsupported CUDA target") {
			t.Fatalf("target %q: %v", target, err)
		}
	}
}
