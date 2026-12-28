package apidoc

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/stdlib"
	"github.com/odvcencio/kuda/x"
)

//go:embed topics.md
var embeddedTopicsMD string

//go:embed reference.json
var embeddedRefJSON []byte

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
	var ref struct {
		Builtins   []BuiltinDoc `json:"builtins"`
		Attributes []AttrDoc    `json:"attributes"`
	}
	if err := json.Unmarshal(embeddedRefJSON, &ref); err != nil {
		panic("apidoc: invalid embedded reference.json: " + err.Error())
	}
	cat := &Catalog{
		StdModules:  make(map[string]*PackageDoc),
		XModules:    make(map[string]*PackageDoc),
		RawSources:  make(map[string][]byte),
		Topics:      builtinTopics(),
		Builtins:    ref.Builtins,
		Attributes:  ref.Attributes,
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
	b.WriteString("Kuda v0.13.0 Offline API Reference\n")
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

func builtinTopics() []GuideTopic {
	var out []GuideTopic
	const pfx = "<!-- topic: "
	for _, chunk := range strings.Split(embeddedTopicsMD, pfx) {
		if chunk = strings.TrimSpace(chunk); chunk == "" {
			continue
		}
		header, body, ok := strings.Cut(chunk, "-->")
		if !ok {
			continue
		}
		name, summary, _ := strings.Cut(header, "|")
		out = append(out, GuideTopic{
			Name:    strings.TrimSpace(name),
			Summary: strings.TrimSpace(summary),
			Body:    strings.TrimSpace(body),
		})
	}
	return out
}
