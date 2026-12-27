package c23

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// ErrorVariantCSpec describes one flattened error variant inside an unboxed C23
// tagged-union `T ! (A | B | ...)` type. Tag 0 is reserved for Ok.
type ErrorVariantCSpec struct {
	Name  string
	Tag   uint32
	CType string // empty for unit error tags (zero payload bytes)
}

// ErrorUnionCSpec specifies an unboxed ISO C23 tagged union emitted by EmitErrorUnionC23.
type ErrorUnionCSpec struct {
	Name      string
	OkCType   string
	Variants  []ErrorVariantCSpec
	TagCType  string // defaults to "uint8_t" (<=255 variants) or "uint32_t"
	SizeBytes uint32 // optional; emits _Static_assert(sizeof(Name) == SizeBytes) when > 0
}

// EmitErrorUnionC23 emits a zero-heap-allocation ISO C23 tagged-union typedef,
// optional _Static_assert size guard, and inline constructors/match helpers.
func EmitErrorUnionC23(spec ErrorUnionCSpec) (string, error) {
	if strings.TrimSpace(spec.Name) == "" {
		return "", fmt.Errorf("emit/c23: error union name is required")
	}
	name := sanitizeUnsafeCIdent(spec.Name)
	okTy := strings.TrimSpace(spec.OkCType)
	if okTy == "" {
		okTy = "int64_t"
	}
	var maxTag uint32
	seenTags := make(map[uint32]string, len(spec.Variants))
	for _, v := range spec.Variants {
		if v.Tag == 0 {
			return "", fmt.Errorf("emit/c23: error variant %q uses reserved Ok tag 0", v.Name)
		}
		if prev, dup := seenTags[v.Tag]; dup {
			return "", fmt.Errorf("emit/c23: duplicate error tag %d for variants %q and %q", v.Tag, prev, v.Name)
		}
		seenTags[v.Tag] = v.Name
		if v.Tag > maxTag {
			maxTag = v.Tag
		}
	}
	tagTy := strings.TrimSpace(spec.TagCType)
	if tagTy == "" {
		if maxTag > 255 || len(spec.Variants) > 255 {
			tagTy = "uint32_t"
		} else {
			tagTy = "uint8_t"
		}
	} else {
		switch tagTy {
		case "uint8_t":
			if maxTag > 255 {
				return "", fmt.Errorf("emit/c23: error tag %d overflows explicit uint8_t tag type", maxTag)
			}
		case "uint16_t":
			if maxTag > 65535 {
				return "", fmt.Errorf("emit/c23: error tag %d overflows explicit uint16_t tag type", maxTag)
			}
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "/* Unboxed Kuda error union: %s (tag 0 = Ok, 1..%d = errors) */\n", name, len(spec.Variants))
	for _, v := range spec.Variants {
		fmt.Fprintf(&b, "#define %s_TAG_%s ((%s)%du)\n",
			strings.ToUpper(name), strings.ToUpper(sanitizeUnsafeCIdent(v.Name)), tagTy, v.Tag)
	}
	fmt.Fprintf(&b, "typedef struct %s {\n", name)
	fmt.Fprintf(&b, "  %s tag;\n", tagTy)
	b.WriteString("  union {\n")
	fmt.Fprintf(&b, "    %s ok;\n", okTy)
	for _, v := range spec.Variants {
		if strings.TrimSpace(v.CType) != "" {
			fmt.Fprintf(&b, "    %s err_%s;\n", v.CType, sanitizeUnsafeCIdent(v.Name))
		}
	}
	b.WriteString("  } payload;\n")
	fmt.Fprintf(&b, "} %s;\n", name)
	if spec.SizeBytes > 0 {
		fmt.Fprintf(&b, "_Static_assert(sizeof(%s) == %du, \"%s size mismatch\");\n", name, spec.SizeBytes, name)
	}
	fmt.Fprintf(&b, "static inline %s %s_ok(%s v) { %s r = {0}; r.tag = 0; r.payload.ok = v; return r; }\n",
		name, name, okTy, name)
	for _, v := range spec.Variants {
		vid := sanitizeUnsafeCIdent(v.Name)
		if strings.TrimSpace(v.CType) != "" {
			fmt.Fprintf(&b, "static inline %s %s_err_%s(%s e) { %s r = {0}; r.tag = %du; r.payload.err_%s = e; return r; }\n",
				name, name, vid, v.CType, name, v.Tag, vid)
		} else {
			fmt.Fprintf(&b, "static inline %s %s_err_%s(void) { %s r = {0}; r.tag = %du; return r; }\n",
				name, name, vid, name, v.Tag)
		}
	}
	fmt.Fprintf(&b, "static inline bool %s_is_ok(const %s *r) { return r && r->tag == 0; }\n", name, name)
	fmt.Fprintf(&b, "static inline %s %s_unwrap_or(const %s *r, %s fb) { return (r && r->tag == 0) ? r->payload.ok : fb; }\n",
		okTy, name, name, okTy)
	return b.String(), nil
}

// EmitUnsafeHelpersC23 emits freestanding ISO C23 typed volatile MMIO load/store
// helpers and a compiler memory barrier (`kd_compiler_barrier`) gated by Kuda's
// `/unsafe/mmio` and `/unsafe/asm` capability checks.
func EmitUnsafeHelpersC23() string {
	return `/* Kuda /unsafe/{mmio,asm} ISO C23 helpers */
static inline void kd_compiler_barrier(void) {
#if defined(__GNUC__) || defined(__clang__) || defined(__FTLC__)
  __asm__ __volatile__("" ::: "memory");
#else
  atomic_signal_fence(memory_order_seq_cst);
#endif
}

static inline uint8_t kd_volatile_load_u8(const volatile uint8_t *p) { return *p; }
static inline uint16_t kd_volatile_load_u16(const volatile uint16_t *p) { return *p; }
static inline uint32_t kd_volatile_load_u32(const volatile uint32_t *p) { return *p; }
static inline uint64_t kd_volatile_load_u64(const volatile uint64_t *p) { return *p; }

static inline void kd_volatile_store_u8(volatile uint8_t *p, uint8_t v) { *p = v; }
static inline void kd_volatile_store_u16(volatile uint16_t *p, uint16_t v) { *p = v; }
static inline void kd_volatile_store_u32(volatile uint32_t *p, uint32_t v) { *p = v; }
static inline void kd_volatile_store_u64(volatile uint64_t *p, uint64_t v) { *p = v; }
`
}

// EmitExternCPrototypesC23 emits ISO C23 function prototypes for `extern "C"`
// declarations governed by Kuda's `/unsafe/ffi` capability.
func EmitExternCPrototypesC23(externs []*ir.ExternDecl) string {
	var b strings.Builder
	for _, ex := range externs {
		if ex == nil {
			continue
		}
		if ex.ABI != "" && !strings.EqualFold(ex.ABI, "c") {
			continue
		}
		ret := irTypeToUnsafeCType(ex.Ret)
		name := ex.ImportName
		if name == "" {
			name = ex.Name
		}
		var params []string
		for _, p := range ex.Params {
			params = append(params, irTypeToUnsafeCType(p.Type)+" "+sanitizeUnsafeCIdent(p.Name))
		}
		if len(params) == 0 {
			params = []string{"void"}
		}
		fmt.Fprintf(&b, "extern %s %s(%s);\n", ret, sanitizeUnsafeCIdent(name), strings.Join(params, ", "))
	}
	return b.String()
}

func irTypeToUnsafeCType(t ir.Type) string {
	switch t.Kind {
	case ir.TypeVoid:
		return "void"
	case ir.TypeBool:
		return "bool"
	case ir.TypeU8:
		return "uint8_t"
	case ir.TypeU16, ir.TypeU16LE, ir.TypeU16BE:
		return "uint16_t"
	case ir.TypeU32, ir.TypeU32LE, ir.TypeU32BE:
		return "uint32_t"
	case ir.TypeU64, ir.TypeU64LE, ir.TypeU64BE, ir.TypeBytes:
		return "uint64_t"
	case ir.TypeI8:
		return "int8_t"
	case ir.TypeI16, ir.TypeI16LE, ir.TypeI16BE:
		return "int16_t"
	case ir.TypeI32, ir.TypeI32LE, ir.TypeI32BE:
		return "int32_t"
	case ir.TypeI64, ir.TypeI64LE, ir.TypeI64BE, ir.TypeDuration, ir.TypeMoney:
		return "int64_t"
	case ir.TypeUsize:
		return "size_t"
	case ir.TypeIsize:
		return "ptrdiff_t"
	case ir.TypeF32:
		return "float"
	case ir.TypeF64:
		return "double"
	case ir.TypePtr:
		if t.Elem != nil {
			if t.Mutable {
				return irTypeToUnsafeCType(*t.Elem) + " *"
			}
			return "const " + irTypeToUnsafeCType(*t.Elem) + " *"
		}
		return "void *"
	default:
		return "int64_t"
	}
}

func sanitizeUnsafeCIdent(s string) string {
	var b strings.Builder
	for i, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_':
			b.WriteRune(r)
		case r >= '0' && r <= '9':
			if i == 0 {
				b.WriteString("id_")
			}
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return "kd_id"
	}
	return out
}
