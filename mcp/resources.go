package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/odvcencio/kuda/internal/apidoc"
	"github.com/odvcencio/kuda/stdlib"
	"github.com/odvcencio/kuda/x"
)

func (s *Server) listResources() []ResourceDef {
	var out []ResourceDef
	addModules := func(dir string, modules []string) {
		for _, name := range modules {
			out = append(out, ResourceDef{
				URI:         "kuda://" + dir + "/" + name,
				Name:        name,
				Description: "Embedded Kuda module " + name,
				MimeType:    "text/x-kuda",
			})
		}
	}
	addModules("stdlib", stdlib.Modules())
	addModules("x", x.Modules())
	out = append(out,
		ResourceDef{
			URI:         "kuda://api",
			Name:        "Kuda Offline API Reference",
			Description: "Compact agent-first overview of Kuda topics, 16 std.* modules, 7 x.* modules, builtins, attributes, and diagnostics.",
			MimeType:    "text/plain",
		},
		ResourceDef{
			URI:         "kuda://api/sugar",
			Name:        "Kuda v0.13.0 Syntax Sugar & Idioms",
			Description: "Modern Kuda idioms: receiver methods, guard, ?T/??, loops, grouped import/const, multiline strings, Go-style deps, and gotchas.",
			MimeType:    "text/markdown",
		},
		ResourceDef{
			URI:         "kuda://api/fmt",
			Name:        "Kuda Formatter Usage (CLI & MCP)",
			Description: "Canonical formatting guide for CLI `kuda fmt` and MCP `kuda_fmt`.",
			MimeType:    "text/markdown",
		},
		ResourceDef{
			URI:         "kuda://diagnostics",
			Name:        "Kuda Diagnostic Catalog",
			Description: "Machine-readable catalog of KDxxxx compiler diagnostics and remediations.",
			MimeType:    "application/json",
		},
		ResourceDef{
			URI:         "kuda://spec",
			Name:        "Kuda Language Specification",
			Description: "Kuda (δ&) architecture, Plan 9 capabilities, 3-rule memory safety, and verification spec.",
			MimeType:    "text/markdown",
		},
	)
	return out
}

func (s *Server) readResource(uri string) (ResourceContent, error) {
	switch {
	case strings.HasPrefix(uri, "kuda://stdlib/"), strings.HasPrefix(uri, "kuda://x/"):
		dir, name, _ := strings.Cut(strings.TrimPrefix(uri, "kuda://"), "/")
		source := stdlib.Source
		if dir == "x" {
			source = x.Source
		}
		src, ok := source(name)
		if !ok {
			return ResourceContent{}, fmt.Errorf("unknown embedded resource %q", uri)
		}
		return ResourceContent{
			URI:      uri,
			MimeType: "text/x-kuda",
			Text:     string(src),
		}, nil

	case uri == "kuda://api":
		return ResourceContent{
			URI:      uri,
			MimeType: "text/plain",
			Text:     apidoc.DefaultCatalog().RenderOverview(false),
		}, nil

	case strings.HasPrefix(uri, "kuda://api/"):
		topicName := strings.TrimPrefix(uri, "kuda://api/")
		t, ok := apidoc.DefaultCatalog().Topic(topicName)
		if !ok {
			return ResourceContent{}, fmt.Errorf("unknown API topic resource %q", uri)
		}
		return ResourceContent{
			URI:      uri,
			MimeType: "text/markdown",
			Text:     fmt.Sprintf("# %s\n\n%s\n\n%s\n", t.Name, t.Summary, t.Body),
		}, nil

	case uri == "kuda://diagnostics":
		var payload any
		if s.opts.AllDiagsFunc != nil {
			payload = s.opts.AllDiagsFunc()
		} else {
			payload = []map[string]string{
				{"prefix": "KD1xxx", "category": "syntax", "summary": "GLR=0 grammar syntax errors."},
				{"prefix": "KD2xxx", "category": "types-wire", "summary": "Type, physical unit, @wire layout, and exhaustive match errors."},
				{"prefix": "KD3xxx", "category": "memory", "summary": "3-rule zero-GC memory safety: borrow, arena escape, linear Fid, &mut aliasing."},
				{"prefix": "KD4xxx", "category": "capabilities", "summary": "Plan 9 uses /path:mode capability subsumption violations."},
				{"prefix": "KD5xxx", "category": "packages", "summary": "kuda.toml manifest, imports, and dependency cycle errors."},
			}
		}
		b, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return ResourceContent{}, err
		}
		return ResourceContent{
			URI:      uri,
			MimeType: "application/json",
			Text:     string(b),
		}, nil

	case uri == "kuda://spec":
		specPath := filepath.Join(s.opts.WorkspaceDir, "docs", "SPEC.md")
		if b, err := os.ReadFile(specPath); err == nil {
			return ResourceContent{
				URI:      uri,
				MimeType: "text/markdown",
				Text:     string(b),
			}, nil
		}
		return ResourceContent{
			URI:      uri,
			MimeType: "text/markdown",
			Text: "# Kuda (δ&) Language Specification Summary\n\n" +
				"- **Plan 9 Capability Core**: `uses /path:mode` (`none < stat < ro, wo < rw < ctl`), `rfork`/`bind`/`mount`, linear `Fid` handles.\n" +
				"- **3-Rule Zero-GC Memory**: non-escaping borrows, lexical bump `arena`, linear single-use `Fid` + no `&mut` aliasing.\n" +
				"- **Targets**: `bin` (native binary via `--platform=...`), `gopkg` (`CGO_ENABLED=0` Plan 9 `.s` AVX2 + `-race` twin), `wasm32` (`+ simd128`), `js` (Micro-ES2022 + `/nav`, `/dom`, `/gpu` bridge).\n" +
				"- **Verification**: `verify` PBT + `memfs.faulty`/`simclock` + TLA+ BFS/Tarjan-SCC + Lean 4 theorem export.\n",
		}, nil

	default:
		return ResourceContent{}, fmt.Errorf("resource not found: %q", uri)
	}
}
