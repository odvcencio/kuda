package frontend

import (
	"html"
	"path/filepath"
	"regexp"
	"testing"
)

var spanTagRe = regexp.MustCompile(`<span class="[^"]*">|</span>`)

func stripHighlightHTML(s string) string {
	return html.UnescapeString(spanTagRe.ReplaceAllString(s, ""))
}

func TestHighlightSpansAndHTMLV0110RoundTrip(t *testing.T) {
	const src = `pkg demo.highlight

/* block comment */
// line comment
@wire(size = 8, align = 4)
linear struct PacketHeader {
    magic: u32le,
    len: u32,
}

enum Status: u8 {
    Ok,
    Invalid,
}

capability ReadSamples {
    read(dst: []mut u8) -> !usize
}

func Process<T, const N: usize>(buf: ArrayVec<T, N>, v: Vec<f32, 4>, gain: f32) -> Status uses /samples/pcm:rw, /proc:exec {
    let banner = """
        kuda v0.11.0
    """
    let raw = b"KD\x00\x01"
    let _ = banner
    let _ = raw
    let _t: Duration = 10ms
    let _sz: Bytes = 64KiB
    let scale = |s: f32| s * gain
    let _y = scale(2.0f32)
    guard buf.len > 0u32 else {
        return .Invalid
    }
    let _ok = true
    let _n = none
    return Status.Ok
}
`
	for _, tc := range []struct {
		name string
		opts HighlightOptions
	}{
		{name: "embedded", opts: HighlightOptions{}},
		{name: "on_disk_grammar_and_query", opts: HighlightOptions{
			GrammarBlobPath: filepath.Join("..", "grammar", "kuda.bin"),
			QueryPath:       filepath.Join("..", "grammar", "highlights.scm"),
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spans, err := HighlightSpans([]byte(src), tc.opts)
			if err != nil {
				t.Fatalf("HighlightSpans: %v", err)
			}
			if len(spans) == 0 {
				t.Fatal("expected non-empty spans")
			}

			// Verify strict ordering and non-overlap.
			byClassText := make(map[string]map[string]bool)
			for i, sp := range spans {
				if sp.Start >= sp.End || int(sp.End) > len(src) {
					t.Fatalf("invalid span bounds at %d: %+v (len=%d)", i, sp, len(src))
				}
				if i > 0 && sp.Start < spans[i-1].End {
					t.Fatalf("overlapping spans at %d: prev=%+v cur=%+v", i, spans[i-1], sp)
				}
				if i > 0 && spans[i-1].End == sp.Start && spans[i-1].Class == sp.Class {
					t.Fatalf("uncoalesced adjacent spans at %d: prev=%+v cur=%+v", i, spans[i-1], sp)
				}
				txt := src[sp.Start:sp.End]
				if byClassText[sp.Class] == nil {
					byClassText[sp.Class] = make(map[string]bool)
				}
				byClassText[sp.Class][txt] = true
			}

			want := []struct {
				class string
				text  string
			}{
				{"tk-at", "@wire"},
				{"tk-ty", "u32le"},
				{"tk-ty", "PacketHeader"},
				{"tk-ty", "ArrayVec"},
				{"tk-ty", "Vec"},
				{"tk-ty", "ReadSamples"},
				{"tk-fn", "Process"},
				{"tk-fn", "read"},
				{"tk-fn", "scale"},
				{"tk-kw", "guard"},
				{"tk-kw", "capability"},
				{"tk-mod", "linear"},
				{"tk-mod", "mut"},
				{"tk-mod", "rw"},
				{"tk-mod", "exec"},
				{"tk-path", "/samples/pcm"},
				{"tk-path", "/proc"},
				{"tk-str", `b"KD\x00\x01"`},
				{"tk-num", "10ms"},
				{"tk-num", "64KiB"},
				{"tk-bool", "true"},
				{"tk-const", "none"},
				{"tk-const", ".Invalid"},
				{"tk-com", "// line comment"},
				{"tk-com", "/* block comment */"},
			}
			for _, w := range want {
				if !byClassText[w.class][w.text] {
					t.Errorf("missing span class=%s text=%q", w.class, w.text)
				}
			}

			out, err := HighlightHTML([]byte(src), tc.opts)
			if err != nil {
				t.Fatalf("HighlightHTML: %v", err)
			}
			if got := stripHighlightHTML(out); got != src {
				t.Fatalf("HTML round-trip mismatch:\ngot len=%d want len=%d", len(got), len(src))
			}
		})
	}
}

func TestHighlightHTMLXSSEscaping(t *testing.T) {
	const src = `pkg xss
// <script>alert(1)</script> & "quoted" 'single'
func f() -> str {
    return "<script>alert(1)</script> & 'x'"
}
`
	out, err := HighlightHTML([]byte(src), HighlightOptions{})
	if err != nil {
		t.Fatalf("HighlightHTML: %v", err)
	}
	if regexp.MustCompile(`<script>`).MatchString(out) {
		t.Fatalf("unescaped <script> found in HTML output: %s", out)
	}
	if got := stripHighlightHTML(out); got != src {
		t.Fatalf("round-trip mismatch after XSS escaping:\ngot:  %q\nwant: %q", got, src)
	}
}

func TestCaptureClass(t *testing.T) {
	cases := map[string]string{
		"comment":             "tk-com",
		"keyword":             "tk-kw",
		"keyword.modifier":    "tk-mod",
		"keyword.control":     "tk-kw",
		"type":                "tk-ty",
		"type.builtin":        "tk-ty",
		"type.definition":     "tk-ty",
		"type.parameter":      "tk-ty",
		"type.custom":         "tk-ty",
		"function":            "tk-fn",
		"function.call":       "tk-fn",
		"function.method":     "tk-fn",
		"function.special":    "tk-fn",
		"attribute":           "tk-at",
		"string.special.path": "tk-path",
		"string.special":      "tk-str",
		"constant":            "tk-const",
		"constant.builtin":    "tk-const",
		"boolean":             "tk-bool",
		"string":              "tk-str",
		"number":              "tk-num",
		"number.float":        "tk-num",
		"number.hex":          "tk-num",
		"property":            "tk-prop",
		"variable.parameter":  "tk-param",
		"namespace":           "tk-ns",
		"unknown.capture":     "",
	}
	for capName, want := range cases {
		if got := CaptureClass(capName); got != want {
			t.Errorf("CaptureClass(%q) = %q, want %q", capName, got, want)
		}
	}
}
