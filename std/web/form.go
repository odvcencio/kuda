package web

import (
	"fmt"
	"html"
	"io"
	"math/big"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// SuspenseChunk pairs a placeholder slot ID with its streamed replacement subtree.
type SuspenseChunk struct {
	SlotID  string
	Content Node
}

var safeSlotIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// RenderStream performs out-of-order streaming Suspense SSR:
//  1. writes shell immediately (with fallback placeholders),
//  2. streams each chunk inside a declarative `<template data-kd-slot="...">`,
//  3. when nonce is non-empty, appends a CSP-nonce-bound swap `<script>` using
//     Trusted-Types-safe `replaceChildren(tpl.content.cloneNode(true))`
//     (zero `innerHTML`, zero `eval`). When nonce is empty, strictly zero `<script>`
//     tags are emitted.
func RenderStream(w io.Writer, shell Node, chunks []SuspenseChunk, nonce ScriptNonce) error {
	if err := RenderHTML(w, shell); err != nil {
		return err
	}
	for _, ch := range chunks {
		if !safeSlotIDRe.MatchString(ch.SlotID) {
			return fmt.Errorf("web: invalid suspense slot ID %q", ch.SlotID)
		}
		if _, err := fmt.Fprintf(w, `<template data-kd-slot="%s">`, html.EscapeString(ch.SlotID)); err != nil {
			return err
		}
		if err := RenderHTML(w, ch.Content); err != nil {
			return err
		}
		if _, err := io.WriteString(w, "</template>"); err != nil {
			return err
		}
		if nonce.val != "" {
			swapJS := fmt.Sprintf(
				`(()=>{const t=document.querySelector('template[data-kd-slot="%s"]');const m=document.querySelector('[data-kd-slot-target="%s"]');if(t&&m){m.replaceChildren(t.content.cloneNode(true));t.remove();}})();`,
				ch.SlotID, ch.SlotID,
			)
			if _, err := fmt.Fprintf(w, `<script nonce="%s">%s</script>`, html.EscapeString(nonce.val), escapeInlineScript(swapJS)); err != nil {
				return err
			}
		}
	}
	return nil
}

// FieldKind identifies the typed decoder for a FormSchema rule.
type FieldKind uint8

const (
	FieldText FieldKind = iota + 1
	FieldInt
	FieldDec128
	FieldEnum
	FieldBool
)

// FieldRule declares typed parsing and validation bounds for one form field.
type FieldRule struct {
	Name      string
	Label     string
	Type      string // Optional HTML input type override for FieldProps.
	Kind      FieldKind
	Required  bool
	MinLen    int
	MaxLen    int
	HasMinInt bool
	MinInt    int64
	HasMaxInt bool
	MaxInt    int64
	DecScale  int // Maximum fractional decimal digits for FieldDec128 (defaults to 2).
	HasMinDec bool
	MinDec    string // Canonical decimal string bound, e.g. "0.00".
	HasMaxDec bool
	MaxDec    string // Canonical decimal string bound, e.g. "10000.00".
	Enum      []string
}

// FormSchema defines a typed form decoder + validator with optional CSRF binding.
type FormSchema struct {
	Name        string
	RequireCSRF bool
	CSRFManager *CSRFManager
	Fields      []FieldRule
}

// DecodedForm holds strongly typed parsed values alongside accessible field errors.
type DecodedForm struct {
	OK        bool
	Values    map[string]string
	Ints      map[string]int64
	DecScaled map[string]*big.Int
	Bools     map[string]bool
	Errors    map[string]string
	CSRFError string
}

// DecodeAndValidate decodes url.Values against fs, checking CSRF tokens, required
// fields, UTF-8 length limits, exact int64/dec128 bounds, and enum allowlists.
func (fs *FormSchema) DecodeAndValidate(sessionID string, vals url.Values) DecodedForm {
	res := DecodedForm{
		OK:        true,
		Values:    make(map[string]string, len(fs.Fields)),
		Ints:      make(map[string]int64),
		DecScaled: make(map[string]*big.Int),
		Bools:     make(map[string]bool),
		Errors:    make(map[string]string),
	}
	if fs == nil {
		return res
	}
	if fs.RequireCSRF {
		tok := vals.Get(CSRFInputName)
		if fs.CSRFManager == nil || !fs.CSRFManager.Verify(sessionID, tok) {
			res.OK = false
			res.CSRFError = "invalid or missing CSRF token"
			res.Errors[CSRFInputName] = res.CSRFError
		}
	}

	for _, rule := range fs.Fields {
		raw := strings.TrimSpace(vals.Get(rule.Name))
		res.Values[rule.Name] = raw
		label := rule.Label
		if label == "" {
			label = rule.Name
		}

		kind := rule.Kind
		if kind == 0 {
			kind = FieldText
		}
		if kind == FieldBool {
			b := raw == "true" || raw == "on" || raw == "1"
			res.Bools[rule.Name] = b
			if rule.Required && !b {
				res.Errors[rule.Name] = label + " is required"
				res.OK = false
			}
			continue
		}

		if raw == "" {
			if rule.Required {
				res.Errors[rule.Name] = label + " is required"
				res.OK = false
			}
			continue
		}

		switch kind {
		case FieldText:
			n := utf8.RuneCountInString(raw)
			if rule.MinLen > 0 && n < rule.MinLen {
				res.Errors[rule.Name] = fmt.Sprintf("%s must be at least %d characters", label, rule.MinLen)
				res.OK = false
			} else if rule.MaxLen > 0 && n > rule.MaxLen {
				res.Errors[rule.Name] = fmt.Sprintf("%s must be at most %d characters", label, rule.MaxLen)
				res.OK = false
			}

		case FieldInt:
			v, err := strconv.ParseInt(raw, 10, 64)
			if err != nil {
				res.Errors[rule.Name] = fmt.Sprintf("%s must be a valid integer", label)
				res.OK = false
				continue
			}
			if rule.HasMinInt && v < rule.MinInt {
				res.Errors[rule.Name] = fmt.Sprintf("%s must be >= %d", label, rule.MinInt)
				res.OK = false
				continue
			}
			if rule.HasMaxInt && v > rule.MaxInt {
				res.Errors[rule.Name] = fmt.Sprintf("%s must be <= %d", label, rule.MaxInt)
				res.OK = false
				continue
			}
			res.Ints[rule.Name] = v

		case FieldDec128:
			scale := rule.DecScale
			if scale <= 0 {
				scale = 2
			}
			scaled, err := parseScaledDecimal(raw, scale)
			if err != nil {
				res.Errors[rule.Name] = fmt.Sprintf("%s must be a valid decimal (max %d places)", label, scale)
				res.OK = false
				continue
			}
			if rule.HasMinDec {
				lo, err := parseScaledDecimal(rule.MinDec, scale)
				if err != nil || scaled.Cmp(lo) < 0 {
					res.Errors[rule.Name] = fmt.Sprintf("%s must be >= %s", label, rule.MinDec)
					res.OK = false
					continue
				}
			}
			if rule.HasMaxDec {
				hi, err := parseScaledDecimal(rule.MaxDec, scale)
				if err != nil || scaled.Cmp(hi) > 0 {
					res.Errors[rule.Name] = fmt.Sprintf("%s must be <= %s", label, rule.MaxDec)
					res.OK = false
					continue
				}
			}
			res.DecScaled[rule.Name] = scaled

		case FieldEnum:
			allowed := false
			for _, opt := range rule.Enum {
				if raw == opt {
					allowed = true
					break
				}
			}
			if !allowed {
				res.Errors[rule.Name] = fmt.Sprintf("%s must be one of: %s", label, strings.Join(rule.Enum, ", "))
				res.OK = false
			}
		}
	}
	return res
}

// FieldProps builds an accessible FormFieldSpec bound to df's prior value and error.
func (fs *FormSchema) FieldProps(name string, df DecodedForm) FormFieldSpec {
	var rule FieldRule
	for _, r := range fs.Fields {
		if r.Name == name {
			rule = r
			break
		}
	}
	label := rule.Label
	if label == "" {
		label = name
	}
	typ := rule.Type
	if typ == "" {
		switch rule.Kind {
		case FieldInt:
			typ = "number"
		case FieldEnum:
			typ = "select"
		case FieldBool:
			typ = "checkbox"
		default:
			typ = "text"
		}
	}
	return FormFieldSpec{
		ID:       "field-" + name,
		Name:     name,
		Label:    label,
		Type:     typ,
		Value:    df.Values[name],
		Error:    df.Errors[name],
		Required: rule.Required,
		Options:  rule.Enum,
	}
}

var decimalRe = regexp.MustCompile(`^([+-])?([0-9]+)(?:\.([0-9]+))?$`)

func parseScaledDecimal(s string, scale int) (*big.Int, error) {
	m := decimalRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return nil, fmt.Errorf("invalid decimal %q", s)
	}
	sign := m[1]
	whole := m[2]
	frac := m[3]
	if len(frac) > scale {
		return nil, fmt.Errorf("decimal precision %d exceeds scale %d", len(frac), scale)
	}
	padded := frac + strings.Repeat("0", scale-len(frac))
	digits := whole + padded
	val, ok := new(big.Int).SetString(digits, 10)
	if !ok {
		return nil, fmt.Errorf("parse decimal %q failed", s)
	}
	if sign == "-" {
		val.Neg(val)
	}
	return val, nil
}
