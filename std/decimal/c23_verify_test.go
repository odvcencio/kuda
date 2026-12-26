package decimal

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func findFTLC(t *testing.T) string {
	t.Helper()
	if env := strings.TrimSpace(os.Getenv("FTLC")); env != "" {
		if env == "none" {
			t.Skip("FTLC=none")
		}
		if _, err := os.Stat(env); err == nil {
			return env
		}
	}
	if p, err := exec.LookPath("ftlc"); err == nil {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cand := filepath.Join(home, ".local", "bin", "ftlc")
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	t.Skip("ftlc not available")
	return ""
}

type ftlcFactsDoc struct {
	Functions []struct {
		Name      string          `json:"name"`
		Runtime   bool            `json:"runtime"`
		Allocates json.RawMessage `json:"allocates"`
		MayThrow  json.RawMessage `json:"may_throw"`
		Syscall   json.RawMessage `json:"syscall"`
		CodeBytes int             `json:"code_bytes"`
	} `json:"functions"`
}

func TestC23DecimalHeaderFTLCFactsAndDifferentialParity(t *testing.T) {
	ftlc := findFTLC(t)
	tmp := t.TempDir()

	hdrPath := filepath.Join(tmp, "kuda_decimal.h")
	if err := os.WriteFile(hdrPath, []byte(C23Header()), 0o644); err != nil {
		t.Fatal(err)
	}

	// Build a standalone C23 harness exporting noinline wrappers so ftlc --facts
	// audits every decimal/COMP-3/zoned/EBCDIC kernel AND streams 1000+ test vectors!
	src := `#include <stdio.h>
#include <stdint.h>
#include <stdbool.h>
#include "kuda_decimal.h"

__attribute__((noinline))
kuda_dec_status_t kuda_test_add(kuda_dec128_t a, kuda_dec128_t b, uint8_t sc, kuda_round_mode_t m, kuda_dec128_t *out) {
    return kuda_dec128_add(a, b, sc, m, out);
}

__attribute__((noinline))
kuda_dec_status_t kuda_test_sub(kuda_dec128_t a, kuda_dec128_t b, uint8_t sc, kuda_round_mode_t m, kuda_dec128_t *out) {
    return kuda_dec128_sub(a, b, sc, m, out);
}

__attribute__((noinline))
kuda_dec_status_t kuda_test_mul(kuda_dec128_t a, kuda_dec128_t b, uint8_t sc, kuda_round_mode_t m, kuda_dec128_t *out) {
    return kuda_dec128_mul(a, b, sc, m, out);
}

__attribute__((noinline))
kuda_dec_status_t kuda_test_div(kuda_dec128_t a, kuda_dec128_t b, uint8_t sc, kuda_round_mode_t m, kuda_dec128_t *out) {
    return kuda_dec128_div(a, b, sc, m, out);
}

__attribute__((noinline))
kuda_dec_status_t kuda_test_comp3_rt(kuda_dec128_t v, uint32_t digits, uint8_t sc, bool is_signed, uint8_t *buf, kuda_dec128_t *out) {
    kuda_dec_status_t st = kuda_comp3_encode(v, digits, sc, is_signed, buf, 32);
    if (st != KUDA_DEC_OK) return st;
    return kuda_comp3_decode(buf, kuda_comp3_byte_len(digits), sc, out);
}

__attribute__((noinline))
kuda_dec_status_t kuda_test_zoned_rt(kuda_dec128_t v, uint32_t digits, uint8_t sc, bool is_signed, uint8_t *buf, kuda_dec128_t *out) {
    kuda_dec_status_t st = kuda_zoned_ebcdic_encode(v, digits, sc, is_signed, buf, 40);
    if (st != KUDA_DEC_OK) return st;
    return kuda_zoned_ebcdic_decode(buf, digits, sc, out);
}

int main(void) {
    /* Read binary commands on stdin:
       op (1=add,2=sub,3=mul,4=div,5=comp3,6=zoned), a_hi, a_lo, a_sc, b_hi, b_lo, b_sc, out_sc, mode */
    int op = 0;
    long long ahi = 0, bhi = 0;
    unsigned long long alo = 0, blo = 0;
    unsigned int asc = 0, bsc = 0, osc = 0, mode = 0;
    while (scanf("%d %lld %llu %u %lld %llu %u %u %u",
                 &op, &ahi, &alo, &asc, &bhi, &blo, &bsc, &osc, &mode) == 9) {
        kuda_dec128_t a = { (uint64_t)alo, (int64_t)ahi, (uint8_t)asc, {0} };
        kuda_dec128_t b = { (uint64_t)blo, (int64_t)bhi, (uint8_t)bsc, {0} };
        kuda_dec128_t out = {0, 0, 0, {0}};
        kuda_dec_status_t st = KUDA_DEC_OK;
        uint8_t buf[40] = {0};
        if (op == 1) st = kuda_test_add(a, b, (uint8_t)osc, (kuda_round_mode_t)mode, &out);
        else if (op == 2) st = kuda_test_sub(a, b, (uint8_t)osc, (kuda_round_mode_t)mode, &out);
        else if (op == 3) st = kuda_test_mul(a, b, (uint8_t)osc, (kuda_round_mode_t)mode, &out);
        else if (op == 4) st = kuda_test_div(a, b, (uint8_t)osc, (kuda_round_mode_t)mode, &out);
        else if (op == 5) st = kuda_test_comp3_rt(a, (uint32_t)blo, (uint8_t)osc, mode != 0, buf, &out);
        else if (op == 6) st = kuda_test_zoned_rt(a, (uint32_t)blo, (uint8_t)osc, mode != 0, buf, &out);
        printf("%d %lld %llu %u\n", (int)st, (long long)out.hi, (unsigned long long)out.lo, (unsigned int)out.scale);
    }
    return 0;
}
`
	cPath := filepath.Join(tmp, "verify_decimal.c")
	binPath := filepath.Join(tmp, "verify_decimal")
	factsPath := filepath.Join(tmp, "facts.json")
	if err := os.WriteFile(cPath, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(ftlc, "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror",
		"--facts="+factsPath, "-I", tmp, "-o", binPath, cPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ftlc compile failed: %v\n%s", err, out)
	}

	// 1. Audit ftlc --facts: EVERY kuda_test_* kernel MUST prove allocates: null, may_throw: null, syscall: null.
	factsRaw, err := os.ReadFile(factsPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc ftlcFactsDoc
	if err := json.Unmarshal(factsRaw, &doc); err != nil {
		t.Fatalf("parse facts.json: %v", err)
	}
	checked := 0
	for _, fn := range doc.Functions {
		if !strings.HasPrefix(fn.Name, "kuda_test_") {
			continue
		}
		checked++
		if strings.TrimSpace(string(fn.Allocates)) != "null" {
			t.Errorf("ftlc --facts: %s allocates = %s, want null", fn.Name, fn.Allocates)
		}
		if strings.TrimSpace(string(fn.MayThrow)) != "null" {
			t.Errorf("ftlc --facts: %s may_throw = %s, want null", fn.Name, fn.MayThrow)
		}
		if strings.TrimSpace(string(fn.Syscall)) != "null" {
			t.Errorf("ftlc --facts: %s syscall = %s, want null", fn.Name, fn.Syscall)
		}
	}
	if checked != 6 {
		t.Fatalf("expected 6 audited kuda_test_* functions in ftlc --facts, got %d", checked)
	}

	// 2. Differential parity across 1,050 vectors (edge ties + seeded PRNG).
	type vec struct {
		op    int
		a, b  Dec128
		outSc uint8
		mode  uint8
	}
	var vecs []vec
	edgePairs := [][2]string{
		{"0.005", "0.000"}, {"0.015", "0.000"}, {"-0.005", "0.000"}, {"-0.015", "0.000"},
		{"12345.675", "0.005"}, {"-9999999.99", "-0.01"}, {"1000000.00", "3.00"},
		{"100000000000000.000", "99999999999999.999"}, {"1.00", "0.00"},
		{"0.1", "0.2"}, {"-42.50", "8.00"}, {"999999999999999999", "1000000000000"},
	}
	for _, p := range edgePairs {
		a, b := MustParse(p[0]), MustParse(p[1])
		for op := 1; op <= 4; op++ {
			for m := uint8(0); m <= 2; m++ {
				vecs = append(vecs, vec{op: op, a: a, b: b, outSc: 2, mode: m})
			}
		}
	}
	// Deterministic SplitMix64 generator up to 1,050 total cases (including COMP-3 & Zoned EBCDIC).
	var seed uint64 = 0x9e3779b97f4a7c15
	nextU64 := func() uint64 {
		seed += 0x9e3779b97f4a7c15
		z := seed
		z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
		z = (z ^ (z >> 27)) * 0x94d049bb133111eb
		return z ^ (z >> 31)
	}
	for len(vecs) < 1050 {
		op := int(nextU64()%6) + 1
		aSc := uint8(nextU64() % 7)
		bSc := uint8(nextU64() % 7)
		oSc := uint8(nextU64() % 7)
		aRaw := int64(nextU64()%2_000_000_000) - 1_000_000_000
		bRaw := int64(nextU64()%2_000_000_000) - 1_000_000_000
		a, _ := FromUnscaledInt64(aRaw, aSc)
		b, _ := FromUnscaledInt64(bRaw, bSc)
		mode := uint8(nextU64() % 3)
		if op == 5 || op == 6 {
			// b.Lo carries digits (11..15), mode carries signed (0 or 1).
			b = Dec128{Lo: 11 + nextU64()%5, Scale: 0}
			mode = uint8(nextU64() % 2)
			oSc = aSc
		}
		vecs = append(vecs, vec{op: op, a: a, b: b, outSc: oSc, mode: mode})
	}

	var stdinBuf bytes.Buffer
	for _, v := range vecs {
		fmt.Fprintf(&stdinBuf, "%d %d %d %d %d %d %d %d %d\n",
			v.op, v.a.Hi, v.a.Lo, v.a.Scale, v.b.Hi, v.b.Lo, v.b.Scale, v.outSc, v.mode)
	}

	runCmd := exec.Command(binPath)
	runCmd.Stdin = &stdinBuf
	outBytes, err := runCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("C23 decimal binary failed: %v\n%s", err, outBytes)
	}
	lines := strings.Split(strings.TrimSpace(string(outBytes)), "\n")
	if len(lines) != len(vecs) {
		t.Fatalf("got %d output lines, want %d", len(lines), len(vecs))
	}

	var comp3Tmp [32]byte
	var zonedTmp [40]byte
	for i, v := range vecs {
		var cSt int
		var cHi int64
		var cLo uint64
		var cSc uint8
		if _, err := fmt.Sscanf(lines[i], "%d %d %d %d", &cSt, &cHi, &cLo, &cSc); err != nil {
			t.Fatalf("line %d parse error: %v (%q)", i, err, lines[i])
		}
		var goRes Dec128
		var goErr error
		switch v.op {
		case 1:
			goRes, goErr = Add(v.a, v.b, v.outSc, RoundMode(v.mode))
		case 2:
			goRes, goErr = Sub(v.a, v.b, v.outSc, RoundMode(v.mode))
		case 3:
			goRes, goErr = Mul(v.a, v.b, v.outSc, RoundMode(v.mode))
		case 4:
			goRes, goErr = Div(v.a, v.b, v.outSc, RoundMode(v.mode))
		case 5:
			n, err := EncodeComp3(v.a, int(v.b.Lo), v.outSc, v.mode != 0, comp3Tmp[:])
			if err != nil {
				goErr = err
			} else {
				goRes, goErr = DecodeComp3(comp3Tmp[:n], v.outSc)
			}
		case 6:
			n, err := EncodeZoned(v.a, int(v.b.Lo), v.outSc, v.mode != 0, ZonedEBCDIC, zonedTmp[:])
			if err != nil {
				goErr = err
			} else {
				goRes, goErr = DecodeZoned(zonedTmp[:n], v.outSc, ZonedEBCDIC)
			}
		}
		wantSt := 0
		if errors.Is(goErr, ErrSizeError) {
			wantSt = 1
		} else if errors.Is(goErr, ErrDivByZero) {
			wantSt = 2
		} else if goErr != nil {
			wantSt = 3
		}
		if cSt != wantSt {
			t.Fatalf("case %d (op=%d a=%s b=%s sc=%d mode=%d): C23 status=%d, Go err=%v (wantSt=%d)",
				i, v.op, v.a, v.b, v.outSc, v.mode, cSt, goErr, wantSt)
		}
		if cSt == 0 && (cHi != goRes.Hi || cLo != goRes.Lo || cSc != goRes.Scale) {
			t.Fatalf("case %d (op=%d a=%s b=%s sc=%d mode=%d): C23=(%d,%d,sc=%d) != Go=(%d,%d,sc=%d)",
				i, v.op, v.a, v.b, v.outSc, v.mode, cHi, cLo, cSc, goRes.Hi, goRes.Lo, goRes.Scale)
		}
	}
	t.Logf("verified %d Go<->C23(ftlc -O3) decimal/COMP-3/zoned vectors with 0 mismatches & 6/6 allocates:null", len(vecs))
}
