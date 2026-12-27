// Package embedded provides a common view of the two embedded Kuda libraries.
package embedded

import (
	"strings"

	"github.com/odvcencio/kuda/stdlib"
	"github.com/odvcencio/kuda/x"
)

// IsImport reports whether a dotted import uses an embedded namespace.
// Unknown names in these namespaces must not fall back to disk packages.
func IsImport(name string) bool {
	return strings.HasPrefix(name, "std.") || strings.HasPrefix(name, "x.")
}

// Source looks up a fully qualified import path.
func Source(name string) ([]byte, bool) {
	switch {
	case strings.HasPrefix(name, "std."):
		return stdlib.Source(name)
	case strings.HasPrefix(name, "x."):
		return x.Source(name)
	}
	return nil, false
}

// All yields each embedded source file in library and module order.
func All(yield func(path string, src []byte) bool) {
	for _, name := range stdlib.Modules() {
		if src, ok := stdlib.Source(name); ok && !yield("stdlib/"+name+".kd", src) {
			return
		}
	}
	for _, name := range x.Modules() {
		if src, ok := x.Source(name); ok && !yield("x/"+name+".kd", src) {
			return
		}
	}
}
