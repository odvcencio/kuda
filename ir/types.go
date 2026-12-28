// Package ir defines the frozen Typed MIR, type/layout contracts, Plan 9
// capability schemas, and build receipt structs shared across Kuda's
// frontend, backends (c23, gopkg, wasm32, js, ptx, native), incremental checker, LSP,
// and verification engine.
package ir

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Pos anchors an AST or MIR node to its 1-based source file, line, column,
// and 0-based byte span.
type Pos struct {
	File      string `json:"file,omitempty"`
	Line      int    `json:"line,omitempty"`
	Col       int    `json:"col,omitempty"`
	EndLine   int    `json:"end_line,omitempty"`
	EndCol    int    `json:"end_col,omitempty"`
	StartByte uint32 `json:"start_byte,omitempty"`
	EndByte   uint32 `json:"end_byte,omitempty"`
}

func (p Pos) String() string {
	if p.File == "" {
		return fmt.Sprintf("%d:%d", p.Line, p.Col)
	}
	return fmt.Sprintf("%s:%d:%d", p.File, p.Line, p.Col)
}

// Target is a bitmask of backend compilation targets supported by Kuda.
type Target uint8

const (
	TargetC23    Target = 1 << iota // Native executable -> ftlc -O3 (Linux/OS/cells)
	TargetGoPkg                     // Zero-CGo dual-mode Go package (Plan 9 .s + purego)
	TargetWasm32                    // Freestanding wasm32 (+ simd128) binary
	TargetJS                        // Micro-ES2022 + Plan 9 Fid slab browser bridge
	TargetPTX                       // CUDA driver module for parallel kernels
	TargetNative                    // Direct machine code and native executable images
	TargetBin    = TargetC23
	TargetAll    = TargetC23 | TargetGoPkg | TargetWasm32 | TargetJS | TargetPTX | TargetNative
)

// Has reports whether mask m includes target t.
func (m Target) Has(t Target) bool { return m&t != 0 }

// ParseTarget parses a canonical target name or a supported alias.
func ParseTarget(s string) (Target, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "bin":
		return TargetBin, true
	case "native":
		return TargetNative, true
	case "gopkg", "go":
		return TargetGoPkg, true
	case "wasm32", "wasm":
		return TargetWasm32, true
	case "js", "es2022":
		return TargetJS, true
	case "ptx":
		return TargetPTX, true
	case "all":
		return TargetAll, true
	default:
		return 0, false
	}
}

// Names returns the individual target names enabled in m.
func (m Target) Names() []string {
	var out []string
	if m.Has(TargetC23) {
		out = append(out, "bin")
	}
	if m.Has(TargetGoPkg) {
		out = append(out, "gopkg")
	}
	if m.Has(TargetWasm32) {
		out = append(out, "wasm32")
	}
	if m.Has(TargetJS) {
		out = append(out, "js")
	}
	if m.Has(TargetPTX) {
		out = append(out, "ptx")
	}
	if m.Has(TargetNative) {
		out = append(out, "native")
	}
	return out
}

func (m Target) String() string {
	if m == TargetAll {
		return "all"
	}
	names := m.Names()
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ",")
}

// TypeKind classifies every static type in Kuda.
type TypeKind uint8

const (
	TypeInvalid TypeKind = iota
	TypeVoid
	TypeBool

	// Native-endian integers
	TypeU8
	TypeU16
	TypeU32
	TypeU64
	TypeUsize
	TypeI8
	TypeI16
	TypeI32
	TypeI64
	TypeIsize

	// Floating-point
	TypeF32
	TypeF64

	// Explicit-endian wire types for @wire structs
	TypeU16LE
	TypeU32LE
	TypeU64LE
	TypeI16LE
	TypeI32LE
	TypeI64LE
	TypeU16BE
	TypeU32BE
	TypeU64BE
	TypeI16BE
	TypeI32BE
	TypeI64BE

	// Strings & JS opaque host handle
	TypeStr
	TypeAny

	// Physical typed units (nominal zero-overhead wrappers over i64/u64)
	TypeDuration // i64 nanoseconds
	TypeBytes    // u64 byte count
	TypeMoney    // i64 micro-dollars ($1.00 == 1_000_000)

	// First-class portable simd128 & math value types
	TypeVec4f   // 4 x f32 (16B, align 16)
	TypeVec4i   // 4 x i32 (16B, align 16)
	TypeVec16u8 // 16 x u8 (16B, align 16)
	TypeMat4f   // 4 x vec4f (64B, align 16)

	// Plan 9 & zero-GC memory handles
	TypeFid   // linear 4-byte 9P2000.L descriptor (niche 0xffffffff)
	TypeArena // linear scoped bump allocator handle
	TypeIdx   // typed 4-byte arena/slab index Idx<T>
	TypeChan  // linear CSP channel chan<T>

	// Compound & user-defined types
	TypeSlice    // []T or []mut T
	TypeArray    // [N]T
	TypePtr      // *T or *mut T
	TypeRef      // &T or &mut T (second-class view)
	TypeOptional // ?T
	TypeResult   // !T or T ! E
	TypeStruct   // named struct
	TypeEnum     // unboxed tagged enum
	TypeTuple    // anonymous aligned tuple (T0, T1, ...)
	// Appended 128-bit native-endian integers (preserve existing numeric identities above)
	TypeI128
	TypeU128
	TypeErrorSet // canonical sorted typed error set (appended to preserve TypeKind values)
	// Appended portable SIMD types
	TypeVec   // portable SIMD vector Vec<T, N>
	TypeMask  // portable SIMD mask Mask<N> (canonical 0x00 / 0xff bytes)
	TypeGrant // linear 8-byte {slot: u32, generation: u32} capability grant handle
)

