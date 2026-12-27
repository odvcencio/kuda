package ir

import (
	"strings"
	"testing"
)

func TestLayoutForTarget(t *testing.T) {
	v := &EnumDef{Name: "Mixed", Repr: TypeU8, Variants: []EnumVariant{
		{Name: "Tiny", PayloadTypes: []Type{TyU8}},
		{Name: "Pair", PayloadTypes: []Type{TyU8, TyUsize, TyU16}},
		{Name: "Record", PayloadFields: []FieldLayout{{Name: "id", Type: TyUsize}, {Name: "data", Type: TyU8}}},
	}}
	m := &Module{Enums: []*EnumDef{v}}
	for _, w := range []uint32{4, 8} {
		for _, n := range []string{"Tiny", "Pair", "Record"} {
			l, err := LayoutForTarget(m, w)
			if err != nil {
				t.Fatal(err)
			}
			e := l.EnumByName["Mixed"]
			if e.PayloadOffset() != w || e.Size != 4*w || e.Align != w {
				t.Fatalf("%d-bit %s: offset=%d size=%d align=%d", 8*w, n, e.PayloadOffset(), e.Size, e.Align)
			}
			if len(e.ByName[n].Members()) == 0 {
				t.Fatal("no members", n)
			}
			f, ok := e.Member("Pair", "f2")
			if !ok || f.Offset != 2*w {
				t.Fatalf("bad tuple field %+v", f)
			}
			f, ok = e.Member("Record", "data")
			if !ok || f.Offset != w {
				t.Fatalf("bad record field %+v", f)
			}
		}
	}
	if v.Align != 0 || v.ByName != nil || v.Variants[2].PayloadFields[1].Offset != 0 || len(v.Variants[0].Members()) != 0 {
		t.Fatalf("layout changed input %+v", v)
	}
}

func TestLayoutDependencyOrderAndCycles(t *testing.T) {
	var m Module
	for i := 0; i < 14; i++ {
		n := string(rune('A' + i))
		next := string(rune('B' + i))
		if i%2 == 0 {
			m.Structs = append(m.Structs, &StructDef{Name: n, Fields: []FieldLayout{{Name: "child", Type: EnumType(next, TypeU8)}}})
		} else {
			ty := StructType(next)
			if i == 13 {
				ty = TyI64
			}
			m.Enums = append(m.Enums, &EnumDef{Name: n, Variants: []EnumVariant{{Name: "child", PayloadTypes: []Type{ty}}}})
		}
	}
	l, err := LayoutForTarget(&m, 8)
	if err != nil {
		t.Fatal(err)
	}
	if got := l.StructByName["A"].Size; got != 64 {
		t.Fatalf("deeply nested enum size %d, want 64", got)
	}
	m.Enums[6].Variants[0].PayloadTypes[0] = ArrayOf(StructType("A"), 2)
	if _, err = LayoutForTarget(&m, 8); err == nil || !strings.Contains(err.Error(), "recursive layout") {
		t.Fatalf("expected recursion error, got %v", err)
	}
	m.Enums[6].Variants[0].PayloadTypes[0] = RefOf(StructType("A"), false)
	if _, err = LayoutForTarget(&m, 8); err != nil {
		t.Fatal(err)
	}
}

func TestLayoutOverflow(t *testing.T) {
	// Exercise declaration sizes without allocating the values.
	const limit = ^uint32(0)
	last := ArrayOf(TyU8, limit)
	if size, _, ok := TypeSizeAlign(last, 4, nil, nil); !ok || size != limit {
		t.Fatalf("last representable array size: %d, %v", size, ok)
	}
	for _, w := range []uint32{4, 8} {
		huge := ArrayOf(TyU64, 1<<29)
		for _, typ := range []Type{huge, ArrayOf(last, 2), OptionalOf(last), ResultOf(last, nil), ResultOf(TyU8, &huge)} {
			if _, _, ok := TypeSizeAlign(typ, w, nil, nil); ok {
				t.Fatalf("accepted overflowing %s at pointer width %d", typ, w)
			}
		}
		for _, repr := range []ReprKind{ReprC, ReprPacked, ReprWire} {
			s := StructDef{Name: "Over", Repr: repr, Fields: []FieldLayout{{Name: "a", Type: last}, {Name: "b", Type: TyU64}}}
			if err := s.ComputeLayout(w, nil, nil); err == nil {
				t.Fatalf("accepted overflowing struct %v", repr)
			}
		}
		tail := StructDef{Name: "Padded", Fields: []FieldLayout{{Name: "a", Type: TyU64}, {Name: "b", Type: ArrayOf(TyU8, limit-8)}}}
		if err := tail.ComputeLayout(w, nil, nil); err == nil {
			t.Error("trailing padding wrapped")
		}
		for _, v := range []EnumVariant{
			{Name: "Tagged", PayloadTypes: []Type{last}},
			{Name: "Tuple", PayloadTypes: []Type{last, TyU8}},
			{Name: "Record", PayloadFields: []FieldLayout{{Name: "x", Type: last}, {Name: "y", Type: TyU64}}},
		} {
			e := EnumDef{Name: "Over", Variants: []EnumVariant{v}}
			if err := e.ComputeLayout(w, nil, nil); err == nil {
				t.Errorf("accepted overflowing %s", v.Name)
			}
		}
	}
}
