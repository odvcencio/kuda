package check_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/frontend"
)

func runCheckOnSingleFile(t *testing.T, name, src string) []check.FileDiag {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	idx, res, err := check.CheckPath(dir)
	if err != nil {
		t.Fatalf("check.CheckPath(%s) error: %v", name, err)
	}
	defer idx.Layer.Close()
	return res.Diagnostics
}

func runBuildOnSingleFile(name, src string) (bool, string) {
	_, diags, err := frontend.Compile(name, []byte(src))
	if err != nil || len(diags) > 0 {
		return true, frontend.RenderDiagnostics([]byte(src), diags)
	}
	return false, ""
}

func TestCheckerVsBuildParityValidCorpus(t *testing.T) {
	globs := []string{"../stdlib/*.kd", "../x/*.kd", "../examples/*.kd"}
	checked := 0
	for _, pat := range globs {
		files, err := filepath.Glob(pat)
		if err != nil {
			t.Fatalf("glob %s: %v", pat, err)
		}
		for _, path := range files {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			// CheckPath on isolated single file avoids unrelated sibling imports in examples/;
			// skip only multi-file examples that explicitly import non-stdlib local files.
			base := filepath.Base(path)
			f, pdiags, perr := frontend.Parse(base, raw)
			if perr != nil || len(pdiags) > 0 {
				t.Errorf("frontend.Parse(%s) failed: %v\n%s", path, perr, frontend.RenderDiagnostics(raw, pdiags))
				continue
			}
			_, bdiags := frontend.Check(f)
			buildHasErr := len(bdiags) > 0

			dir := t.TempDir()
			tmpFile := filepath.Join(dir, base)
			if err := os.WriteFile(tmpFile, raw, 0o600); err != nil {
				t.Fatalf("write tmp %s: %v", tmpFile, err)
			}
			_, cres, cerr := check.CheckPath(dir)
			if cerr != nil {
				t.Fatalf("check.CheckPath(%s) error: %v", path, cerr)
			}
			checkHasErr := len(cres.Diagnostics) > 0
			if checkHasErr || buildHasErr {
				t.Errorf("valid file %s failed parity (checkErr=%v buildErr=%v)\ncheck:\n%v\nbuild:\n%s",
					path, checkHasErr, buildHasErr, cres.Diagnostics, frontend.RenderDiagnostics(raw, bdiags))
			}
			checked++
		}
	}
	if checked < 20 {
		t.Fatalf("expected >= 20 valid .kd files checked, got %d", checked)
	}
	t.Logf("VALID_PARITY_OK files=%d (check=0 build=0)", checked)
}

