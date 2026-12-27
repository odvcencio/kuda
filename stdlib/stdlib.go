// Package stdlib embeds Kuda's canonical `.kd` standard library modules
// (`arena_collections`, `collections`, `core`, `crypto`, `decimal`, `json`, `math`, `math3d`, `media`,
// `netplay`, `path`, `plan9`, `pqc`, `scene3d`, `sci`, `slides`, `sort`, `task`, `text`, `textlayout`,
// `time`, `turboquant`, `web`, `wire`).
// Every embedded module parses with 0 CST errors under `grammar/kuda.bin`
// and compiles cleanly when imported via `import std.<module>`.
package stdlib

import (
	"embed"
	"io/fs"
	"strings"
)

//go:embed *.kd
var files embed.FS

var canonicalModules = []string{
	"arena_collections",
	"collections",
	"core",
	"crypto",
	"decimal",
	"json",
	"math",
	"math3d",
	"media",
	"netplay",
	"path",
	"plan9",
	"pqc",
	"scene3d",
	"sci",
	"slides",
	"sort",
	"task",
	"text",
	"textlayout",
	"time",
	"turboquant",
	"web",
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
