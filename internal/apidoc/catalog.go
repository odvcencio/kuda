package apidoc

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/stdlib"
	"github.com/odvcencio/kuda/x"
)

// GuideTopic is one concise, agent-first embedded reference topic.
type GuideTopic struct {
	Name    string `json:"name"`
	Summary string `json:"summary"`
	Body    string `json:"body"`
}

// BuiltinDoc documents one built-in function, scoped intrinsic, or dot-method.
type BuiltinDoc struct {
	Name      string `json:"name"`
	Signature string `json:"signature"`
	Uses      string `json:"uses,omitempty"`
	Summary   string `json:"summary"`
}

// AttrDoc documents one Kuda attribute or compile-time intrinsic.
type AttrDoc struct {
	Name    string `json:"name"`
	Syntax  string `json:"syntax"`
	Summary string `json:"summary"`
}

// SearchHit is one ranked search result returned by Catalog.Search.
type SearchHit struct {
	Kind      string `json:"kind"` // topic | module | symbol | member | builtin | attr | diag
	Name      string `json:"name"`
	Package   string `json:"package,omitempty"`
	Signature string `json:"signature,omitempty"`
	Summary   string `json:"summary,omitempty"`
	Score     int    `json:"score"`
}

// Catalog holds the complete offline embedded Kuda API & language reference.
type Catalog struct {
	StdModules  map[string]*PackageDoc `json:"std_modules"`
	XModules    map[string]*PackageDoc `json:"x_modules"`
	RawSources  map[string][]byte      `json:"-"`
	Topics      []GuideTopic           `json:"topics"`
	Builtins    []BuiltinDoc           `json:"builtins"`
	Attributes  []AttrDoc              `json:"attributes"`
	Diagnostics []frontend.DiagDoc     `json:"diagnostics"`
	ParseErrors []string               `json:"parse_errors,omitempty"`
}

var (
	defaultCatalogOnce sync.Once
	defaultCatalogInst *Catalog
)

// DefaultCatalog builds (once) and returns the thread-safe embedded Kuda API catalog.
func DefaultCatalog() *Catalog {
	defaultCatalogOnce.Do(func() {
		defaultCatalogInst = buildCatalog()
	})
	return defaultCatalogInst
}

func buildCatalog() *Catalog {
	cat := &Catalog{
		StdModules:  make(map[string]*PackageDoc),
		XModules:    make(map[string]*PackageDoc),
		RawSources:  make(map[string][]byte),
		Topics:      builtinTopics(),
		Builtins:    builtinDocs(),
		Attributes:  builtinAttrs(),
		Diagnostics: frontend.AllDiagDocs(),
	}

	ws := NewWorkspace()
	for _, name := range stdlib.Modules() {
		full := "std." + name
		src, ok := stdlib.Source(name)
		if !ok {
			cat.ParseErrors = append(cat.ParseErrors, full+": source missing")
			continue
		}
		cat.RawSources[full] = src
		pd, err := ExtractPackage(full, map[string][]byte{full + ".kd": src})
		if err != nil {
			cat.ParseErrors = append(cat.ParseErrors, fmt.Sprintf("%s: %v", full, err))
			continue
		}
		cat.StdModules[full] = pd
		ws.Packages[full] = pd
	}
	for _, name := range x.Modules() {
		full := "x." + name
		src, ok := x.Source(name)
		if !ok {
			cat.ParseErrors = append(cat.ParseErrors, full+": source missing")
			continue
		}
		cat.RawSources[full] = src
		pd, err := ExtractPackage(full, map[string][]byte{full + ".kd": src})
		if err != nil {
			cat.ParseErrors = append(cat.ParseErrors, fmt.Sprintf("%s: %v", full, err))
			continue
		}
		cat.XModules[full] = pd
		ws.Packages[full] = pd
	}

	// Resolve cross-references across all 23 embedded modules.
	ResolveRefs(ws, cat)
	return cat
}

// ModuleNames returns sorted std.* and x.* module names.
func (c *Catalog) ModuleNames() ([]string, []string) {
	std := make([]string, 0, len(c.StdModules))
	for k := range c.StdModules {
		std = append(std, k)
	}
	sort.Strings(std)
	xs := make([]string, 0, len(c.XModules))
	for k := range c.XModules {
		xs = append(xs, k)
	}
	sort.Strings(xs)
	return std, xs
}

