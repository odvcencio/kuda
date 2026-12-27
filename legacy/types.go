// Package legacy implements Kuda's native, agent-verifiable COBOL and Fortran
// porting pipeline (`kuda port cobol` / `kuda port fortran`):
//   - Real CST parsing via standalone `gotreesitter/grammars/cobol` & `gotreesitter/grammars/fortran`
//   - Lowering to clean, human-steerable Kuda source (`@wire`, `Dec128`, `@layout(col_major, base=1)`)
//     plus zero-alloc C23 (`ftlc -std=gnu23 -O3 --facts`)
//   - Machine-readable Agent Porting Plan & Equivalence Contract (`.port-receipt.json`)
//   - Differential Golden Oracle & Property-Shrinking Verifier over 1,000+ edge cases
package legacy

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/odvcencio/kuda/std/decimal"
)

// Language identifies a supported legacy source language.
type Language string

const (
	LanguageCOBOL   Language = "cobol"
	LanguageFortran Language = "fortran"
)

// DetectLanguage infers the legacy language from a filename extension.
func DetectLanguage(filename string) (Language, bool) {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".cob", ".cbl", ".cobol", ".cpy":
		return LanguageCOBOL, true
	case ".f", ".for", ".f77", ".f90", ".f95", ".f03", ".f08":
		return LanguageFortran, true
	default:
		return "", false
	}
}

// ParseLanguage parses a CLI language string ("cobol" or "fortran").
func ParseLanguage(s string) (Language, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "cobol", "cob", "cbl":
		return LanguageCOBOL, true
	case "fortran", "ftn", "f90", "f77":
		return LanguageFortran, true
	default:
		return "", false
	}
}

// PortOptions configures COBOL/Fortran lowering and receipt generation.
type PortOptions struct {
	// PackageName overrides the emitted Kuda `pkg` name (defaults to `legacy.<unit>`).
	PackageName string
	// RoundedMode sets the default COBOL ROUNDED rounding mode (defaults to RoundHalfUp;
	// set to RoundHalfEven for banker's rounding).
	RoundedMode decimal.RoundMode
	// HasRoundedMode explicitly selects RoundedMode (otherwise defaults to RoundHalfUp).
	HasRoundedMode bool
	// WireEncoding sets ASCII vs EBCDIC record encoding for COBOL @wire records.
	WireEncoding decimal.RecordEncoding
	// FTLCPath optionally overrides the ftlc binary path during verification.
	FTLCPath string
}

func (o PortOptions) effectiveRoundMode() decimal.RoundMode {
	if o.HasRoundedMode {
		return o.RoundedMode
	}
	return decimal.RoundHalfUp
}

// PortResult bundles all outputs of `kuda port cobol|fortran`.
type PortResult struct {
	Language   Language     `json:"language"`
	SourceFile string       `json:"source_file"`
	UnitName   string       `json:"unit_name"`
	KudaSource string       `json:"kuda_source"`
	C23Source  string       `json:"c23_source"`
	Receipt    *PortReceipt `json:"receipt"`
	COBOL      *COBOLUnit   `json:"-"`
	Fortran    *FortranUnit `json:"-"`
}

// PortSource dispatches to PortCOBOL or PortFortran based on lang.
func PortSource(lang Language, filename string, src []byte, opts PortOptions) (*PortResult, error) {
	switch lang {
	case LanguageCOBOL:
		return PortCOBOL(filename, src, opts)
	case LanguageFortran:
		return PortFortran(filename, src, opts)
	default:
		return nil, fmt.Errorf("legacy: unsupported language %q (expected cobol or fortran)", lang)
	}
}

// sanitizeIdent turns a COBOL hyphenated name or Fortran uppercase name into a valid
// lowercase Kuda/C23 identifier.
func sanitizeIdent(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "unnamed"
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z':
			b.WriteByte(c + ('a' - 'A'))
		case (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_':
			b.WriteByte(c)
		case c == '-':
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return "unnamed"
	}
	if out[0] >= '0' && out[0] <= '9' {
		out = "v_" + out
	}
	// Avoid Kuda/C23 reserved keywords.
	switch out {
	case "type", "fn", "func", "let", "mut", "var", "pub", "pkg", "module", "import",
		"struct", "enum", "match", "if", "else", "for", "while", "return",
		"fail", "defer", "arena", "rfork", "mount", "bind", "par", "alt",
		"chan", "cap", "const", "extern", "verify", "test", "in", "as",
		"int", "double", "float", "char", "void", "static", "register", "restrict":
		out = "k_" + out
	}
	return out
}

// toPascalCase converts a COBOL/Fortran symbol into a PascalCase Kuda struct name.
func toPascalCase(raw string) string {
	parts := strings.FieldsFunc(strings.ToLower(strings.TrimSpace(raw)), func(r rune) bool {
		return r == '-' || r == '_' || r == ' '
	})
	var b strings.Builder
	for _, p := range parts {
		if p == "" {
			continue
		}
		if p[0] >= 'a' && p[0] <= 'z' {
			b.WriteByte(p[0] - ('a' - 'A'))
			b.WriteString(p[1:])
		} else {
			b.WriteString(p)
		}
	}
	if b.Len() == 0 {
		return "LegacyUnit"
	}
	res := b.String()
	if res[0] >= '0' && res[0] <= '9' {
		res = "R" + res
	}
	return res
}
