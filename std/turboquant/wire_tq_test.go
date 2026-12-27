package turboquant

import (
	"encoding/binary"
	"errors"
	"math"
	"testing"
)

func TestTQWireHeaderSizeAndRoundTrip(t *testing.T) {
	if TQHeaderSize != 22 {
		t.Fatalf("TQHeaderSize = %d, want 22", TQHeaderSize)
	}

	cases := []TQHeader{
		{Dim: 128, Bits: 2, Version: TQVersion, Seed: 0x12345678, NormScale: 1.5, Flags: TQFlagMSE},
		{Dim: 384, Bits: 3, Version: 0, Seed: 0xdeadbeef, NormScale: 0.0, Flags: TQFlagIP},
		{Dim: 4096, Bits: 4, Version: TQVersion, Seed: 42, NormScale: 12.25, Flags: TQFlagSplitKV},
	}

	var buf [TQHeaderSize]byte
	for _, want := range cases {
		if err := EncodeTQHeader(buf[:], want); err != nil {
			t.Fatalf("EncodeTQHeader(%+v): %v", want, err)
		}
		if string(buf[0:4]) != "TQ\x00\x01" {
			t.Fatalf("bad magic bytes: %q", buf[0:4])
		}
		if err := ValidateTQHeader(buf[:]); err != nil {
			t.Fatalf("ValidateTQHeader: %v", err)
		}
		got, err := DecodeTQHeader(buf[:])
		if err != nil {
			t.Fatalf("DecodeTQHeader: %v", err)
		}
		wantVer := want.Version
		if wantVer == 0 {
			wantVer = TQVersion
		}
		if got.Dim != want.Dim || got.Bits != want.Bits || got.Version != wantVer ||
			got.Seed != want.Seed || got.NormScale != want.NormScale || got.Flags != want.Flags {
			t.Fatalf("round-trip mismatch: got %+v, want %+v", got, want)
		}
	}
}

func TestTQWireZeroAllocs(t *testing.T) {
	var buf [TQHeaderSize]byte
	h := TQHeader{Dim: 384, Bits: 3, Version: TQVersion, Seed: 0x0badc0de, NormScale: 2.25, Flags: TQFlagSplitKV}
	if err := EncodeTQHeader(buf[:], h); err != nil {
		t.Fatalf("EncodeTQHeader: %v", err)
	}

	if allocs := testing.AllocsPerRun(1000, func() {
		if err := EncodeTQHeader(buf[:], h); err != nil {
			t.Fatal(err)
		}
	}); allocs != 0 {
		t.Fatalf("EncodeTQHeader allocs/op = %v, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(1000, func() {
		if _, err := DecodeTQHeader(buf[:]); err != nil {
			t.Fatal(err)
		}
	}); allocs != 0 {
		t.Fatalf("DecodeTQHeader allocs/op = %v, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(1000, func() {
		if err := ValidateTQHeader(buf[:]); err != nil {
			t.Fatal(err)
		}
	}); allocs != 0 {
		t.Fatalf("ValidateTQHeader allocs/op = %v, want 0", allocs)
	}

	var legBuf [TQHeaderSize]byte
	lh := TQLegacyHeader{Type: tqLegacyTypeMSE, Dim: 384, Bits: 2, Norm: 1.0, PackedLen: 96, SignsLen: 0}
	if allocs := testing.AllocsPerRun(1000, func() {
		if err := EncodeLegacyTQ22Header(legBuf[:], lh); err != nil {
			t.Fatal(err)
		}
	}); allocs != 0 {
		t.Fatalf("EncodeLegacyTQ22Header allocs/op = %v, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(1000, func() {
		if _, err := DecodeLegacyTQ22Header(legBuf[:]); err != nil {
			t.Fatal(err)
		}
	}); allocs != 0 {
		t.Fatalf("DecodeLegacyTQ22Header allocs/op = %v, want 0", allocs)
	}
}

