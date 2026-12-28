// Package pkg implements Kuda's `kuda.toml` project manifest parser, multi-file
// package discovery and import DAG resolver (with cycle detection and embedded
// `std::*` module loading), and content-addressed `.kuda/cache/` build cache.
package pkg

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// DefaultManifestFile is the canonical Kuda package manifest filename.
const DefaultManifestFile = "kuda.toml"

// PackageMeta describes the `[package]` table of `kuda.toml`.
type PackageMeta struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Edition string `json:"edition,omitempty"`
	SrcDir  string `json:"src_dir,omitempty"`
}

// Dependency (aliased as DepSpec) describes an entry under `[dependencies]` in `kuda.toml`,
// including optional default-deny capability and budget ceilings.
type Dependency struct {
	Path     string   `json:"path,omitempty"`
	Version  string   `json:"version,omitempty"`
	Caps     []string `json:"caps,omitempty"`
	HasCaps  bool     `json:"has_caps,omitempty"`
	Pure     bool     `json:"pure,omitempty"`
	Unsafe   bool     `json:"unsafe,omitempty"`
	MaxArena string   `json:"max_arena,omitempty"`
}

// DepSpec is an alias for Dependency exposing per-dependency policy ceilings.
type DepSpec = Dependency

// WorkspaceMeta describes the optional `[workspace]` table of `kuda.toml`.
type WorkspaceMeta struct {
	Members []string `json:"members,omitempty"`
}

// Manifest represents a parsed `kuda.toml` project manifest.
type Manifest struct {
	Package      PackageMeta           `json:"package"`
	Workspace    WorkspaceMeta         `json:"workspace,omitempty"`
	Dependencies map[string]Dependency `json:"dependencies,omitempty"`
	Capabilities []string              `json:"capabilities,omitempty"`
	Targets      []string              `json:"targets,omitempty"`
}

// DefaultManifest constructs a minimal manifest for a directory without `kuda.toml`.
func DefaultManifest(dir string) *Manifest {
	name := filepath.Base(filepath.Clean(dir))
	if name == "" || name == "." || name == string(filepath.Separator) {
		name = "main"
	}
	return &Manifest{
		Package: PackageMeta{
			Name:    sanitizePkgName(name),
			Version: "0.1.0",
			Edition: "2026",
		},
		Dependencies: make(map[string]Dependency),
		Targets:      []string{"bin"},
	}
}

// LoadManifest reads and parses a `kuda.toml` file from disk.
func LoadManifest(path string) (*Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read manifest %s: %w", path, err)
	}
	m, err := ParseManifest(data)
	if err != nil {
		return nil, fmt.Errorf("parse manifest %s: %w", path, err)
	}
	return m, nil
}

// ParseManifest parses a clean subset of TOML sufficient for `kuda.toml`:
// `[package]`, `[dependencies]`, `[capabilities]`, `[targets]`, comments (`#`),
// quoted strings, inline tables `{ path = "...", version = "..." }`, and string arrays.
func ParseManifest(data []byte) (*Manifest, error) {
	m := &Manifest{
		Package: PackageMeta{
			Version: "0.1.0",
			Edition: "2026",
		},
		Dependencies: make(map[string]Dependency),
	}

	section := ""
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")

	for i := 0; i < len(lines); i++ {
		line := stripTOMLComment(lines[i])
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.TrimSpace(line[1 : len(line)-1])
			continue
		}

		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			return nil, fmt.Errorf("line %d: expected key = value, got %q", i+1, line)
		}
		key := strings.Trim(strings.TrimSpace(line[:eq]), `"'`)
		val := strings.TrimSpace(line[eq+1:])

		// Handle multi-line arrays cleanly.
		if strings.HasPrefix(val, "[") && !strings.Contains(val, "]") {
			for i+1 < len(lines) {
				i++
				next := strings.TrimSpace(stripTOMLComment(lines[i]))
				if next == "" {
					continue
				}
				val += " " + next
				if strings.Contains(next, "]") {
					break
				}
			}
		}

		switch section {
		case "package":
			s, err := parseTOMLString(val)
			if err != nil {
				return nil, fmt.Errorf("line %d: [package].%s: %w", i+1, key, err)
			}
			switch key {
			case "name":
				m.Package.Name = s
			case "version":
				m.Package.Version = s
			case "edition":
				m.Package.Edition = s
			case "src_dir", "src":
				m.Package.SrcDir = s
			}
		case "dependencies":
			dep, err := parseTOMLDep(val)
			if err != nil {
				return nil, fmt.Errorf("line %d: [dependencies].%s: %w", i+1, key, err)
			}
			m.Dependencies[key] = dep
		case "capabilities":
			switch key {
			case "paths", "allow", "default", "uses":
				arr, err := parseTOMLStringArray(val)
				if err != nil {
					return nil, fmt.Errorf("line %d: [capabilities].%s: %w", i+1, key, err)
				}
				m.Capabilities = append(m.Capabilities, arr...)
			default:
				// Also allow `/fs/workspace = "rw"` entry form.
				if strings.HasPrefix(key, "/") {
					mode, err := parseTOMLString(val)
					if err != nil {
						return nil, fmt.Errorf("line %d: [capabilities].%s: %w", i+1, key, err)
					}
					m.Capabilities = append(m.Capabilities, key+":"+mode)
				}
			}
		case "targets":
			switch key {
			case "enabled", "targets", "default":
				arr, err := parseTOMLStringArray(val)
				if err != nil {
					return nil, fmt.Errorf("line %d: [targets].%s: %w", i+1, key, err)
				}
				m.Targets = arr
			}
		case "workspace":
			switch key {
			case "members":
				arr, err := parseTOMLStringArray(val)
				if err != nil {
					return nil, fmt.Errorf("line %d: [workspace].%s: %w", i+1, key, err)
				}
				m.Workspace.Members = arr
			}
		}
	}

	if m.Package.Name == "" && len(m.Workspace.Members) == 0 {
		return nil, fmt.Errorf("[package].name is required")
	}
	return m, nil
}