// RawSource returns the raw .kd source bytes for an embedded module or symbol
// (e.g. "std.math", "x.scene3d", "std.math.Sin").
func (c *Catalog) RawSource(target string) ([]byte, string, bool) {
	t := strings.TrimSpace(target)
	if raw, ok := c.RawSources[t]; ok {
		return raw, t + ".kd", true
	}
	if sym, _, pd, ok := c.lookupEmbedded(t); ok && pd != nil {
		if raw, ok := c.RawSources[pd.Name]; ok {
			if sym == nil {
				return raw, pd.Name + ".kd", true
			}
			// Return the full module slice starting at the symbol's doc/decl line through next blank/decl?
			// Returning the lines from the symbol's line up to the matching end keeps it clean and exact.
			lines := strings.Split(string(raw), "\n")
			start := sym.Line - 1
			for start > 0 && strings.HasPrefix(strings.TrimSpace(lines[start-1]), "//") {
				start--
			}
			if start < 0 {
				start = 0
			}
			end := sym.Line
			for end < len(lines) {
				tr := strings.TrimSpace(lines[end])
				if end > sym.Line && (strings.HasPrefix(tr, "func ") || strings.HasPrefix(tr, "struct ") || strings.HasPrefix(tr, "enum ") || strings.HasPrefix(tr, "const ") || strings.HasPrefix(tr, "type ")) {
					break
				}
				end++
			}
			return []byte(strings.Join(lines[start:end], "\n") + "\n"), fmt.Sprintf("%s.kd:%d", pd.Name, sym.Line), true
		}
	}
	return nil, "", false
}

// Topic looks up an embedded guide topic by name (case-insensitive).
func (c *Catalog) Topic(name string) (GuideTopic, bool) {
	n := strings.ToLower(strings.TrimSpace(name))
	for _, t := range c.Topics {
		if t.Name == n {
			return t, true
		}
	}
	return GuideTopic{}, false
}

// LookupModule looks up an embedded std.* or x.* module by full name.
func (c *Catalog) LookupModule(name string) (*PackageDoc, bool) {
	n := strings.TrimSpace(name)
	if pd, ok := c.StdModules[n]; ok {
		return pd, true
	}
	if pd, ok := c.XModules[n]; ok {
		return pd, true
	}
	return nil, false
}

// lookupEmbedded resolves std.mod, x.mod, std.mod.Sym, x.mod.Sym, std.mod.Type.Member.
func (c *Catalog) lookupEmbedded(path string) (*SymbolDoc, *MemberDoc, *PackageDoc, bool) {
	p := strings.TrimSpace(path)
	if pd, ok := c.LookupModule(p); ok {
		return nil, nil, pd, true
	}
	for _, prefix := range []string{"std.", "x."} {
		if !strings.HasPrefix(p, prefix) {
			continue
		}
		rest := strings.TrimPrefix(p, prefix)
		mod, symPath, hasDot := strings.Cut(rest, ".")
		fullMod := prefix + mod
		pd, ok := c.LookupModule(fullMod)
		if !ok {
			return nil, nil, nil, false
		}
		if !hasDot || symPath == "" {
			return nil, nil, pd, true
		}
		sym, mem, ok := pd.Lookup(symPath)
		if ok {
			return sym, mem, pd, true
		}
		return nil, nil, nil, false
	}
	return nil, nil, nil, false
}

// Lookup resolves a query against topics, std.*/x.* modules & symbols,
// builtins, attributes, and KDxxxx diagnostics.
func (c *Catalog) Lookup(target string) (any, bool) {
	q := strings.TrimSpace(target)
	if q == "" {
		return c, true
	}
	if t, ok := c.Topic(q); ok {
		return t, true
	}
	if sym, mem, pd, ok := c.lookupEmbedded(q); ok {
		if mem != nil {
			return mem, true
		}
		if sym != nil {
			return sym, true
		}
		return pd, true
	}
	ql := strings.ToLower(q)
	for _, b := range c.Builtins {
		if strings.ToLower(b.Name) == ql {
			return b, true
		}
	}
	attrQ := strings.TrimPrefix(ql, "@")
	for _, a := range c.Attributes {
		if strings.ToLower(strings.TrimPrefix(a.Name, "@")) == attrQ {
			return a, true
		}
	}
	if strings.HasPrefix(strings.ToUpper(q), "KD") {
		if d, ok := frontend.LookupDiag(q); ok {
			return d, true
		}
	}
	return nil, false
}

