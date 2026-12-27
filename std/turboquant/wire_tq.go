package turboquant

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"math"
)

const (
	// TQHeaderSize is the exact byte width of the shared TQ wire header.
	TQHeaderSize = 22

	// TQVersion is the current version byte for the CRC-protected TQ\x00\x01 header.
	TQVersion uint8 = 1

	// TQHeader flag values carried in bytes [16:18].
	TQFlagMSE     uint16 = 0
	TQFlagIP      uint16 = 1
	TQFlagSplitKV uint16 = 2

	// Legacy turboquant v0.2.1 22-byte header constants (disjoint magic byte [2] = 0x01).
	tqLegacyVersion uint8 = 1
	tqLegacyTypeMSE uint8 = 1
	tqLegacyTypeIP  uint8 = 2
)

var (
	tqWireMagic = [4]byte{'T', 'Q', 0x00, 0x01}

	// ErrTQHeaderShort is returned when the buffer is smaller than 22 bytes.
	ErrTQHeaderShort = errors.New("turboquant: TQ header buffer shorter than 22 bytes")
	// ErrTQBadMagic is returned when bytes [0:4] do not match "TQ\x00\x01" (or "TQ" for legacy).
	ErrTQBadMagic = errors.New("turboquant: invalid TQ header magic")
	// ErrTQBadVersion is returned when the header version byte is unsupported.
	ErrTQBadVersion = errors.New("turboquant: unsupported TQ header version")
	// ErrTQBadType is returned when a legacy TQ header carries an unknown type byte.
	ErrTQBadType = errors.New("turboquant: unsupported legacy TQ header type")
	// ErrTQBadDim is returned when Dim is zero.
	ErrTQBadDim = errors.New("turboquant: TQ header dim must be > 0")
	// ErrTQBadBits is returned when Bits is outside [1, 8].
	ErrTQBadBits = errors.New("turboquant: TQ header bits must be in [1, 8]")
	// ErrTQBadNormScale is returned when NormScale is NaN, Inf, or negative.
	ErrTQBadNormScale = errors.New("turboquant: TQ header norm_scale must be finite and >= 0")
	// ErrTQBadCRC is returned when the IEEE CRC-32 checksum over bytes [0:18] mismatches.
	ErrTQBadCRC = errors.New("turboquant: TQ header CRC-32 mismatch")
)

// TQHeader is the CRC-protected 22-byte TQ interoperability header shared across
// Kuda, corkscrewdb, mirage, and DeltaDB.
//
// Wire layout (big-endian, exact 22 bytes):
//
//	[0:4]   magic      "TQ\x00\x01"
//	[4:6]   dim        uint16 (> 0)
//	[6]     bits       uint8  (1..8)
//	[7]     version    uint8  (TQVersion = 1)
//	[8:12]  seed       uint32
//	[12:16] norm_scale float32 (IEEE 754, finite and >= 0)
//	[16:18] flags      uint16  (TQFlagMSE / TQFlagIP / TQFlagSplitKV)
//	[18:22] crc32      uint32  (IEEE CRC-32 over bytes [0:18])
type TQHeader struct {
	Dim       uint16
	Bits      uint8
	Version   uint8
	Seed      uint32
	NormScale float32
	Flags     uint16
}

// EncodeTQHeader validates h and encodes it into dst[:22] with zero allocations.
func EncodeTQHeader(dst []byte, h TQHeader) error {
	if len(dst) < TQHeaderSize {
		return ErrTQHeaderShort
	}
	ver := h.Version
	if ver == 0 {
		ver = TQVersion
	}
	if ver != TQVersion {
		return ErrTQBadVersion
	}
	if h.Dim == 0 {
		return ErrTQBadDim
	}
	if h.Bits < 1 || h.Bits > 8 {
		return ErrTQBadBits
	}
	if math.IsNaN(float64(h.NormScale)) || math.IsInf(float64(h.NormScale), 0) || h.NormScale < 0 {
		return ErrTQBadNormScale
	}

	dst[0] = tqWireMagic[0]
	dst[1] = tqWireMagic[1]
	dst[2] = tqWireMagic[2]
	dst[3] = tqWireMagic[3]
	binary.BigEndian.PutUint16(dst[4:6], h.Dim)
	dst[6] = h.Bits
	dst[7] = ver
	binary.BigEndian.PutUint32(dst[8:12], h.Seed)
	binary.BigEndian.PutUint32(dst[12:16], math.Float32bits(h.NormScale))
	binary.BigEndian.PutUint16(dst[16:18], h.Flags)
	sum := crc32.ChecksumIEEE(dst[:18])
	binary.BigEndian.PutUint32(dst[18:22], sum)
	return nil
}

