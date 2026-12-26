package web

import (
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"net/http"
	"regexp"
	"strings"
)

// SafeHTML is a branded string guaranteed to have been produced via HTML escaping
// or Kuda's typed SSR renderer (no raw unescaped string constructor is exposed).
type SafeHTML struct {
	raw string
}

// String returns the verified safe HTML markup.
func (s SafeHTML) String() string { return s.raw }

// EscapeAsSafeHTML wraps plain text as HTML-escaped SafeHTML.
func EscapeAsSafeHTML(text string) SafeHTML {
	return SafeHTML{raw: html.EscapeString(text)}
}

// RenderSafeHTML renders a typed Node tree through RenderHTML into a SafeHTML value.
func RenderSafeHTML(n Node) (SafeHTML, error) {
	out, err := RenderHTMLString(n)
	if err != nil {
		return SafeHTML{}, err
	}
	return SafeHTML{raw: out}, nil
}

// CheckedURL is a branded URL validated by SafeURL against javascript:, vbscript:,
// data:, file:, and control-character scheme obfuscation attacks.
// (Note: the existing exported SafeURL function in ssr.go is preserved unchanged.)
type CheckedURL struct {
	raw string
}

// String returns the validated URL string.
func (u CheckedURL) String() string { return u.raw }

// ParseSafeURL validates raw via SafeURL and returns a branded CheckedURL on success.
func ParseSafeURL(raw string) (CheckedURL, bool) {
	safe, ok := SafeURL(raw)
	if !ok {
		return CheckedURL{}, false
	}
	return CheckedURL{raw: safe}, true
}

// SafeCSSValue is a branded CSS property value verified free of breakout,
// expression(), @import, behavior:, javascript:, and </style tokens.
type SafeCSSValue struct {
	raw string
}

// String returns the validated CSS value.
func (v SafeCSSValue) String() string { return v.raw }

// NewSafeCSSValue validates raw and returns a branded SafeCSSValue.
func NewSafeCSSValue(raw string) (SafeCSSValue, error) {
	if !isSafeCSSValue(raw) {
		return SafeCSSValue{}, fmt.Errorf("web: unsafe CSS value %q", raw)
	}
	return SafeCSSValue{raw: strings.TrimSpace(raw)}, nil
}

// ScriptNonce is a 128-bit cryptographically random CSP Level 3 nonce.
type ScriptNonce struct {
	val string
}

// String returns the raw base64 nonce value (without the `nonce-` prefix).
func (n ScriptNonce) String() string { return n.val }

// NewCSPNonce mints a fresh 128-bit random CSP Level 3 nonce via crypto/rand.
func NewCSPNonce() (ScriptNonce, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return ScriptNonce{}, fmt.Errorf("web: mint CSP nonce: %w", err)
	}
	return ScriptNonce{val: base64.RawStdEncoding.EncodeToString(raw[:])}, nil
}

// CSPPolicy models a strict CSP Level 3 policy with Trusted Types enforcement.
type CSPPolicy struct {
	DefaultSrc             string
	ScriptSrc              []string
	StyleSrc               []string
	ImgSrc                 []string
	FontSrc                []string
	ConnectSrc             []string
	ObjectSrc              string
	BaseURI                string
	FrameAncestors         string
	FormAction             string
	RequireTrustedTypesFor string
	Nonce                  ScriptNonce
}

// DefaultCSPPolicy returns Kuda's strict nonce-based CSP Level 3 policy with
// `'strict-dynamic'`, `'wasm-unsafe-eval'`, and Trusted Types enforcement.
func DefaultCSPPolicy(nonce ScriptNonce) CSPPolicy {
	scriptSrc := []string{"'wasm-unsafe-eval'"}
	styleSrc := []string{"'self'"}
	if nonce.val != "" {
		scriptSrc = []string{"'nonce-" + nonce.val + "'", "'strict-dynamic'", "'wasm-unsafe-eval'"}
		styleSrc = []string{"'self'", "'nonce-" + nonce.val + "'"}
	} else {
		scriptSrc = []string{"'none'"}
	}
	return CSPPolicy{
		DefaultSrc:             "'self'",
		ScriptSrc:              scriptSrc,
		StyleSrc:               styleSrc,
		ObjectSrc:              "'none'",
		BaseURI:                "'none'",
		FrameAncestors:         "'none'",
		FormAction:             "'self'",
		RequireTrustedTypesFor: "'script'",
		Nonce:                  nonce,
	}
}

