package ir

import (
	"strings"
	"testing"
)

func TestWireStructLayouts(t *testing.T) {
	// CellbinHeader: 152 bytes exact wire layout.
	cellbin := &StructDef{
		Name:      "CellbinHeader",
		Repr:      ReprWire,
		WireSize:  152,
		WireAlign: 8,
		Fields: []FieldLayout{
			{Name: "magic", Type: ArrayOf(TyU8, 8)},
			{Name: "version", Type: TyU32LE},
			{Name: "flags", Type: TyU32LE},
			{Name: "alignment", Type: TyU64LE},
			{Name: "manifest_offset", Type: TyU64LE},
			{Name: "manifest_length", Type: TyU64LE},
			{Name: "entry_toc_off", Type: TyU64LE},
			{Name: "entry_toc_size", Type: TyU64LE},
			{Name: "entry_count", Type: TyU64LE},
			{Name: "payload_offset", Type: TyU64LE},
			{Name: "payload_length", Type: TyU64LE},
			{Name: "unpacked_bytes", Type: TyU64LE},
			{Name: "merkle_root", Type: ArrayOf(TyU8, 32)},
			{Name: "base_abi_hash", Type: ArrayOf(TyU8, 32)},
		},
	}
	if err := cellbin.ComputeLayout(8, nil, nil); err != nil {
		t.Fatalf("CellbinHeader layout failed: %v", err)
	}
	if cellbin.Size != 152 || cellbin.Align != 8 {
		t.Fatalf("got size=%d align=%d, want 152/8", cellbin.Size, cellbin.Align)
	}
	if got := cellbin.ByName["entry_toc_off"].Offset; got != 40 {
		t.Fatalf("entry_toc_off offset = %d, want 40", got)
	}
	if got := cellbin.ByName["base_abi_hash"].Offset; got != 120 {
		t.Fatalf("base_abi_hash offset = %d, want 120", got)
	}

	// GsxmHeader: 24 bytes exact wire layout.
	gsxm := &StructDef{
		Name:      "GsxmHeader",
		Repr:      ReprWire,
		WireSize:  24,
		WireAlign: 4,
		Fields: []FieldLayout{
			{Name: "magic", Type: TyU32LE},
			{Name: "version", Type: TyU16LE},
			{Name: "opcode", Type: TyU16LE},
			{Name: "request_id", Type: TyU32LE},
			{Name: "payload_size", Type: TyU32LE},
			{Name: "status", Type: TyI32LE},
			{Name: "flags", Type: TyU32LE},
		},
	}
	if err := gsxm.ComputeLayout(4, nil, nil); err != nil {
		t.Fatalf("GsxmHeader layout failed: %v", err)
	}
	if gsxm.Size != 24 || gsxm.Align != 4 {
		t.Fatalf("got size=%d align=%d, want 24/4", gsxm.Size, gsxm.Align)
	}

	// Mismatched wire size must error.
	bad := &StructDef{
		Name:     "BadWire",
		Repr:     ReprWire,
		WireSize: 10,
		Fields:   []FieldLayout{{Name: "a", Type: TyU32LE}},
	}
	if err := bad.ComputeLayout(8, nil, nil); err == nil {
		t.Fatalf("expected wire size mismatch error, got nil")
	}
}

func TestEnumLayoutAndNicheOptional(t *testing.T) {
	ed := &EnumDef{
		Name: "PatchOp",
		Repr: TypeU8,
		Variants: []EnumVariant{
			{Name: "SetText", Discriminant: 0, PayloadFields: []FieldLayout{
				{Name: "node", Type: TyU32},
				{Name: "text", Type: TyStr},
			}},
			{Name: "Remove", Discriminant: 1, PayloadTypes: []Type{TyU32}},
		},
	}
	if err := ed.ComputeLayout(4, nil, nil); err != nil {
		t.Fatalf("enum layout failed: %v", err)
	}
	// On ptrSize=4: tag=1B, payload align=4, SetText payload = u32(4) + str(8) = 12B => offset 4 + 12 = 16B.
	if ed.Size != 16 || ed.Align != 4 {
		t.Fatalf("got size=%d align=%d, want 16/4", ed.Size, ed.Align)
	}

	// Niche-optimized ?Fid is still 4 bytes.
	if sz, al, ok := TypeSizeAlign(OptionalOf(TyFid), 8, nil, nil); !ok || sz != 4 || al != 4 {
		t.Fatalf("?Fid size=%d align=%d ok=%v, want 4/4/true", sz, al, ok)
	}
}

func TestPhysicalUnitParsing(t *testing.T) {
	cases := []struct {
		lit  string
		want int64
		kind TypeKind
	}{
		{"100ns", 100, TypeDuration},
		{"50us", 50_000, TypeDuration},
		{"10ms", 10_000_000, TypeDuration},
		{"2s", 2_000_000_000, TypeDuration},
		{"4KiB", 4096, TypeBytes},
		{"64KiB", 65536, TypeBytes},
		{"32MiB", 33554432, TypeBytes},
		{"26KB", 26000, TypeBytes},
		{"$2.50", 2_500_000, TypeMoney},
	}
	for _, tc := range cases {
		v, ty, ok := ParseUnitLiteral(tc.lit)
		if !ok || v != tc.want || ty.Kind != tc.kind {
			t.Fatalf("ParseUnitLiteral(%q) = (%d, %v, %v), want (%d, %v, true)", tc.lit, v, ty.Kind, ok, tc.want, tc.kind)
		}
	}
}