// DecodeTQHeader validates and decodes a 22-byte TQ\x00\x01 header from src with
// zero allocations.
func DecodeTQHeader(src []byte) (TQHeader, error) {
	if len(src) < TQHeaderSize {
		return TQHeader{}, ErrTQHeaderShort
	}
	if src[0] != tqWireMagic[0] || src[1] != tqWireMagic[1] || src[2] != tqWireMagic[2] || src[3] != tqWireMagic[3] {
		return TQHeader{}, ErrTQBadMagic
	}
	if src[7] != TQVersion {
		return TQHeader{}, ErrTQBadVersion
	}
	wantCRC := binary.BigEndian.Uint32(src[18:22])
	gotCRC := crc32.ChecksumIEEE(src[:18])
	if gotCRC != wantCRC {
		return TQHeader{}, ErrTQBadCRC
	}
	dim := binary.BigEndian.Uint16(src[4:6])
	if dim == 0 {
		return TQHeader{}, ErrTQBadDim
	}
	bits := src[6]
	if bits < 1 || bits > 8 {
		return TQHeader{}, ErrTQBadBits
	}
	norm := math.Float32frombits(binary.BigEndian.Uint32(src[12:16]))
	if math.IsNaN(float64(norm)) || math.IsInf(float64(norm), 0) || norm < 0 {
		return TQHeader{}, ErrTQBadNormScale
	}
	return TQHeader{
		Dim:       dim,
		Bits:      bits,
		Version:   src[7],
		Seed:      binary.BigEndian.Uint32(src[8:12]),
		NormScale: norm,
		Flags:     binary.BigEndian.Uint16(src[16:18]),
	}, nil
}

// ValidateTQHeader verifies that src starts with a valid 22-byte TQ\x00\x01
// header with zero allocations.
func ValidateTQHeader(src []byte) error {
	_, err := DecodeTQHeader(src)
	return err
}

// TQLegacyHeader models the pre-existing turboquant v0.2.1 22-byte framing
// (magic "TQ", version 1 at byte [2], type 1 MSE or 2 IP at byte [3]), kept
// disjoint from TQ\x00\x01 so existing wire frames remain byte-compatible.
//
// Wire layout (big-endian, exact 22 bytes):
//
//	[0:2]   magic      "TQ"
//	[2]     version    uint8 (1)
//	[3]     type       uint8 (1 = MSE, 2 = IP)
//	[4:6]   dim        uint16 (> 0)
//	[6]     bits       uint8  (1..8)
//	[7]     reserved   0
//	[8:12]  norm       float32 (IEEE 754, finite and >= 0)
//	[12:16] packed_len uint32
//	[16:20] signs_len  uint32
//	[20:22] reserved   0, 0
type TQLegacyHeader struct {
	Type      uint8
	Dim       uint16
	Bits      uint8
	Norm      float32
	PackedLen uint32
	SignsLen  uint32
}

// EncodeLegacyTQ22Header encodes a turboquant v0.2.1 22-byte header into dst[:22]
// with zero allocations.
func EncodeLegacyTQ22Header(dst []byte, h TQLegacyHeader) error {
	if len(dst) < TQHeaderSize {
		return ErrTQHeaderShort
	}
	if h.Type != tqLegacyTypeMSE && h.Type != tqLegacyTypeIP {
		return ErrTQBadType
	}
	if h.Dim == 0 {
		return ErrTQBadDim
	}
	if h.Bits < 1 || h.Bits > 8 {
		return ErrTQBadBits
	}
	if math.IsNaN(float64(h.Norm)) || math.IsInf(float64(h.Norm), 0) || h.Norm < 0 {
		return ErrTQBadNormScale
	}
	dst[0] = 'T'
	dst[1] = 'Q'
	dst[2] = tqLegacyVersion
	dst[3] = h.Type
	binary.BigEndian.PutUint16(dst[4:6], h.Dim)
	dst[6] = h.Bits
	dst[7] = 0
	binary.BigEndian.PutUint32(dst[8:12], math.Float32bits(h.Norm))
	binary.BigEndian.PutUint32(dst[12:16], h.PackedLen)
	binary.BigEndian.PutUint32(dst[16:20], h.SignsLen)
	dst[20] = 0
	dst[21] = 0
	return nil
}

// DecodeLegacyTQ22Header decodes a turboquant v0.2.1 22-byte header from src
// with zero allocations. It rejects TQ\x00\x01 extended headers cleanly.
func DecodeLegacyTQ22Header(src []byte) (TQLegacyHeader, error) {
	if len(src) < TQHeaderSize {
		return TQLegacyHeader{}, ErrTQHeaderShort
	}
	if src[0] != 'T' || src[1] != 'Q' {
		return TQLegacyHeader{}, ErrTQBadMagic
	}
	if src[2] != tqLegacyVersion {
		return TQLegacyHeader{}, ErrTQBadVersion
	}
	if src[3] != tqLegacyTypeMSE && src[3] != tqLegacyTypeIP {
		return TQLegacyHeader{}, ErrTQBadType
	}
	dim := binary.BigEndian.Uint16(src[4:6])
	if dim == 0 {
		return TQLegacyHeader{}, ErrTQBadDim
	}
	bits := src[6]
	if bits < 1 || bits > 8 {
		return TQLegacyHeader{}, ErrTQBadBits
	}
	norm := math.Float32frombits(binary.BigEndian.Uint32(src[8:12]))
	if math.IsNaN(float64(norm)) || math.IsInf(float64(norm), 0) || norm < 0 {
		return TQLegacyHeader{}, ErrTQBadNormScale
	}
	return TQLegacyHeader{
		Type:      src[3],
		Dim:       dim,
		Bits:      bits,
		Norm:      norm,
		PackedLen: binary.BigEndian.Uint32(src[12:16]),
		SignsLen:  binary.BigEndian.Uint32(src[16:20]),
	}, nil
}
