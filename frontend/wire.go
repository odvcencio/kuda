package frontend

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/ir"
)

// WireBitField describes one packed `@bits(N)` field inside a `@wire` struct.
type WireBitField struct {
	Name      string
	Type      ir.Type
	BitOffset int
	BitWidth  int
	BitOrder  string // "lsb" | "msb"
	HasMagic  bool
	MagicVal  uint64
	EnumName  string
	ValidVals []uint64
}

// WireBitLayout stores the exact verified bit-level layout of a `@wire` struct.
type WireBitLayout struct {
	StructName string
	TotalBits  int
	TotalBytes uint32
	BitOrder   string // "lsb" | "msb"
	DeclaredSz uint32
	Fields     []WireBitField
}

// CheckWireBitfields validates `@bits(N)` and `@bitorder(lsb|msb)` attributes on
// `@wire` structs, rejecting non-byte-aligned totals, out-of-range widths, invalid
// bit orders, or `@wire(size=N)` mismatches with `KD2905`.
func CheckWireBitfields(file *File) (map[string]*WireBitLayout, []diag.Diagnostic) {
	layouts := make(map[string]*WireBitLayout)
	var diags []diag.Diagnostic
	if file == nil {
		return layouts, nil
	}

	enums := make(map[string][]uint64, len(file.Enums))
	for _, en := range file.Enums {
		var vals []uint64
		var next uint64
		for _, v := range en.Variants {
			cur := next
			if v.Discriminant != nil {
				if il, ok := v.Discriminant.(*IntLitExpr); ok {
					cur = il.Val
				}
			}
			vals = append(vals, cur)
			next = cur + 1
		}
		enums[en.Name] = vals
	}

	addErr := func(pos ir.Pos, msg, hint string) {
		diags = append(diags, diag.Diagnostic{
			Code:     "KD2905",
			Severity: diag.SeverityError,
			Line:     pos.Line,
			Col:      pos.Col,
			Message:  msg,
			Hint:     hint,
		})
	}

	for _, st := range file.Structs {
		isWire := false
		var declaredSz uint32
		bitOrder := "lsb"
		hasBits := false

		for _, a := range st.Attrs {
			switch a.Name {
			case "wire":
				isWire = true
				for _, arg := range a.Args {
					if arg.Key == "size" {
						if sz, err := strconv.ParseUint(arg.Value, 0, 32); err == nil {
							declaredSz = uint32(sz)
						} else {
							addErr(arg.Pos, fmt.Sprintf("invalid @wire size %q on %s", arg.Value, st.Name), "Specify an integer byte count such as `@wire(size = 4)`.")
						}
					}
				}
			case "bitorder":
				if len(a.Args) != 1 {
					addErr(a.Pos, fmt.Sprintf("@bitorder on %s expects exactly one argument (lsb or msb)", st.Name), "Use `@bitorder(lsb)` or `@bitorder(msb)`.")
					continue
				}
				ord := strings.ToLower(strings.TrimSpace(a.Args[0].Value))
				if ord != "lsb" && ord != "msb" {
					addErr(a.Pos, fmt.Sprintf("invalid @bitorder(%q) on %s", a.Args[0].Value, st.Name), "Use `@bitorder(lsb)` or `@bitorder(msb)`.")
					continue
				}
				bitOrder = ord
			}
		}
		for _, f := range st.Fields {
			if hasAttrNamed(f.Attrs, "bits") {
				hasBits = true
				break
			}
		}
		if !hasBits {
			continue
		}
		if !isWire {
			addErr(st.Pos, fmt.Sprintf("struct %s uses @bits fields without @wire", st.Name), "Annotate bitfield structs with `@wire`.")
		}

		layout := &WireBitLayout{
			StructName: st.Name,
			BitOrder:   bitOrder,
			DeclaredSz: declaredSz,
		}
		curBit := 0
		badField := false
		for _, f := range st.Fields {
			width, ok := parseBitsAttr(f.Attrs)
			if !ok {
				addErr(f.Pos, fmt.Sprintf("field %s.%s missing valid @bits(N) annotation", st.Name, f.Name), "Annotate every field in a @bits @wire struct with `@bits(1..64)`.")
				badField = true
				continue
			}
			if width <= 0 || width > 64 {
				addErr(f.Pos, fmt.Sprintf("field %s.%s has @bits(%d); width must be in 1..64", st.Name, f.Name, width), "Choose a bit width between 1 and 64 inclusive.")
				badField = true
				continue
			}
			ft, maxBits := wireFieldStorageType(f.TypeRef, enums)
			if maxBits > 0 && width > maxBits {
				addErr(f.Pos, fmt.Sprintf("field %s.%s width @bits(%d) exceeds storage type %s (%d bits)", st.Name, f.Name, width, f.TypeRef.String(), maxBits), "Widen the field type or reduce @bits(N).")
				badField = true
				continue
			}

			wbf := WireBitField{
				Name:      f.Name,
				Type:      ft,
				BitOffset: curBit,
				BitWidth:  width,
				BitOrder:  bitOrder,
			}
			if mv, okM := parseMagicAttr(f.Attrs, f.Default); okM {
				wbf.HasMagic = true
				wbf.MagicVal = mv
			}
			if f.TypeRef != nil {
				if vals, isEnum := enums[f.TypeRef.Name]; isEnum {
					wbf.EnumName = f.TypeRef.Name
					wbf.ValidVals = vals
				}
			}
			layout.Fields = append(layout.Fields, wbf)
			curBit += width
		}
		if badField {
			continue
		}
		if curBit == 0 || curBit%8 != 0 {
			addErr(st.Pos, fmt.Sprintf("@wire struct %s @bits total is %d bits (must be a positive multiple of 8)", st.Name, curBit), "Add padding bits or adjust @bits(N) so the sum matches an exact byte boundary.")
			continue
		}
		layout.TotalBits = curBit
		layout.TotalBytes = uint32(curBit / 8)
		if declaredSz > 0 && layout.TotalBytes != declaredSz {
			addErr(st.Pos, fmt.Sprintf("@wire(size = %d) on %s mismatches @bits total (%d bytes / %d bits)", declaredSz, st.Name, layout.TotalBytes, layout.TotalBits), "Match `@wire(size = ...)` to the exact byte sum of all `@bits(N)` fields.")
			continue
		}
		layouts[st.Name] = layout
	}
	return layouts, diags
}

