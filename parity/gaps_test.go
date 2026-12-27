package parity

import "testing"

func checkBuild(t *testing.T, key, log string) {
	t.Helper()
	t.Fatalf("%s: %s", key, log)
}

// There are no expected mismatches. Let runProbe report the actual and expected bytes.
func checkKnownResult(*testing.T, string, string, int, []byte, []byte) {}
