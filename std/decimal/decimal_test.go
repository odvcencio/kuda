package decimal

import (
	"bytes"
	"errors"
	"testing"
)

func TestDec128ParseAndWordsRoundTrip(t *testing.T) {
	cases := []struct {
		in    string
		want  string
		scale uint8
	}{
		{"0", "0", 0},
		{"0.00", "0.00", 2},
		{"-0.00", "0.00", 2},
		{"12345.67", "12345.67", 2},
		{"-12345.67", "-12345.67", 2},
		{"0.000000000000000001", "0.000000000000000001", 18},
		{"-0.000000000000000001", "-0.000000000000000001", 18},
		{"99999999999999999999.123456789012345678", "99999999999999999999.123456789012345678", 18},
		{"-99999999999999999999.123456789012345678", "-99999999999999999999.123456789012345678", 18},
	}
	for _, tc := range cases {
		d, err := Parse(tc.in)
		if err != nil {
			t.Fatalf("Parse(%q) err=%v", tc.in, err)
		}
		if d.Scale != tc.scale {
			t.Fatalf("Parse(%q) scale=%d want %d", tc.in, d.Scale, tc.scale)
		}
		if got := d.String(); got != tc.want {
			t.Fatalf("Parse(%q).String()=%q want %q", tc.in, got, tc.want)
		}
		d2, err := FromWords(d.Words(), d.Scale)
		if err != nil || d2 != d {
			t.Fatalf("Words roundtrip failed for %q: %v %v", tc.in, d2, err)
		}
	}
}

func TestDec128RoundingModes(t *testing.T) {
	// Test positive and negative ties across all 3 COBOL rounding modes.
	cases := []struct {
		in    string
		scale uint8
		trunc string
		up    string
		even  string
	}{
		{"0.005", 2, "0.00", "0.01", "0.00"},
		{"0.015", 2, "0.01", "0.02", "0.02"},
		{"0.025", 2, "0.02", "0.03", "0.02"},
		{"0.035", 2, "0.03", "0.04", "0.04"},
		{"-0.005", 2, "0.00", "-0.01", "0.00"},
		{"-0.015", 2, "-0.01", "-0.02", "-0.02"},
		{"-0.025", 2, "-0.02", "-0.03", "-0.02"},
		{"-0.035", 2, "-0.03", "-0.04", "-0.04"},
		{"2.5", 0, "2", "3", "2"},
		{"3.5", 0, "3", "4", "4"},
		{"-2.5", 0, "-2", "-3", "-2"},
		{"-3.5", 0, "-3", "-4", "-4"},
		{"1.234", 2, "1.23", "1.23", "1.23"},
		{"1.236", 2, "1.23", "1.24", "1.24"},
		{"-1.234", 2, "-1.23", "-1.23", "-1.23"},
		{"-1.236", 2, "-1.23", "-1.24", "-1.24"},
	}
	for _, tc := range cases {
		d := MustParse(tc.in)
		gT, err := Rescale(d, tc.scale, RoundTrunc)
		if err != nil || gT.String() != tc.trunc {
			t.Fatalf("Rescale(%s, Trunc) = %s (err=%v), want %s", tc.in, gT, err, tc.trunc)
		}
		gU, err := Rescale(d, tc.scale, RoundHalfUp)
		if err != nil || gU.String() != tc.up {
			t.Fatalf("Rescale(%s, HalfUp) = %s (err=%v), want %s", tc.in, gU, err, tc.up)
		}
		gE, err := Rescale(d, tc.scale, RoundHalfEven)
		if err != nil || gE.String() != tc.even {
			t.Fatalf("Rescale(%s, HalfEven) = %s (err=%v), want %s", tc.in, gE, err, tc.even)
		}
	}
}

