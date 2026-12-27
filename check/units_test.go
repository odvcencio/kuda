package check_test

import (
	"strings"
	"testing"
)

func TestPhysicalUnitsAcrossCheckAndBuild(t *testing.T) {
	const prefix = `pkg measures
type Capacity = Bytes
func take(n: Duration) -> Duration { return n }
func sample(t: Duration, b: Bytes, cost: Money, n: u32) {
    `
	for _, test := range []struct {
		body  string
		valid bool
	}{
		{"let a: [2]Bytes = [64KiB, b]", true},
		{"let a: [2]Capacity = [b * 2, 4KiB / n]", true},
		{"let a: [2]Duration = [5ms, 2 * t]", true},
		{"let a: [2]Money = [$1.20, cost - $0.05]", true},
		{"let a: u64 = 3KiB / b", true},
		{"let a: i64 = 2ms / t", true},
		{"let a: i64 = cost / $0.25", true},
		{"let a: bool = 2ms < t", true},
		{"let a: Duration = take(t + 5ms)", true},
		{"let a: [2]Bytes = [1, 1]", false},
		{"let a: [2]Bytes = [1, -2]", false},
		{"let a: [2]Bytes = [-2, -2]", false},
		{"let a: [2]Bytes = [64KiB, -2]", false},
		{"let a: [2]Capacity = [64KiB, 1u32]", false},
		{"let a: [2]Duration = [t, 4]", false},
		{"let a: [2]Money = [cost, 1.50]", false},
		{"let a: [2]Bytes = [64KiB, 3ms]", false},
		{"let a: Capacity = 17", false},
		{"let a: u64 = b", false},
		{"let a: Money = -2", false},
		{"let a = t + b", false},
		{"let a = 1 + t", false},
		{"let a = cost - 1", false},
		{"let a = take(42)", false},
		{"let a = 4.5 * t", false},
		{"let a = t * 2.0", false},
		{"let a = b * b", false},
		{"let a = cost == 0", false},
		{"let a = t >= b", false},
		{"let a = n / t", false},
		{"let a = t % t", false},
	} {
		t.Run(test.body, func(t *testing.T) {
			src := prefix + test.body + "\n}\n"
			fail, message := runBuildOnSingleFile("units.kd", src)
			if fail == test.valid || fail && !strings.Contains(message, "KD2101") {
				t.Errorf("build rejected=%v, want valid=%v: %s", fail, test.valid, message)
			}
			ds := runCheckOnSingleFile(t, "units.kd", src)
			if (len(ds) == 0) != test.valid {
				t.Errorf("check diagnostics %v, want valid=%v", ds, test.valid)
			}
			for _, d := range ds {
				if d.Diag.Code != "KD2101" {
					t.Errorf("expected KD2101, got %v", d)
				}
			}
		})
	}
}

// The editor and compiler must agree even when a literal has an explicit
// suffix or the destination type is hidden by an alias.
func TestScalarNumberFamilies(t *testing.T) {
	for _, tc := range []struct {
		expr  string
		valid bool
	}{
		{"take(17)", true},
		{"take(-17)", true},
		{"take(1.5f32)", true},
		{"take(17u32)", false},
		{"take(-17i32)", false},
		{"let n: u32 = 1.5", false},
		{"let n: Small = 256", false},
		{"let n: Small = -1", false},
		{"let n: Small = 255", true},
		{"let n: u16 = other", true},
		{"let n: i32 = p9.write(fid, \"a\")", true},
		{"let n: f32 = p9.write(fid, \"a\")", false},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			src := "pkg demo\ntype Small = u8\nfunc take(x: f64) {}\nfunc test(other: u32, fid: Fid) { " + tc.expr + "; p9.clunk(fid) }\n"
			if fail, why := runBuildOnSingleFile("scalar.kd", src); fail == tc.valid {
				t.Fatalf("build valid=%v, want %v: %s", !fail, tc.valid, why)
			}
			if ds := runCheckOnSingleFile(t, "scalar.kd", src); (len(ds) == 0) != tc.valid {
				t.Fatalf("check valid=%v, want %v: %v", len(ds) == 0, tc.valid, ds)
			}
		})
	}
}

func TestConstUnitDimensionsAcrossCheckAndBuild(t *testing.T) {
	cases := []struct {
		name  string
		src   string
		valid bool
	}{
		{
			name:  "valid_velocity_ratio",
			src:   "pkg u\n@unit(\"m\") const D: f64 = 10.0;\n@unit(\"s\") const T: f64 = 2.0;\n@unit(\"m/s\") const V: f64 = D / T;\n",
			valid: true,
		},
		{
			name:  "valid_dimensionless_scale",
			src:   "pkg u\n@unit(\"m\") const D: f64 = 10.0;\n@unit(\"m\") const D2: f64 = 2.0 * D;\n",
			valid: true,
		},
		{
			name:  "bad_const_add_m_s",
			src:   "pkg u\n@unit(\"m\") const D: f64 = 10.0;\n@unit(\"s\") const T: f64 = 2.0;\nconst BAD: f64 = D + T;\n",
			valid: false,
		},
		{
			name:  "bad_annotated_const_ratio",
			src:   "pkg u\n@unit(\"m\") const D: f64 = 10.0;\n@unit(\"s\") const T: f64 = 2.0;\n@unit(\"m\") const BAD: f64 = D / T;\n",
			valid: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fail, msg := runBuildOnSingleFile(tc.name+".kd", tc.src)
			if fail == tc.valid || (fail && !strings.Contains(msg, "KD2903")) {
				t.Errorf("build fail=%v want valid=%v: %s", fail, tc.valid, msg)
			}
			ds := runCheckOnSingleFile(t, tc.name+".kd", tc.src)
			if (len(ds) == 0) != tc.valid {
				t.Errorf("check diags=%+v want valid=%v", ds, tc.valid)
			}
			if !tc.valid {
				has2903 := false
				for _, d := range ds {
					if d.Diag.Code == "KD2903" {
						has2903 = true
					}
				}
				if !has2903 {
					t.Errorf("expected KD2903 from check, got %+v", ds)
				}
			}
		})
	}
}
