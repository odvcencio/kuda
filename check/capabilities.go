package check

import (
	"sort"

	"github.com/odvcencio/kuda/ir"
)

func (d *DeclHIR) capabilityBoundary() bool {
	return d.Pub || d.Name == "main" || d.HasExplicitUses
}

func (d *DeclHIR) infersUses() bool {
	return d.Kind == KindFn && !d.capabilityBoundary()
}

// inferPrivateUses computes the least set of requirements for private
// helpers. Seed from direct operations and callees outside the update.
// Reusing previous rows as seeds would keep removed requirements alive
// forever in a recursive group. Only the supplied nodes may be modified.
func inferPrivateUses(nodes map[string]*DeclHIR, callees map[string][]string, lookup func(string) (*DeclHIR, bool)) {
	reverse := make(map[string][]string)
	work := make([]string, 0)
	pending := make(map[string]bool)
	for id, d := range nodes {
		if !d.infersUses() {
			continue
		}
		d.EffUses = d.DirectUses
		for _, target := range callees[id] {
			if c, ok := nodes[target]; ok && c.infersUses() {
				reverse[target] = append(reverse[target], id)
			} else if callee, ok := lookup(target); ok {
				d.EffUses = mergeUses(d.EffUses, callee.EffUses)
			}
		}
		if len(d.EffUses) != 0 {
			work = append(work, id)
			pending[id] = true
		}
	}
	for len(work) > 0 {
		id := work[0]
		work = work[1:]
		pending[id] = false
		for _, caller := range reverse[id] {
			d := nodes[caller]
			next := mergeUses(d.EffUses, nodes[id].EffUses)
			if usesEqual(d.EffUses, next) {
				continue
			}
			d.EffUses = next
			if !pending[caller] {
				work = append(work, caller)
				pending[caller] = true
			}
		}
	}
	for _, d := range nodes {
		if d.infersUses() {
			d.RecomputeSigDigest()
		}
	}
}

// Only edited declarations and their private callers can acquire new
// inferred rows. Rebuild these edges from the fork, including any newly
// introduced calls. Never write through pointers owned by the base index.
func (idx *WorkspaceIndex) inferForkUses(changed, deleted map[string]*DeclHIR, lookup func(string) (*DeclHIR, bool), file func(string) *FileIndex, resolve func(*FileIndex, string, string) (*DeclHIR, bool)) {
	nodes := make(map[string]*DeclHIR)
	work := make([]string, 0, len(changed)+len(deleted))
	for id, d := range changed {
		work = append(work, id)
		if d.infersUses() {
			nodes[id] = d
		}
	}
	for id := range deleted {
		work = append(work, id)
	}
	for len(work) > 0 {
		id := work[0]
		work = work[1:]
		for _, cid := range idx.RevCallers[id] {
			if _, seen := nodes[cid]; seen {
				continue
			}
			if d, ok := lookup(cid); ok && d.infersUses() {
				clone := *d
				nodes[cid] = &clone
				work = append(work, cid)
			}
		}
	}
	edges := make(map[string][]string, len(nodes))
	for id, d := range nodes {
		fi := file(d.File)
		for _, ref := range callsWithMethods(d, fi, resolve) {
			if target, ok := resolve(fi, ref.Scope, ref.Name); ok && (target.Kind == KindFn || target.Kind == KindExtern) {
				edges[id] = append(edges[id], target.ID)
			}
		}
	}
	inferPrivateUses(nodes, edges, lookup)
	for id, d := range nodes {
		if old, ok := idx.Symbols[id]; ok && !usesEqual(old.EffUses, d.EffUses) {
			changed[id] = d
		}
	}
}

// An explicit read and an explicit write do not imply a combined grant.
// Keep both when neither subsumes the other.
func normalizeUses(rows []ir.UsesRow) []ir.UsesRow {
	if len(rows) < 2 {
		return rows
	}
	byPath := make(map[string][]ir.UsesRow, len(rows))
	for _, r := range rows {
		existing := byPath[r.Path]
		if ir.UsesSubsumes(existing, r) {
			continue
		}
		keep := existing[:0]
		for _, old := range existing {
			if !r.Mode.Subsumes(old.Mode) {
				keep = append(keep, old)
			}
		}
		byPath[r.Path] = append(keep, r)
	}
	out := make([]ir.UsesRow, 0, len(rows))
	for _, rs := range byPath {
		out = append(out, rs...)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path == out[j].Path {
			return out[i].Mode < out[j].Mode
		}
		return out[i].Path < out[j].Path
	})
	return out
}
