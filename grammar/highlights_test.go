package grammar

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	gts "github.com/odvcencio/gotreesitter"
)

const fullV0110Sample = `pkg demo.highlights

import std.math as m

/* block comment */
// line comment
const LIMIT: usize = 64

@wire(size = 8, align = 4)
linear struct Packet {
    hdr: u32le,
    len: u32,
}

enum State: u8 {
    Idle,
    Active(u32),
}

trait Read {
    func read(self: &Self, buf: []mut u8) -> usize
}

impl Read for Packet {
    func read(self: &Packet, buf: []mut u8) -> usize {
        return self.len as usize
    }
}

capability Runner {
    exec_cmd(cmd: str) -> !i32
}

@realtime
@deterministic
func Compute<T, const N: usize>(x: i128, y: u128, ch: chan<u32>, d: Duration, b: Bytes) -> i64 uses /proc:exec, /clock:ro {
    let banner = """
        hello kuda
    """
    let _ = banner;
    let (a, c) = (1u32, 2u32);
    var s: u32 = a + c;
    guard x >= 0i128 else {
        return -1;
    }
    errdefer {
        s = 0u32;
    }
    let inc = |v: u32| v + 1u32;
    let _z = inc(s);
    let _st = State.Idle;
    let _d = .Active;
    let _ok = true;
    let _no = false;
    let _n = none;
    let _t: Duration = 10ms;
    let _sz: Bytes = 64KiB;
    let _w: u128 = y;
    let _v: vec4f = vec4f(0.0f32);
    let _a: Arena;
    let _q = m.sin(1.0);
    alt {
        v = <-ch => {
            s = v
        }
        timeout(10ms) => {
            s = 0u32
        }
    }
    par {
        s = s + 1u32
    }
    return s as i64
}
`

func TestHighlightsAndTagsCompileAndCaptureV0110(t *testing.T) {
	lang, err := Language()
	if err != nil {
		t.Fatalf("Language(): %v", err)
	}
	if _, err := gts.NewQuery(HighlightQuery(), lang); err != nil {
		t.Fatalf("HighlightQuery failed to compile: %v", err)
	}
	tq, err := gts.NewQuery(TagsQuery(), lang)
	if err != nil {
		t.Fatalf("TagsQuery failed to compile: %v", err)
	}

	hl, err := gts.NewHighlighter(lang, HighlightQuery())
	if err != nil {
		t.Fatalf("NewHighlighter: %v", err)
	}
	src := []byte(fullV0110Sample)
	ranges := hl.Highlight(src)
	if len(ranges) == 0 {
		t.Fatal("expected non-empty highlight ranges")
	}

	byCapture := make(map[string]map[string]bool)
	for _, r := range ranges {
		txt := string(src[r.StartByte:r.EndByte])
		if byCapture[r.Capture] == nil {
			byCapture[r.Capture] = make(map[string]bool)
		}
		byCapture[r.Capture][txt] = true
	}

	wantCaptures := []struct {
		capture string
		token   string
	}{
		{"comment", "// line comment"},
		{"comment", "/* block comment */"},
		{"keyword", "pkg"},
		{"keyword", "import"},
		{"keyword.modifier", "linear"},
		{"keyword.modifier", "mut"},
		{"keyword", "trait"},
		{"keyword", "impl"},
		{"keyword", "capability"},
		{"keyword", "guard"},
		{"keyword", "errdefer"},
		{"keyword", "par"},
		{"keyword", "alt"},
		{"keyword", "timeout"},
		{"keyword", "uses"},
		{"keyword", "func"},
		{"namespace", "m"},
		{"constant", "LIMIT"},
		{"type.definition", "Packet"},
		{"type.definition", "State"},
		{"type.definition", "Read"},
		{"type.definition", "Runner"},
		{"type.parameter", "T"},
		{"type.parameter", "N"},
		{"type.builtin", "i128"},
		{"type.builtin", "u128"},
		{"type.builtin", "u32le"},
		{"type.builtin", "Duration"},
		{"type.builtin", "Bytes"},
		{"type.builtin", "vec4f"},
		{"type.builtin", "Arena"},
		{"function", "Compute"},
		{"function.method", "read"},
		{"function.method", "exec_cmd"},
		{"function.call", "sin"},
		{"attribute", "@wire"},
		{"attribute", "@realtime"},
		{"attribute", "@deterministic"},
		{"string.special.path", "/proc"},
		{"keyword.modifier", "exec"},
		{"keyword.modifier", "ro"},
		{"variable.parameter", "v"},
		{"constant", "Idle"},
		{"constant", ".Active"},
		{"boolean", "true"},
		{"boolean", "false"},
		{"constant.builtin", "none"},
		{"number", "10ms"},
		{"number", "64KiB"},
		{"number", "64"},
		{"number.float", "1.0"},
	}
	for _, want := range wantCaptures {
		if !byCapture[want.capture][want.token] {
			t.Errorf("missing capture @%s for %q (got keys=%v)", want.capture, want.token, mapKeys(byCapture[want.capture]))
		}
	}

	// Verify multiline string captured as @string.
	foundMulti := false
	for tok := range byCapture["string"] {
		if strings.Contains(tok, "hello kuda") {
			foundMulti = true
			break
		}
	}
	if !foundMulti {
		t.Errorf("expected multiline string captured as @string, got %v", mapKeys(byCapture["string"]))
	}

	// Verify TagsQuery matches declarations across structs, traits, impl methods, capabilities, consts, and functions.
	parser := gts.NewParser(lang)
	tree, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	defer tree.Release()
	tagDefs := make(map[string]map[string]bool)
	for _, m := range tq.Execute(tree) {
		var name, defKind string
		for _, c := range m.Captures {
			if c.Name == "name" {
				name = string(src[c.Node.StartByte():c.Node.EndByte()])
			} else if strings.HasPrefix(c.Name, "definition.") {
				defKind = c.Name
			}
		}
		if name != "" && defKind != "" {
			if tagDefs[defKind] == nil {
				tagDefs[defKind] = make(map[string]bool)
			}
			tagDefs[defKind][name] = true
		}
	}
	for _, want := range []struct{ kind, name string }{
		{"definition.constant", "LIMIT"},
		{"definition.class", "Packet"},
		{"definition.class", "State"},
		{"definition.interface", "Read"},
		{"definition.interface", "Runner"},
		{"definition.method", "read"},
		{"definition.method", "exec_cmd"},
		{"definition.function", "Compute"},
	} {
		if !tagDefs[want.kind][want.name] {
			t.Errorf("tags.scm missing @%s %q (got %v)", want.kind, want.name, mapKeys(tagDefs[want.kind]))
		}
	}
}

