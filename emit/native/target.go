// Package native lowers checked Kuda MIR directly to machine code and
// executable images. It never launches a compiler, assembler or linker.
package native

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
)

// Target selects a CPU instruction set and a process ABI.
type Target struct{ OS, Arch string }

var supported = []Target{
	{"linux", "amd64"}, {"linux", "arm64"},
	{"darwin", "amd64"}, {"darwin", "arm64"},
	{"windows", "amd64"}, {"windows", "arm64"},
	{"freebsd", "amd64"}, {"freebsd", "arm64"},
}

// Targets lists the deterministic order used for cross-builds.
func Targets() []Target { return slices.Clone(supported) }

func (t Target) String() string { return t.OS + "/" + t.Arch }

func (t Target) ExeSuffix() string {
	if t.OS == "windows" {
		return ".exe"
	}
	return ""
}

// ParseTarget accepts an os/arch pair, or the current machine for an empty name.
func ParseTarget(name string) (Target, error) {
	name = strings.TrimSpace(name)
	if name == "" || name == "host" {
		name = runtime.GOOS + "/" + runtime.GOARCH
	}
	for _, t := range supported {
		if t.String() == name {
			return t, nil
		}
	}
	return Target{}, fmt.Errorf("native: unsupported platform %q (available %v)", name, supported)
}

func round(n, alignment int) int { return (n + alignment - 1) &^ (alignment - 1) }
