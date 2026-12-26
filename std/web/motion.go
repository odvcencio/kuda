package web

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// SpringPreset defines a deterministic damped-harmonic spring lowered to pure
// CSS `linear(...)` easing (zero imperative JavaScript animation loops).
type SpringPreset struct {
	Name      string
	Mass      float64
	Stiffness float64
	Damping   float64
	Property  string // CSS property to transition (defaults to "transform, opacity").
}

// Built-in GoSX-aligned declarative motion presets.
var (
	MotionCrisp  = SpringPreset{Name: "crisp", Mass: 1, Stiffness: 320, Damping: 26}
	MotionSmooth = SpringPreset{Name: "smooth", Mass: 1, Stiffness: 170, Damping: 22}
	MotionSnappy = SpringPreset{Name: "snappy", Mass: 0.8, Stiffness: 420, Damping: 28}
	MotionGentle = SpringPreset{Name: "gentle", Mass: 1.2, Stiffness: 120, Damping: 20}
)

const springDT = 1.0 / 240.0

// DurationMS computes the analytic settle-time upper bound in milliseconds
// (matching GoSX's spring physics formula), capped at 10,000 ms.
func (s SpringPreset) DurationMS() int {
	p := s.normalized()
	omega0 := math.Sqrt(p.Stiffness / p.Mass)
	zeta := p.Damping / (2.0 * math.Sqrt(p.Stiffness*p.Mass))
	const tol = 1e-3
	const safety = 1.4
	var rate float64
	if zeta < 1.0 {
		rate = zeta * omega0
	} else {
		rate = omega0 * (zeta - math.Sqrt(zeta*zeta-1.0))
	}
	if rate <= 0 || math.IsNaN(rate) {
		return 10000
	}
	negLnTol := -math.Log(tol)
	var dur float64
	if zeta < 1.0 {
		dur = safety * (negLnTol / rate)
	} else {
		t0 := negLnTol / rate
		dur = safety * (negLnTol + math.Log(1.0+rate*t0)) / rate
	}
	if dur > 10.0 || math.IsNaN(dur) {
		dur = 10.0
	}
	ms := int(math.Ceil(dur * 1000.0))
	if ms < 1 {
		return 1
	}
	return ms
}

// LinearEasing samples the spring trajectory into a CSS `linear(...)` timing
// function with samples stops (pure CSS, zero runtime JS).
func (s SpringPreset) LinearEasing(samples int) string {
	if samples < 4 {
		samples = 16
	}
	if samples > 64 {
		samples = 64
	}
	p := s.normalized()
	durSec := float64(s.DurationMS()) / 1000.0
	var b strings.Builder
	b.WriteString("linear(")
	for i := 0; i <= samples; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		t := durSec * (float64(i) / float64(samples))
		v := springValue(p, 0.0, 1.0, t, durSec)
		b.WriteString(strconv.FormatFloat(v, 'f', 4, 64))
	}
	b.WriteByte(')')
	return b.String()
}

// TransitionCSS returns the CSS `transition` declaration value for s.
func (s SpringPreset) TransitionCSS() (string, error) {
	prop := strings.TrimSpace(s.Property)
	if prop == "" {
		prop = "transform, opacity"
	}
	if !isSafeCSSValue(prop) {
		return "", fmt.Errorf("%w: unsafe motion property %q", ErrUnsafeCSS, prop)
	}
	dur := s.DurationMS()
	ease := s.LinearEasing(16)
	var out []string
	for _, p := range strings.Split(prop, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if !isSafeCSSIdent(p) {
			return "", fmt.Errorf("%w: unsafe motion property %q", ErrUnsafeCSS, p)
		}
		out = append(out, fmt.Sprintf("%s %dms %s", p, dur, ease))
	}
	return strings.Join(out, ", "), nil
}

func (s SpringPreset) normalized() SpringPreset {
	if s.Mass <= 0 {
		s.Mass = 1
	}
	if s.Stiffness <= 0 {
		s.Stiffness = 170
	}
	if s.Damping <= 0 {
		s.Damping = 22
	}
	return s
}

func springValue(p SpringPreset, from, to, t, dur float64) float64 {
	if !(t > 0) {
		return from
	}
	if t >= dur {
		return to
	}
	steps := int(t / springDT)
	x := from
	v := 0.0
	for i := 0; i < steps; i++ {
		f := -p.Stiffness*(x-to) - p.Damping*v
		v += (f / p.Mass) * springDT
		x += v * springDT
	}
	return x
}

// ViewTransitionRule emits a scoped StyleRule assigning `view-transition-name`
// safely inside a stylesheet (avoiding inline `style=` attributes under strict CSP).
func ViewTransitionRule(selector, name string) (StyleRule, error) {
	name = strings.TrimSpace(name)
	if !isSafeCSSIdent(name) || strings.EqualFold(name, "none") {
		return StyleRule{}, fmt.Errorf("%w: invalid view-transition-name %q", ErrUnsafeCSS, name)
	}
	return StyleRule{
		Selector: selector,
		Decls:    []StyleDecl{{Prop: "view-transition-name", Value: name}},
	}, nil
}

// ViewTransitionAttr attaches Kuda's declarative view-transition marker attribute.
func ViewTransitionAttr(name string) (Attr, error) {
	name = strings.TrimSpace(name)
	if !isSafeCSSIdent(name) {
		return Attr{}, fmt.Errorf("%w: invalid view-transition identifier %q", ErrUnsafeCSS, name)
	}
	return A("data-kd-view-transition", name), nil
}

// RenderMotionCSS emits declarative CSS motion classes and View Transition rules
// inside `@layer components`, ALWAYS appending `@media (prefers-reduced-motion: reduce)`.
func RenderMotionCSS(presets ...SpringPreset) (string, error) {
	if len(presets) == 0 {
		presets = []SpringPreset{MotionCrisp, MotionSmooth, MotionSnappy, MotionGentle}
	}
	var sb strings.Builder
	sb.WriteString("@layer components{")
	for _, p := range presets {
		name := strings.TrimSpace(p.Name)
		if !isSafeCSSIdent(name) {
			return "", fmt.Errorf("%w: invalid motion preset name %q", ErrUnsafeCSS, p.Name)
		}
		tr, err := p.TransitionCSS()
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&sb, ".kd-motion-%s{transition:%s;}", name, tr)
	}
	sb.WriteString("@media (prefers-reduced-motion:reduce){*,::before,::after,::view-transition-old(*),::view-transition-new(*){animation-duration:0.01ms !important;animation-iteration-count:1 !important;transition-duration:0.01ms !important;scroll-behavior:auto !important;}}")
	sb.WriteByte('}')
	css := sb.String()
	if err := SanitizeCSS(css); err != nil {
		return "", err
	}
	return css, nil
}
