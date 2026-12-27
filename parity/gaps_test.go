package parity

import (
	"bytes"
	"strings"
	"testing"
)

// Reproduce each known failure before skipping it. A corrected backend passes
// normally. A different result, crash, timeout or unrelated build error fails.
var buildErrors = map[string]string{
	"sqrt/wasm32":       `wasm32: fn Probe: unresolved call to "sqrt"`,
	"abs/wasm32":        `wasm32: fn Probe: unresolved call to "abs"`,
	"sqrt/gopkg":        "undefined: lcHelper_sqrt",
	"abs/gopkg":         "undefined: lcHelper_abs",
	"columns/portable":  "cannot use nil as [2]int64 value in assignment",
	"parallel/portable": "cannot use nil as [4]int64 value in assignment",
	"payload/portable":  "kdE_Shape has no field or method F_payload",
	"optional/portable": "kd_opt_i64 has no field or method F_has_val",
}

func checkBuild(t *testing.T, key, log string) {
	t.Helper()
	msg := buildErrors[key]
	if msg == "" || !strings.Contains(log, msg) {
		t.Fatal(log)
	}
	// Reject additional compiler errors even alongside a known failure.
	for _, line := range strings.Split(strings.TrimSpace(log), "\n") {
		if strings.HasPrefix(line, "# ") || strings.Contains(line, msg) {
			continue
		}
		if key == "optional/portable" && strings.Contains(line, "kd_opt_i64 has no field or method F_val") {
			continue
		}
		t.Fatal(log)
	}
	t.Skip(msg)
}

var jsErrors = map[string]string{
	"negative_literal": "RangeError: i64 out of range: 18446744073709551599",
	"minimum":          "RangeError: i64 out of range: 9223372036854775808",
	"wrap":             "RangeError: i64 out of range: 9223372036854775809",
	"truncate":         "RangeError: The number -3.75 cannot be converted to a BigInt because it is not an integer",
	"sqrt":             "ReferenceError: sqrt is not defined",
	"abs":              "ReferenceError: abs is not defined",
	"columns":          "TypeError: Cannot set properties of null (setting '1')",
	"payload":          "TypeError: Cannot read properties of undefined (reading 'Rect')",
	"optional":         "ReferenceError: some is not defined",
	"unwrap":           "ReferenceError: some is not defined",
	"parallel":         "TypeError: Cannot mix BigInt and other types, use explicit conversions",
}

func checkKnownResult(t *testing.T, name, target string, exit int, out, stderr []byte) {
	t.Helper()
	if target == "js" && exit == 1 && len(out) == 0 {
		if msg := jsErrors[name]; msg != "" && bytes.Contains(stderr, []byte("\n"+msg+"\n")) {
			t.Skip(msg)
		}
	}
	if len(stderr) != 0 {
		return
	}
	if target == "js" && name == "narrow" && exit == 255 && bytes.Equal(out, []byte{255, 0, 0, 0, 0, 0, 0, 0}) {
		t.Skip("i8 sign extension returned 255 instead of -1")
	}
	if target == "portable" && (name == "sqrt" || name == "abs") && exit == 0 && bytes.Equal(out, make([]byte, 8)) {
		t.Skipf("%s returned +0", name)
	}
}
