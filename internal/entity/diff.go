package entity

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// List reads a file or a directory tree. File names are relative to the
// directory so comparing two checkouts does not report every entity as moved.
func List(path string) ([]DeclEntity, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	out := []DeclEntity{}
	err = filepath.WalkDir(path, func(p string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if p != path && strings.HasPrefix(entry.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if info.IsDir() && (filepath.Ext(p) != ".kd" || entry.Type()&os.ModeSymlink != 0) {
			return nil
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		name := p
		if info.IsDir() {
			name, err = filepath.Rel(path, p)
			if err != nil {
				return err
			}
		}
		m, err := Extract(filepath.ToSlash(name), src)
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		out = append(out, m.Decls...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(out, func(a, b DeclEntity) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

type Change struct {
	ID        string   `json:"id"`
	Kind      string   `json:"kind"`
	OldFile   string   `json:"old_file,omitempty"`
	File      string   `json:"file,omitempty"`
	Widenings []string `json:"widenings,omitempty"`
}

// Diff reports movement and capability widening independently from edits.
// The body digest includes the signature, so a signature change takes priority.
func Diff(old, next []DeclEntity) ([]Change, error) {
	index := func(ds []DeclEntity) (map[string]DeclEntity, error) {
		byID := map[string]DeclEntity{}
		for _, d := range ds {
			if prev, ok := byID[d.ID]; ok {
				return nil, fmt.Errorf("duplicate %s in %s and %s", d.ID, prev.File, d.File)
			}
			byID[d.ID] = d
		}
		return byID, nil
	}
	a, err := index(old)
	if err != nil {
		return nil, err
	}
	b, err := index(next)
	if err != nil {
		return nil, err
	}
	out := []Change{}
	for _, id := range keys(a, b) {
		x, y := a[id], b[id]
		record := func(kind string, paths []string) {
			out = append(out, Change{id, kind, x.File, y.File, paths})
		}
		switch {
		case x.ID == "":
			record("added", nil)
		case y.ID == "":
			record("removed", nil)
		default:
			if x.File != y.File {
				record("moved", nil)
			}
			if x.SigDigest != y.SigDigest {
				record("sig_changed", nil)
			} else if x.BodyDigest != y.BodyDigest {
				record("body_changed", nil)
			}
		}
		if paths := Widenings(x, y); len(paths) > 0 {
			record("cap_widened", paths)
		}
	}
	return out, nil
}