func TestTQWireRejectsCorruption(t *testing.T) {
	var valid [TQHeaderSize]byte
	h := TQHeader{Dim: 256, Bits: 2, Version: TQVersion, Seed: 7, NormScale: 1.25, Flags: TQFlagMSE}
	if err := EncodeTQHeader(valid[:], h); err != nil {
		t.Fatalf("EncodeTQHeader: %v", err)
	}

	// Short buffers.
	for _, n := range []int{0, 4, 21} {
		if err := ValidateTQHeader(valid[:n]); !errors.Is(err, ErrTQHeaderShort) {
			t.Fatalf("len=%d: got %v, want ErrTQHeaderShort", n, err)
		}
		if err := EncodeTQHeader(valid[:n], h); !errors.Is(err, ErrTQHeaderShort) {
			t.Fatalf("encode len=%d: got %v, want ErrTQHeaderShort", n, err)
		}
	}

	// Invalid encoder inputs.
	badInputs := []struct {
		name string
		h    TQHeader
		want error
	}{
		{"bad_version", TQHeader{Dim: 128, Bits: 2, Version: 2, NormScale: 1}, ErrTQBadVersion},
		{"zero_dim", TQHeader{Dim: 0, Bits: 2, NormScale: 1}, ErrTQBadDim},
		{"zero_bits", TQHeader{Dim: 128, Bits: 0, NormScale: 1}, ErrTQBadBits},
		{"nine_bits", TQHeader{Dim: 128, Bits: 9, NormScale: 1}, ErrTQBadBits},
		{"nan_norm", TQHeader{Dim: 128, Bits: 2, NormScale: float32(math.NaN())}, ErrTQBadNormScale},
		{"inf_norm", TQHeader{Dim: 128, Bits: 2, NormScale: float32(math.Inf(1))}, ErrTQBadNormScale},
		{"neg_norm", TQHeader{Dim: 128, Bits: 2, NormScale: -0.5}, ErrTQBadNormScale},
	}
	var tmp [TQHeaderSize]byte
	for _, tc := range badInputs {
		if err := EncodeTQHeader(tmp[:], tc.h); !errors.Is(err, tc.want) {
			t.Fatalf("%s: got %v, want %v", tc.name, err, tc.want)
		}
	}

	// Every single byte flip in the 22-byte header must be rejected.
	for i := 0; i < TQHeaderSize; i++ {
		corrupt := valid
		corrupt[i] ^= 0x01
		if err := ValidateTQHeader(corrupt[:]); err == nil {
			t.Fatalf("bit flip at byte %d was accepted", i)
		}
	}

	// Legacy v0.2.1 magic ("TQ\x01\x01") must be rejected by DecodeTQHeader.
	var legacy [TQHeaderSize]byte
	if err := EncodeLegacyTQ22Header(legacy[:], TQLegacyHeader{Type: tqLegacyTypeMSE, Dim: 128, Bits: 2, Norm: 1.0, PackedLen: 32}); err != nil {
		t.Fatalf("EncodeLegacyTQ22Header: %v", err)
	}
	if _, err := DecodeTQHeader(legacy[:]); !errors.Is(err, ErrTQBadMagic) {
		t.Fatalf("legacy header decoded by DecodeTQHeader: got %v, want ErrTQBadMagic", err)
	}
}

func TestTQWireLegacy22Interop(t *testing.T) {
	// Exact byte layout of turboquant v0.2.1 22-byte MSE header.
	var raw [TQHeaderSize]byte
	raw[0], raw[1] = 'T', 'Q'
	raw[2] = 1 // wireVersion
	raw[3] = 1 // wireTypeMSE
	binary.BigEndian.PutUint16(raw[4:6], 384)
	raw[6] = 2
	raw[7] = 0
	binary.BigEndian.PutUint32(raw[8:12], math.Float32bits(3.5))
	binary.BigEndian.PutUint32(raw[12:16], 96)
	binary.BigEndian.PutUint32(raw[16:20], 0)
	raw[20], raw[21] = 0, 0

	got, err := DecodeLegacyTQ22Header(raw[:])
	if err != nil {
		t.Fatalf("DecodeLegacyTQ22Header: %v", err)
	}
	if got.Type != 1 || got.Dim != 384 || got.Bits != 2 || got.Norm != 3.5 || got.PackedLen != 96 || got.SignsLen != 0 {
		t.Fatalf("legacy decode mismatch: %+v", got)
	}

	var reencoded [TQHeaderSize]byte
	if err := EncodeLegacyTQ22Header(reencoded[:], got); err != nil {
		t.Fatalf("EncodeLegacyTQ22Header: %v", err)
	}
	if reencoded != raw {
		t.Fatalf("legacy re-encode mismatch:\ngot:  %x\nwant: %x", reencoded, raw)
	}

	// Extended TQ\x00\x01 header must be rejected by DecodeLegacyTQ22Header.
	var ext [TQHeaderSize]byte
	if err := EncodeTQHeader(ext[:], TQHeader{Dim: 384, Bits: 2, NormScale: 1.0}); err != nil {
		t.Fatalf("EncodeTQHeader: %v", err)
	}
	if _, err := DecodeLegacyTQ22Header(ext[:]); !errors.Is(err, ErrTQBadVersion) {
		t.Fatalf("extended header accepted by DecodeLegacyTQ22Header: got %v, want ErrTQBadVersion", err)
	}
}