// Type represents a resolved static type in Kuda's Typed MIR.
type Type struct {
	Kind     TypeKind `json:"kind"`
	Name     string   `json:"name,omitempty"`      // struct/enum/primitive canonical name
	Elem     *Type    `json:"elem,omitempty"`      // element type for slice/array/ptr/ref/opt/idx/chan/result
	ErrType  *Type    `json:"err_type,omitempty"`  // optional error type for TypeResult (nil => Errno/i32)
	Fields   []Type   `json:"fields,omitempty"`    // element types for TypeTuple
	ArrayLen uint32   `json:"array_len,omitempty"` // fixed length for TypeArray
	Mutable  bool     `json:"mutable,omitempty"`   // mut qualifier for slice/ptr/ref
	Repr     TypeKind `json:"repr,omitempty"`      // discriminant integer kind for TypeEnum
	UnitDim  string   `json:"unit_dim,omitempty"`  // canonical rational @unit dimension (e.g. "m^1*s^-1", "USD^1")
}

// Predefined singleton primitive and common slice types.
var (
	TyInvalid = Type{Kind: TypeInvalid, Name: "invalid"}
	TyVoid    = Type{Kind: TypeVoid, Name: "void"}
	TyBool    = Type{Kind: TypeBool, Name: "bool"}

	TyU8    = Type{Kind: TypeU8, Name: "u8"}
	TyU16   = Type{Kind: TypeU16, Name: "u16"}
	TyU32   = Type{Kind: TypeU32, Name: "u32"}
	TyU64   = Type{Kind: TypeU64, Name: "u64"}
	TyUsize = Type{Kind: TypeUsize, Name: "usize"}
	TyI8    = Type{Kind: TypeI8, Name: "i8"}
	TyI16   = Type{Kind: TypeI16, Name: "i16"}
	TyI32   = Type{Kind: TypeI32, Name: "i32"}
	TyI64   = Type{Kind: TypeI64, Name: "i64"}
	TyI128  = Type{Kind: TypeI128, Name: "i128"}
	TyU128  = Type{Kind: TypeU128, Name: "u128"}
	TyIsize = Type{Kind: TypeIsize, Name: "isize"}

	TyF32 = Type{Kind: TypeF32, Name: "f32"}
	TyF64 = Type{Kind: TypeF64, Name: "f64"}

	TyU16LE = Type{Kind: TypeU16LE, Name: "u16le"}
	TyU32LE = Type{Kind: TypeU32LE, Name: "u32le"}
	TyU64LE = Type{Kind: TypeU64LE, Name: "u64le"}
	TyI16LE = Type{Kind: TypeI16LE, Name: "i16le"}
	TyI32LE = Type{Kind: TypeI32LE, Name: "i32le"}
	TyI64LE = Type{Kind: TypeI64LE, Name: "i64le"}
	TyU16BE = Type{Kind: TypeU16BE, Name: "u16be"}
	TyU32BE = Type{Kind: TypeU32BE, Name: "u32be"}
	TyU64BE = Type{Kind: TypeU64BE, Name: "u64be"}
	TyI16BE = Type{Kind: TypeI16BE, Name: "i16be"}
	TyI32BE = Type{Kind: TypeI32BE, Name: "i32be"}
	TyI64BE = Type{Kind: TypeI64BE, Name: "i64be"}

	TyStr = Type{Kind: TypeStr, Name: "str"}
	TyAny = Type{Kind: TypeAny, Name: "any"}

	TyDuration = Type{Kind: TypeDuration, Name: "Duration"}
	TyBytes    = Type{Kind: TypeBytes, Name: "Bytes"}
	TyMoney    = Type{Kind: TypeMoney, Name: "Money"}

	TyVec4f   = Type{Kind: TypeVec4f, Name: "vec4f"}
	TyVec4i   = Type{Kind: TypeVec4i, Name: "vec4i"}
	TyVec16u8 = Type{Kind: TypeVec16u8, Name: "vec16u8"}
	TyMat4f   = Type{Kind: TypeMat4f, Name: "mat4f"}

	TyFid   = Type{Kind: TypeFid, Name: "Fid"}
	TyArena = Type{Kind: TypeArena, Name: "Arena"}

	TySliceU8     = SliceOf(TyU8, false)
	TySliceMutU8  = SliceOf(TyU8, true)
	TySliceF32    = SliceOf(TyF32, false)
	TySliceMutF32 = SliceOf(TyF32, true)
	TySliceU32    = SliceOf(TyU32, false)
	TySliceMutU32 = SliceOf(TyU32, true)
)

// Type constructors.
func SliceOf(elem Type, mut bool) Type {
	e := elem
	return Type{Kind: TypeSlice, Elem: &e, Mutable: mut}
}

func ArrayOf(elem Type, length uint32) Type {
	e := elem
	return Type{Kind: TypeArray, Elem: &e, ArrayLen: length}
}

func PtrOf(elem Type, mut bool) Type {
	e := elem
	return Type{Kind: TypePtr, Elem: &e, Mutable: mut}
}

func RefOf(elem Type, mut bool) Type {
	e := elem
	return Type{Kind: TypeRef, Elem: &e, Mutable: mut}
}

func OptionalOf(elem Type) Type {
	e := elem
	return Type{Kind: TypeOptional, Elem: &e}
}

func ResultOf(ok Type, errTy *Type) Type {
	e := ok
	return Type{Kind: TypeResult, Elem: &e, ErrType: errTy}
}

func IdxOf(elem Type) Type {
	e := elem
	return Type{Kind: TypeIdx, Elem: &e}
}

func ChanOf(elem Type) Type {
	e := elem
	return Type{Kind: TypeChan, Elem: &e}
}

func StructType(name string) Type {
	return Type{Kind: TypeStruct, Name: name}
}

func EnumType(name string, repr TypeKind) Type {
	if repr == TypeInvalid {
		repr = TypeU8
	}
	return Type{Kind: TypeEnum, Name: name, Repr: repr}
}

func TupleOf(fields ...Type) Type {
	cp := make([]Type, len(fields))
	copy(cp, fields)
	return Type{Kind: TypeTuple, Fields: cp}
}

// ErrorSetDef describes a canonical sorted deduplicated error set in `T ! (A | B)`.
// Outer tag 0 is reserved for Ok; tags 1..N correspond to sorted Members[0..N-1].
type ErrorSetDef struct {
	Name    string   `json:"name"`
	Members []Type   `json:"members"`
	Tags    []uint32 `json:"tags"`
}

