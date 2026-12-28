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
	Module  string `json:"module,omitempty"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Edition string `json:"edition,omitempty"`
	SrcDir  string `json:"src_dir,omitempty"`
}

// Dependency (aliased as DepSpec) describes an entry under `[dependencies]` in `kuda.toml`,
// including optional default-deny capability and budget ceilings.
type Dependency struct {
	Path, Module, Version, MaxArena string
	Caps                            []string
	HasCaps, Pure, Unsafe, Private  bool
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
	Replace      map[string]string     `json:"replace,omitempty"`
	Private      []string              `json:"private,omitempty"`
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
		Package:      PackageMeta{Name: sanitizePkgName(name), Version: "0.1.0", Edition: "2026"},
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
	m := &Manifest{Package: PackageMeta{Version: "0.1.0", Edition: "2026"}, Dependencies: make(map[string]Dependency), Replace: make(map[string]string)}

	section := ""
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")

	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(stripTOMLComment(lines[i]))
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
			case "module":
				m.Package.Module = s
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
			dep, err := parseTOMLDep(key, val)
			if err != nil {
				return nil, fmt.Errorf("line %d: [dependencies].%s: %w", i+1, key, err)
			}
			if dep.Module != "" && strings.Contains(key, "/") {
				key = dep.Module[strings.LastIndexByte(dep.Module, '/')+1:]
			}
			m.Dependencies[key] = dep
		case "replace":
			s, err := parseTOMLString(val)
			if err != nil {
				return nil, fmt.Errorf("line %d: [replace].%s: %w", i+1, key, err)
			}
			m.Replace[key] = s
		case "modules":
			if key == "private" {
				arr, err := parseTOMLStringArray(val)
				if err != nil {
					return nil, fmt.Errorf("line %d: [modules].%s: %w", i+1, key, err)
				}
				m.Private = append(m.Private, arr...)
			}
		case "capabilities":
			if key == "paths" || key == "allow" || key == "default" || key == "uses" {
				arr, err := parseTOMLStringArray(val)
				if err != nil {
					return nil, fmt.Errorf("line %d: [capabilities].%s: %w", i+1, key, err)
				}
				m.Capabilities = append(m.Capabilities, arr...)
			} else if strings.HasPrefix(key, "/") {
				mode, err := parseTOMLString(val)
				if err != nil {
					return nil, fmt.Errorf("line %d: [capabilities].%s: %w", i+1, key, err)
				}
				m.Capabilities = append(m.Capabilities, key+":"+mode)
			}
		case "targets":
			if key == "enabled" || key == "targets" || key == "default" {
				arr, err := parseTOMLStringArray(val)
				if err != nil {
					return nil, fmt.Errorf("line %d: [targets].%s: %w", i+1, key, err)
				}
				m.Targets = arr
			}
		case "workspace":
			if key == "members" {
				arr, err := parseTOMLStringArray(val)
				if err != nil {
					return nil, fmt.Errorf("line %d: [workspace].%s: %w", i+1, key, err)
				}
				m.Workspace.Members = arr
			}
		}
	}

	if m.Package.Name == "" && m.Package.Module != "" {
		m.Package.Name = sanitizePkgName(m.Package.Module[strings.LastIndexByte(m.Package.Module, '/')+1:])
	}
	if m.Package.Name == "" && len(m.Workspace.Members) == 0 {
		return nil, fmt.Errorf("[package].name or [package].module is required")
	}
	return m, nil
}

func fmtQuotedList(items []string) string {
	out := make([]string, len(items))
	for i, s := range items {
		out[i] = fmt.Sprintf("%q", s)
	}
	return "[" + strings.Join(out, ", ") + "]"
}

func sortedMapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Format serializes m deterministically as canonical `kuda.toml`.
func (m *Manifest) Format() []byte {
	var b strings.Builder
	if m.Package.Name != "" || m.Package.Module != "" {
		b.WriteString("[package]\n")
		for _, kv := range [][2]string{{"module", m.Package.Module}, {"name", m.Package.Name}, {"version", m.Package.Version}, {"edition", m.Package.Edition}, {"src_dir", m.Package.SrcDir}} {
			if kv[1] != "" {
				fmt.Fprintf(&b, "%s = %q\n", kv[0], kv[1])
			}
		}
	}
	if len(m.Workspace.Members) > 0 {
		fmt.Fprintf(&b, "\n[workspace]\nmembers = %s\n", fmtQuotedList(m.Workspace.Members))
	}
	if len(m.Private) > 0 {
		fmt.Fprintf(&b, "\n[modules]\nprivate = %s\n", fmtQuotedList(m.Private))
	}
	if len(m.Dependencies) > 0 {
		b.WriteString("\n[dependencies]\n")
		for _, k := range sortedMapKeys(m.Dependencies) {
			d := m.Dependencies[k]
			hasPolicy := d.HasCaps || d.Pure || d.Unsafe || d.Private || d.MaxArena != ""
			if d.Path == "" && d.Module != "" && !hasPolicy {
				fmt.Fprintf(&b, "%s = %q\n", k, d.Module+"@"+d.Version)
			} else if d.Path == "" && d.Module == "" && !hasPolicy {
				fmt.Fprintf(&b, "%s = %q\n", k, d.Version)
			} else {
				var fields []string
				for _, kv := range [][2]string{{"path", d.Path}, {"module", d.Module}, {"version", d.Version}, {"max_arena", d.MaxArena}} {
					if kv[1] != "" {
						fields = append(fields, fmt.Sprintf("%s = %q", kv[0], kv[1]))
					}
				}
				if d.Private {
					fields = append(fields, "private = true")
				}
				if d.HasCaps {
					fields = append(fields, "caps = "+fmtQuotedList(sortedCopy(d.Caps)))
				}
				if d.Pure {
					fields = append(fields, "pure = true")
				}
				if d.Unsafe {
					fields = append(fields, "unsafe = true")
				}
				fmt.Fprintf(&b, "%s = { %s }\n", k, strings.Join(fields, ", "))
			}
		}
	}
	if len(m.Replace) > 0 {
		b.WriteString("\n[replace]\n")
		for _, k := range sortedMapKeys(m.Replace) {
			fmt.Fprintf(&b, "%s = %q\n", k, m.Replace[k])
		}
	}
	if len(m.Capabilities) > 0 {
		fmt.Fprintf(&b, "\n[capabilities]\nallow = %s\n", fmtQuotedList(m.Capabilities))
	}
	if len(m.Targets) > 0 {
		fmt.Fprintf(&b, "\n[targets]\nenabled = %s\n", fmtQuotedList(m.Targets))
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
	var q byte
	esc := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if esc {
			esc = false
		} else if q != 0 {
			if c == '\\' && q == '"' {
				esc = true
			} else if c == q {
				q = 0
			}
		} else if c == '"' || c == '\'' {
			q = c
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
	var out []string
	for _, p := range splitTOMLComma(strings.TrimSpace(v[1 : len(v)-1])) {
		if p = strings.TrimSpace(p); p != "" {
			s, err := parseTOMLString(p)
			if err != nil {
				return nil, err
			}
			out = append(out, s)
		}
	}
	return out, nil
}

func parseTOMLDep(key, val string) (Dependency, error) {
	v := strings.TrimSpace(val)
	var dep Dependency
	if strings.HasPrefix(v, "{") && strings.HasSuffix(v, "}") {
		for _, part := range splitTOMLComma(strings.TrimSpace(v[1 : len(v)-1])) {
			k, rv, ok := strings.Cut(strings.TrimSpace(part), "=")
			if strings.TrimSpace(part) == "" {
				continue
			}
			if !ok || strings.TrimSpace(k) == "" {
				return dep, fmt.Errorf("invalid inline dependency entry %q", part)
			}
			var err error
			switch k = strings.TrimSpace(k); k {
			case "path":
				dep.Path, err = parseTOMLString(rv)
			case "module":
				dep.Module, err = parseTOMLString(rv)
			case "version":
				dep.Version, err = parseTOMLString(rv)
			case "max_arena":
				dep.MaxArena, err = parseTOMLString(rv)
			case "caps":
				dep.Caps, err = parseTOMLStringArray(rv)
				dep.HasCaps = true
			case "pure":
				dep.Pure, err = strconv.ParseBool(strings.TrimSpace(rv))
			case "unsafe":
				dep.Unsafe, err = strconv.ParseBool(strings.TrimSpace(rv))
			case "private":
				dep.Private, err = strconv.ParseBool(strings.TrimSpace(rv))
			}
			if err != nil {
				return dep, err
			}
		}
		return dep, nil
	}
	s, err := parseTOMLString(v)
	if err != nil {
		return dep, err
	}
	if strings.HasPrefix(s, ".") || strings.HasPrefix(s, "/") {
		return Dependency{Path: s}, nil
	}
	if mod, ver, ok := strings.Cut(s, "@"); ok && mod != "" && ver != "" {
		return Dependency{Module: mod, Version: ver}, nil
	}
	if strings.Contains(key, "/") {
		return Dependency{Module: key, Version: s}, nil
	}
	if strings.Contains(s, "/") {
		return Dependency{Path: s}, nil
	}
	return Dependency{Version: s}, nil
}

func kudaModCacheDir() string {
	if d := strings.TrimSpace(os.Getenv("KUDA_MOD_CACHE")); d != "" {
		return d
	}
	if d := strings.TrimSpace(os.Getenv("XDG_CACHE_HOME")); d != "" {
		return filepath.Join(d, "kuda", "mod")
	}
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return filepath.Join(h, ".cache", "kuda", "mod")
	}
	return filepath.Join(".kuda", "mod")
}

func lookupModReplace(cur, root *Manifest, alias, mod string) string {
	for _, pair := range strings.Split(os.Getenv("KUDA_REPLACE"), ",") {
		if k, v, ok := strings.Cut(strings.TrimSpace(pair), "="); ok && strings.TrimSpace(v) != "" && (strings.TrimSpace(k) == alias || (mod != "" && strings.TrimSpace(k) == mod)) {
			return strings.TrimSpace(v)
		}
	}
	for _, m := range []*Manifest{cur, root} {
		if m != nil {
			if v := m.Replace[alias]; v != "" {
				return v
			}
			if mod != "" && m.Replace[mod] != "" {
				return m.Replace[mod]
			}
		}
	}
	return ""
}

func isPrivateMod(mod string, cur, root *Manifest) bool {
	var pats []string
	for _, m := range []*Manifest{cur, root} {
		if m != nil {
			pats = append(pats, m.Private...)
		}
	}
	for _, env := range []string{os.Getenv("KUDA_PRIVATE"), os.Getenv("GOPRIVATE")} {
		for _, p := range strings.Split(env, ",") {
			if p = strings.TrimSpace(p); p != "" {
				pats = append(pats, p)
			}
		}
	}
	for _, p := range pats {
		if ok, _ := filepath.Match(p, mod); ok || strings.HasPrefix(mod, strings.TrimSuffix(p, "*")) {
			return true
		}
	}
	return false
}

func splitTOMLComma(s string) []string {
	var parts []string
	var cur strings.Builder
	var q byte
	esc, depth := false, 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if esc {
			esc = false
		} else if q != 0 {
			if c == '\\' && q == '"' {
				esc = true
			} else if c == q {
				q = 0
			}
		} else if c == '"' || c == '\'' {
			q = c
		} else if c == '[' {
			depth++
		} else if c == ']' && depth > 0 {
			depth--
		} else if c == ',' && depth == 0 {
			parts = append(parts, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(c)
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
