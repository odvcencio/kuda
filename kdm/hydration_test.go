package kdm_test

import (
	"strings"
	"testing"

	"github.com/odvcencio/kuda/kdm"
)

func TestIslandInitialSignalProps(t *testing.T) {
	prog, diags, err := kdm.Compile("counter.kdm", []byte(`package demo
@island pub component Counter(secret: str, initial: i64, disabled: bool) uses /dom/counter:rw {
  signal count: i64 = initial
  signal locked: bool = disabled
  <output>{count}</output>
}`))
	if err != nil || kdm.HasErrors(diags) {
		t.Fatalf("compile: %v %v", diags, err)
	}
	var out strings.Builder
	props := kdm.Props{"initial": kdm.IntVal(9007199254740993), "disabled": kdm.BoolVal(true), "secret": kdm.StrVal("server-only")}
	if err := kdm.RenderSSR(&out, prog, "Counter", props, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "server-only") || !strings.Contains(out.String(), `data-kd-init='["0","9007199254740993","1"]'`) {
		t.Fatalf("wrong positional initializer or leaked server prop: %s", out.String())
	}
}