// TagType returns the smallest unsigned tag type for this error set:
// u8 for up to 255 error members, u32 thereafter.
func (es *ErrorSetDef) TagType() Type {
	if es != nil && len(es.Members) > 255 {
		return TyU32
	}
	return TyU8
}

// TagSize returns the byte size of the outer tag (1 for <=255 members, 4 otherwise).
func (es *ErrorSetDef) TagSize() uint32 {
	if es != nil && len(es.Members) > 255 {
		return 4
	}
	return 1
}

// MemberTag returns the outer tag (1..N) for the error member with canonical name.
func (es *ErrorSetDef) MemberTag(name string) (uint32, bool) {
	if es == nil {
		return 0, false
	}
	for i, m := range es.Members {
		if m.String() == name || m.Name == name {
			if i < len(es.Tags) {
				return es.Tags[i], true
			}
			return uint32(i + 1), true
		}
	}
	return 0, false
}

// MemberByTag returns the error member type for outer tag (1..N).
func (es *ErrorSetDef) MemberByTag(tag uint32) (Type, bool) {
	if es == nil || tag == 0 {
		return TyInvalid, false
	}
	for i, t := range es.Tags {
		if t == tag && i < len(es.Members) {
			return es.Members[i], true
		}
	}
	if int(tag-1) < len(es.Members) {
		return es.Members[tag-1], true
	}
	return TyInvalid, false
}

// HasMember reports whether name is a member of this error set.
func (es *ErrorSetDef) HasMember(name string) bool {
	_, ok := es.MemberTag(name)
	return ok
}

// ComputeLayout computes the inline tagged union layout for Result(okTy, es)
// using checked 32-bit arithmetic.
func (es *ErrorSetDef) ComputeLayout(okTy Type, ptrSize uint32, structs map[string]*StructDef, enums map[string]*EnumDef) (tagSize, payloadOff, payloadSize, payloadAlign, totalSize, totalAlign uint32, ok bool) {
	if ptrSize == 0 {
		ptrSize = 8
	}
	tagSize = es.TagSize()
	payloadAlign = 1
	if okTy.Kind != TypeVoid && okTy.Kind != TypeInvalid {
		os, oa, oOk := TypeSizeAlign(okTy, ptrSize, structs, enums)
		if !oOk {
			return 0, 0, 0, 0, 0, 0, false
		}
		if os > payloadSize {
			payloadSize = os
		}
		if oa > payloadAlign {
			payloadAlign = oa
		}
	}
	if es != nil {
		for _, m := range es.Members {
			ms, ma, mOk := TypeSizeAlign(m, ptrSize, structs, enums)
			if !mOk {
				return 0, 0, 0, 0, 0, 0, false
			}
			if ms > payloadSize {
				payloadSize = ms
			}
			if ma > payloadAlign {
				payloadAlign = ma
			}
		}
	}
	totalAlign = maxU32(tagSize, payloadAlign)
	payloadOff, end, fOk := layoutField(tagSize, payloadSize, payloadAlign)
	if !fOk {
		return 0, 0, 0, 0, 0, 0, false
	}
	totalSize = AlignUp(end, totalAlign)
	if totalSize < end {
		return 0, 0, 0, 0, 0, 0, false
	}
	return tagSize, payloadOff, payloadSize, payloadAlign, totalSize, totalAlign, true
}

// ErrorSetOf constructs a TypeErrorSet reference with its canonical key name.
func ErrorSetOf(key string) Type {
	return Type{Kind: TypeErrorSet, Name: key}
}

// GrantOf constructs a linear typed capability grant handle Grant<schema, iface>.
func GrantOf(schema, iface string) Type {
	return Type{Kind: TypeGrant, Name: schema + ":" + iface}
}

// GrantSchema extracts the schema name from a TypeGrant.
func GrantSchema(t Type) string {
	s, _, _ := strings.Cut(t.Name, ":")
	return s
}

// GrantInterface extracts the capability interface name from a TypeGrant.
func GrantInterface(t Type) string {
	_, i, _ := strings.Cut(t.Name, ":")
	return i
}

// LookupPrimitive resolves a primitive or built-in type name.
func LookupPrimitive(name string) (Type, bool) {
	switch name {
	case "void":
		return TyVoid, true
	case "bool":
		return TyBool, true
	case "u8":
		return TyU8, true
	case "u16":
		return TyU16, true
	case "u32":
		return TyU32, true
	case "u64":
		return TyU64, true
	case "u128":
		return TyU128, true
	case "usize":
		return TyUsize, true
	case "i8":
		return TyI8, true
	case "i16":
		return TyI16, true
	case "i32":
		return TyI32, true
	case "i64":
		return TyI64, true
	case "i128":
		return TyI128, true
	case "isize":
		return TyIsize, true
	case "f32":
		return TyF32, true
	case "f64":
		return TyF64, true
	case "u16le":
		return TyU16LE, true
	case "u32le":
		return TyU32LE, true
	case "u64le":
		return TyU64LE, true
	case "i16le":
		return TyI16LE, true
	case "i32le":
		return TyI32LE, true
	case "i64le":
		return TyI64LE, true
	case "u16be":
		return TyU16BE, true
	case "u32be":
		return TyU32BE, true
	case "u64be":
		return TyU64BE, true
	case "i16be":
		return TyI16BE, true
	case "i32be":
		return TyI32BE, true
	case "i64be":
		return TyI64BE, true
	case "str":
		return TyStr, true
	case "any":
		return TyAny, true
	case "Duration":
		return TyDuration, true
	case "Bytes":
		return TyBytes, true
	case "Money":
		return TyMoney, true
	case "vec4f":
		return TyVec4f, true
	case "vec4i":
		return TyVec4i, true
	case "vec16u8":
		return TyVec16u8, true
	case "mat4f":
		return TyMat4f, true
	case "Fid":
		return TyFid, true
	case "Arena":
		return TyArena, true
	default:
		return TyInvalid, false
	}
}

