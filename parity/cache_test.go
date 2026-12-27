package parity

import (
	"bytes"
	"testing"

	"github.com/odvcencio/kuda/emit/native"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
)

// The other tests execute the cold program. Also compare images after a
// real cache round trip. This detects repeated side effects, lost layout
// information and altered constants without needing a target toolchain.
func TestCachedModuleParity(t *testing.T) {
	cache, err := pkg.OpenCache(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range corpus(t) {
		t.Run(tc.name, func(t *testing.T) {
			src := []byte(tc.source() + "\nfunc main() -> i32 { return Probe(3) as i32 }\n")
			cold, ds, err := frontend.CompileForTarget(tc.name+".kd", src, ir.TargetNative)
			if err != nil {
				t.Fatalf("%v\n%s", err, frontend.RenderDiagnostics(src, ds))
			}
			key := pkg.HashBytes(src)
			if err := cache.Put(key, cold); err != nil {
				t.Fatal(err)
			}
			warm, ok := cache.Get(key)
			if !ok {
				t.Fatal("cache missed its own entry")
			}
			for _, target := range native.Targets() {
				a, err := native.Emit(cold, target)
				if err != nil {
					t.Fatalf("cold %s: %v", target, err)
				}
				b, err := native.Emit(warm, target)
				if err != nil {
					t.Fatalf("warm %s: %v", target, err)
				}
				if !bytes.Equal(a.Image, b.Image) {
					t.Fatalf("%s: image changed on cache hit (%d and %d bytes)", target, len(a.Image), len(b.Image))
				}
			}
		})
	}
}