// Search searches topics, embedded modules & symbols, builtins, attributes, and
// KDxxxx diagnostics, ranked with exact matches first, then prefix, then substring.
func (c *Catalog) Search(query string) []SearchHit {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	var hits []SearchHit
	score := func(name, extra string) int {
		nl := strings.ToLower(name)
		if nl == q {
			return 100
		}
		if strings.HasPrefix(nl, q) {
			return 80
		}
		if strings.Contains(nl, q) {
			return 60
		}
		if idx := strings.LastIndexByte(nl, '.'); idx >= 0 {
			short := nl[idx+1:]
			if short == q {
				return 95
			}
			if strings.HasPrefix(short, q) {
				return 75
			}
			if strings.Contains(short, q) {
				return 55
			}
		}
		if strings.Contains(strings.ToLower(extra), q) {
			return 30
		}
		return 0
	}

	for _, t := range c.Topics {
		if sc := score(t.Name, t.Summary+" "+t.Body); sc > 0 {
			hits = append(hits, SearchHit{Kind: "topic", Name: t.Name, Summary: t.Summary, Score: sc})
		}
	}
	scanMods := func(mods map[string]*PackageDoc) {
		for modName, pd := range mods {
			if sc := score(modName, pd.Summary); sc > 0 {
				hits = append(hits, SearchHit{Kind: "module", Name: modName, Package: modName, Summary: pd.Summary, Score: sc})
			}
			for _, sym := range pd.Symbols {
				if sc := score(modName+"."+sym.Name, sym.Signature+" "+sym.Summary); sc > 0 {
					hits = append(hits, SearchHit{Kind: "symbol", Name: modName + "." + sym.Name, Package: modName, Signature: sym.Signature, Summary: sym.Summary, Score: sc})
				}
				for _, m := range sym.Methods {
					full := modName + "." + sym.Name + "." + m.Name
					if sc := score(full, m.Signature+" "+m.Summary); sc > 0 {
						hits = append(hits, SearchHit{Kind: "member", Name: full, Package: modName, Signature: m.Signature, Summary: m.Summary, Score: sc})
					}
				}
			}
		}
	}
	scanMods(c.StdModules)
	scanMods(c.XModules)

	for _, b := range c.Builtins {
		if sc := score(b.Name, b.Signature+" "+b.Summary); sc > 0 {
			hits = append(hits, SearchHit{Kind: "builtin", Name: b.Name, Signature: b.Signature, Summary: b.Summary, Score: sc})
		}
	}
	for _, a := range c.Attributes {
		if sc := score(a.Name, a.Syntax+" "+a.Summary); sc > 0 {
			hits = append(hits, SearchHit{Kind: "attr", Name: a.Name, Signature: a.Syntax, Summary: a.Summary, Score: sc})
		}
	}
	for _, d := range c.Diagnostics {
		if sc := score(d.Code, d.Title+" "+d.Summary+" "+d.Remediation); sc > 0 {
			hits = append(hits, SearchHit{Kind: "diag", Name: d.Code, Summary: d.Title + ": " + d.Summary, Score: sc})
		}
	}

	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Name < hits[j].Name
	})
	return hits
}

// RenderOverview renders the compact agent-first overview for `kuda api`.
func (c *Catalog) RenderOverview(compact bool) string {
	var b strings.Builder
	b.WriteString("Kuda v0.11.0 Offline API Reference\n")
	b.WriteString("Quick rules: Go-style capitalization exports (zero `pub`), `--target=bin` default, Plan 9 `uses /path:mode`, zero-GC 3-rule memory, GLR=0 grammar.\n\n")
	b.WriteString("Topics (kuda api <topic>):\n")
	for _, t := range c.Topics {
		if compact {
			fmt.Fprintf(&b, "  %s\n", t.Name)
		} else {
			fmt.Fprintf(&b, "  %-13s %s\n", t.Name, t.Summary)
		}
	}
	stdNames, xNames := c.ModuleNames()
	fmt.Fprintf(&b, "\nEmbedded std.* modules (%d):\n", len(stdNames))
	for _, name := range stdNames {
		pd := c.StdModules[name]
		if compact {
			fmt.Fprintf(&b, "  %s (%d symbols)\n", name, len(pd.Symbols))
		} else {
			fmt.Fprintf(&b, "  %-16s %3d symbols  %s\n", name, len(pd.Symbols), pd.Summary)
		}
	}
	fmt.Fprintf(&b, "\nEmbedded x.* modules (%d):\n", len(xNames))
	for _, name := range xNames {
		pd := c.XModules[name]
		if compact {
			fmt.Fprintf(&b, "  %s (%d symbols)\n", name, len(pd.Symbols))
		} else {
			fmt.Fprintf(&b, "  %-16s %3d symbols  %s\n", name, len(pd.Symbols), pd.Summary)
		}
	}
	b.WriteString("\nUsage:\n")
	b.WriteString("  kuda api <topic>                  Guide topic (e.g. capabilities, recipes, builtins)\n")
	b.WriteString("  kuda api <std.mod|x.mod>          Module API index (e.g. std.math, x.scene3d)\n")
	b.WriteString("  kuda api <mod.Sym>                Symbol signature, contracts, fields, methods, docs\n")
	b.WriteString("  kuda api search <query>           Ranked search across modules, builtins, attrs, KDxxxx\n")
	b.WriteString("  kuda api --compact <mod>          Signatures + attrs + uses ONLY (zero prose)\n")
	b.WriteString("  kuda api --json <target>          Machine-readable JSON output\n")
	b.WriteString("  kuda api --source <mod[.Sym]>     Raw embedded .kd source\n")
	b.WriteString("  kuda api --all                    Full offline reference dump\n")
	return b.String()
}