// String renders the canonical Kuda surface syntax for t.
func (t Type) String() string {
	switch t.Kind {
	case TypeSlice:
		if t.Elem == nil {
			return "[]invalid"
		}
		if t.Mutable {
			return "[]mut " + t.Elem.String()
		}
		return "[]" + t.Elem.String()
	case TypeArray:
		if t.Elem == nil {
			return fmt.Sprintf("[%d]invalid", t.ArrayLen)
		}
		return fmt.Sprintf("[%d]%s", t.ArrayLen, t.Elem.String())
	case TypePtr:
		if t.Elem == nil {
			return "*invalid"
		}
		if t.Mutable {
			return "*mut " + t.Elem.String()
		}
		return "*" + t.Elem.String()
	case TypeRef:
		if t.Elem == nil {
			return "&invalid"
		}
		if t.Mutable {
			return "&mut " + t.Elem.String()
		}
		return "&" + t.Elem.String()
	case TypeOptional:
		if t.Elem == nil {
			return "?invalid"
		}
		return "?" + t.Elem.String()
	case TypeResult:
		if t.Elem == nil {
			return "!invalid"
		}
		if t.ErrType != nil {
			return t.Elem.String() + " ! " + t.ErrType.String()
		}
		return "!" + t.Elem.String()
	case TypeIdx:
		if t.Elem == nil {
			return "Idx<invalid>"
		}
		return "Idx<" + t.Elem.String() + ">"
	case TypeChan:
		if t.Elem == nil {
			return "chan<" + "invalid>"
		}
		return "chan<" + t.Elem.String() + ">"
	case TypeVec:
		if t.Elem == nil {
			return fmt.Sprintf("Vec<invalid, %d>", t.ArrayLen)
		}
		return fmt.Sprintf("Vec<%s, %d>", t.Elem.String(), t.ArrayLen)
	case TypeMask:
		return fmt.Sprintf("Mask<%d>", t.ArrayLen)
	case TypeStruct, TypeEnum, TypeErrorSet:
		return t.Name
	case TypeGrant:
		s, i, _ := strings.Cut(t.Name, ":")
		return "Grant<" + s + "," + i + ">"
	case TypeTuple:
		parts := make([]string, len(t.Fields))
		for i, f := range t.Fields {
			parts[i] = f.String()
		}
		return "(" + strings.Join(parts, ", ") + ")"
	default:
		if t.Name != "" {
			return t.Name
		}
		return t.Kind.String()
	}
}

func (k TypeKind) String() string {
	switch k {
	case TypeVoid:
		return "void"
	case TypeBool:
		return "bool"
	case TypeU8:
		return "u8"
	case TypeU16:
		return "u16"
	case TypeU32:
		return "u32"
	case TypeU64:
		return "u64"
	case TypeU128:
		return "u128"
	case TypeUsize:
		return "usize"
	case TypeI8:
		return "i8"
	case TypeI16:
		return "i16"
	case TypeI32:
		return "i32"
	case TypeI64:
		return "i64"
	case TypeI128:
		return "i128"
	case TypeIsize:
		return "isize"
	case TypeF32:
		return "f32"
	case TypeF64:
		return "f64"
	case TypeU16LE:
		return "u16le"
	case TypeU32LE:
		return "u32le"
	case TypeU64LE:
		return "u64le"
	case TypeI16LE:
		return "i16le"
	case TypeI32LE:
		return "i32le"
	case TypeI64LE:
		return "i64le"
	case TypeU16BE:
		return "u16be"
	case TypeU32BE:
		return "u32be"
	case TypeU64BE:
		return "u64be"
	case TypeI16BE:
		return "i16be"
	case TypeI32BE:
		return "i32be"
	case TypeI64BE:
		return "i64be"
	case TypeStr:
		return "str"
	case TypeAny:
		return "any"
	case TypeDuration:
		return "Duration"
	case TypeBytes:
		return "Bytes"
	case TypeMoney:
		return "Money"
	case TypeVec4f:
		return "vec4f"
	case TypeVec4i:
		return "vec4i"
	case TypeVec16u8:
		return "vec16u8"
	case TypeMat4f:
		return "mat4f"
	case TypeFid:
		return "Fid"
	case TypeArena:
		return "Arena"
	case TypeIdx:
		return "Idx"
	case TypeChan:
		return "chan"
	case TypeSlice:
		return "slice"
	case TypeArray:
		return "array"
	case TypePtr:
		return "ptr"
	case TypeRef:
		return "ref"
	case TypeOptional:
		return "optional"
	case TypeResult:
		return "result"
	case TypeStruct:
		return "struct"
	case TypeEnum:
		return "enum"
	case TypeTuple:
		return "tuple"
	case TypeErrorSet:
		return "error_set"
	case TypeGrant:
		return "Grant"
	default:
		return "invalid"
	}
}

// EffectiveKind maps enums and wire-endian integers to their underlying native scalar kind.
func (t Type) EffectiveKind() TypeKind {
	switch t.Kind {
	case TypeEnum:
		if t.Repr != TypeInvalid {
			return t.Repr
		}
		return TypeU8
	case TypeU16LE, TypeU16BE:
		return TypeU16
	case TypeU32LE, TypeU32BE, TypeFid, TypeIdx:
		return TypeU32
	case TypeU64LE, TypeU64BE, TypeBytes:
		return TypeU64
	case TypeI16LE, TypeI16BE:
		return TypeI16
	case TypeI32LE, TypeI32BE:
		return TypeI32
	case TypeI64LE, TypeI64BE, TypeDuration, TypeMoney:
		return TypeI64
	default:
		return t.Kind
	}
}

// IsByteArray recognizes a fixed [N]u8 array, including aliases.
func (t Type) IsByteArray() bool {
	return t.Kind == TypeArray && t.Elem != nil && t.Elem.Kind == TypeU8
}

func (t Type) IsInteger() bool {
	switch t.EffectiveKind() {
	case TypeU8, TypeU16, TypeU32, TypeU64, TypeU128, TypeUsize,
		TypeI8, TypeI16, TypeI32, TypeI64, TypeI128, TypeIsize:
		return true
	default:
		return false
	}
}

func (t Type) IsSigned() bool {
	switch t.EffectiveKind() {
	case TypeI8, TypeI16, TypeI32, TypeI64, TypeI128, TypeIsize:
		return true
	default:
		return false
	}
}

