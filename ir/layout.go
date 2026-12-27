package ir

import (
	"fmt"
	"slices"
)

// Layouts contains one target's definitions in declaration order and by name.
// An emitter may use a different pointer size from the checker.
type Layouts struct {
	Structs      []*StructDef
	Enums        []*EnumDef
	StructByName map[string]*StructDef
	EnumByName   map[string]*EnumDef
}

// LayoutIssue identifies the source declaration for a layout failure.
type LayoutIssue struct {
	Struct *StructDef
	Enum   *EnumDef
	Err    error
}

// ComputeLayouts resolves by-value dependencies before computing each layout.
// It updates the supplied definitions. References and slices break recursion.
func ComputeLayouts(ptrSize uint32, structs []*StructDef, enums []*EnumDef) (*Layouts, []LayoutIssue) {
	l := &Layouts{Structs: structs, Enums: enums, StructByName: make(map[string]*StructDef, len(structs)), EnumByName: make(map[string]*EnumDef, len(enums))}
	for _, s := range structs {
		l.StructByName[s.Name] = s
	}
	for _, e := range enums {
		l.EnumByName[e.Name] = e
	}
	type node struct {
		kind TypeKind
		name string
	}
	const (
		visiting = iota + 1
		done
		failed
	)
	state := make(map[node]int, len(structs)+len(enums))
	var issues []LayoutIssue
	var visit func(Type) error
	visit = func(t Type) error {
		switch t.Kind {
		case TypeArray, TypeOptional, TypeResult:
			if t.Elem != nil {
				if err := visit(*t.Elem); err != nil {
					return err
				}
			}
			if t.Kind == TypeResult && t.ErrType != nil {
				if t.ErrType.Kind == TypeErrorSet {
					return nil
				}
				return visit(*t.ErrType)
			}
			return nil
		case TypeStruct, TypeEnum:
		default:
			return nil
		}
		k := node{t.Kind, t.Name}
		switch state[k] {
		case visiting:
			return fmt.Errorf("recursive layout of %s requires a reference", t.Name)
		case done:
			return nil
		case failed:
			return fmt.Errorf("layout of %s is unavailable", t.Name)
		}
		state[k] = visiting
		var issue LayoutIssue
		fields := func(fs []FieldLayout) error {
			for _, f := range fs {
				if err := visit(f.Type); err != nil {
					return err
				}
			}
			return nil
		}
		if t.Kind == TypeStruct {
			s := l.StructByName[t.Name]
			if s == nil {
				state[k] = failed
				return fmt.Errorf("unknown struct %s", t.Name)
			}
			issue.Struct = s
			issue.Err = fields(s.Fields)
			if issue.Err == nil {
				issue.Err = s.ComputeLayout(ptrSize, l.StructByName, l.EnumByName)
			}
		} else {
			e := l.EnumByName[t.Name]
			// A foreign tag-only enum can carry just its integer representation.
			if e == nil {
				state[k] = done
				return nil
			}
			issue.Enum = e
			for _, v := range e.Variants {
				for _, pt := range v.PayloadTypes {
					issue.Err = visit(pt)
					if issue.Err != nil {
						break
					}
				}
				if issue.Err == nil {
					issue.Err = fields(v.PayloadFields)
				}
				if issue.Err != nil {
					break
				}
			}
			if issue.Err == nil {
				issue.Err = e.ComputeLayout(ptrSize, l.StructByName, l.EnumByName)
			}
		}
		if issue.Err != nil {
			state[k] = failed
			issues = append(issues, issue)
			return issue.Err
		}
		state[k] = done
		return nil
	}
	for _, e := range enums {
		_ = visit(EnumType(e.Name, e.Repr))
	}
	for _, s := range structs {
		_ = visit(StructType(s.Name))
	}
	return l, issues
}

// LayoutForTarget leaves the frozen module untouched. Nested layouts may
// depend on the target pointer width even when the outer type has no pointers.
func LayoutForTarget(mod *Module, ptrSize uint32) (*Layouts, error) {
	if ptrSize != 4 && ptrSize != 8 {
		return nil, fmt.Errorf("unsupported pointer size %d", ptrSize)
	}
	structs := make([]*StructDef, 0, len(mod.Structs))
	for _, s := range mod.Structs {
		if s == nil {
			continue
		}
		cp := *s
		cp.Fields = cloneLayoutFields(s.Fields)
		cp.Derives = slices.Clone(s.Derives)
		structs = append(structs, &cp)
	}
	enums := make([]*EnumDef, 0, len(mod.Enums))
	for _, e := range mod.Enums {
		if e == nil {
			continue
		}
		cp := *e
		cp.Derives = slices.Clone(e.Derives)
		cp.Variants = slices.Clone(e.Variants)
		for i := range cp.Variants {
			v := &cp.Variants[i]
			v.PayloadFields = cloneLayoutFields(v.PayloadFields)
			v.PayloadTypes = slices.Clone(v.PayloadTypes)
		}
		enums = append(enums, &cp)
	}
	l, issues := ComputeLayouts(ptrSize, structs, enums)
	if len(issues) > 0 {
		return nil, issues[0].Err
	}
	return l, nil
}

func cloneLayoutFields(fields []FieldLayout) []FieldLayout {
	out := slices.Clone(fields)
	for i := range out {
		out[i].DefaultBytes = slices.Clone(out[i].DefaultBytes)
	}
	return out
}

// PayloadOffset is the common start of the payload union, including padding
// required by other variants.
func (e *EnumDef) PayloadOffset() uint32 {
	return AlignUp(e.TagSize, e.Align)
}

// Members returns the payload fields in storage order relative to the union.
// Tuple members are named f0, f1, ... in the lowered representation.
func (v EnumVariant) Members() []FieldLayout {
	if len(v.PayloadTypes) != 0 {
		return v.tupleFields
	}
	return v.PayloadFields
}

// Binding returns a tuple member by position or a record member by name.
// A record pattern can project a subset in a different order.
func (v EnumVariant) Binding(index int, name string) (FieldLayout, bool) {
	if len(v.PayloadFields) != 0 {
		for _, f := range v.PayloadFields {
			if f.Name == name {
				return f, true
			}
		}
	} else if index >= 0 && index < len(v.tupleFields) {
		return v.tupleFields[index], true
	}
	return FieldLayout{}, false
}

// Member resolves a lowered projection against this target's payload layout.
func (e *EnumDef) Member(variant, field string) (FieldLayout, bool) {
	for _, f := range e.ByName[variant].Members() {
		if f.Name == field {
			return f, true
		}
	}
	return FieldLayout{}, false
}