// RenderAll renders the complete offline reference dump (`kuda api --all`).
func (c *Catalog) RenderAll(compact bool) string {
	var b strings.Builder
	b.WriteString(c.RenderOverview(compact))
	for _, t := range c.Topics {
		fmt.Fprintf(&b, "\n=== TOPIC: %s ===\n%s\n", t.Name, t.Body)
	}
	stdNames, xNames := c.ModuleNames()
	for _, name := range append(stdNames, xNames...) {
		pd, _ := c.LookupModule(name)
		fmt.Fprintf(&b, "\n=== MODULE: %s ===\n%s", name, pd.RenderText(compact))
	}
	return b.String()
}

func builtinAttrs() []AttrDoc {
	return []AttrDoc{
		{Name: "@wire", Syntax: "@wire(size = N, align = A)", Summary: "Exact zero-padding wire layout verified at compile time."},
		{Name: "@repr", Syntax: "@repr(c | packed | soa | u8..u64)", Summary: "Controls ABI alignment, struct-of-arrays layout, or enum tag width."},
		{Name: "@derive", Syntax: "@derive(Eq, Debug, Wire, Json)", Summary: "Synthesizes zero-alloc pure-MIR helpers for structs and enums."},
		{Name: "@unit", Syntax: "@unit(\"m/s\")", Summary: "Dimensional unit checked statically across arithmetic and const initializers (KD2903)."},
		{Name: "@budget", Syntax: "@budget(stack = 32KiB, alloc = 0, disk_write = 1GiB)", Summary: "Enforces stack, heap, and disk-write budgets statically."},
		{Name: "@realtime", Syntax: "@realtime", Summary: "Forbids blocking I/O and heap alloc; elides print and log.* calls unconditionally."},
		{Name: "@deterministic", Syntax: "@deterministic", Summary: "Enforces strict reproducible IEEE-754 floating-point semantics."},
		{Name: "@fastmath", Syntax: "@fastmath", Summary: "Allows reassociation and FMA contraction; incompatible with @deterministic callers."},
		{Name: "@no_panic", Syntax: "@no_panic", Summary: "Rejects panic, assert, unwrap, or trap paths in the function."},
		{Name: "@prove_elided", Syntax: "@prove_elided", Summary: "Requires static bounds/div-zero/overflow elision proofs (KD2505)."},
		{Name: "@prove_fused", Syntax: "@prove_fused", Summary: "Requires independent fusion verifier proof on iterator pipelines (KD3401/KD8101)."},
		{Name: "@assert_fact", Syntax: "@assert_fact(allocates == none)", Summary: "Enforces sealed machine-code facts emitted by the binary backend."},
		{Name: "@island", Syntax: "@island", Summary: "Marks a reactive .kdm component emitted as freestanding WASM32 + micro-ES2022."},
		{Name: "@fsm", Syntax: "@fsm", Summary: "Enables enum state-machine transition verification and helper synthesis."},
		{Name: "@grad", Syntax: "@grad", Summary: "Compile-time MIR reverse-mode autodiff generating a zero-alloc <fn>_grad companion."},
		{Name: "@atomic_step", Syntax: "@atomic_step", Summary: "Marks a non-yielding cancellation-safe alt arm step (KD3105)."},
		{Name: "@shareable", Syntax: "@shareable", Summary: "Seals a type's thread-safety contract in kuda.lock."},
		{Name: "@step", Syntax: "@step(hz = N, rollback = fn)", Summary: "Fixed-rate simulation step handler with rollback metadata."},
		{Name: "@specialize", Syntax: "@specialize", Summary: "Marks a concrete impl overriding a generic trait impl."},
		{Name: "@mdpp", Syntax: "@mdpp(\"...\")", Summary: "Compile-time Markdown++ HTML intrinsic embedded in .rodata ([]u8) with Kuda highlighting."},
		{Name: "@mdpp_file", Syntax: "@mdpp_file(\"rel.md\")", Summary: "Compile-time Markdown++ file intrinsic (traversal-checked, KD5003)."},
	}
}