// ApplyWireBitLayout stamps exact BitOffset, BitWidth, and BitOrder metadata
// onto matching fields in an ir.StructDef.
func ApplyWireBitLayout(sd *ir.StructDef, layout *WireBitLayout) {
	if sd == nil || layout == nil {
		return
	}
	byName := make(map[string]WireBitField, len(layout.Fields))
	for _, f := range layout.Fields {
		byName[f.Name] = f
	}
	for i := range sd.Fields {
		if bf, ok := byName[sd.Fields[i].Name]; ok {
			sd.Fields[i].BitOffset = bf.BitOffset
			sd.Fields[i].BitWidth = bf.BitWidth
			sd.Fields[i].BitOrder = bf.BitOrder
		}
	}
}

// SynthesizeValidateViewMIR builds a zero-copy, zero-allocation pure bitwise
// validator function `<StructName>__validate_view(buf: []u8) -> i32` returning:
//   - 0 on valid packet,
//   - 1 when `buf.len < layout.TotalBytes`,
//   - 2 + fieldIndex on magic constant mismatch,
//   - 100 + fieldIndex on invalid enum discriminant.
func SynthesizeValidateViewMIR(st *StructDecl, layout *WireBitLayout) *ir.Func {
	name := layout.StructName
	if st != nil && st.Name != "" {
		name = st.Name
	}
	fn := &ir.Func{
		Name:    name + "__validate_view",
		Pub:     IsExportedName(name + "__validate_view"),
		Targets: ir.TargetAll,
		Params: []ir.Local{
			{ID: 0, Name: "buf", RawName: "buf", Type: ir.TySliceU8, IsParam: true},
		},
		Ret: ir.TyI32,
	}
	bufGet := &ir.LocalGet{LocalID: 0, Ty: ir.TySliceU8}

	// 1. Bounds guard: if buf.len < TotalBytes { return 1; }
	fn.Body = append(fn.Body, &ir.If{
		Cond: &ir.Binary{
			Op:    "<",
			Left:  &ir.SliceLen{Slice: bufGet},
			Right: &ir.ConstInt{Ty: ir.TyUsize, Val: uint64(layout.TotalBytes)},
			Ty:    ir.TyBool,
		},
		Then: []ir.Stmt{
			&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 1}},
		},
	})

	// 2. Per-field magic & enum discriminant checks via pure mask/shift extraction.
	nextLocal := 1
	for idx, f := range layout.Fields {
		if !f.HasMagic && len(f.ValidVals) == 0 {
			continue
		}
		extract := ExtractWireFieldExpr(0, layout, f)
		valID := nextLocal
		nextLocal++
		vName := fmt.Sprintf("v_%s", f.Name)
		fn.Locals = append(fn.Locals, ir.Local{ID: valID, Name: vName, RawName: vName, Type: ir.TyU64})
		fn.Body = append(fn.Body, &ir.LocalSet{LocalID: valID, Val: extract})
		vGet := &ir.LocalGet{LocalID: valID, Ty: ir.TyU64}

		if f.HasMagic {
			fn.Body = append(fn.Body, &ir.If{
				Cond: &ir.Binary{
					Op:    "!=",
					Left:  vGet,
					Right: &ir.ConstInt{Ty: ir.TyU64, Val: f.MagicVal},
					Ty:    ir.TyBool,
				},
				Then: []ir.Stmt{
					&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: uint64(2 + idx)}},
				},
			})
		}

		if len(f.ValidVals) > 0 {
			var invalidCond ir.Expr
			for _, vv := range f.ValidVals {
				neq := &ir.Binary{
					Op:    "!=",
					Left:  vGet,
					Right: &ir.ConstInt{Ty: ir.TyU64, Val: vv},
					Ty:    ir.TyBool,
				}
				if invalidCond == nil {
					invalidCond = neq
				} else {
					invalidCond = &ir.Binary{Op: "&&", Left: invalidCond, Right: neq, Ty: ir.TyBool}
				}
			}
			fn.Body = append(fn.Body, &ir.If{
				Cond: invalidCond,
				Then: []ir.Stmt{
					&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: uint64(100 + idx)}},
				},
			})
		}
	}

	fn.Body = append(fn.Body, &ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}})
	return fn
}

