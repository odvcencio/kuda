package check_test

import (
	"strings"
	"testing"
)

func TestParallelLoopStorage(t *testing.T) {
	const head = `pkg loop
struct Mix { samples: [8]usize }
func work(mut out: []mut usize, input: []usize) {
    var total: usize
    var mix: Mix
`
	for _, tc := range []struct {
		name, body string
		race       bool
	}{
		{"range", "par for i in 0..8 { out[i] = i }", false},
		{"indexed", "par for i, v in input { out[i] = v }", false},
		{"repeated", "par for v in input { out[v] = v }", true},
		{"wrong_binding", "par for i, v in input { out[v] = i }", true},
		{"local", "par for v in input { var buf: [1]usize; buf[0] = v }", false},
		{"shifted_alias", "par for i in 0..8 { let buf = out[7-i..]; buf[i] = i }", true},
		{"alias", "let buf = out[..]; par for i in 0..8 { buf[i] = i }", false},
		{"field", "par for i in 0..8 { mix.samples[i] = i }", false},
		{"field_conflict", "par for i in 0..8 { mix.samples[1] = i }", true},
		{"shadow_key", "par for i in 0..8 { if true { let i: usize = 0; out[i] = i } }", true},
		{"shadow_capture", "par for i in 0..8 { if false { var total: usize; total = i }\n    total = i }", true},
		{"nested", "par for i in 0..8 { par for j in 0..8 { out[i] = j } }", true},
		{"captured_reference", "par for i in 0..8 { let p = &mut total; *p = i }", true},
		{"deferred", "par for i in 0..8 { defer { total = i } }", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := head + tc.body + "\n}\n"
			checkParallelLoop(t, src, tc.race)
		})
	}
}

func TestGenericParallelRace(t *testing.T) {
	checkParallelLoop(t, `pkg loop
func last<T>(items: []T) -> usize {
    var total: usize
    par for item in items { total += 1 }
    return total
}
func work(input: []u8) -> usize { return last(input) }
`, true)
}

func checkParallelLoop(t *testing.T, src string, race bool) {
	t.Helper()
	failed, why := runBuildOnSingleFile("loop.kd", src)
	diags := runCheckOnSingleFile(t, "loop.kd", src)
	if race {
		if !failed || !strings.Contains(why, "KD3007") || len(diags) == 0 || diags[0].Diag.Code != "KD3007" {
			t.Fatalf("expected KD3007, build: %s, check: %+v", why, diags)
		}
	} else if failed || len(diags) != 0 {
		t.Fatalf("unexpected rejection, build: %s, check: %+v", why, diags)
	}
}
func TestLoopBindings(t *testing.T) {
	for _, tc := range []struct{ body, code string }{
		{"par for i, i in input { out[i] = i }", "KD2001"},
		{"par for i, value in input { i = value }", "KD3005"},
		{"for value in input { value = 0 }", "KD3005"},
	} {
		src := "pkg loop\nfunc f(mut out: []mut usize, input: []usize) { " + tc.body + " }\n"
		failed, why := runBuildOnSingleFile("loop.kd", src)
		ds := runCheckOnSingleFile(t, "loop.kd", src)
		if !failed || !strings.Contains(why, tc.code) || len(ds) == 0 || ds[0].Diag.Code != tc.code {
			t.Errorf("%s: want %s, got %s, %+v", tc.body, tc.code, why, ds)
		}
	}
}
