package entity

import (
	"maps"
	"slices"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// Join combines replicas without assuming either represents an ancestor.
// Identical input is already a fixed point, including its original whitespace.
func Join(a, b []byte, opts MergeOptions) (*MergeResult, error) {
	return mergeFile(nil, a, b, opts, false)
}

// Import identity excludes individual names in a grouped import. Keep
// comments with that group even when its set of names changes.
func unionImports(base, a, b []ImportEntity, mergeDoc func(string, string, string) string) []ImportEntity {
	type key struct {
		path, alias string
		grouped     bool
	}
	keyOf := func(i ImportEntity) key { return key{i.path(), i.Alias, len(i.Items) > 0} }
	docs := map[key]string{}
	for _, imp := range base {
		docs[keyOf(imp)] = imp.Doc
	}
	all := map[key]ImportEntity{}
	for _, imp := range slices.Concat(a, b) {
		k := keyOf(imp)
		prev, exists := all[k]
		imp.Items = union(prev.Items, imp.Items)
		if exists && prev.Doc != imp.Doc {
			if mergeDoc != nil {
				imp.Doc = mergeDoc(docs[k], prev.Doc, imp.Doc)
			} else {
				// Multiple specs for the same path within one file.
				imp.Doc = strings.Trim(prev.Doc+"\n"+imp.Doc, "\n")
			}
		}
		all[k] = imp
	}
	out := slices.Collect(maps.Values(all))
	slices.SortFunc(out, func(a, b ImportEntity) int {
		a.Doc, b.Doc = "", ""
		return strings.Compare(a.source(), b.source())
	})
	return out
}

func joinMode(a, b ir.CapMode) ir.CapMode {
	if a.Subsumes(b) {
		return a
	}
	if b.Subsumes(a) {
		return b
	}
	if a == ir.CapExec || b == ir.CapExec {
		return ir.CapCtl
	}
	return ir.CapRW // incomparable read-only and write-only
}

type row map[string]ir.CapMode

func modes(uses []Use) row {
	out := row{}
	for _, u := range uses {
		m, _ := ir.ParseCapMode(u.Mode) // parsed by the frontend
		out[u.Path] = joinMode(out[u.Path], m)
	}
	return out
}

func widened(base, next row) []string {
	var paths []string
	for _, p := range slices.Sorted(maps.Keys(next)) {
		if old, exists := base[p]; !exists || !old.Subsumes(next[p]) {
			paths = append(paths, p+":"+next[p].String())
		}
	}
	return paths
}

// Widenings includes method capabilities. Each method has a separate ceiling.
func Widenings(before, after DeclEntity) []string {
	out := widened(modes(before.Uses), modes(after.Uses))
	old := byName(before.Members)
	for _, m := range after.Members {
		var prev DeclEntity
		if p := old[m.Name]; p != nil {
			prev = *p
		}
		for _, path := range Widenings(prev, m) {
			out = append(out, m.Name+" "+path)
		}
	}
	return out
}

func mergeUses(base, a, b []Use, three bool) []Use {
	old, left, right := modes(base), modes(a), modes(b)
	var out []Use
	for _, p := range keys(left, right) {
		x, hasX := left[p]
		y, hasY := right[p]
		v, exists := old[p]
		mode := joinMode(x, y)
		// An observed removal or restriction survives an unchanged replica.
		if three && exists {
			if hasX && x == v && v.Subsumes(y) {
				if !hasY {
					continue
				}
				mode = y
			} else if hasY && y == v && v.Subsumes(x) {
				if !hasX {
					continue
				}
				mode = x
			}
		}
		out = append(out, Use{p, mode.String()})
	}
	return out
}

func otherAttrs(attrs []string) string {
	var keep []string
	for _, a := range attrs {
		if !strings.HasPrefix(a, "@derive(") {
			keep = append(keep, a)
		}
	}
	return strings.Join(keep, "\n")
}

func byName(ds []DeclEntity) map[string]*DeclEntity {
	out := make(map[string]*DeclEntity, len(ds))
	for i := range ds {
		out[ds[i].Name] = &ds[i]
	}
	return out
}

func names(ds []DeclEntity) []string {
	out := make([]string, len(ds))
	for i, d := range ds {
		out[i] = d.Name
	}
	return out
}

func wireLayout(d DeclEntity) string {
	var parts []string
	for _, a := range d.Attrs {
		if a == "@wire" || strings.HasPrefix(a, "@wire(") {
			parts = append(parts, a)
		}
	}
	for _, field := range d.Members {
		parts = append(parts, field.Header)
	}
	return strings.Join(parts, "\n")
}

// Base members keep their relative order. Concurrent additions use lexical
// order. For a wire struct only a complete, unambiguous layout can win.
func memberOrder(base, a, b DeclEntity) ([]string, bool) {
	old, left, right := names(base.Members), names(a.Members), names(b.Members)
	if base.Wire || a.Wire || b.Wire {
		x, y := wireLayout(a), wireLayout(b)
		switch {
		case x == y:
			return left, true
		case base.ID != "" && wireLayout(base) == x:
			return unionOrder(right, old), true
		case base.ID != "" && wireLayout(base) == y:
			return unionOrder(left, old), true
		default:
			return nil, false
		}
	}
	if slices.Equal(left, right) {
		return left, true
	}
	if base.ID != "" {
		if slices.Equal(old, left) {
			return unionOrder(right, old), true
		}
		if slices.Equal(old, right) {
			return unionOrder(left, old), true
		}
	}
	return unionOrder(old, union(left, right)), true
}

func unionOrder(first, rest []string) []string {
	seen := map[string]bool{}
	for _, name := range first {
		seen[name] = true
	}
	for _, name := range rest {
		if !seen[name] {
			first = append(first, name)
		}
	}
	return first
}
