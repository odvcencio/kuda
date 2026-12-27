package frontend_test

import (
	"testing"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
)

func TestWave4CCapInterfaceDiagnostics(t *testing.T) {
	cases := []struct {
		name string
		code string
		src  string
	}{
		{
			name: "KD4210_unknown_verb",
			code: "KD4210",
			src:  "pkg app\ncapability Bad {\n    teleport(dst: []mut u8) -> !usize\n}\n",
		},
		{
			name: "KD4210_bad_read_sig",
			code: "KD4210",
			src:  "pkg app\ncapability Bad {\n    read(x: i32) -> !usize\n}\n",
		},
		{
			name: "KD4211_missing_entry",
			code: "KD4211",
			src:  "pkg app\ncapability ReadSamples {\n    read(dst: []mut u8) -> !usize\n}\ncap Samples at \"/samples\" {\n    file \"pcm\": ro u8,\n}\n@entry(\"nope\")\nimpl ReadSamples for Samples {}\n",
		},
		{
			name: "KD4211_mode_insufficient",
			code: "KD4211",
			src:  "pkg app\ncapability WriteSamples {\n    write(src: []u8) -> !usize\n}\ncap Samples at \"/samples\" {\n    file \"pcm\": ro u8,\n}\n@entry(\"pcm\")\nimpl WriteSamples for Samples {}\n",
		},
		{
			name: "KD4212_delegate_widens_mode",
			code: "KD4212",
			src:  "pkg app\ncapability ReadSamples {\n    read(dst: []mut u8) -> !usize\n}\ncapability WriteSamples {\n    write(src: []u8) -> !usize\n}\ncap Samples at \"/samples\" {\n    file \"pcm\": rw u8,\n}\n@entry(\"pcm\")\nimpl ReadSamples for Samples {}\n@entry(\"pcm\")\nimpl WriteSamples for Samples {}\nfunc bad() ! uses /samples/pcm:rw {\n    let r = Samples_open_pcm_as_ReadSamples()?;\n    let w: Grant<Samples, WriteSamples> = delegate(&r)?;\n    clunk(w);\n    clunk(r);\n}\n",
		},
		{
			name: "KD4214_use_after_revoke",
			code: "KD4214",
			src:  "pkg app\ncapability ReadSamples {\n    read(dst: []mut u8) -> !usize\n}\ncap Samples at \"/samples\" {\n    file \"pcm\": ro u8,\n}\n@entry(\"pcm\")\nimpl ReadSamples for Samples {}\nfunc bad(dst: []mut u8) -> !usize uses /samples/pcm:ro {\n    let g = Samples_open_pcm_as_ReadSamples()?;\n    revoke(&g);\n    let n = g.read(dst)?;\n    clunk(g);\n    return n;\n}\n",
		},
		{
			name: "KD3003_unconsumed_grant",
			code: "KD3003",
			src:  "pkg app\ncapability ReadSamples {\n    read(dst: []mut u8) -> !usize\n}\ncap Samples at \"/samples\" {\n    file \"pcm\": ro u8,\n}\n@entry(\"pcm\")\nimpl ReadSamples for Samples {}\nfunc leak() ! uses /samples/pcm:ro {\n    let g = Samples_open_pcm_as_ReadSamples()?;\n}\n",
		},
		{
			name: "KD7004_path_too_deep",
			code: "KD7004",
			src:  "pkg app\ncapability ReadSamples {\n    read(dst: []mut u8) -> !usize\n}\ncap Deep at \"/a/b/c/d\" {\n    file \"pcm\": ro u8,\n}\n@entry(\"pcm\")\nimpl ReadSamples for Deep {}\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			codes, detail := diagCodes(tc.src)
			if !hasW4ADiagCode(codes, tc.code) {
				t.Fatalf("expected diagnostic %s, got %v\n%s", tc.code, codes, detail)
			}
		})
	}
}

func TestWave4AGrantLayoutFormatAndCache(t *testing.T) {
	gt := ir.GrantOf("Samples", "ReadSamples")
	sz, al, ok := ir.TypeSizeAlign(gt, 8, nil, nil)
	if !ok || sz != 8 || al != 4 || !gt.IsLinear() {
		t.Fatalf("unexpected Grant layout/linearity: sz=%d al=%d ok=%v linear=%v", sz, al, ok, gt.IsLinear())
	}
	sz32, al32, ok32 := ir.TypeSizeAlign(gt, 4, nil, nil)
	if !ok32 || sz32 != 8 || al32 != 4 {
		t.Fatalf("unexpected 32-bit Grant layout: sz=%d al=%d ok=%v", sz32, al32, ok32)
	}

	const src = `pkg wave4c.cache

capability ReadSamples {
    read(dst: []mut u8) -> !usize
}

cap Samples at "/samples" {
    file "pcm": ro u8,
}

@entry("pcm")
impl ReadSamples for Samples {}

@budget(stack = 32KiB, alloc = 0)
func ReadOnce(dst: []mut u8) -> !usize uses /samples/pcm:ro {
    let g = Samples_open_pcm_as_ReadSamples()?;
    let n = g.read(dst)?;
    clunk(g);
    return n;
}
`
	f1, err := frontend.Format([]byte(src))
	if err != nil {
		t.Fatalf("Format failed: %v", err)
	}
	f2, err := frontend.Format(f1)
	if err != nil || string(f1) != string(f2) {
		t.Fatalf("Format not idempotent: err=%v\n%s\n---\n%s", err, f1, f2)
	}

	mod, diags, err := frontend.Compile("cap.kd", []byte(src))
	if err != nil {
		t.Fatalf("Compile failed: %v (diags=%+v)", err, diags)
	}
	if len(mod.CapInterfaces) != 1 || len(mod.CapBindings) != 1 {
		t.Fatalf("expected 1 cap interface and 1 binding, got %d / %d", len(mod.CapInterfaces), len(mod.CapBindings))
	}

	cache, err := pkg.OpenCache(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	key := pkg.CacheKey(map[string]string{"cap.kd": "v1"}, "m", ir.TargetAll, 8, pkg.CompilerVersion)
	if err := cache.Put(key, mod); err != nil {
		t.Fatalf("cache.Put failed: %v", err)
	}
	got, hit := cache.Get(key)
	if !hit || got == nil || len(got.CapBindings) != 1 || len(got.CapInterfaces) != 1 {
		t.Fatalf("cache round-trip failed: hit=%v got=%+v", hit, got)
	}
}