func (t Type) IsUnsigned() bool {
	return t.IsInteger() && !t.IsSigned()
}

func (t Type) IsFloat() bool {
	return t.Kind == TypeF32 || t.Kind == TypeF64
}

func (t Type) IsNumeric() bool {
	return t.IsInteger() || t.IsFloat()
}

func (t Type) Is64Bit() bool {
	switch t.EffectiveKind() {
	case TypeU64, TypeI64, TypeF64:
		return true
	default:
		return false
	}
}

func (t Type) Is128Bit() bool {
	switch t.EffectiveKind() {
	case TypeU128, TypeI128:
		return true
	default:
		return false
	}
}

func (t Type) IsWireEndian() bool {
	return t.IsLittleEndian() || t.IsBigEndian()
}

func (t Type) IsLittleEndian() bool {
	switch t.Kind {
	case TypeU16LE, TypeU32LE, TypeU64LE, TypeI16LE, TypeI32LE, TypeI64LE:
		return true
	default:
		return false
	}
}

func (t Type) IsBigEndian() bool {
	switch t.Kind {
	case TypeU16BE, TypeU32BE, TypeU64BE, TypeI16BE, TypeI32BE, TypeI64BE:
		return true
	default:
		return false
	}
}

func (t Type) IsUnit() bool {
	return t.Kind == TypeDuration || t.Kind == TypeBytes || t.Kind == TypeMoney
}

func (t Type) IsSIMD() bool {
	return t.Kind == TypeVec4f || t.Kind == TypeVec4i || t.Kind == TypeVec16u8 || t.Kind == TypeMat4f || t.Kind == TypeVec || t.Kind == TypeMask
}

// IsLinear reports whether t is a move-only linear resource handle (must be consumed).
func (t Type) IsLinear() bool {
	return t.Kind == TypeFid || t.Kind == TypeArena || t.Kind == TypeChan || t.Kind == TypeGrant
}

// IsView reports whether t is a second-class borrowed view (&T, []T, str) that
// cannot be stored inside escaping heap/outer-region structs.
func (t Type) IsView() bool {
	return t.Kind == TypeRef || t.Kind == TypeSlice
}

// Equal reports deep structural type equality.
func (t Type) Equal(o Type) bool {
	if t.Kind != o.Kind || t.Mutable != o.Mutable || t.ArrayLen != o.ArrayLen {
		return false
	}
	switch t.Kind {
	case TypeStruct, TypeEnum, TypeErrorSet, TypeGrant:
		return t.Name == o.Name
	case TypeTuple:
		if len(t.Fields) != len(o.Fields) {
			return false
		}
		for i := range t.Fields {
			if !t.Fields[i].Equal(o.Fields[i]) {
				return false
			}
		}
		return true
	case TypeSlice, TypeArray, TypePtr, TypeRef, TypeOptional, TypeIdx, TypeChan, TypeVec:
		if t.Elem == nil || o.Elem == nil {
			return t.Elem == o.Elem
		}
		return t.Elem.Equal(*o.Elem)
	case TypeMask:
		return t.ArrayLen == o.ArrayLen
	case TypeResult:
		if (t.Elem == nil) != (o.Elem == nil) {
			return false
		}
		if t.Elem != nil && !t.Elem.Equal(*o.Elem) {
			return false
		}
		if (t.ErrType == nil) != (o.ErrType == nil) {
			return false
		}
		if t.ErrType != nil && !t.ErrType.Equal(*o.ErrType) {
			return false
		}
		return true
	default:
		return true
	}
}

// TypeSizeAlign returns the byte size and alignment of t for the given pointer width
// (4 for wasm32, 8 for 64-bit C23/GoPkg). User structs and enums are resolved via
// the optional maps.
func TypeSizeAlign(t Type, ptrSize uint32, structs map[string]*StructDef, enums map[string]*EnumDef) (size, align uint32, ok bool) {
	if ptrSize == 0 {
		ptrSize = 8
	}
	switch t.Kind {
	case TypeVoid:
		return 0, 1, true
	case TypeBool, TypeU8, TypeI8:
		return 1, 1, true
	case TypeU16, TypeI16, TypeU16LE, TypeI16LE, TypeU16BE, TypeI16BE:
		return 2, 2, true
	case TypeU32, TypeI32, TypeF32, TypeU32LE, TypeI32LE, TypeU32BE, TypeI32BE, TypeFid, TypeIdx:
		return 4, 4, true
	case TypeGrant:
		// Linear 8-byte { slot: u32, generation: u32 } handle on all targets.
		return 8, 4, true
	case TypeU64, TypeI64, TypeF64, TypeU64LE, TypeI64LE, TypeU64BE, TypeI64BE,
		TypeDuration, TypeBytes, TypeMoney:
		return 8, 8, true
	case TypeI128, TypeU128:
		return 16, 8, true
	case TypeUsize, TypeIsize, TypePtr, TypeRef, TypeChan, TypeAny:
		return ptrSize, ptrSize, true
	case TypeSlice, TypeStr:
		// { ptr, len } pair: 8B on wasm32, 16B on 64-bit
		return ptrSize * 2, ptrSize, true
	case TypeArena:
		// { base, off, cap } header
		return ptrSize * 3, ptrSize, true
	case TypeVec4f, TypeVec4i, TypeVec16u8:
		return 16, 16, true
	case TypeMat4f:
		return 64, 16, true
	case TypeVec:
		if t.Elem == nil {
			return 0, 0, false
		}
		es, ea, eok := TypeSizeAlign(*t.Elem, ptrSize, structs, enums)
		if !eok {
			return 0, 0, false
		}
		size := uint64(es) * uint64(t.ArrayLen)
		if size > 64 || size == 0 {
			return 0, 0, false
		}
		return uint32(size), ea, true
	case TypeMask:
		if !ValidVecLanes(t.ArrayLen) {
			return 0, 0, false
		}
		return t.ArrayLen, 1, true
	case TypeArray:
		if t.Elem == nil {
			return 0, 0, false
		}
		es, ea, eok := TypeSizeAlign(*t.Elem, ptrSize, structs, enums)
		if !eok {
			return 0, 0, false
		}
		size := uint64(es) * uint64(t.ArrayLen)
		if size > 1<<32-1 {
			return 0, 0, false
		}
		return uint32(size), ea, true
	case TypeOptional:
		if t.Elem == nil {
			return 0, 0, false
		}
		// Niche optimization for Fid, Idx<T>, &T, *T, []T
		switch t.Elem.Kind {
		case TypeFid, TypeIdx, TypePtr, TypeRef, TypeSlice:
			return TypeSizeAlign(*t.Elem, ptrSize, structs, enums)
		default:
			es, ea, eok := TypeSizeAlign(*t.Elem, ptrSize, structs, enums)
			if !eok {
				return 0, 0, false
			}
			// { bool has_val; T val; }
			return taggedSize(1, es, ea, ea)
		}
	case TypeResult:
		if t.Elem == nil {
			return 0, 0, false
		}
		es, ea, eok := TypeSizeAlign(*t.Elem, ptrSize, structs, enums)
		if !eok {
			return 0, 0, false
		}
		errS, errA := uint32(4), uint32(4)
		if t.ErrType != nil {
			s, a, ok := TypeSizeAlign(*t.ErrType, ptrSize, structs, enums)
			if !ok {
				return 0, 0, false
			}
			errS, errA = s, a
		}
		a := maxU32(ea, errA)
		return taggedSize(errS, es, ea, a)
	case TypeStruct:
		if structs != nil {
			if sd, found := structs[t.Name]; found && sd.Align > 0 {
				return sd.Size, sd.Align, true
			}
		}
		return 0, 0, false
	case TypeEnum:
		if enums != nil {
			if ed, found := enums[t.Name]; found && ed.Align > 0 {
				return ed.Size, ed.Align, true
			}
		}
		if t.Repr != TypeInvalid {
			return TypeSizeAlign(Type{Kind: t.Repr}, ptrSize, nil, nil)
		}
		return 1, 1, true
	case TypeTuple:
		_, size, align, ok := TupleLayout(t, ptrSize, structs, enums)
		return size, align, ok
	case TypeErrorSet:
		return 0, 0, false
	default:
		return 0, 0, false
	}
}