func builtinDocs() []BuiltinDoc {
	return []BuiltinDoc{
		{Name: "println", Signature: "println(fmt_or_val, args...) -> void", Uses: "/io/stdout:wo (debug-exempt if omitted)", Summary: "Zero-alloc formatted stdout line; elided in release builds unless /io/stdout:wo or --debug."},
		{Name: "print", Signature: "print(fmt_or_val, args...) -> void", Uses: "/io/stdout:wo (debug-exempt if omitted)", Summary: "Zero-alloc formatted stdout without newline."},
		{Name: "eprintln", Signature: "eprintln(fmt_or_val, args...) -> void", Uses: "/io/stderr:wo (debug-exempt if omitted)", Summary: "Zero-alloc formatted stderr line; elided in release builds unless /io/stderr:wo or --debug."},
		{Name: "eprint", Signature: "eprint(fmt_or_val, args...) -> void", Uses: "/io/stderr:wo (debug-exempt if omitted)", Summary: "Zero-alloc formatted stderr without newline."},
		{Name: "log.debug", Signature: "log.debug(fmt_or_val, args...) -> void", Summary: "Zero-capability-contagion [DEBUG] stderr sink; elided unless --debug or --log-level=debug."},
		{Name: "log.info", Signature: "log.info(fmt_or_val, args...) -> void", Summary: "Zero-capability-contagion [INFO] stderr sink; enabled by default in release, elided in @realtime."},
		{Name: "log.warn", Signature: "log.warn(fmt_or_val, args...) -> void", Summary: "Zero-capability-contagion [WARN] stderr sink; elided by --log-level=error|off or @realtime."},
		{Name: "log.error", Signature: "log.error(fmt_or_val, args...) -> void", Summary: "Zero-capability-contagion [ERROR] stderr sink; elided by --log-level=off or @realtime."},
		{Name: "len", Signature: "len(x: []T | [N]T | str) -> usize", Summary: "Returns element/byte length."},
		{Name: "some", Signature: "some(v: T) -> ?T", Summary: "Wraps a value into an optional ?T."},
		{Name: "none", Signature: "none -> ?T", Summary: "Empty optional literal."},
		{Name: "is_some", Signature: "opt.is_some() -> bool", Summary: "Reports whether an optional holds a value."},
		{Name: "is_none", Signature: "opt.is_none() -> bool", Summary: "Reports whether an optional is empty."},
		{Name: "unwrap_or", Signature: "opt.unwrap_or(default: T) -> T", Summary: "Returns value or default (equivalent to `opt ?? default`)."},
		{Name: "assert", Signature: "assert(cond: bool) -> void", Summary: "Fails verification or traps if cond is false."},
		{Name: "assert_eq", Signature: "assert_eq(got: T, want: T) -> void", Summary: "Asserts two values are equal."},
		{Name: "clunk", Signature: "clunk(fid: Fid) -> void", Summary: "Consumes and closes a linear Plan 9 Fid handle."},
		{Name: "mul_hi", Signature: "mul_hi(a: T, b: T) -> T", Summary: "High half of full-width integer multiplication."},
		{Name: "mul_wide", Signature: "mul_wide(a: u64|i64, b: u64|i64) -> u128|i128", Summary: "Full 128-bit widening multiplication."},
		{Name: "split_at_mut", Signature: "s.split_at_mut(mid: usize) -> ([]mut T, []mut T)", Summary: "Splits a mutable slice into two disjoint mutable halves."},
		{Name: "iter", Signature: "s.iter() -> Iter<T>", Summary: "Zero-alloc fused iterator over a slice or fixed array (.map, .filter, .fold, .reduce, .sum, .count, .any, .all, .find, .zip, .enumerate)."},
		{Name: "as_bytes", Signature: "x.as_bytes() -> []u8", Summary: "Zero-copy byte slice view over str, slice, array, or @wire struct."},
		{Name: "as_str", Signature: "b.as_str() -> str", Summary: "Zero-copy str view over []u8."},
		{Name: "proc.run", Signature: "proc.run(bin, args, stdin, out, &mut n, timeout_ms) -> !i32", Uses: "/proc:exec", Summary: "Zero-shell subprocess execution with bounded stdout and timeout."},
		{Name: "fs.read_file", Signature: "fs.read_file(a: &mut Arena, path: str) -> ![]u8", Uses: "/fs:ro", Summary: "Reads a file into caller-provided arena storage."},
		{Name: "fs.write_file", Signature: "fs.write_file(path: str, data: []u8) -> !usize", Uses: "/fs:wo", Summary: "Writes bytes to path."},
		{Name: "io.read_stdin", Signature: "io.read_stdin(buf: []mut u8) -> !usize", Uses: "/io/stdin:ro", Summary: "Reads bytes from stdin into caller buffer."},
		{Name: "clock.mono_ns", Signature: "clock.mono_ns() -> !Duration", Uses: "/clock:ro", Summary: "Reads monotonic clock nanoseconds."},
		{Name: "rand.u64", Signature: "rand.u64() -> u64", Uses: "/rand:ro", Summary: "Reads 64 bits from OS CSPRNG."},
		{Name: "simd.fma", Signature: "simd.fma(a, b, c: vec4f) -> vec4f", Summary: "Fused multiply-add (a*b + c) on 4-lane f32 vectors."},
		{Name: "simd.dot_f32", Signature: "simd.dot_f32(a, b: vec4f) -> f32", Summary: "4-lane f32 dot product."},
		{Name: "simd.splat", Signature: "simd.splat(v: f32) -> vec4f", Summary: "Broadcasts scalar f32 across 4 SIMD lanes."},
		{Name: "plan9.open", Signature: "plan9.open(path: str, mode: u32) -> !Fid", Summary: "Opens a Plan 9 capability path returning a linear Fid."},
		{Name: "plan9.clunk", Signature: "plan9.clunk(fid: Fid) -> void", Summary: "Consumes and closes a Plan 9 Fid."},
		{Name: "vec4f", Signature: "vec4f(x, y, z, w: f32) -> vec4f", Summary: "Constructs a 4-lane f32 vector."},
		{Name: "vec4i", Signature: "vec4i(x, y, z, w: i32) -> vec4i", Summary: "Constructs a 4-lane i32 vector."},
		{Name: "vec16u8", Signature: "vec16u8(...) -> vec16u8", Summary: "Constructs a 16-lane u8 vector."},
	}
}

