package frontend

import (
	"fmt"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/ir"
)

// Limit a chain of new specializations independently of the number of
// concrete functions used in a package. A growing type like Pair<T,T>
// can double the symbol length at every step, well before the depth cap.
const (
	maxSpecializationDepth = 256
	maxSpecializations     = 8192
	maxSpecializationName  = 16 << 10
)

// Concrete functions are checked on two worklists. Store their discovery
// depth with the symbol so calls crossing the trait boundary keep the same
// ancestry. Reusing a specialization (including ordinary recursion) is free.
type specializationWork struct {
	depth  int
	levels map[string]int
}

func (c *checker) specializations() *specializationWork {
	if c.traits != nil {
		return &c.traits.work
	}
	return &c.work
}

func specializationLimit(name string, depth, count int) (string, string) {
	switch {
	case len(name) > maxSpecializationName:
		return fmt.Sprintf("generic specialization name exceeds %d bytes", maxSpecializationName), "check for types that grow at each recursive step"
	case depth >= maxSpecializationDepth:
		return fmt.Sprintf("generic instantiation depth exceeds %d for %.96s", maxSpecializationDepth, name), "check for recursion that changes the concrete type at each call"
	case count >= maxSpecializations:
		return fmt.Sprintf("generic specialization count exceeds %d for %.96s", maxSpecializations, name), "reduce the number of distinct concrete types in this package"
	}
	return "", ""
}

func (w *specializationWork) reserve(name string, pos ir.Pos, diags *[]diag.Diagnostic) bool {
	if w.levels[name] != 0 {
		return true
	}
	if msg, hint := specializationLimit(name, w.depth, len(w.levels)); msg != "" {
		*diags = append(*diags, makeTraitDiag(pos, "KD2504", msg, hint))
		return false
	}
	if w.levels == nil {
		w.levels = make(map[string]int)
	}
	w.levels[name] = w.depth + 1
	return true
}

func (c *checker) beginGenericType(name string, pos ir.Pos) bool {
	if c.instantiating[name] {
		c.errf(pos, "KD2504", "break recursive value cycles using Idx<T> or *T", "infinite generic type instantiation cycle for %.96s", name)
		return false
	}
	if msg, hint := specializationLimit(name, len(c.instantiating), len(c.structMeta)+len(c.enumMeta)); msg != "" {
		c.errf(pos, "KD2504", hint, "%s", msg)
		return false
	}
	c.instantiating[name] = true
	return true
}