func TestDec128ZeroFloatDriftArithmetic(t *testing.T) {
	// Classic float64 drift: 0.1 + 0.2 == 0.30000000000000004 in IEEE-754!
	a := MustParse("0.1")
	b := MustParse("0.2")
	sum, err := Add(a, b, 18, RoundHalfEven)
	if err != nil {
		t.Fatal(err)
	}
	if sum.String() != "0.300000000000000000" {
		t.Fatalf("0.1 + 0.2 = %s, want exact 0.3", sum)
	}

	// Compound financial interest: $1,000,000.00 * 0.0525 / 12
	principal := MustParse("1000000.00")
	rate := MustParse("0.0525")
	twelve := MustParse("12")
	annual, err := Mul(principal, rate, 4, RoundHalfEven)
	if err != nil {
		t.Fatal(err)
	}
	if annual.String() != "52500.0000" {
		t.Fatalf("annual = %s, want 52500.0000", annual)
	}
	monthly, err := Div(annual, twelve, 2, RoundHalfUp)
	if err != nil {
		t.Fatal(err)
	}
	if monthly.String() != "4375.00" {
		t.Fatalf("monthly = %s, want 4375.00", monthly)
	}

	// Huge 256-bit intermediate product: 10^15.000000000 * 10^15.000000000 / 10^18 -> exact 10^30
	bigA := MustParse("1000000000000000.000000000")
	bigB := MustParse("1000000000000000.000000000")
	prod, err := Mul(bigA, bigB, 2, RoundTrunc)
	if err != nil {
		t.Fatalf("256-bit intermediate Mul failed: %v", err)
	}
	if prod.String() != "1000000000000000000000000000000.00" {
		t.Fatalf("big prod = %s", prod)
	}

	// Division by zero -> ON SIZE ERROR
	if _, err := Div(a, MustParse("0"), 2, RoundTrunc); !errors.Is(err, ErrDivByZero) {
		t.Fatalf("Div by zero err=%v, want ErrDivByZero", err)
	}

	// Signed 128-bit overflow -> ErrSizeError
	maxD := Dec128{Lo: MaxInt128.Lo, Hi: MaxInt128.Hi, Scale: 0}
	if _, err := Add(maxD, MustParse("1"), 0, RoundTrunc); !errors.Is(err, ErrSizeError) {
		t.Fatalf("MaxInt128 + 1 err=%v, want ErrSizeError", err)
	}

	// PIC overflow boundary: PIC S9(7)V99 max is 9999999.99
	spec := PicSpec{Digits: 9, Scale: 2, Signed: true, Usage: UsageComp3}
	okVal, sizeErr, _ := StorePic(MustParse("9999999.99"), spec, RoundHalfUp)
	if sizeErr || okVal.String() != "9999999.99" {
		t.Fatalf("boundary valid value failed: %s sizeErr=%v", okVal, sizeErr)
	}
	_, sizeErr, _ = StorePic(MustParse("9999999.995"), spec, RoundHalfUp)
	if !sizeErr {
		t.Fatalf("9999999.995 rounded HalfUp to 10000000.00 MUST trigger ON SIZE ERROR")
	}
	// Unsigned COBOL storage strips sign and reports signStripped=true.
	uSpec := PicSpec{Digits: 7, Scale: 2, Signed: false, Usage: UsageDisplay}
	uVal, uErr, stripped := StorePic(MustParse("-123.45"), uSpec, RoundTrunc)
	if uErr || !stripped || uVal.String() != "123.45" {
		t.Fatalf("unsigned StorePic = (%s, err=%v, stripped=%v)", uVal, uErr, stripped)
	}
}

