// Package stdlib embeds Kuda's 17 core std.* modules. Application-specific
// modules live in x/ and Go runtime libraries live in std/.
package stdlib

import (
	"embed"
	"io/fs"
	"strings"
)

//go:embed *.kd
var files embed.FS

var canonicalModules = []string{
	"collections",
	"core",
	"crypto",
	"decimal",
	"http",
	"json",
	"math",
	"math3d",
	"path",
	"plan9",
	"pqc",
	"sci",
	"sort",
	"task",
	"text",
	"time",
	"wire",
}

// Modules returns the sorted canonical names of all embedded stdlib modules.
func Modules() []string {
	out := make([]string, len(canonicalModules))
	copy(out, canonicalModules)
	return out
}

// FS returns the embedded read-only filesystem containing all stdlib `.kd` files.
func FS() fs.FS {
	return files
}

// Source returns the raw `.kd` bytes for a stdlib module name.
// It accepts `"core"`, `"std.core"`, or `"core.kd"`.
func Source(name string) ([]byte, bool) {
	n := strings.TrimSpace(name)
	n = strings.TrimPrefix(n, "std.")
	n = strings.TrimSuffix(n, ".kd")
	if n == "" || strings.ContainsAny(n, "/\\") {
		return nil, false
	}
	b, err := files.ReadFile(n + ".kd")
	if err != nil {
		return nil, false
	}
	return b, true
}