// Format serializes m deterministically as canonical `kuda.toml`.
func (m *Manifest) Format() []byte {
	var b strings.Builder
	if m.Package.Name != "" {
		b.WriteString("[package]\n")
		fmt.Fprintf(&b, "name = %q\n", m.Package.Name)
		if m.Package.Version != "" {
			fmt.Fprintf(&b, "version = %q\n", m.Package.Version)
		}
		if m.Package.Edition != "" {
			fmt.Fprintf(&b, "edition = %q\n", m.Package.Edition)
		}
		if m.Package.SrcDir != "" {
			fmt.Fprintf(&b, "src_dir = %q\n", m.Package.SrcDir)
		}
	}

	if len(m.Workspace.Members) > 0 {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("[workspace]\n")
		b.WriteString("members = [")
		for i, mem := range m.Workspace.Members {
			if i > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, "%q", mem)
		}
		b.WriteString("]\n")
	}

	if len(m.Dependencies) > 0 {
		b.WriteString("\n[dependencies]\n")
		keys := make([]string, 0, len(m.Dependencies))
		for k := range m.Dependencies {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			d := m.Dependencies[k]
			hasPolicy := d.HasCaps || d.Pure || d.Unsafe || d.MaxArena != ""
			if d.Path != "" || hasPolicy {
				var fields []string
				if d.Path != "" {
					fields = append(fields, fmt.Sprintf("path = %q", d.Path))
				}
				if d.Version != "" {
					fields = append(fields, fmt.Sprintf("version = %q", d.Version))
				}
				if d.HasCaps {
					var capItems []string
					for _, c := range sortedCopy(d.Caps) {
						capItems = append(capItems, fmt.Sprintf("%q", c))
					}
					fields = append(fields, fmt.Sprintf("caps = [%s]", strings.Join(capItems, ", ")))
				}
				if d.Pure {
					fields = append(fields, "pure = true")
				}
				if d.Unsafe {
					fields = append(fields, "unsafe = true")
				}
				if d.MaxArena != "" {
					fields = append(fields, fmt.Sprintf("max_arena = %q", d.MaxArena))
				}
				fmt.Fprintf(&b, "%s = { %s }\n", k, strings.Join(fields, ", "))
			} else {
				fmt.Fprintf(&b, "%s = %q\n", k, d.Version)
			}
		}
	}

	if len(m.Capabilities) > 0 {
		b.WriteString("\n[capabilities]\n")
		b.WriteString("allow = [")
		for i, c := range m.Capabilities {
			if i > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, "%q", c)
		}
		b.WriteString("]\n")
	}

	if len(m.Targets) > 0 {
		b.WriteString("\n[targets]\n")
		b.WriteString("enabled = [")
		for i, t := range m.Targets {
			if i > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, "%q", t)
		}
		b.WriteString("]\n")
	}
	return []byte(b.String())
}

// Hash returns the SHA-256 hex digest of the canonical formatted manifest.
func (m *Manifest) Hash() string {
	sum := sha256.Sum256(m.Format())
	return hex.EncodeToString(sum[:])
}

// ParsedCapabilities converts m.Capabilities strings (e.g. "/fs/workspace:rw")
// into validated ir.UsesRow values.
func (m *Manifest) ParsedCapabilities() ([]ir.UsesRow, error) {
	if m == nil || len(m.Capabilities) == 0 {
		return nil, nil
	}
	out := make([]ir.UsesRow, 0, len(m.Capabilities))
	for _, entry := range m.Capabilities {
		path := strings.TrimSpace(entry)
		modeStr := "ro"
		if idx := strings.LastIndexByte(path, ':'); idx > 0 {
			modeStr = path[idx+1:]
			path = path[:idx]
		}
		if !strings.HasPrefix(path, "/") {
			return nil, fmt.Errorf("capability path %q must start with '/'", entry)
		}
		mode, ok := ir.ParseCapMode(modeStr)
		if !ok {
			return nil, fmt.Errorf("invalid capability mode %q in %q", modeStr, entry)
		}
		out = append(out, ir.UsesRow{Path: path, Mode: mode})
	}
	return out, nil
}

