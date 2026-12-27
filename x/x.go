// Package x embeds Kuda's seven application and incubator modules (x.*).
// The 16 core Kuda modules (std.*) live in stdlib/. The Go libraries in
// std/ support the host, GPU, and compiler runtime.
package x

import (
	"embed"
	"io/fs"
	"strings"
)

//go:embed *.kd
var files embed.FS

// Modules returns the sorted names of the embedded x modules.
func Modules() []string {
	return []string{"media", "netplay", "scene3d", "slides", "textlayout", "turboquant", "web"}
}

// FS returns the read-only filesystem containing the embedded .kd files.
func FS() fs.FS {
	return files
}

// Source accepts a short name, import path, or filename such as "slides",
// "x.slides", or "slides.kd".
func Source(name string) ([]byte, bool) {
	n := strings.TrimPrefix(strings.TrimSpace(name), "x.")
	n = strings.TrimSuffix(n, ".kd")
	if n == "" || strings.ContainsAny(n, "/\\") {
		return nil, false
	}
	b, err := files.ReadFile(n + ".kd")
	return b, err == nil
}