// TupleLayout computes ordinary aligned aggregate layout for a TypeTuple.
func TupleLayout(t Type, ptrSize uint32, structs map[string]*StructDef, enums map[string]*EnumDef) (fields []FieldLayout, size, align uint32, ok bool) {
	if ptrSize == 0 {
		ptrSize = 8
	}
	if t.Kind != TypeTuple {
		return nil, 0, 0, false
	}
	fields = make([]FieldLayout, len(t.Fields))
	var off uint32
	var maxAlign uint32 = 1
	for i, ft := range t.Fields {
		fs, fa, fok := TypeSizeAlign(ft, ptrSize, structs, enums)
		if !fok {
			return nil, 0, 0, false
		}
		start, end, lok := layoutField(off, fs, fa)
		if !lok {
			return nil, 0, 0, false
		}
		fields[i] = FieldLayout{
			Name:   fmt.Sprintf("f%d", i),
			Type:   ft,
			Offset: start,
			Size:   fs,
			Align:  fa,
		}
		off = end
		if fa > maxAlign {
			maxAlign = fa
		}
	}
	total := AlignUp(off, maxAlign)
	if total < off {
		return nil, 0, 0, false
	}
	return fields, total, maxAlign, true
}

// TypeSizeAlignWithErrorSets computes byte size and alignment including TypeErrorSet results.
func TypeSizeAlignWithErrorSets(t Type, ptrSize uint32, structs map[string]*StructDef, enums map[string]*EnumDef, errSets map[string]*ErrorSetDef) (size, align uint32, ok bool) {
	if t.Kind == TypeResult && t.ErrType != nil && t.ErrType.Kind == TypeErrorSet {
		var es *ErrorSetDef
		if errSets != nil {
			es = errSets[t.ErrType.Name]
		}
		okTy := TyVoid
		if t.Elem != nil {
			okTy = *t.Elem
		}
		_, _, _, _, totalSize, totalAlign, lOk := es.ComputeLayout(okTy, ptrSize, structs, enums)
		return totalSize, totalAlign, lOk
	}
	return TypeSizeAlign(t, ptrSize, structs, enums)
}

// IsTypedErrorResult reports whether t is a TypeResult backed by a TypeErrorSet.
func IsTypedErrorResult(t Type) bool {
	return t.Kind == TypeResult && t.ErrType != nil && t.ErrType.Kind == TypeErrorSet
}

// Check both the padding before a field and the full extent of the
// field. All target layouts use 32-bit byte offsets, even on 64-bit CPUs.
func layoutField(offset, size, align uint32) (start, end uint32, ok bool) {
	start = AlignUp(offset, align)
	if start < offset || size > ^uint32(0)-start {
		return 0, 0, false
	}
	return start, start + size, true
}

func taggedSize(prefix, payload, payloadAlign, align uint32) (uint32, uint32, bool) {
	_, end, ok := layoutField(prefix, payload, payloadAlign)
	size := AlignUp(end, align)
	if !ok || size < end {
		return 0, 0, false
	}
	return size, align, true
}

// AlignUp rounds v up to the next multiple of align (align >= 1).
func AlignUp(v, align uint32) uint32 {
	if align <= 1 {
		return v
	}
	rem := v % align
	if rem == 0 {
		return v
	}
	return v + (align - rem)
}

func maxU32(a, b uint32) uint32 {
	if a > b {
		return a
	}
	return b
}

// ReprKind specifies struct byte-layout discipline.
type ReprKind uint8

const (
	ReprDefault ReprKind = iota
	ReprC                // @repr(c): standard C23 ABI alignment and padding
	ReprWire             // @wire(size=N, align=A): zero implicit padding, exact wire byte count
	ReprPacked           // @repr(packed): 1-byte field alignment
)

func (r ReprKind) String() string {
	switch r {
	case ReprC:
		return "c"
	case ReprWire:
		return "wire"
	case ReprPacked:
		return "packed"
	default:
		return "default"
	}
}