// ValidateCapabilities checks that every `uses` row declared across mod's
// functions is subsumed by the manifest's `[capabilities]` allowlist.
func ValidateCapabilities(mod *ir.Module, m *Manifest) []error {
	if m == nil || len(m.Capabilities) == 0 {
		return nil
	}
	allowed, err := m.ParsedCapabilities()
	if err != nil {
		return []error{err}
	}
	var errs []error
	for _, fn := range mod.Funcs {
		for _, need := range fn.Uses {
			if !ir.UsesSubsumes(allowed, need) {
				errs = append(errs, fmt.Errorf("KD4202: function %s requires %s, which exceeds kuda.toml [capabilities]", fn.Name, need.String()))
			}
		}
	}
	return errs
}

func stripTOMLComment(s string) string {
	inQuote := byte(0)
	escaped := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			escaped = false
			continue
		}
		if inQuote != 0 {
			if c == '\\' && inQuote == '"' {
				escaped = true
			} else if c == inQuote {
				inQuote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			inQuote = c
		} else if c == '#' {
			return s[:i]
		}
	}
	return s
}

func parseTOMLString(val string) (string, error) {
	v := strings.TrimSpace(val)
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		return strconv.Unquote(v)
	}
	if len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'' {
		return v[1 : len(v)-1], nil
	}
	return v, nil
}

func parseTOMLStringArray(val string) ([]string, error) {
	v := strings.TrimSpace(val)
	if !strings.HasPrefix(v, "[") || !strings.HasSuffix(v, "]") {
		return nil, fmt.Errorf("expected array [...], got %q", val)
	}
	inner := strings.TrimSpace(v[1 : len(v)-1])
	if inner == "" {
		return nil, nil
	}
	parts := splitTOMLComma(inner)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		s, err := parseTOMLString(p)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func parseTOMLDep(val string) (Dependency, error) {
	v := strings.TrimSpace(val)
	if strings.HasPrefix(v, "{") && strings.HasSuffix(v, "}") {
		var dep Dependency
		inner := strings.TrimSpace(v[1 : len(v)-1])
		for _, part := range splitTOMLComma(inner) {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			eq := strings.IndexByte(part, '=')
			if eq <= 0 {
				return dep, fmt.Errorf("invalid inline dependency entry %q", part)
			}
			k := strings.TrimSpace(part[:eq])
			rawVal := part[eq+1:]
			switch k {
			case "path":
				s, err := parseTOMLString(rawVal)
				if err != nil {
					return dep, err
				}
				dep.Path = s
			case "version":
				s, err := parseTOMLString(rawVal)
				if err != nil {
					return dep, err
				}
				dep.Version = s
			case "caps":
				arr, err := parseTOMLStringArray(rawVal)
				if err != nil {
					return dep, err
				}
				dep.Caps = arr
				dep.HasCaps = true
			case "pure":
				bv, err := strconv.ParseBool(strings.TrimSpace(rawVal))
				if err != nil {
					return dep, fmt.Errorf("invalid pure flag %q: %w", rawVal, err)
				}
				dep.Pure = bv
			case "unsafe":
				bv, err := strconv.ParseBool(strings.TrimSpace(rawVal))
				if err != nil {
					return dep, fmt.Errorf("invalid unsafe flag %q: %w", rawVal, err)
				}
				dep.Unsafe = bv
			case "max_arena":
				s, err := parseTOMLString(rawVal)
				if err != nil {
					return dep, err
				}
				dep.MaxArena = s
			}
		}
		return dep, nil
	}
	s, err := parseTOMLString(v)
	if err != nil {
		return Dependency{}, err
	}
	// Heuristic: relative or slash-prefixed strings are local paths.
	if strings.HasPrefix(s, ".") || strings.HasPrefix(s, "/") || strings.Contains(s, "/") {
		return Dependency{Path: s}, nil
	}
	return Dependency{Version: s}, nil
}

func splitTOMLComma(s string) []string {
	var parts []string
	var cur strings.Builder
	inQuote := byte(0)
	escaped := false
	bracketDepth := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			cur.WriteByte(c)
			escaped = false
			continue
		}
		if inQuote != 0 {
			if c == '\\' && inQuote == '"' {
				escaped = true
			} else if c == inQuote {
				inQuote = 0
			}
			cur.WriteByte(c)
			continue
		}
		switch c {
		case '"', '\'':
			inQuote = c
			cur.WriteByte(c)
		case '[':
			bracketDepth++
			cur.WriteByte(c)
		case ']':
			if bracketDepth > 0 {
				bracketDepth--
			}
			cur.WriteByte(c)
		case ',':
			if bracketDepth == 0 {
				parts = append(parts, cur.String())
				cur.Reset()
			} else {
				cur.WriteByte(c)
			}
		default:
			cur.WriteByte(c)
		}
	}
	if cur.Len() > 0 {
		parts = append(parts, cur.String())
	}
	return parts
}

func sanitizePkgName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "main"
	}
	return b.String()
}