func TestComp3EncodeDecode(t *testing.T) {
	// PIC S9(7)V99 COMP-3 -> 9 digits -> 5 bytes.
	// +12345.67 -> 00 12 34 56 7C
	buf := make([]byte, Comp3ByteLen(9))
	n, err := EncodeComp3(MustParse("12345.67"), 9, 2, true, buf)
	if err != nil || n != 5 {
		t.Fatalf("EncodeComp3 err=%v n=%d", err, n)
	}
	wantPos := []byte{0x00, 0x12, 0x34, 0x56, 0x7C}
	if !bytes.Equal(buf, wantPos) {
		t.Fatalf("COMP-3 +12345.67 got % X, want % X", buf, wantPos)
	}
	dec, err := DecodeComp3(buf, 2)
	if err != nil || dec.String() != "12345.67" {
		t.Fatalf("DecodeComp3 got %s err=%v", dec, err)
	}

	// -12345.67 -> 00 12 34 56 7D
	n, err = EncodeComp3(MustParse("-12345.67"), 9, 2, true, buf)
	if err != nil || n != 5 {
		t.Fatalf("EncodeComp3 neg err=%v", err)
	}
	wantNeg := []byte{0x00, 0x12, 0x34, 0x56, 0x7D}
	if !bytes.Equal(buf, wantNeg) {
		t.Fatalf("COMP-3 -12345.67 got % X, want % X", buf, wantNeg)
	}
	dec, err = DecodeComp3(buf, 2)
	if err != nil || dec.String() != "-12345.67" {
		t.Fatalf("DecodeComp3 neg got %s err=%v", dec, err)
	}

	// Even digit count: PIC 9(4) COMP-3 -> 3 bytes, leading zero nibble, unsigned 0xF.
	ebuf := make([]byte, Comp3ByteLen(4))
	_, err = EncodeComp3(MustParse("4829"), 4, 0, false, ebuf)
	if err != nil {
		t.Fatal(err)
	}
	wantEven := []byte{0x04, 0x82, 0x9F}
	if !bytes.Equal(ebuf, wantEven) {
		t.Fatalf("COMP-3 unsigned even got % X, want % X", ebuf, wantEven)
	}
	dec, err = DecodeComp3(ebuf, 0)
	if err != nil || dec.String() != "4829" {
		t.Fatalf("DecodeComp3 even got %s err=%v", dec, err)
	}

	// Alternate IBM sign nibbles: 0xB negative, 0xA/0xE positive, -0 with 0xD.
	if d, err := DecodeComp3([]byte{0x01, 0x2B}, 0); err != nil || d.String() != "-12" {
		t.Fatalf("0xB sign decode = %s err=%v", d, err)
	}
	if d, err := DecodeComp3([]byte{0x00, 0x0D}, 2); err != nil || !d.IsZero() {
		t.Fatalf("-0 COMP-3 decode = %s err=%v", d, err)
	}
	// Invalid nibbles must be rejected.
	if _, err := DecodeComp3([]byte{0x1A, 0x2C}, 0); !errors.Is(err, ErrInvalidBCD) {
		t.Fatalf("bad digit nibble err=%v want ErrInvalidBCD", err)
	}
	if _, err := DecodeComp3([]byte{0x12, 0x34}, 0); !errors.Is(err, ErrInvalidBCD) {
		t.Fatalf("bad sign nibble err=%v want ErrInvalidBCD", err)
	}
}

