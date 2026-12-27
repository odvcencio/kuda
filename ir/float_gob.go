package ir

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
)

// GobEncode preserves negative zero. Gob's default struct encoding
// omits a floating-point field whenever it compares equal to zero.
func (v ConstFloat) GobEncode() ([]byte, error) {
	b := make([]byte, 9)
	binary.LittleEndian.PutUint64(b, math.Float64bits(v.Val))
	switch v.Ty {
	case TyF32, TyF64:
		b[8] = byte(v.Ty.Kind)
		return b, nil
	}
	// Retain type metadata on noncanonical or dimensioned literals.
	extra, err := json.Marshal(v.Ty)
	if err != nil {
		return nil, err
	}
	return append(b, extra...), nil
}

// GobDecode restores a cached literal including its type.
func (v *ConstFloat) GobDecode(b []byte) error {
	if len(b) < 9 {
		return fmt.Errorf("short floating-point literal")
	}
	var ty Type
	switch {
	case len(b) == 9 && b[8] == byte(TypeF32):
		ty = TyF32
	case len(b) == 9 && b[8] == byte(TypeF64):
		ty = TyF64
	case b[8] == 0:
		if err := json.Unmarshal(b[9:], &ty); err != nil {
			return err
		}
	default:
		return fmt.Errorf("invalid floating-point literal type %d", b[8])
	}
	*v = ConstFloat{Ty: ty, Val: math.Float64frombits(binary.LittleEndian.Uint64(b))}
	return nil
}