// ExtractWireFieldExpr synthesizes a pure bitwise mask-and-shift `u64` MIR
// expression extracting field f from slice local bufLocalID with zero C bitfield UB.
func ExtractWireFieldExpr(bufLocalID int, layout *WireBitLayout, f WireBitField) ir.Expr {
	bufGet := &ir.LocalGet{LocalID: bufLocalID, Ty: ir.TySliceU8}
	startByte := f.BitOffset / 8
	endByte := (f.BitOffset + f.BitWidth - 1) / 8

	var acc ir.Expr
	if f.BitOrder == "msb" {
		for b := startByte; b <= endByte; b++ {
			byteVal := &ir.Cast{
				Src: &ir.IndexGet{
					Base:  bufGet,
					Index: &ir.ConstInt{Ty: ir.TyUsize, Val: uint64(b)},
					Ty:    ir.TyU8,
				},
				DstTy: ir.TyU64,
			}
			if acc == nil {
				acc = byteVal
			} else {
				acc = &ir.Binary{
					Op:    "|",
					Left:  &ir.Binary{Op: "<<", Left: acc, Right: &ir.ConstInt{Ty: ir.TyU64, Val: 8}, Ty: ir.TyU64},
					Right: byteVal,
					Ty:    ir.TyU64,
				}
			}
		}
		spanBits := (endByte - startByte + 1) * 8
		relOff := f.BitOffset - startByte*8
		shift := spanBits - relOff - f.BitWidth
		if shift > 0 {
			acc = &ir.Binary{Op: ">>", Left: acc, Right: &ir.ConstInt{Ty: ir.TyU64, Val: uint64(shift)}, Ty: ir.TyU64}
		}
	} else {
		for b := startByte; b <= endByte; b++ {
			byteVal := &ir.Cast{
				Src: &ir.IndexGet{
					Base:  bufGet,
					Index: &ir.ConstInt{Ty: ir.TyUsize, Val: uint64(b)},
					Ty:    ir.TyU8,
				},
				DstTy: ir.TyU64,
			}
			shiftAmt := uint64((b - startByte) * 8)
			term := ir.Expr(byteVal)
			if shiftAmt > 0 {
				term = &ir.Binary{Op: "<<", Left: byteVal, Right: &ir.ConstInt{Ty: ir.TyU64, Val: shiftAmt}, Ty: ir.TyU64}
			}
			if acc == nil {
				acc = term
			} else {
				acc = &ir.Binary{Op: "|", Left: acc, Right: term, Ty: ir.TyU64}
			}
		}
		shift := f.BitOffset - startByte*8
		if shift > 0 {
			acc = &ir.Binary{Op: ">>", Left: acc, Right: &ir.ConstInt{Ty: ir.TyU64, Val: uint64(shift)}, Ty: ir.TyU64}
		}
	}

	if f.BitWidth < 64 {
		mask := (uint64(1) << uint(f.BitWidth)) - 1
		acc = &ir.Binary{Op: "&", Left: acc, Right: &ir.ConstInt{Ty: ir.TyU64, Val: mask}, Ty: ir.TyU64}
	}
	return acc
}