func TestZonedDecimalAndEBCDICAndRedefinesWire(t *testing.T) {
	// Test all 4 DISPLAY zoned formats.
	formats := []ZonedFormat{
		ZonedEBCDIC,
		ZonedASCIIOverpunch,
		ZonedASCIISeparateTrailing,
		ZonedASCIISeparateLeading,
	}
	vals := []string{"0.00", "123.45", "-123.45", "9999.90", "-0.01", "-10.00"}
	var buf [32]byte
	for _, fm := range formats {
		for _, vs := range vals {
			d := MustParse(vs)
			n, err := EncodeZoned(d, 6, 2, true, fm, buf[:])
			if err != nil {
				t.Fatalf("EncodeZoned(%s, fmt=%d) err=%v", vs, fm, err)
			}
			got, err := DecodeZoned(buf[:n], 2, fm)
			if err != nil {
				t.Fatalf("DecodeZoned(%s, fmt=%d) err=%v", vs, fm, err)
			}
			if !got.Equal(d) {
				t.Fatalf("Zoned roundtrip fmt=%d %s -> %s", fm, d, got)
			}
		}
	}

	// CP037 EBCDIC bijective check over all 256 byte values.
	for i := 0; i < 256; i++ {
		e := ASCIIToEBCDIC(byte(i))
		a := EBCDICToASCII(e)
		if a != byte(i) {
			t.Fatalf("CP037 roundtrip mismatch at 0x%02X -> 0x%02X -> 0x%02X", i, e, a)
		}
	}

	// Fixed-width EBCDIC space padding (0x40).
	var eb [10]byte
	EncodeFixedEBCDIC("KUDA-01", eb[:])
	if eb[7] != 0x40 || eb[8] != 0x40 || eb[9] != 0x40 {
		t.Fatalf("expected EBCDIC 0x40 padding, got % X", eb)
	}
	if s := DecodeFixedEBCDIC(eb[:]); s != "KUDA-01" {
		t.Fatalf("DecodeFixedEBCDIC got %q, want KUDA-01", s)
	}

	// @wire(size=23) + REDEFINES overlay test:
	//   01 TX-RECORD (23 bytes):
	//     05 ACCT-ID     PIC X(10)            [0..10)
	//     05 AMOUNT      PIC S9(7)V99 COMP-3  [10..15)  (5 bytes)
	//     05 TX-DATE     PIC X(8)             [15..23)  (8 bytes)
	//     05 TX-DATE-NUM REDEFINES TX-DATE    PIC 9(8)  [15..23)
	//     05 AMOUNT-RAW  REDEFINES AMOUNT     PIC X(5)  [10..15)
	layout, err := NewRecordLayout("TX-RECORD", 23, EncodingEBCDIC, []RecordField{
		{Name: "ACCT-ID", Length: 10, Kind: FieldAlpha},
		{Name: "AMOUNT", Digits: 9, Scale: 2, Signed: true, Kind: FieldComp3},
		{Name: "TX-DATE", Length: 8, Kind: FieldAlpha},
		{Name: "TX-DATE-NUM", Redefines: "TX-DATE", Digits: 8, Scale: 0, Signed: false, Kind: FieldZoned},
		{Name: "AMOUNT-RAW", Redefines: "AMOUNT", Length: 5, Kind: FieldRaw},
	})
	if err != nil {
		t.Fatalf("NewRecordLayout err=%v", err)
	}
	rec, err := NewWireRecord(layout, nil)
	if err != nil {
		t.Fatalf("NewWireRecord err=%v", err)
	}
	if err := rec.SetString("ACCT-ID", "A1001"); err != nil {
		t.Fatal(err)
	}
	if err := rec.SetDec128("AMOUNT", MustParse("-9876.54"), RoundHalfUp); err != nil {
		t.Fatal(err)
	}
	if err := rec.SetString("TX-DATE", "20261226"); err != nil {
		t.Fatal(err)
	}
	// Reading TX-DATE-NUM through REDEFINES overlay over EBCDIC "20261226" MUST yield 20261226!
	dateNum, err := rec.GetDec128("TX-DATE-NUM")
	if err != nil || dateNum.String() != "20261226" {
		t.Fatalf("REDEFINES TX-DATE-NUM = %s (err=%v), want 20261226", dateNum, err)
	}
	// Reading AMOUNT-RAW through REDEFINES overlay MUST reveal exact COMP-3 bytes 00 09 87 65 4D!
	rawAmt, err := rec.RawSlice("AMOUNT-RAW")
	if err != nil || !bytes.Equal(rawAmt, []byte{0x00, 0x09, 0x87, 0x65, 0x4D}) {
		t.Fatalf("REDEFINES AMOUNT-RAW = % X, want 00 09 87 65 4D", rawAmt)
	}
}

func TestZeroAllocHotPaths(t *testing.T) {
	a := MustParse("123456.78")
	b := MustParse("987654.32")
	var buf [8]byte

	if n := testing.AllocsPerRun(200, func() {
		_, _ = Add(a, b, 2, RoundHalfEven)
		_, _ = Mul(a, b, 4, RoundHalfUp)
		_, _ = Div(b, a, 6, RoundHalfEven)
		_, _ = EncodeComp3(a, 11, 2, true, buf[:])
		_, _ = DecodeComp3(buf[:6], 2)
		_, _ = EncodeZoned(a, 8, 2, true, ZonedEBCDIC, buf[:])
		_, _ = DecodeZoned(buf[:8], 2, ZonedEBCDIC)
	}); n != 0 {
		t.Fatalf("expected 0 allocs/op on decimal hot paths, got %.2f", n)
	}
}