// HeaderValue serializes p into a single CR/LF-free Content-Security-Policy header.
func (p CSPPolicy) HeaderValue() string {
	var parts []string
	addScalar := func(name, val string) {
		val = sanitizeHeaderVal(val)
		if val != "" {
			parts = append(parts, name+" "+val)
		}
	}
	addList := func(name string, vals []string) {
		var clean []string
		for _, v := range vals {
			v = sanitizeHeaderVal(v)
			if v != "" {
				clean = append(clean, v)
			}
		}
		if len(clean) > 0 {
			parts = append(parts, name+" "+strings.Join(clean, " "))
		}
	}
	addScalar("default-src", p.DefaultSrc)
	addList("script-src", p.ScriptSrc)
	addList("style-src", p.StyleSrc)
	addList("img-src", p.ImgSrc)
	addList("font-src", p.FontSrc)
	addList("connect-src", p.ConnectSrc)
	addScalar("object-src", p.ObjectSrc)
	addScalar("base-uri", p.BaseURI)
	addScalar("frame-ancestors", p.FrameAncestors)
	addScalar("form-action", p.FormAction)
	addScalar("require-trusted-types-for", p.RequireTrustedTypesFor)
	return strings.Join(parts, "; ")
}

// SecurityHeaders configures enterprise browser defense-in-depth HTTP headers.
type SecurityHeaders struct {
	CSP               CSPPolicy
	ContentTypeOpts   string
	ReferrerPolicy    string
	COOP              string
	COEP              string
	PermissionsPolicy string
	HSTS              string
}

// DefaultSecurityHeaders returns strict CSP Level 3, nosniff, Referrer-Policy,
// COOP/COEP cross-origin isolation, Permissions-Policy, and HSTS defaults.
func DefaultSecurityHeaders(nonce ScriptNonce) SecurityHeaders {
	return SecurityHeaders{
		CSP:               DefaultCSPPolicy(nonce),
		ContentTypeOpts:   "nosniff",
		ReferrerPolicy:    "strict-origin-when-cross-origin",
		COOP:              "same-origin",
		COEP:              "require-corp",
		PermissionsPolicy: "camera=(), microphone=(), geolocation=()",
		HSTS:              "max-age=31536000; includeSubDomains",
	}
}

// Apply writes all configured defense-in-depth headers onto hdr.
func (h SecurityHeaders) Apply(hdr http.Header) {
	if hdr == nil {
		return
	}
	if v := h.CSP.HeaderValue(); v != "" {
		hdr.Set("Content-Security-Policy", v)
	}
	set := func(k, v string) {
		v = sanitizeHeaderVal(v)
		if v != "" {
			hdr.Set(k, v)
		}
	}
	set("X-Content-Type-Options", h.ContentTypeOpts)
	set("Referrer-Policy", h.ReferrerPolicy)
	set("Cross-Origin-Opener-Policy", h.COOP)
	set("Cross-Origin-Embedder-Policy", h.COEP)
	set("Permissions-Policy", h.PermissionsPolicy)
	set("Strict-Transport-Security", h.HSTS)
}

func sanitizeHeaderVal(s string) string {
	return strings.TrimSpace(strings.NewReplacer("\r", "", "\n", "", "\x00", "").Replace(s))
}

// SubresourceIntegrity computes a W3C SRI `sha384-<base64>` digest for data.
func SubresourceIntegrity(data []byte) string {
	sum := sha512.Sum384(data)
	return "sha384-" + base64.StdEncoding.EncodeToString(sum[:])
}

// SecurityHeadersMiddleware wraps next with fresh per-request CSP Level 3 nonces
// and enterprise security headers attached to both req.Nonce and resp.Headers.
func SecurityHeadersMiddleware(next HandlerFunc, customize func(*SecurityHeaders)) HandlerFunc {
	return func(req *Request, resp *Response) error {
		nonce, err := NewCSPNonce()
		if err != nil {
			return err
		}
		req.Nonce = nonce
		sec := DefaultSecurityHeaders(nonce)
		if customize != nil {
			customize(&sec)
		}
		sec.Apply(resp.Headers)
		return next(req, resp)
	}
}

// ApplySecurityHeaders enables automatic per-request CSP Level 3 nonce minting
// and enterprise defense-in-depth response headers on every route dispatched by r.
func (r *Router) ApplySecurityHeaders(customize ...func(*SecurityHeaders)) {
	r.autoSecurityHeaders = true
	if len(customize) > 0 {
		r.securityCustomizer = customize[0]
	} else {
		r.securityCustomizer = nil
	}
}

var (
	inlineCloseScriptRe = regexp.MustCompile(`(?i)</script`)
	inlineCloseStyleRe  = regexp.MustCompile(`(?i)</style`)
	inlineHTMLCommentRe = regexp.MustCompile(`<!--`)
)

// escapeInlineScript neutralizes case-varied `</script` and `<!--` breakout vectors.
func escapeInlineScript(js string) string {
	out := inlineCloseScriptRe.ReplaceAllString(js, `<\/script`)
	out = inlineHTMLCommentRe.ReplaceAllString(out, `\x3c!--`)
	return out
}

// escapeInlineStyle neutralizes case-varied `</style` breakout vectors.
func escapeInlineStyle(css string) string {
	return inlineCloseStyleRe.ReplaceAllString(css, `<\/style`)
}

// ErrUnsafeCSS is returned by CSS sanitizers on disallowed constructs.
var ErrUnsafeCSS = errors.New("web: unsafe CSS construct")
