package kdm

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
)

// CompileEntry compiles the exact bytes read by a file-based command.
// The directory of the entry file bounds import resolution. For a site
// spanning several directories use CompileWithOptions and its RootDir.
// A non-nil watch records dependencies, even when a helper fails to build.
func CompileEntry(path string, src []byte, watch *SourceWatch) (*Program, []Diagnostic, error) {
	return compileWithOptions(filepath.Base(path), src, entryOptions(path, ""), watch)
}

// CheckEntry resolves the same imports as CompileEntry and returns a
// partial syntax tree for editors. For a site, supply its root directory.
// The empty root selects the entry's own directory.
func CheckEntry(path string, src []byte, root string) (*File, []Diagnostic) {
	return checkWithOptions(filepath.Base(path), src, entryOptions(path, root), nil)
}

func entryOptions(path, root string) CompileOptions {
	dir := filepath.Dir(path)
	if root == "" {
		root = dir
	}
	return CompileOptions{BaseDir: dir, RootDir: root}
}

// SourceWatch tracks file choices and contents across one compilation.
// Use a fresh instance for each build. Changed may run concurrently after
// compilation ends. It checks the actual inputs, including missing imports.
type SourceWatch struct {
	root  string
	paths map[string]string
	files map[string]sourceStamp
}
type sourceStamp struct {
	sum      [sha256.Size]byte
	readable bool
}

func (w *SourceWatch) choice(path, real string) {
	if w != nil {
		w.paths[path] = real
	}
}

// Changed reports whether any previously resolved file has changed or a
// missing candidate now exists. Never read a newly redirected symlink.
func (w *SourceWatch) Changed() bool {
	if w == nil {
		return false
	}
	rs := resolveState{rootDir: w.root}
	for path, previous := range w.paths {
		real := ""
		if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() {
			if resolved, ok := rs.withinRoot(path); ok {
				real = resolved
			}
		}
		if real != previous {
			return true
		}
	}
	for path, previous := range w.files {
		src, err := rs.readSource(path)
		if (err == nil) != previous.readable || (err == nil && sha256.Sum256(src) != previous.sum) {
			return true
		}
	}
	return false
}

func (rs *resolveState) readSource(path string) ([]byte, error) {
	if rs.rootDir == "" {
		return os.ReadFile(path)
	}
	rel, err := filepath.Rel(rs.rootDir, path)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, fmt.Errorf("import outside project root")
	}
	root, err := os.OpenRoot(rs.rootDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.ReadFile(rel)
}

func (rs *resolveState) loadSource(path string, embedded []byte) ([]byte, error) {
	// Declarations in a component are already part of its source bytes.
	if rs.inputByPath == nil && embedded != nil {
		return embedded, nil
	}
	src := embedded
	name := "module/" + path
	if embedded == nil {
		var err error
		src, err = rs.readSource(path)
		if rs.watch != nil && err != nil {
			rs.watch.files[path] = sourceStamp{}
		}
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(rs.baseDir, path)
		if err != nil {
			return nil, err
		}
		name = "file/" + filepath.ToSlash(rel)
	}
	// Only the stable relative name and bytes read by this compilation
	// go into the receipt. No absolute checkout paths or second read.
	sum := sha256.Sum256(src)
	if rs.watch != nil && embedded == nil {
		rs.watch.files[path] = sourceStamp{sum, true}
	}
	rs.inputByPath[path] = sourceInput{name, sum}
	return src, nil
}

type sourceInput struct {
	name string
	sum  [sha256.Size]byte
}

// SourceSHA256 binds a proof to its entry and imported sources. Keep the
// plain SHA-256 of the entry when it has no external dependencies.
func (f *File) SourceSHA256(src []byte) string {
	if f == nil || len(f.inputs) == 0 {
		return sha256Hex(src)
	}
	h := sha256.New()
	h.Write([]byte("kdm-sources-v1\x00"))
	root := sha256.Sum256(src)
	h.Write(root[:])
	for _, input := range f.inputs {
		h.Write([]byte(input.name))
		h.Write([]byte{0})
		h.Write(input.sum[:])
	}
	return hex.EncodeToString(h.Sum(nil))
}