// FieldLayout describes one field inside a StructDef or EnumVariant payload.
type FieldLayout struct {
	Name         string `json:"name"`
	Pub          bool   `json:"pub,omitempty"`
	Type         Type   `json:"type"`
	Offset       uint32 `json:"offset"`
	Size         uint32 `json:"size"`
	Align        uint32 `json:"align"`
	HasDefault   bool   `json:"has_default,omitempty"`
	DefaultU64   uint64 `json:"default_u64,omitempty"`
	DefaultBytes []byte `json:"default_bytes,omitempty"`
	BitOffset    int    `json:"bit_offset,omitempty"`
	BitWidth     int    `json:"bit_width,omitempty"`
	BitOrder     string `json:"bit_order,omitempty"` // "lsb" | "msb"
}

// ConstArg records one resolved compile-time constant generic argument.
type ConstArg struct {
	Name string   `json:"name"`
	Ty   TypeKind `json:"ty"`
	Bits Uint128  `json:"bits"`
}

// Specialization records the generic template origin and concrete type/const
// arguments from which a monomorphized struct, enum, or function was emitted.
type Specialization struct {
	Origin string     `json:"origin"`
	Types  []Type     `json:"types,omitempty"`
	Consts []ConstArg `json:"consts,omitempty"`
}

// DigestKey returns a canonical deterministic string representation for hashing.
func (s *Specialization) DigestKey() string {
	if s == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s<", s.Origin)
	for i, t := range s.Types {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(t.String())
	}
	for _, c := range s.Consts {
		fmt.Fprintf(&b, ",%s:%s=%d:%d", c.Name, c.Ty.String(), c.Bits.Hi, c.Bits.Lo)
	}
	b.WriteByte('>')
	return b.String()
}

// StructDef is a resolved struct layout contract shared by all backends.
type StructDef struct {
	Name      string                 `json:"name"`
	Pub       bool                   `json:"pub,omitempty"`
	Pos       Pos                    `json:"pos,omitempty"`
	Repr      ReprKind               `json:"repr"`
	WireSize  uint32                 `json:"wire_size,omitempty"`  // declared @wire(size=N)
	WireAlign uint32                 `json:"wire_align,omitempty"` // declared @wire(align=A)
	Size      uint32                 `json:"size"`
	Align     uint32                 `json:"align"`
	Derives   []string               `json:"derives,omitempty"`
	Spec      *Specialization        `json:"spec,omitempty"`
	Fields    []FieldLayout          `json:"fields"`
	ByName    map[string]FieldLayout `json:"-"`
}

// ComputeLayout computes exact field offsets, struct size, and struct alignment.
// For ReprWire, implicit compiler padding is forbidden and declared WireSize (if > 0)
// must match the exact packed sum of field sizes.
func (s *StructDef) ComputeLayout(ptrSize uint32, structs map[string]*StructDef, enums map[string]*EnumDef) error {
	if ptrSize == 0 {
		ptrSize = 8
	}
	s.ByName = make(map[string]FieldLayout, len(s.Fields))
	var off uint32
	var maxAlign uint32 = 1

	for i := range s.Fields {
		f := &s.Fields[i]
		fSize, fAlign, ok := TypeSizeAlign(f.Type, ptrSize, structs, enums)
		if !ok {
			return fmt.Errorf("struct %s.%s: cannot compute layout of type %s", s.Name, f.Name, f.Type)
		}
		if s.Repr == ReprWire || s.Repr == ReprPacked {
			// Zero implicit padding in wire/packed structs.
			fAlign = 1
		}
		f.Offset, off, ok = layoutField(off, fSize, fAlign)
		if !ok {
			return fmt.Errorf("struct %s.%s: field exceeds 32-bit layout", s.Name, f.Name)
		}
		f.Size, f.Align = fSize, fAlign
		maxAlign = maxU32(maxAlign, fAlign)
		s.ByName[f.Name] = *f
	}

	switch s.Repr {
	case ReprWire:
		if s.WireAlign > 0 {
			s.Align = s.WireAlign
		} else {
			s.Align = 1
		}
		s.Size = off
		if s.WireSize > 0 && s.Size != s.WireSize {
			return fmt.Errorf("struct %s: @wire(size=%d) mismatch: fields sum to %d bytes", s.Name, s.WireSize, s.Size)
		}
	case ReprPacked:
		s.Align = 1
		s.Size = off
	default:
		s.Align = maxAlign
		s.Size = AlignUp(off, maxAlign)
		if s.Size < off {
			return fmt.Errorf("struct %s: trailing padding exceeds 32-bit layout", s.Name)
		}
	}
	return nil
}

// EnumVariant describes one variant of an unboxed tagged EnumDef.
type EnumVariant struct {
	Name          string        `json:"name"`
	Discriminant  int64         `json:"discriminant"`
	PayloadTypes  []Type        `json:"payload_types,omitempty"`  // tuple variant
	PayloadFields []FieldLayout `json:"payload_fields,omitempty"` // record variant
	PayloadSize   uint32        `json:"payload_size,omitempty"`
	PayloadAlign  uint32        `json:"payload_align,omitempty"`
	tupleFields   []FieldLayout
}

// EnumDef represents an unboxed tagged union or C-like enum.
type EnumDef struct {
	Name       string                 `json:"name"`
	Pub        bool                   `json:"pub,omitempty"`
	Pos        Pos                    `json:"pos,omitempty"`
	Repr       TypeKind               `json:"repr"` // TypeU8, TypeU16, TypeU32, TypeI32, etc.
	TagSize    uint32                 `json:"tag_size"`
	Size       uint32                 `json:"size"`
	Align      uint32                 `json:"align"`
	HasPayload bool                   `json:"has_payload,omitempty"`
	Derives    []string               `json:"derives,omitempty"`
	Spec       *Specialization        `json:"spec,omitempty"`
	Variants   []EnumVariant          `json:"variants"`
	ByName     map[string]EnumVariant `json:"-"`
}

