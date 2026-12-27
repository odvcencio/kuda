package ir

import (
	"fmt"
	"strings"
)

// VectorPlan records optional auto-vectorization metadata attached to loops.
type VectorPlan struct {
	Width            uint32 `json:"width,omitempty"`
	Lanes            uint32 `json:"lanes,omitempty"`
	Tail             bool   `json:"tail,omitempty"`
	RequiredFeatures string `json:"required_features,omitempty"`
	ScalarFallback   bool   `json:"scalar_fallback,omitempty"`
}

// SimdStore represents a masked or indexed vector store (e.g. store_masked, scatter).
// Scatter validates all active indices before writing; highest active lane wins duplicates.
type SimdStore struct {
	Pos     Pos
	Base    Expr
	Index   Expr
	Value   Expr
	Mask    Expr
	Indices []uint8 `json:"indices,omitempty"`
}

func (s *SimdStore) StmtPos() Pos { return s.Pos }

// ValidVecElem reports whether t is a supported element type for Vec<T, N>.
// Excludes i128/u128, pointers, units, and user aggregates.
func ValidVecElem(t Type) bool {
	if t.UnitDim != "" {
		return false
	}
	switch t.Kind {
	case TypeI8, TypeU8, TypeI16, TypeU16, TypeI32, TypeU32, TypeI64, TypeU64, TypeF32, TypeF64:
		return true
	default:
		return false
	}
}

// ValidVecLanes reports whether n is a supported lane count for Vec<T, N> or Mask<N>.
func ValidVecLanes(n uint32) bool {
	switch n {
	case 2, 4, 8, 16, 32, 64:
		return true
	default:
		return false
	}
}

// ValidVecShape validates elem and lane count n against the 64-byte portable SIMD ceiling.
func ValidVecShape(elem Type, n uint32) (bytes uint32, ok bool) {
	if !ValidVecElem(elem) || !ValidVecLanes(n) {
		return 0, false
	}
	es, _, eok := TypeSizeAlign(elem, 8, nil, nil)
	if !eok || es == 0 {
		return 0, false
	}
	total := uint64(es) * uint64(n)
	if total == 0 || total > 64 {
		return 0, false
	}
	return uint32(total), true
}

// VectorOf constructs a canonical Vec<elem, n> static type.
func VectorOf(elem Type, n uint32) Type {
	e := elem
	return Type{
		Kind:     TypeVec,
		Name:     fmt.Sprintf("Vec<%s, %d>", elem.String(), n),
		Elem:     &e,
		ArrayLen: n,
	}
}

// MaskOf constructs a canonical Mask<n> static type.
func MaskOf(n uint32) Type {
	return Type{
		Kind:     TypeMask,
		Name:     fmt.Sprintf("Mask<%d>", n),
		ArrayLen: n,
	}
}

// IsVector reports whether t is a generic portable vector Vec<T, N>.
func (t Type) IsVector() bool { return t.Kind == TypeVec && t.Elem != nil && t.ArrayLen > 0 }

// IsMask reports whether t is a portable SIMD mask Mask<N>.
func (t Type) IsMask() bool { return t.Kind == TypeMask && t.ArrayLen > 0 }

// VecElemTag returns a short identifier token for elem (e.g. "f32", "u8").
func VecElemTag(elem Type) string {
	switch elem.Kind {
	case TypeI8:
		return "i8"
	case TypeU8:
		return "u8"
	case TypeI16:
		return "i16"
	case TypeU16:
		return "u16"
	case TypeI32:
		return "i32"
	case TypeU32:
		return "u32"
	case TypeI64:
		return "i64"
	case TypeU64:
		return "u64"
	case TypeF32:
		return "f32"
	case TypeF64:
		return "f64"
	default:
		return elem.String()
	}
}

// VecCTypeName returns the deterministic C23 typedef name for Vec<T, N>.
func VecCTypeName(t Type) string {
	if t.Kind == TypeMask {
		return fmt.Sprintf("kd_mask_%d", t.ArrayLen)
	}
	if t.Kind == TypeVec && t.Elem != nil {
		return fmt.Sprintf("kd_vec_%s_%d", VecElemTag(*t.Elem), t.ArrayLen)
	}
	return ""
}

// ValidateSIMDFeature verifies that the requested --simd mode is supported for target.
// Returns a KD2414-prefixed error when an explicitly requested CPU feature is unavailable.
func ValidateSIMDFeature(target Target, mode string) error {
	m := strings.ToLower(strings.TrimSpace(mode))
	if m == "" || m == "auto" || m == "scalar" {
		return nil
	}
	switch m {
	case "avx2":
		if target == TargetC23 || target == TargetGoPkg || target == TargetNative {
			return nil
		}
		return fmt.Errorf("KD2414: SIMD feature %q is unavailable for target %s", m, target.String())
	case "neon":
		if target == TargetC23 || target == TargetGoPkg || target == TargetNative {
			return nil
		}
		return fmt.Errorf("KD2414: SIMD feature %q is unavailable for target %s", m, target.String())
	case "simd128":
		if target == TargetWasm32 || target == TargetJS {
			return nil
		}
		return fmt.Errorf("KD2414: SIMD feature %q is unavailable for target %s", m, target.String())
	default:
		return fmt.Errorf("KD2414: unknown SIMD feature %q (expected auto, scalar, avx2, neon, or simd128)", mode)
	}
}

// PlanVectorLoop computes a deterministic VectorPlan for a contiguous scalar loop.
func PlanVectorLoop(elem Type, lanes uint32, feature string) VectorPlan {
	w, ok := ValidVecShape(elem, lanes)
	if !ok {
		return VectorPlan{ScalarFallback: true}
	}
	return VectorPlan{
		Width:            w,
		Lanes:            lanes,
		Tail:             true,
		RequiredFeatures: feature,
		ScalarFallback:   feature == "scalar",
	}
}
