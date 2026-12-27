package frontend_test

import (
	"testing"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func TestGenericIndexedParallelLoop(t *testing.T) {
	src := []byte(`pkg loop
func copyAll<T>(mut out: []mut T, input: []T) {
    guard out.len >= input.len else { return }
    par for i, value in input { out[i] = value }
}
func work(mut bytes: []mut u8, a: []u8, mut samples: []mut i64, b: []i64) {
    copyAll(bytes, a)
    copyAll(samples, b)
}
`)
	m, diags, err := frontend.Compile("loop.kd", src)
	if err != nil || len(diags) != 0 {
		t.Fatalf("compile: %v\n%s", err, frontend.RenderDiagnostics(src, diags))
	}
	found := 0
	for _, fn := range m.Funcs {
		for _, st := range fn.Body {
			if loop, ok := st.(*ir.ForRange); ok && loop.Parallel {
				found++
			}
		}
	}
	if found != 2 {
		t.Fatalf("expected a parallel loop in both specializations, got %d", found)
	}
}