// ComputeLayout computes the unboxed tagged union size and alignment for e.
func (e *EnumDef) ComputeLayout(ptrSize uint32, structs map[string]*StructDef, enums map[string]*EnumDef) error {
	if e.Repr == TypeInvalid {
		e.Repr = TypeU8
	}
	tagS, tagA, ok := TypeSizeAlign(Type{Kind: e.Repr}, ptrSize, nil, nil)
	if !ok {
		return fmt.Errorf("enum %s: invalid repr %s", e.Name, e.Repr)
	}
	e.TagSize = tagS
	e.ByName = make(map[string]EnumVariant, len(e.Variants))

	var maxPaySize uint32
	var maxPayAlign uint32 = 1
	e.HasPayload = false

	for i := range e.Variants {
		v := &e.Variants[i]
		if len(v.PayloadTypes) > 0 {
			e.HasPayload = true
			var off uint32
			var va uint32 = 1
			v.tupleFields = make([]FieldLayout, len(v.PayloadTypes))
			for j, pt := range v.PayloadTypes {
				ps, pa, pok := TypeSizeAlign(pt, ptrSize, structs, enums)
				if !pok {
					return fmt.Errorf("enum %s.%s: cannot compute layout of payload %s", e.Name, v.Name, pt)
				}
				start, end, ok := layoutField(off, ps, pa)
				if !ok {
					return fmt.Errorf("enum %s.%s: tuple exceeds 32-bit layout", e.Name, v.Name)
				}
				v.tupleFields[j] = FieldLayout{Name: fmt.Sprintf("f%d", j), Type: pt, Offset: start, Size: ps, Align: pa}
				off = end
				if pa > va {
					va = pa
				}
			}
			v.PayloadSize = AlignUp(off, va)
			if v.PayloadSize < off {
				return fmt.Errorf("enum %s.%s: tuple padding exceeds 32-bit layout", e.Name, v.Name)
			}
			v.PayloadAlign = va
		} else if len(v.PayloadFields) > 0 {
			e.HasPayload = true
			var off uint32
			var va uint32 = 1
			for j := range v.PayloadFields {
				pf := &v.PayloadFields[j]
				ps, pa, pok := TypeSizeAlign(pf.Type, ptrSize, structs, enums)
				if !pok {
					return fmt.Errorf("enum %s.%s.%s: cannot compute layout of %s", e.Name, v.Name, pf.Name, pf.Type)
				}
				pf.Offset, off, pok = layoutField(off, ps, pa)
				if !pok {
					return fmt.Errorf("enum %s.%s.%s: field exceeds 32-bit layout", e.Name, v.Name, pf.Name)
				}
				pf.Size, pf.Align = ps, pa
				if pa > va {
					va = pa
				}
			}
			v.PayloadSize = AlignUp(off, va)
			if v.PayloadSize < off {
				return fmt.Errorf("enum %s.%s: payload padding exceeds 32-bit layout", e.Name, v.Name)
			}
			v.PayloadAlign = va
		}
		if v.PayloadSize > maxPaySize {
			maxPaySize = v.PayloadSize
		}
		if v.PayloadAlign > maxPayAlign {
			maxPayAlign = v.PayloadAlign
		}
		e.ByName[v.Name] = *v
	}

	if !e.HasPayload {
		e.Size = tagS
		e.Align = tagA
		return nil
	}
	align := maxU32(tagA, maxPayAlign)
	e.Size, e.Align, ok = taggedSize(e.TagSize, maxPaySize, align, align)
	if !ok {
		return fmt.Errorf("enum %s: payload exceeds 32-bit layout", e.Name)
	}
	return nil
}

// ParseUnitLiteral parses a Kuda physical unit literal such as "10ms", "50us",
// "100ns", "2s", "4KiB", "64KiB", "32MiB", "1GiB", "26KB", or "$2.50".
// Duration values are returned in nanoseconds, Bytes in bytes, and Money in micro-dollars.
func ParseUnitLiteral(lit string) (val int64, ty Type, ok bool) {
	s := strings.ReplaceAll(strings.TrimSpace(lit), "_", "")
	if s == "" {
		return 0, TyInvalid, false
	}
	if strings.HasPrefix(s, "$") {
		numStr := s[1:]
		parts := strings.Split(numStr, ".")
		if len(parts) > 2 {
			return 0, TyInvalid, false
		}
		whole, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil {
			return 0, TyInvalid, false
		}
		var frac int64
		if len(parts) == 2 {
			fStr := parts[1]
			if len(fStr) > 6 {
				fStr = fStr[:6]
			}
			for len(fStr) < 6 {
				fStr += "0"
			}
			frac, err = strconv.ParseInt(fStr, 10, 64)
			if err != nil {
				return 0, TyInvalid, false
			}
		}
		if whole > math.MaxInt64/1_000_000 {
			return 0, TyInvalid, false
		}
		return whole*1_000_000 + frac, TyMoney, true
	}

	type unitDef struct {
		suffix string
		mult   int64
		ty     Type
	}
	// Longest suffixes first.
	units := []unitDef{
		{"KiB", 1024, TyBytes},
		{"MiB", 1024 * 1024, TyBytes},
		{"GiB", 1024 * 1024 * 1024, TyBytes},
		{"KB", 1000, TyBytes},
		{"MB", 1000 * 1000, TyBytes},
		{"GB", 1000 * 1000 * 1000, TyBytes},
		{"ns", 1, TyDuration},
		{"us", 1_000, TyDuration},
		{"ms", 1_000_000, TyDuration},
		{"s", 1_000_000_000, TyDuration},
		{"m", 60 * 1_000_000_000, TyDuration},
		{"h", 3600 * 1_000_000_000, TyDuration},
		{"B", 1, TyBytes},
	}
	for _, u := range units {
		if strings.HasSuffix(s, u.suffix) {
			numPart := strings.TrimSuffix(s, u.suffix)
			if numPart == "" {
				return 0, TyInvalid, false
			}
			n, err := strconv.ParseInt(numPart, 10, 64)
			if err != nil {
				return 0, TyInvalid, false
			}
			if u.mult > 1 && n > math.MaxInt64/u.mult {
				return 0, TyInvalid, false
			}
			return n * u.mult, u.ty, true
		}
	}
	return 0, TyInvalid, false
}