func builtinTopics() []GuideTopic {
	return []GuideTopic{
		{
			Name:    "overview",
			Summary: "Kuda v0.11.0 architecture, core invariants, and zero-GC systems model.",
			Body: `Kuda (Delta Andromedae) is a Plan 9-native, zero-GC systems language and toolchain.
- Exports follow Go-style capitalization (zero visibility keyword; do NOT write pre-v0.10 modifiers).
- Canonical native binary target is --target=bin (default for kuda build; cross-compile via --platform=linux/amd64,darwin/arm64,windows/amd64 or --platform=all).
- Other targets: --target=wasm32, --target=gopkg, --target=js, --target=ptx, --target=native.
- Single Typed MIR lowers all targets with deterministic compile-time layout and safety checks.
- Grammar: GLR=0, zero external scanners.`,
		},
		{
			Name:    "syntax",
			Summary: "Functions, bindings, control flow, structs, enums, traits, and generics.",
			Body: `pkg main
func Add(a: i32, b: i32) -> i32 { return a + b }
let x: i32 = 1         // immutable binding
var y: i32 = 2         // mutable binding
struct Point { x: f32, y: f32 }
let p = Point.{ x: 1.0f32, y: 2.0f32 }   // .{} struct literals
enum State { Idle, Running { hz: u32 } }
let s = State.Running.{ hz: 60 }         // dot paths or .Idle shorthand
func (self: &Point) NormSq() -> f32 { return self.x * self.x + self.y * self.y }
trait Show { func Name(self: &Self) -> str }
impl Show for Point { func Name(self: &Point) -> str { return "Point" } }
Go-style ASI inserts semicolons automatically.`,
		},
		{
			Name:    "types",
			Summary: "Scalars, wide ints, endian wire types, units, @wire, and @repr.",
			Body: `Scalars: bool, str, void, any, usize, isize, i8..i128, u8..u128, f32, f64.
Endian wire types: u16le, u32le, u64le, u16be, u32be, u64be, i16le..i64be.
Physical unit literals: Duration (ns, us, ms, s, m, h), Bytes (B, KiB, MiB, GiB, KB, MB, GB), Money ($1.00 = 1_000_000).
@unit("m/s") checks dimensional compatibility statically in expressions and const initializers (KD2903).
@wire(size = N, align = A) enforces zero implicit padding with @sizeof(T) and @offsetof(T, field).
Tuples: (T, U), destructure with let (a, b) = pair.`,
		},
		{
			Name:    "memory",
			Summary: "3-rule zero-GC memory safety: borrows, lexical arena, linear handles.",
			Body: `1. Non-escaping borrows: &T and &mut T cannot outlive their owner (KD3002).
2. Lexical arenas: arena a(4KiB) { ... } bump-allocates without GC; slices cannot escape a.
3. Linear handles and disjointness: linear struct/enum values (and Fid, Grant) must be consumed once (KD3101); no overlapping &mut aliasing (KD3005/KD3002); split slices with split_at_mut.
Fiber stacks: 4 KiB / 32 KiB enforced via @budget(stack = 32KiB, alloc = 0).`,
		},
		{
			Name:    "errors",
			Summary: "Errno results (!T), typed error unions, optionals (?T), defer/errdefer.",
			Body: `Fallible errno return: func open() -> !Fid  (or shorthand ! for void).
Typed error union: func load() -> i32 ! (ParseErr | IoErr).
Propagate with ?; handle optionals (?T) with ?? fallback, is_some(), is_none(), unwrap_or().
LIFO cleanup: defer { ... } runs on every exit; errdefer { ... } runs only on error return.`,
		},
		{
			Name:    "capabilities",
			Summary: "Plan 9 uses /path:mode, Grant<Schema, Iface>, and 3-layer print/log model.",
			Body: `Mode lattice: none < stat < ro, wo < rw < ctl (exec for /proc:exec).
Declare capabilities on functions: func main() -> ! uses /fs:ro, /io/stdout:wo.
3-layer output/diagnostic model:
  1. println/print/eprintln/eprint WITH uses /io/stdout:wo (/io/stderr:wo): always emitted program output.
  2. log.debug/log.info/log.warn/log.error: zero-capability-contagion stderr diagnostics, filtered at compile time by --log-level=off|error|warn|info|debug (default info in release, debug with --debug or kuda test; always elided in @realtime).
  3. Bare println (no capability): debug-exempt; elided in release builds and @realtime, emitted with --debug/-g or kuda test.
Typed grants: cap Store at "/store" { file "data": rw u64, } + capability Reader { ... } + Store_open_data_as_Reader() -> !Grant<Store, Reader> with delegate (attenuation-only, KD4212), revoke, clunk.`,
		},
		{
			Name:    "concurrency",
			Summary: "M:N work-stealing fibers, par, chan<T>, alt, rfork, race-free rules.",
			Body: `Default runtime: --runtime=fibers (M:N work-stealing with epoll netpoll); alternative --runtime=pthread.
Fork-join: par { branchA; branchB } — write-write and read-write races rejected statically (KD3007).
Channels & select: chan<T>, send/recv, alt { x := <-ch => ..., timeout(10ms) => ... }.
Isolated child namespace: rfork(0) { ... }.`,
		},
		{
			Name:    "simd",
			Summary: "Portable Vec<T, N>, Mask<N>, vec4f/vec4i/vec16u8, @deterministic/@fastmath.",
			Body: `Portable vectors: Vec<f32, 4> (interchangeable with vec4f), Vec<i32, 4> (vec4i), Vec<u8, 16> (vec16u8), Mask<N>.
Built-in ops: simd.fma, simd.dot_f32, simd.splat.
Dispatch flags: --simd=auto|scalar|avx2|neon|simd128.
Use @deterministic for bit-exact reductions; @fastmath enables reassociation/FMA.`,
		},
		{
			Name:    "web",
			Summary: "Kuda Markup (.kdm), SSR, islands, KGPU v2, and Shimu (x.web, x.scene3d).",
			Body: `.kdm compiles to zero-VDOM SSR HTML + scoped CSS + Nonce CSP L3; static pages ship 0 B JS.
Interactive @island components emit freestanding WASM32 + GSXM 24-byte DOM patches using data-shimu-* attributes and X-Shimu-Nav/X-Shimu-Redirect headers.
x.scene3d encodes KSCN v2 -> KGPU v2 binary frames for WebGPU replay (0 host imports in client.wasm).`,
		},
		{
			Name:    "mdpp",
			Summary: "Compile-time @mdpp / @mdpp_file intrinsics and kuda md subcommands.",
			Body: `@mdpp("# Title\n...") and @mdpp_file("rel.md") render Markdown++ HTML into .rodata ([]u8) at compile time with gotreesitter Kuda/.kdm fence highlighting.
@mdpp_file rejects absolute paths and .. traversal (KD5003).
CLI: kuda md render|fmt|lint|parse|check-examples; kuda doc --format=md|mdpp|html|json.`,
		},
		{
			Name:    "cli",
			Summary: "Core kuda CLI commands and flags.",
			Body: `kuda api [topic|std.mod|x.mod|mod.Sym|search <q>] [--json|--compact|--all|--source]
kuda doc [--format=md|mdpp|html|json] [--short] <file|dir|std.mod[.Sym]> [Sym[.Member]]
kuda check [--no-cache] [--locked] <file|dir|kuda.toml>
kuda build [--target=bin|native|gopkg|wasm32|js|ptx] [--platform=os/arch,...|all] [--debug|-g] [--log-level=off|error|warn|info|debug] [-o out] <input>
kuda run [--debug|-g] [--log-level=...] <file.kd|dir> [-- args...]
kuda test [--filter re] [--sim] [--bench re] <file|dir>
kuda verify [--emit-tla dir] [--emit-lean dir] <file.kd|.kdm>
kuda entity list [--json] <file.kd|dir>  List IDs, digests, uses and locations.
kuda entity diff [--json] <old> <new>  Compare entities and flag wider permissions.
kuda merge [--base base.kd] [--allow-cap-widening] [--check] [--json] [-o out.kd] ours.kd theirs.kd
  Join two replicas or supply a common ancestor to track deletions. Conflicts exit 1.
kuda merge-driver <base> <ours> <theirs> [path]  Write a Git merge to <ours>.
kuda fmt [-w|--check] <file.kd|.kdm>
kuda highlight [--html|--json] [--lang kuda|kdm] [file|-]
kuda md <render|fmt|lint|parse|check-examples> [file.md|-]
kuda explain-error <KDxxxx|--all>
kuda lsp / kuda mcp / kuda doctor`,
		},
		{
			Name:    "builtins",
			Summary: "Summary of built-in functions, scoped namespaces, and attributes.",
			Body: `Use 'kuda api search <name>' to find any builtin, attribute, or std.*/x.* symbol.
Output & logs: println, print, eprintln, eprint, log.debug, log.info, log.warn, log.error.
Core: len, some, none, is_some, is_none, unwrap_or, assert, assert_eq, clunk, mul_hi, mul_wide.
Iterators: .iter().map/filter/fold/reduce/sum/count/any/all/find/zip/enumerate/take/skip/chunks/windows.
OS/Plan 9: fs.*, os.*, io.*, net.*, proc.run, clock.*, rand.*, plan9.*, atomic.*, cancel.*, mem.*, disk.*, arena.*.`,
		},
		{
			Name:    "diagnostics",
			Summary: "KDxxxx diagnostic code ranges and remediation workflow.",
			Body: `KD1xxx: syntax (GLR=0 parser)
KD2xxx: types, @wire layouts, units (KD2903), generics, derives
KD3xxx: memory safety — borrows/arena escape (KD3002), &mut alias (KD3005), par race (KD3007), linear leak (KD3101), errdefer (KD3205)
KD4xxx: Plan 9 capabilities (KD4201), allowlist (KD4202), delegation attenuation (KD4212), supply chain (KD4305/KD4306)
KD5xxx: packages, manifests, @mdpp_file path safety (KD5003), lockfile (KD5010)
KD6xxx: .kdm markup, XSS, A11y, DAG (KD6007), liveness (KD6008)
KD7xxx: lints & architectural Watch-Out guards
KD8xxx: MIRI UB checks (KD8001/KD8002), fusion verifier (KD8101/KD8102)
Run 'kuda explain-error KDxxxx' for bad/good examples and exact remediation.`,
		},
		{
			Name:    "recipes",
			Summary: "Minimal copy-paste Kuda v0.11.0 recipes for common tasks.",
			Body: `1. Hello binary (with explicit stdout capability):
   pkg main
   func main() -> i32 uses /io/stdout:wo { println("hello"); return 0 }

2. Single-file KudaScript:
   #!/usr/bin/env -S kuda run
   uses /io/stdout:wo
   func main() -> i32 { log.info("running"); println("ok"); return 0 }

3. Arena + file read:
   func load(mut a: &mut Arena, path: str) -> !usize uses /fs:ro {
       let data = fs.read_file(a, path)?
       return data.len
   }

4. Wire packet:
   @wire(size = 8, align = 4)
   struct Hdr { magic: u32le, version: u16le, flags: u16le }

5. Cross-compile ELF, Mach-O, PE:
   kuda build --platform=linux/amd64,darwin/arm64,windows/amd64 -o dist/app .`,
		},
	}
}