func TestCheckerVsBuildParityNegativeFixtures(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "errdefer_infallible",
			src:  "pkg p\nfunc cleanup() {}\nfunc f() { errdefer cleanup(); }\n",
		},
		{
			name: "unused_bare_import",
			src:  "pkg p\nimport std.math\nfunc main() -> i32 { return 0 }\n",
		},
		{
			name: "unused_alias_import",
			src:  "pkg p\nimport std.math as m\nfunc main() -> i32 { return 0 }\n",
		},
		{
			name: "unused_item_import",
			src:  "pkg p\nimport std.crypto.{Sha256}\nfunc main() -> i32 { return 0 }\n",
		},
		{
			name: "null_init_global_array",
			src:  "pkg p\nvar buf: [4]u32 = null\nfunc main() -> i32 { return 0 }\n",
		},
		{
			name: "null_init_local_array",
			src:  "pkg p\nfunc main() -> i32 {\n    var buf: [4]u32 = null\n    return 0\n}\n",
		},
		{
			name: "guard_non_diverging_else",
			src:  "pkg p\nfunc f(x: i32) -> i32 {\n    guard x > 0 else {\n        let _y: i32 = 1\n    }\n    return x\n}\n",
		},
		{
			name: "guard_partial_if_else",
			src:  "pkg p\nfunc f(x: i32) -> i32 {\n    guard x > 0 else {\n        if x < -10 {\n            return -1\n        }\n    }\n    return x\n}\n",
		},
		{
			name: "u8_literal_overflow",
			src:  "pkg p\nfunc f() -> u8 {\n    let x: u8 = 300\n    return x\n}\n",
		},
		{
			name: "u8_literal_negative",
			src:  "pkg p\nfunc f() -> u8 {\n    let x: u8 = -1\n    return x\n}\n",
		},
		{
			name: "i8_literal_overflow",
			src:  "pkg p\nfunc f() -> i8 {\n    let x: i8 = 128\n    return x\n}\n",
		},
		{
			name: "i8_literal_underflow",
			src:  "pkg p\nfunc f() -> i8 {\n    let x: i8 = -129\n    return x\n}\n",
		},
		{
			name: "soa_element_addr",
			src:  "pkg p\n@soa struct Pt { x: u32, y: u32 }\nvar pts: [4]Pt\nfunc f() -> i32 {\n    let _p = &pts[0]\n    return 0\n}\n",
		},
		{
			name: "soa_element_mut_addr",
			src:  "pkg p\n@soa struct Pt { x: u32, y: u32 }\nvar pts: [4]Pt\nfunc f() -> i32 {\n    let _p = &mut pts[0]\n    return 0\n}\n",
		},
		{
			name: "par_for_outer_scalar_race",
			src:  "pkg p\nfunc f() -> i32 {\n    var total: i64 = 0\n    par for i in 0..4 {\n        total += i as i64\n    }\n    return total as i32\n}\n",
		},
		{
			name: "par_for_outer_field_race",
			src:  "pkg p\nstruct S { count: i64 }\nfunc f() -> i32 {\n    var s: S = S.{ count: 0 }\n    par for _i in 0..4 {\n        s.count += 1\n    }\n    return s.count as i32\n}\n",
		},
		{
			name: "par_for_outer_array_bad_index",
			src:  "pkg p\nfunc f() -> i32 {\n    var arr: [4]i64\n    par for i in 0..4 {\n        arr[0] = i as i64\n    }\n    return arr[0] as i32\n}\n",
		},
		{
			name: "private_main_cap_bypass",
			src:  "pkg p\nfunc main() ! uses /io/stdout:wo {\n    arena a(1KiB) {\n        let _d = fs.read_file(a, \"/etc/hostname\")?\n    }\n}\n",
		},
		{
			name: "exported_fn_missing_fs_cap",
			src:  "pkg p\nfunc ReadIt() ! {\n    arena a(1KiB) {\n        let _d = fs.read_file(a, \"/etc/hostname\")?\n    }\n}\n",
		},
		{
			name: "unknown_struct_field_read",
			src:  "pkg p\nstruct S { x: i32 }\nfunc f(s: S) -> i32 {\n    return s.nope\n}\n",
		},
		{
			name: "unknown_struct_lit_field",
			src:  "pkg p\nstruct S { x: i32 }\nfunc f() -> S {\n    return S.{ nope: 1 }\n}\n",
		},
		{
			name: "unknown_slice_field",
			src:  "pkg p\nfunc f(s: []u8) -> usize {\n    return s.nope\n}\n",
		},
		{
			name: "unknown_method_call",
			src:  "pkg p\nfunc f(x: i64) -> i64 {\n    return x.bogus()\n}\n",
		},
		{
			name: "wrong_arity_call",
			src:  "pkg p\nfunc add(a: i32, b: i32) -> i32 { return a + b }\nfunc f() -> i32 {\n    return add(1)\n}\n",
		},
		{
			name: "immutable_let_reassign",
			src:  "pkg p\nfunc f() -> i32 {\n    let x: i32 = 1\n    x = 2\n    return x\n}\n",
		},
		{
			name: "unknown_free_function",
			src:  "pkg p\nfunc f() -> i32 {\n    return does_not_exist(1)\n}\n",
		},
		{
			name: "unknown_struct_literal",
			src:  "pkg p\nfunc f() -> i32 {\n    let _s = MissingStruct.{ x: 1 }\n    return 0\n}\n",
		},
		{
			name: "index_non_indexable",
			src:  "pkg p\nfunc f(x: i32) -> i32 {\n    return x[0]\n}\n",
		},
		{
			name: "recv_non_channel",
			src:  "pkg p\nfunc f(x: i32) -> i32 {\n    return <-x\n}\n",
		},
		{
			name: "call_non_callable",
			src:  "pkg p\nfunc f(x: i32) -> i32 {\n    return x()\n}\n",
		},
		{
			name: "iterate_non_iterable",
			src:  "pkg p\nfunc f(x: i32) -> i32 {\n    for _item in x {\n        return 1\n    }\n    return 0\n}\n",
		},
		{
			name: "par_block_write_write_race",
			src:  "pkg p\nfunc f() -> i64 {\n    var x: i64 = 0\n    par {\n        x = 1\n        x = 2\n    }\n    return x\n}\n",
		},
		{
			name: "par_block_read_write_race",
			src:  "pkg p\nfunc f() -> i64 {\n    var x: i64 = 0\n    var y: i64 = 0\n    par {\n        x = 1\n        y = x\n    }\n    return y\n}\n",
		},
		{
			name: "linear_unconsumed_leak",
			src:  "pkg p\nlinear struct Handle { fd: i32 }\nfunc leak() {\n    let h = Handle.{ fd: 1 }\n}\n",
		},
		{
			name: "unit_mismatch_in_func",
			src:  "pkg p\n@unit(\"m\") const D: f64 = 10.0\n@unit(\"s\") const T: f64 = 2.0\nfunc bad() -> f64 {\n    return D + T\n}\n",
		},
		{
			name: "unit_mismatch_in_const",
			src:  "pkg p\n@unit(\"m\") const D: f64 = 10.0;\n@unit(\"s\") const T: f64 = 2.0;\nconst BAD: f64 = D + T;\n",
		},
	}

	wantCode := map[string]string{
		"par_block_write_write_race": "KD3007",
		"par_block_read_write_race":  "KD3007",
		"linear_unconsumed_leak":     "KD3101",
		"unit_mismatch_in_func":      "KD2903",
		"unit_mismatch_in_const":     "KD2903",
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cdiags := runCheckOnSingleFile(t, tc.name+".kd", tc.src)
			checkHasErr := len(cdiags) > 0
			buildHasErr, bmsg := runBuildOnSingleFile(tc.name+".kd", tc.src)
			if !checkHasErr || !buildHasErr {
				t.Fatalf("parity mismatch on %s: checkHasErr=%v (diags=%+v) buildHasErr=%v (msg=%s)",
					tc.name, checkHasErr, cdiags, buildHasErr, bmsg)
			}
			if want, ok := wantCode[tc.name]; ok {
				hasCheckCode := false
				for _, d := range cdiags {
					if d.Diag.Code == want {
						hasCheckCode = true
					}
				}
				if !hasCheckCode || !strings.Contains(bmsg, want) {
					t.Fatalf("expected %s in both check and build on %s:\ncheck=%+v\nbuild=%s",
						want, tc.name, cdiags, bmsg)
				}
			}
		})
	}
}