func TestHighlightsCoversAllGrammarKeywords(t *testing.T) {
	raw, err := os.ReadFile("grammar.go")
	if err != nil {
		t.Fatalf("read grammar.go: %v", err)
	}
	re := regexp.MustCompile(`gg\.Str\("([a-zA-Z_][a-zA-Z0-9_]*)"\)`)
	skip := map[string]bool{
		"_":    true,
		"true": true, "false": true, "null": true, "none": true,
		"ro": true, "wo": true, "rw": true, "ctl": true, "stat": true, "exec": true,
		"void": true, "bool": true, "u8": true, "u16": true, "u32": true, "u64": true, "u128": true, "usize": true,
		"i8": true, "i16": true, "i32": true, "i64": true, "i128": true, "isize": true, "f32": true, "f64": true,
		"u16le": true, "u32le": true, "u64le": true, "i16le": true, "i32le": true, "i64le": true,
		"u16be": true, "u32be": true, "u64be": true, "i16be": true, "i32be": true, "i64be": true,
		"str": true, "any": true, "Duration": true, "Bytes": true, "Money": true,
		"vec4f": true, "vec4i": true, "vec16u8": true, "mat4f": true, "Fid": true, "Arena": true,
	}
	hl := HighlightQuery()
	for _, m := range re.FindAllStringSubmatch(string(raw), -1) {
		kw := m[1]
		if skip[kw] {
			continue
		}
		if !strings.Contains(hl, `"`+kw+`"`) {
			t.Errorf("grammar keyword %q missing from grammar/highlights.scm", kw)
		}
	}
}

func TestVSCodeTextMateGrammarsV0110(t *testing.T) {
	checkFile := func(rel string, forbid []string, require []string) {
		t.Helper()
		p := filepath.Join("..", rel)
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("%s invalid JSON: %v", rel, err)
		}
		text := string(raw)
		for _, bad := range forbid {
			if strings.Contains(text, bad) {
				t.Errorf("%s contains obsolete token %q", rel, bad)
			}
		}
		for _, req := range require {
			if !strings.Contains(text, req) {
				t.Errorf("%s missing required v0.11.0 token %q", rel, req)
			}
		}
	}

	checkFile("editors/vscode/syntaxes/kuda.tmLanguage.json",
		[]string{"|pub|", "|fn|"},
		[]string{
			"string.quoted.triple.kuda",
			"func", "guard", "errdefer", "trait", "impl", "linear", "capability", "timeout",
			"unit", "integration", "e2e", "table", "property", "before", "after", "each", "all",
			"given", "when", "then", "expect", "reject", "matches",
			"i128", "u128", "Vec", "Mask", "ArrayVec", "Ring", "BitSet", "SmallVec", "Grant", "ErrorTrace",
			"exec", "\\\\?\\\\?",
		},
	)
	checkFile("editors/vscode/syntaxes/kdm.tmLanguage.json",
		[]string{"|pub|", "|fn|"},
		[]string{"func", "exec", "i128", "u128"},
	)

	// Ensure triple-quote rule precedes regular double-quote string rule in kuda.tmLanguage.json.
	kudaRaw, _ := os.ReadFile(filepath.Join("..", "editors/vscode/syntaxes/kuda.tmLanguage.json"))
	tripleIdx := strings.Index(string(kudaRaw), "string.quoted.triple.kuda")
	doubleIdx := strings.Index(string(kudaRaw), "string.quoted.double.kuda")
	if tripleIdx < 0 || doubleIdx < 0 || tripleIdx >= doubleIdx {
		t.Fatalf("triple-quote rule (%d) must precede double-quote rule (%d)", tripleIdx, doubleIdx)
	}
}

func mapKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
