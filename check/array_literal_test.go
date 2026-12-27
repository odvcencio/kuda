package check_test

import "testing"

func TestArrayLiteralParity(t *testing.T) {
	const header = `pkg arrays
type Count = u32
type Counts = [2]Count
const width: usize = 2
`
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"stadium", `var limit: u32 = 13103
    var counts = [limit, 122u32, 116u32, 19u32]
    counts[0] = 4848
    let size: u32 = counts[0]
    let rows: [4]u32 = counts`, true},
		{"width", "let a = [4848u32, 122u32, 116u32, 19u32]; let b: [4]u32 = a", true},
		{"comment", "let a = [1u32, /* row */ 2u32]; let b: [2]u32 = a", true},
		{"default", "let a = [1, 2]; let b: [2]i64 = a", true},
		{"first", "let a = [1u16, 2u32]; let b: [2]u16 = a", true},
		{"mixed variables", "let a = [n, other]; let b: [2]u32 = a", true},
		{"floats", "let a = [1.0f32, 2.0f64]; let b: [2]f32 = a", true},
		{"bytes", `let a: []u8 = b"abc"; let b: []u8 = @bytes("abc")`, true},
		{"byte array", "let a = [1u8, 2u8]; let b: [2]u8 = a", true},
		{"typed", "let a: [2]u8 = [1, 255]", true},
		{"named length", "let a: [width]u32 = [1, 2]", true},
		{"nested", "let a = [[1u16], [2u16]]; let b: [2][1]u16 = a", true},
		{"slice", "let a: []u32 = [1, 2]", true},
		{"alias", "let a: Counts = [1, 2]; let b: u32 = a[0]", true},
		{"empty", "let a = []; let b: [0]u8 = a", true},
		{"typed empty", "let a: [0]u32 = []", true},
		{"wrong width", "let a = [1u8, 2u32]; let b: [2]u32 = a", false},
		{"wrong length", "let a: [3]u32 = [1, 2]", false},
		{"wrong type", "let a = [n, false]", false},
		{"wrong context", "let a: [2]u8 = [true, 2]", false},
		{"wrong category", "let a = [1u32, 2.0f32]", false},
		{"explicit integer", "let a: [2]f64 = [1.0, 2u32]", false},
		{"wrong slice", "let a: []u32 = [1, false]", false},
		{"overflow", "let a: [2]u8 = [1, 256]", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := header + "func sample(n: u32, other: u16) {\n    " + tc.body + "\n}\n"
			if failed, detail := runBuildOnSingleFile("arrays.kd", src); failed == tc.valid {
				t.Errorf("frontend.Compile valid=%t, want %t: %s", !failed, tc.valid, detail)
			}
			if ds := runCheckOnSingleFile(t, "arrays.kd", src); (len(ds) == 0) != tc.valid {
				t.Errorf("check valid=%t, want %t: %v", len(ds) == 0, tc.valid, ds)
			}
		})
	}
}

func TestArrayLiteralChecksLaterNames(t *testing.T) {
	ds := runCheckOnSingleFile(t, "arrays.kd", "pkg arrays\nfunc sample(n: u32) { let a = [n, missing] }\n")
	if len(ds) != 1 || ds[0].Diag.Code != "KD2002" {
		t.Fatalf("expected an undefined name diagnostic, got %v", ds)
	}
}

func TestCheckInferredArrayReturn(t *testing.T) {
	const src = `pkg arrays
func rows(first: u32) { return [first, 2u32] }
func sample() { let a: [2]u32 = rows(1) }
`
	if ds := runCheckOnSingleFile(t, "arrays.kd", src); len(ds) != 0 {
		t.Fatalf("lost array type in inferred signature: %v", ds)
	}
}