func TestCapabilityLatticeAndDCE(t *testing.T) {
	have := []UsesRow{
		{Path: "/fs", Mode: CapRW},
		{Path: "/clock", Mode: CapRO},
	}
	if !UsesSubsumes(have, UsesRow{Path: "/fs/journal/active.wal", Mode: CapRO}) {
		t.Fatalf("/fs:rw should subsume /fs/journal/active.wal:ro")
	}
	if UsesSubsumes(have, UsesRow{Path: "/fs2/a", Mode: CapRO}) {
		t.Fatalf("/fs:rw must not subsume /fs2/a:ro")
	}
	if UsesSubsumes(have, UsesRow{Path: "/clock/ctl", Mode: CapRW}) {
		t.Fatalf("/clock:ro must not subsume /clock/ctl:rw")
	}

	mod := NewModule("demo")
	mod.Globals = []*Global{
		{ID: 0, Name: "used_g", Type: TyU32, Targets: TargetAll},
		{ID: 1, Name: "dead_g", Type: TyU32, Targets: TargetAll},
	}
	mod.Funcs = []*Func{
		{
			Name: "main", ExportName: "main", Pub: true, Targets: TargetC23, Ret: TyI32,
			Body: []Stmt{
				&Return{Val: &Call{FuncName: "helper", Ty: TyI32}},
			},
		},
		{
			Name: "helper", Targets: TargetAll, Ret: TyI32,
			Body: []Stmt{
				&Return{Val: &Cast{Src: &GlobalGet{GlobalID: 0, Ty: TyU32}, DstTy: TyI32}},
			},
		},
		{
			Name: "js_only", ExportName: "init", Pub: true, Targets: TargetJS, Ret: TyVoid,
		},
		{
			Name: "dead_fn", Targets: TargetAll, Ret: TyVoid,
		},
	}

	cMod := mod.DCE(TargetC23)
	if len(cMod.Funcs) != 2 {
		t.Fatalf("DCE(TargetC23) kept %d funcs, want 2", len(cMod.Funcs))
	}
	if len(cMod.Globals) != 1 || cMod.Globals[0].Name != "used_g" {
		t.Fatalf("DCE(TargetC23) globals = %+v, want [used_g]", cMod.Globals)
	}
}

func TestReceiptMergeAndAssertFacts(t *testing.T) {
	mod := NewModule("cells::zygote")
	mod.Funcs = []*Func{
		{
			Name: "verify_cellbin", Pub: true, Targets: TargetC23, Ret: TyI32,
			Uses: []UsesRow{{Path: "/fs/rootfs", Mode: CapRO}},
			AssertFacts: []AssertFact{
				{Field: "allocates", Op: "==", Value: "none"},
				{Field: "code_bytes", Op: "<=", Value: "512"},
			},
		},
	}
	rec := BuildReceipt(mod, "c23-ftlc-O3")
	factsJSON := `[{"name":"cells_zygote_verify_cellbin","ir_before":173,"ir_after":113,"code_bytes":302,"frame_bytes":0,"spill_slots":0,"may_throw":null,"allocates":null,"syscall":null}]`
	facts, err := ParseFtlcFacts([]byte(factsJSON))
	if err != nil {
		t.Fatalf("ParseFtlcFacts: %v", err)
	}
	rec.MergeFtlcFacts(facts)

	if errs := rec.VerifyAssertFacts(mod); len(errs) != 0 {
		t.Fatalf("unexpected assert_fact failures: %v", errs)
	}
	b, err := rec.MarshalJSONIndent()
	if err != nil {
		t.Fatalf("MarshalJSONIndent: %v", err)
	}
	if !strings.Contains(string(b), `"allocates": null`) || !strings.Contains(string(b), `"code_bytes": 302`) {
		t.Fatalf("unexpected receipt json:\n%s", string(b))
	}

	// Regression test: unmatched runtime symbols appended before matched module functions
	// must not invalidate earlier index lookups when r.Functions reallocates.
	mod2 := NewModule("demo")
	mod2.Funcs = []*Func{
		{Name: "alpha", Pub: true, Targets: TargetC23, Ret: TyI32},
		{Name: "beta", Pub: true, Targets: TargetC23, Ret: TyI32},
	}
	rec2 := BuildReceipt(mod2, "c23-ftlc-O3")
	rec2.MergeFtlcFacts([]FtlcFact{
		{Name: "__ftl_start", CodeBytes: 16},
		{Name: "__ftl_exit", CodeBytes: 24},
		{Name: "__ftl_write", CodeBytes: 32},
		{Name: "alpha", CodeBytes: 128},
		{Name: "beta", CodeBytes: 256},
	})
	if rec2.Functions[0].Codegen == nil || rec2.Functions[0].Codegen.CodeBytes != 128 {
		t.Fatalf("alpha lost merged Codegen after slice append: %+v", rec2.Functions[0])
	}
	if rec2.Functions[1].Codegen == nil || rec2.Functions[1].Codegen.CodeBytes != 256 {
		t.Fatalf("beta lost merged Codegen after slice append: %+v", rec2.Functions[1])
	}
}
