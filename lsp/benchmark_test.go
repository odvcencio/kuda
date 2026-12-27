package lsp

import (
	"strings"
	"testing"
)

func TestProfileHintsAreSnapshotBound(t *testing.T) {
	const source = `pkg demo
func mix(seed: u32) -> u32 {
  var n=seed
  for i in 0..4096 { n = (n ^ (n >> 4)) + (i as u32) }
  return n
}
bench "render block" (b: &mut Bench) {
  for i in 0..b.N { b.Consume(mix(i as u32)) }
}
`
	c := openParity(t, source, true)
	lenses := rpcResult[[]CodeLens](c, "textDocument/codeLens", c.at(0, 0))
	if len(lenses) != 2 {
		t.Fatalf("lenses: %+v", lenses)
	}
	res := rpcResult[params](c, "workspace/executeCommand", lenses[1].Command)
	if res["status"] != "passed" || !strings.Contains(res["summary"].(string), "mix") {
		t.Fatalf("%+v", res)
	}
	hints := func() string {
		h, err := c.server.inlayHints(c.uri, nil)
		if err != nil {
			t.Fatal(err)
		}
		return hintLabels(h)
	}
	if !strings.Contains(hints(), "% CPU") {
		t.Fatal(hints())
	}
	c.change(source + "\n")
	if strings.Contains(hints(), "% CPU") {
		t.Fatal("profile hints survived a source edit")
	}
}