func hasAttrNamed(attrs []Attr, name string) bool {
	for _, a := range attrs {
		if a.Name == name {
			return true
		}
	}
	return false
}

func parseBitsAttr(attrs []Attr) (int, bool) {
	for _, a := range attrs {
		if a.Name != "bits" {
			continue
		}
		if len(a.Args) != 1 {
			return 0, false
		}
		n, err := strconv.Atoi(strings.TrimSpace(a.Args[0].Value))
		if err != nil {
			return 0, false
		}
		return n, true
	}
	return 0, false
}

func parseMagicAttr(attrs []Attr, def Expr) (uint64, bool) {
	for _, a := range attrs {
		if a.Name == "magic" && len(a.Args) == 1 {
			v, err := strconv.ParseUint(strings.TrimSpace(a.Args[0].Value), 0, 64)
			if err == nil {
				return v, true
			}
		}
	}
	if il, ok := def.(*IntLitExpr); ok {
		return il.Val, true
	}
	return 0, false
}

func wireFieldStorageType(tr *TypeRef, enums map[string][]uint64) (ir.Type, int) {
	if tr == nil {
		return ir.TyInvalid, 0
	}
	if _, isEnum := enums[tr.Name]; isEnum {
		return ir.EnumType(tr.Name, ir.TypeU8), 64
	}
	t, ok := ir.LookupPrimitive(tr.Name)
	if !ok {
		return ir.TyInvalid, 0
	}
	switch t.EffectiveKind() {
	case ir.TypeU8, ir.TypeI8, ir.TypeBool:
		return t, 8
	case ir.TypeU16, ir.TypeI16, ir.TypeU16LE, ir.TypeI16LE, ir.TypeU16BE, ir.TypeI16BE:
		return t, 16
	case ir.TypeU32, ir.TypeI32, ir.TypeU32LE, ir.TypeI32LE, ir.TypeU32BE, ir.TypeI32BE:
		return t, 32
	case ir.TypeU64, ir.TypeI64, ir.TypeU64LE, ir.TypeI64LE, ir.TypeU64BE, ir.TypeI64BE:
		return t, 64
	default:
		return t, 0
	}
}
