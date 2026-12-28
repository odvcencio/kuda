package check

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/overlay"
	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/gotreesitter/taproot/walk"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/internal/embedded"
	"github.com/odvcencio/kuda/internal/mathcall"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/kdm"
	"github.com/odvcencio/kuda/pkg"
)

type stdlibCatalog struct {
	files   map[string]*FileIndex
	symbols map[string]*DeclHIR
	exports map[string]map[string]string
}

var (
	stdlibOnce sync.Once
	stdlibCat  *stdlibCatalog
)

func getStdlibCatalog(lang *gts.Language) *stdlibCatalog {
	stdlibOnce.Do(func() {
		cat := &stdlibCatalog{
			files:   make(map[string]*FileIndex, 8),
			symbols: make(map[string]*DeclHIR, 96),
			exports: make(map[string]map[string]string, 8),
		}
		if lang == nil {
			var err error
			lang, err = grammar.Language()
			if err != nil {
				stdlibCat = cat
				return
			}
		}
		parser := gts.NewParser(lang)
		for path, src := range embedded.All {
			semiSrc := frontend.InsertSemicolons(src)
			tree, err := parser.Parse(semiSrc)
			if err != nil || tree == nil {
				continue
			}
			fi := LowerFile(path, lang, semiSrc, tree.RootNode(), nil, nil)
			tree.Release()
			cat.files[fi.Package] = fi
			exp := cat.exports[fi.Package]
			if exp == nil {
				exp = make(map[string]string, len(fi.Decls))
				cat.exports[fi.Package] = exp
			}
			for _, d := range fi.Decls {
				cat.symbols[d.ID] = d
				if d.Kind != KindTest && d.Kind != KindVerify && d.Pub {
					exp[d.ExportName()] = d.ID
				}
			}
		}
		stdlibCat = cat
	})
	return stdlibCat
}

type FileDiag struct {
	File, DeclID string
	Diag         diag.Diagnostic
	Rendered     string
}

type CheckStats struct {
	ChangedFiles, ChangedRangesCount, DeclsReLowered int
	SigChangedDecls, BodyOnlyDecls, DeclsRechecked   int
	TotalDecls, TotalTests, SkippedTests             int
	AffectedTests                                    []string
	SkippedTestsPct                                  float64
	MerkleRoot                                       string
}

type CheckResult struct {
	Diagnostics []FileDiag
	Stats       CheckStats
	ModFiles    map[string]*FileIndex
	OverlaySyms map[string]*DeclHIR
}

type InspectInfo struct {
	File              string   `json:"file"`
	Line              int      `json:"line"`
	Package           string   `json:"package"`
	Symbol            string   `json:"symbol"`
	Kind              string   `json:"kind"`
	Pub               bool     `json:"pub"`
	InferredSignature string   `json:"inferredSignature"`
	SigDigest         string   `json:"sigDigest"`
	BodyDigest        string   `json:"bodyDigest"`
	DeclaredUses      []string `json:"declaredUses"`
	DirectUses        []string `json:"directUses"`
	ActiveUses        []string `json:"activeUses"`
	Callees           []string `json:"callees"`
	Callers           []string `json:"callers"`
	AffectedTests     []string `json:"affectedTests"`
	TotalTests        int      `json:"totalTests"`
	SkippedTestsPct   float64  `json:"skippedTestsPct"`
	AcidSummary       string   `json:"acidSummary"`
}

// WorkspaceIndex is an immutable snapshot of a parsed and checked Kuda (.kd)
// workspace backed by gotreesitter/overlay. Multiple goroutines (e.g. 8 speculative
// coding agents) can call CheckFork concurrently on sibling overlay.Fork() views.
type WorkspaceIndex struct {
	module                        string
	Lang                          *gts.Language
	Layer                         *overlay.Layer
	Files                         map[string]*FileIndex
	Symbols                       map[string]*DeclHIR
	PkgExports                    map[string]map[string]string
	ShortPkg                      map[string]string // trailing segment (e.g. "wire") -> full pkg ("std.wire")
	Callees, RevCallers, RevTypes map[string][]string
	DiagsByFile                   map[string][]FileDiag
	TotalTests                    int
	MerkleRoot                    [32]byte
}

// LoadPath loads a single .kd file or an entire directory tree of .kd files into an overlay.Layer.
func LoadPath(targetPath string) (*overlay.Layer, *gts.Language, error) {
	lang, err := grammar.Language()
	if err != nil {
		return nil, nil, err
	}
	info, err := os.Stat(targetPath)
	if err != nil {
		return nil, nil, err
	}
	root := overlay.New()
	if !info.IsDir() {
		raw, err := os.ReadFile(targetPath)
		if err != nil {
			root.Close()
			return nil, nil, err
		}
		name := filepath.ToSlash(filepath.Clean(targetPath))
		if err := root.Put(name, overlay.Document{Language: lang, Source: frontend.InsertSemicolons(raw)}); err != nil {
			root.Close()
			return nil, nil, err
		}
		return root, lang, nil
	}
	_, manifestErr := os.Stat(filepath.Join(targetPath, pkg.DefaultManifestFile))
	isProject := manifestErr == nil
	err = filepath.WalkDir(targetPath, func(p string, d os.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return werr
		}
		if isProject && strings.HasSuffix(p, ".kdm") {
			raw, rerr := os.ReadFile(p)
			if rerr != nil {
				return rerr
			}
			lowered, lerr := kdm.EmitKD(p, raw)
			if lerr != nil {
				return lerr
			}
			rel, rerr := filepath.Rel(targetPath, p)
			if rerr != nil {
				rel = p
			}
			return root.Put(filepath.ToSlash(rel)+".kd", overlay.Document{Language: lang, Source: frontend.InsertSemicolons(lowered)})
		}
		if !strings.HasSuffix(p, ".kd") {
			return nil
		}
		raw, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		rel, rerr := filepath.Rel(targetPath, p)
		if rerr != nil {
			rel = p
		}
		return root.Put(filepath.ToSlash(rel), overlay.Document{Language: lang, Source: frontend.InsertSemicolons(raw)})
	})
	if err != nil {
		root.Close()
		return nil, nil, err
	}
	return root, lang, nil
}

// CheckPath loads targetPath (.kd file or workspace directory) into an overlay.Layer
// and builds the complete two-level Merkle WorkspaceIndex. Caller owns idx.Layer.Close().
// checkFrontendParityDiags runs targeted frontend AST passes that have no
// single-declaration HIR equivalent yet (error unions, @unit dimensions,
// linear consumption, and par-block races) so `kuda check` and `kuda lsp`
// match `kuda build` without slowing down files that omit those features.
func checkFrontendParityDiags(p string, src []byte) []FileDiag {
	s := string(src)
	needErr := strings.Contains(s, "!") || strings.Contains(s, "@trace")
	needUnit := strings.Contains(s, "@unit")
	needLin := strings.Contains(s, "linear")
	needPar := strings.Contains(s, "par")
	if !needErr && !needUnit && !needLin && !needPar {
		return nil
	}
	af, _, perr := frontend.Parse(p, src)
	if perr != nil || af == nil {
		return nil
	}
	var out []FileDiag
	appendDiags := func(ds []diag.Diagnostic) {
		for _, ed := range ds {
			out = append(out, FileDiag{File: p, Diag: ed})
		}
	}
	if needErr {
		_, ediags := frontend.CheckErrorUnions(af)
		appendDiags(ediags)
	}
	if needUnit {
		_, udiags := frontend.CheckUnitDimensions(af)
		appendDiags(udiags)
	}
	if needLin {
		appendDiags(frontend.CheckLinearAndCancelSafety(af))
	}
	if needPar {
		appendDiags(frontend.CheckParBlockRaces(af))
	}
	return out
}

func isFrontendParityDiagCode(code string) bool {
	switch code {
	case "KD2903", "KD2904", "KD3007", "KD3101", "KD3102":
		return true
	}
	return strings.HasPrefix(code, "KD32")
}

func CheckPath(targetPath string) (*WorkspaceIndex, *CheckResult, error) {
	var module string
	var rootDir string
	if info, err := os.Stat(targetPath); err == nil && info.IsDir() {
		rootDir = targetPath
		manifest, err := pkg.LoadManifest(filepath.Join(targetPath, pkg.DefaultManifestFile))
		if err == nil {
			module = manifest.Package.Name
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, nil, err
		}
	}
	layer, lang, err := LoadPath(targetPath)
	if err != nil {
		return nil, nil, err
	}
	idx, res, err := buildWorkspaceIndex(lang, layer, module, rootDir)
	if err != nil {
		layer.Close()
		return nil, nil, err
	}
	return idx, res, nil
}

func BuildWorkspaceIndex(lang *gts.Language, layer *overlay.Layer) (*WorkspaceIndex, *CheckResult, error) {
	return buildWorkspaceIndex(lang, layer, "", "")
}

func buildWorkspaceIndex(lang *gts.Language, layer *overlay.Layer, module, rootDir string) (*WorkspaceIndex, *CheckResult, error) {
	if lang == nil {
		var err error
		lang, err = grammar.Language()
		if err != nil {
			return nil, nil, err
		}
	}
	names := layer.Names()
	idx := &WorkspaceIndex{
		module: module,
		Lang:   lang, Layer: layer,
		Files:       make(map[string]*FileIndex, len(names)),
		Symbols:     make(map[string]*DeclHIR, len(names)*16),
		PkgExports:  make(map[string]map[string]string, 32),
		ShortPkg:    make(map[string]string, 32),
		Callees:     make(map[string][]string, len(names)*14),
		RevCallers:  make(map[string][]string, len(names)*10),
		RevTypes:    make(map[string][]string, len(names)*4),
		DiagsByFile: make(map[string][]FileDiag, len(names)),
	}

	type parsedUnit struct {
		fi    *FileIndex
		sdiag []FileDiag
		err   error
	}
	units := make([]parsedUnit, len(names))
	workers := max(1, runtime.GOMAXPROCS(0))
	var wg sync.WaitGroup
	var next int
	var mu sync.Mutex
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				i := next
				next++
				mu.Unlock()
				if i >= len(names) {
					return
				}
				p := names[i]
				tree, err := layer.Tree(p)
				if err != nil {
					units[i].err = fmt.Errorf("parse %s: %w", p, err)
					return
				}
				src, _ := layer.Source(p)
				parseSrc := src
				rootNode := tree.RootNode()
				var reparsed *gts.Tree
				if rootNode.HasError() {
					if semi := frontend.InsertSemicolons(src); !bytes.Equal(semi, src) {
						if t2, err2 := gts.NewParser(lang).Parse(semi); err2 == nil && t2 != nil {
							reparsed = t2
							parseSrc = semi
							rootNode = t2.RootNode()
						}
					}
				}
				fi := lowerFileInModule(p, lang, parseSrc, rootNode, nil, nil, module)
				var sd []FileDiag
				if fi.HasSyntax {
					sd = syntaxDiagnostics(p, lang, src, rootNode)
				}
				if reparsed != nil {
					reparsed.Release()
				}
				units[i] = parsedUnit{fi: fi, sdiag: sd}
			}
		}()
	}
	wg.Wait()

	for i, p := range names {
		if units[i].err != nil {
			return nil, nil, units[i].err
		}
		fi := units[i].fi
		fi.RootDir = rootDir
		idx.Files[p] = fi
		if len(units[i].sdiag) > 0 {
			idx.DiagsByFile[p] = units[i].sdiag
		}
		exp := idx.PkgExports[fi.Package]
		if exp == nil {
			exp = make(map[string]string, 32)
			idx.PkgExports[fi.Package] = exp
			short := shortPkgName(fi.Package)
			if _, exists := idx.ShortPkg[short]; !exists {
				idx.ShortPkg[short] = fi.Package
			}
		}
		for _, d := range fi.Decls {
			idx.Symbols[d.ID] = d
			if d.Kind == KindImpl {
				for _, m := range d.Methods {
					idx.Symbols[m.ID] = m
					exp[m.ExportName()] = m.ID
				}
				continue
			}
			if d.Kind != KindTest && d.Kind != KindVerify {
				exp[d.ExportName()] = d.ID
			} else {
				idx.TotalTests++
			}
		}
	}

	idx.rebuildEdgesAndInferUses()

	fileDiags := make([][]FileDiag, len(names))
	next = 0
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				i := next
				next++
				mu.Unlock()
				if i >= len(names) {
					return
				}
				p := names[i]
				fi := idx.Files[p]
				src, _ := layer.Source(p)
				out := append([]FileDiag(nil), idx.DiagsByFile[p]...)
				for _, d := range fi.Decls {
					out = append(out, checkDecl(d, fi, src, idx.resolveScopeExport, nil)...)
				}
				out = append(out, checkUnusedImportsFile(fi, src)...)
				out = append(out, checkFrontendParityDiags(p, src)...)
				fileDiags[i] = out
			}
		}()
	}
	wg.Wait()

	var allDiags []FileDiag
	for i, p := range names {
		idx.DiagsByFile[p] = fileDiags[i]
		allDiags = append(allDiags, fileDiags[i]...)
	}
	idx.MerkleRoot = computeWorkspaceMerkle(idx.Files)

	return idx, &CheckResult{
		Diagnostics: allDiags,
		Stats: CheckStats{
			ChangedFiles: len(names), DeclsReLowered: len(idx.Symbols),
			DeclsRechecked: len(idx.Symbols), TotalDecls: len(idx.Symbols),
			TotalTests: idx.TotalTests, MerkleRoot: hex.EncodeToString(idx.MerkleRoot[:8]),
		},
	}, nil
}

func shortPkgName(pkg string) string {
	if idx := strings.LastIndexByte(pkg, '.'); idx >= 0 {
		return pkg[idx+1:]
	}
	return pkg
}

func (idx *WorkspaceIndex) lookupExport(pkg, name string) (*DeclHIR, bool) {
	if m, ok := idx.PkgExports[pkg]; ok {
		if id, ok := m[name]; ok {
			d, exists := idx.Symbols[id]
			return d, exists
		}
	}
	if full, ok := idx.ShortPkg[pkg]; ok {
		if m, ok := idx.PkgExports[full]; ok {
			if id, ok := m[name]; ok {
				d, exists := idx.Symbols[id]
				return d, exists
			}
		}
	}
	if embedded.IsImport(pkg) {
		cat := getStdlibCatalog(idx.Lang)
		if m, ok := cat.exports[pkg]; ok {
			if id, ok := m[name]; ok {
				d, exists := cat.symbols[id]
				return d, exists
			}
		}
	}
	return nil, false
}

func (idx *WorkspaceIndex) resolveScopeExport(fi *FileIndex, scope, name string) (*DeclHIR, bool) {
	return resolveScopeWith(fi, scope, name, idx.lookupExport)
}

func resolveScopeWith(fi *FileIndex, scope, name string, getExport func(pkg, name string) (*DeclHIR, bool)) (*DeclHIR, bool) {
	if scope == "" || scope == fi.Package {
		return getExport(fi.Package, name)
	}
	for _, im := range fi.Imports {
		if im.Alias == scope || im.Pkg == scope {
			return getExport(im.Pkg, name)
		}
	}
	return nil, false
}

func (idx *WorkspaceIndex) rebuildEdgesAndInferUses() {
	revC := make(map[string]map[string]struct{}, len(idx.Symbols))
	revT := make(map[string]map[string]struct{}, len(idx.Symbols)/4)
	for _, fi := range idx.Files {
		for _, d := range fi.Decls {
			var callees []string
			for _, cr := range callsWithMethods(d, fi, idx.resolveScopeExport) {
				if target, ok := idx.resolveScopeExport(fi, cr.Scope, cr.Name); ok && (target.Kind == KindFn || target.Kind == KindExtern) {
					callees = append(callees, target.ID)
					addEdge(revC, target.ID, d.ID)
				}
			}
			sort.Strings(callees)
			idx.Callees[d.ID] = callees
			for _, tn := range d.RawTypes {
				if target, ok := resolveTypeDecl(fi, tn, idx.resolveScopeExport); ok {
					addEdge(revT, target.ID, d.ID)
				}
			}
		}
	}
	for k, m := range revC {
		idx.RevCallers[k] = sortedKeys(m)
	}
	for k, m := range revT {
		idx.RevTypes[k] = sortedKeys(m)
	}
	inferPrivateUses(idx.Symbols, idx.Callees, func(id string) (*DeclHIR, bool) {
		decl, ok := idx.Symbols[id]
		return decl, ok
	})
}

func usesEqual(a, b []ir.UsesRow) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Path != b[i].Path || a[i].Mode != b[i].Mode {
			return false
		}
	}
	return true
}

func addEdge(g map[string]map[string]struct{}, from, to string) {
	if g[from] == nil {
		g[from] = make(map[string]struct{})
	}
	g[from][to] = struct{}{}
}

// CheckFork performs an incremental two-level Merkle check and exact affected-test
// selection on a forked overlay.Layer without mutating the base WorkspaceIndex.
func (idx *WorkspaceIndex) CheckFork(fork *overlay.Layer) (*CheckResult, error) {
	changedFiles, err := fork.ChangedSince(idx.Layer)
	if err != nil {
		return nil, err
	}
	if len(changedFiles) == 0 {
		return &CheckResult{
			Diagnostics: idx.allDiagnostics(),
			Stats: CheckStats{
				TotalDecls: len(idx.Symbols), TotalTests: idx.TotalTests,
				SkippedTests: idx.TotalTests, SkippedTestsPct: 100.0,
				MerkleRoot: hex.EncodeToString(idx.MerkleRoot[:8]),
			},
		}, nil
	}

	modFiles := make(map[string]*FileIndex, len(changedFiles))
	overlaySyms := make(map[string]*DeclHIR, len(changedFiles)*16)
	deletedSyms := make(map[string]*DeclHIR)
	overlayExports := make(map[string]map[string]string)
	syntaxDiags := make(map[string][]FileDiag, len(changedFiles))
	rangesCount, reLowered := 0, 0

	for _, path := range changedFiles {
		oldFI := idx.Files[path]
		src, exists := fork.Source(path)
		if !exists {
			if oldFI != nil {
				for _, d := range oldFI.Decls {
					deletedSyms[d.ID] = d
				}
			}
			continue
		}
		tree, err := fork.Tree(path)
		if err != nil {
			return nil, err
		}
		ranges, err := fork.ChangedRanges(path)
		if err != nil {
			return nil, err
		}
		rangesCount += len(ranges)

		parseSrc := src
		rootNode := tree.RootNode()
		lowerBase := oldFI
		lowerRanges := ranges
		var reparsed *gts.Tree
		if rootNode.HasError() {
			if semi := frontend.InsertSemicolons(src); !bytes.Equal(semi, src) {
				if t2, err2 := gts.NewParser(idx.Lang).Parse(semi); err2 == nil && t2 != nil {
					reparsed = t2
					parseSrc = semi
					rootNode = t2.RootNode()
					lowerBase = nil
					lowerRanges = nil
				}
			}
		}
		newFI := lowerFileInModule(path, idx.Lang, parseSrc, rootNode, lowerBase, lowerRanges, idx.module)
		modFiles[path] = newFI
		if newFI.HasSyntax {
			syntaxDiags[path] = syntaxDiagnostics(path, idx.Lang, src, rootNode)
		}
		if reparsed != nil {
			reparsed.Release()
		}
		for _, d := range newFI.Decls {
			if oldFI == nil || touchesAnyRange(d.StartByte, d.EndByte, ranges) || newFI.HasSyntax || oldFI.HasSyntax {
				reLowered++
			}
			overlaySyms[d.ID] = d
			if d.Kind == KindImpl {
				if overlayExports[newFI.Package] == nil {
					overlayExports[newFI.Package] = make(map[string]string)
				}
				for _, m := range d.Methods {
					overlaySyms[m.ID] = m
					overlayExports[newFI.Package][m.ExportName()] = m.ID
				}
				continue
			}
			if d.Kind != KindTest && d.Kind != KindVerify {
				if overlayExports[newFI.Package] == nil {
					overlayExports[newFI.Package] = make(map[string]string)
				}
				overlayExports[newFI.Package][d.ExportName()] = d.ID
				short := shortPkgName(newFI.Package)
				if short != newFI.Package {
					if overlayExports[short] == nil {
						overlayExports[short] = make(map[string]string)
					}
					overlayExports[short][d.ExportName()] = d.ID
				}
			}
		}
		if oldFI != nil {
			for _, oldD := range oldFI.Decls {
				if _, ok := overlaySyms[oldD.ID]; !ok {
					deletedSyms[oldD.ID] = oldD
				}
			}
		}
	}

	getSym := func(id string) (*DeclHIR, bool) {
		if _, del := deletedSyms[id]; del {
			return nil, false
		}
		if d, ok := overlaySyms[id]; ok {
			return d, true
		}
		if d, ok := idx.Symbols[id]; ok {
			return d, true
		}
		d, ok := getStdlibCatalog(idx.Lang).symbols[id]
		return d, ok
	}
	getExport := func(pkg, name string) (*DeclHIR, bool) {
		if m, ok := overlayExports[pkg]; ok {
			if id, ok := m[name]; ok {
				return getSym(id)
			}
		}
		if d, ok := idx.lookupExport(pkg, name); ok {
			if _, del := deletedSyms[d.ID]; del {
				return nil, false
			}
			if od, over := overlaySyms[d.ID]; over {
				return od, true
			}
			return d, true
		}
		return nil, false
	}
	resolveScope := func(fi *FileIndex, scope, name string) (*DeclHIR, bool) {
		return resolveScopeWith(fi, scope, name, getExport)
	}
	getFile := func(path string) *FileIndex {
		if fi, ok := modFiles[path]; ok {
			return fi
		}
		return idx.Files[path]
	}

	idx.inferForkUses(overlaySyms, deletedSyms, getSym, getFile, resolveScope)

	recheckSet := make(map[string]struct{}, 16)
	dirtyForTests := make(map[string]struct{}, 16)
	sigChanged, bodyOnly := 0, 0
	for id, delD := range deletedSyms {
		sigChanged++
		dirtyForTests[id] = struct{}{}
		for _, c := range idx.RevCallers[delD.ID] {
			recheckSet[c] = struct{}{}
		}
		for _, u := range idx.RevTypes[delD.ID] {
			recheckSet[u] = struct{}{}
		}
	}

	var sigQueue []string
	for id, newD := range overlaySyms {
		oldD, existed := idx.Symbols[id]
		if !existed || newD.SigDigest != oldD.SigDigest {
			sigChanged++
			recheckSet[id], dirtyForTests[id] = struct{}{}, struct{}{}
			sigQueue = append(sigQueue, id)
		} else if newD.BodyDigest != oldD.BodyDigest {
			bodyOnly++
			recheckSet[id], dirtyForTests[id] = struct{}{}, struct{}{}
			if newBorrowCheck(getFile(newD.File), resolveScope, nil).hasViewOutput(newD) {
				sigQueue = append(sigQueue, id)
			}
		}
	}

	seenSig := make(map[string]bool, len(sigQueue))
	for len(sigQueue) > 0 {
		cur := sigQueue[0]
		sigQueue = sigQueue[1:]
		if seenSig[cur] {
			continue
		}
		seenSig[cur] = true
		for _, callerID := range idx.RevCallers[cur] {
			if _, del := deletedSyms[callerID]; del {
				continue
			}
			recheckSet[callerID] = struct{}{}
			cd, ok := getSym(callerID)
			if ok && newBorrowCheck(getFile(cd.File), resolveScope, nil).hasViewOutput(cd) {
				sigQueue = append(sigQueue, callerID)
			}

		}
		for _, userID := range idx.RevTypes[cur] {
			if _, del := deletedSyms[userID]; !del {
				recheckSet[userID] = struct{}{}
			}
		}
	}

	recheckedByFile := make(map[string]map[string][]FileDiag)
	touched := make(map[string]bool, len(changedFiles)+len(recheckSet))
	for _, f := range changedFiles {
		touched[f] = true
	}
	for id := range recheckSet {
		if d, ok := getSym(id); ok {
			src, _ := fork.Source(d.File)
			touched[d.File] = true
			if recheckedByFile[d.File] == nil {
				recheckedByFile[d.File] = make(map[string][]FileDiag)
			}
			recheckedByFile[d.File][id] = checkDecl(d, getFile(d.File), src, resolveScope, nil)
		}
	}

	affectedTests := idx.selectAffectedTests(dirtyForTests, overlaySyms, deletedSyms, modFiles, resolveScope)

	var mergedDiags []FileDiag
	for path, oldList := range idx.DiagsByFile {
		if !touched[path] {
			mergedDiags = append(mergedDiags, oldList...)
			continue
		}
		if _, exists := fork.Source(path); !exists {
			continue
		}
		if sdiags, ok := syntaxDiags[path]; ok {
			mergedDiags = append(mergedDiags, sdiags...)
			if len(sdiags) == 0 {
				if src, ok2 := fork.Source(path); ok2 {
					mergedDiags = append(mergedDiags, checkUnusedImportsFile(getFile(path), src)...)
					mergedDiags = append(mergedDiags, checkFrontendParityDiags(path, src)...)
				}
			}
		} else {
			for _, fd := range oldList {
				if fd.DeclID == "" && fd.Diag.Code != "KD2050" && !isFrontendParityDiagCode(fd.Diag.Code) {
					mergedDiags = append(mergedDiags, fd)
				}
			}
			if src, ok2 := fork.Source(path); ok2 {
				mergedDiags = append(mergedDiags, checkUnusedImportsFile(getFile(path), src)...)
				mergedDiags = append(mergedDiags, checkFrontendParityDiags(path, src)...)
			}
		}
		oldByDecl := make(map[string][]FileDiag)
		for _, fd := range oldList {
			if fd.DeclID != "" {
				oldByDecl[fd.DeclID] = append(oldByDecl[fd.DeclID], fd)
			}
		}
		for _, d := range getFile(path).Decls {
			if _, was := recheckSet[d.ID]; was {
				mergedDiags = append(mergedDiags, recheckedByFile[path][d.ID]...)
			} else {
				mergedDiags = append(mergedDiags, oldByDecl[d.ID]...)
			}
		}
	}
	for path, sdiags := range syntaxDiags {
		if _, existed := idx.DiagsByFile[path]; !existed {
			mergedDiags = append(mergedDiags, sdiags...)
			for _, d := range modFiles[path].Decls {
				mergedDiags = append(mergedDiags, recheckedByFile[path][d.ID]...)
			}
		}
	}

	totalTests, existing := idx.TotalTests, 0
	for id, d := range overlaySyms {
		if _, ok := idx.Symbols[id]; ok {
			existing++
		} else if d.Kind == KindTest || d.Kind == KindVerify {
			totalTests++
		}
	}
	for _, d := range deletedSyms {
		if d.Kind == KindTest || d.Kind == KindVerify {
			totalTests--
		}
	}
	skipped := max(0, totalTests-len(affectedTests))
	skipPct := 100.0
	if totalTests > 0 {
		skipPct = float64(skipped) * 100.0 / float64(totalTests)
	}
	return &CheckResult{
		Diagnostics: mergedDiags, ModFiles: modFiles, OverlaySyms: overlaySyms,
		Stats: CheckStats{
			ChangedFiles: len(changedFiles), ChangedRangesCount: rangesCount,
			DeclsReLowered: reLowered, SigChangedDecls: sigChanged, BodyOnlyDecls: bodyOnly,
			DeclsRechecked: len(recheckSet),
			TotalDecls:     len(idx.Symbols) + len(overlaySyms) - existing - len(deletedSyms),
			AffectedTests:  affectedTests, TotalTests: totalTests,
			SkippedTests: skipped, SkippedTestsPct: skipPct,
			MerkleRoot: hex.EncodeToString(idx.MerkleRoot[:8]),
		},
	}, nil
}

func (idx *WorkspaceIndex) selectAffectedTests(dirty map[string]struct{}, overlaySyms, deletedSyms map[string]*DeclHIR, modFiles map[string]*FileIndex, resolveScope func(*FileIndex, string, string) (*DeclHIR, bool)) []string {
	extraRev := make(map[string][]string)
	for _, fi := range modFiles {
		for _, d := range fi.Decls {
			for _, cr := range callsWithMethods(d, fi, resolveScope) {
				if target, ok := resolveScope(fi, cr.Scope, cr.Name); ok {
					extraRev[target.ID] = append(extraRev[target.ID], d.ID)
				}
			}
		}
	}
	visited := make(map[string]bool, 16)
	queue := make([]string, 0, len(dirty))
	for id := range dirty {
		queue = append(queue, id)
	}
	var tests []string
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if visited[cur] {
			continue
		}
		visited[cur] = true
		if _, del := deletedSyms[cur]; !del {
			d, ok := overlaySyms[cur]
			if !ok {
				d, ok = idx.Symbols[cur]
			}
			if ok && (d.Kind == KindTest || d.Kind == KindVerify) {
				tests = append(tests, d.ID)
			}
		}
		for _, nexts := range [][]string{idx.RevCallers[cur], idx.RevTypes[cur], extraRev[cur]} {
			for _, nxt := range nexts {
				if !visited[nxt] {
					queue = append(queue, nxt)
				}
			}
		}
	}
	sort.Strings(tests)
	return tests
}

func (idx *WorkspaceIndex) AffectedTestsLive(symID string, live *CheckResult) []string {
	if live == nil {
		return idx.selectAffectedTests(map[string]struct{}{symID: {}}, nil, nil, nil, idx.resolveScopeExport)
	}
	getExp := func(pkg, name string) (*DeclHIR, bool) {
		for _, d := range live.OverlaySyms {
			if (d.Package == pkg || shortPkgName(d.Package) == pkg) && d.ExportName() == name && d.Kind != KindTest && d.Kind != KindVerify {
				return d, true
			}
		}
		return idx.lookupExport(pkg, name)
	}
	resScope := func(fi *FileIndex, scope, name string) (*DeclHIR, bool) {
		return resolveScopeWith(fi, scope, name, getExp)
	}
	return idx.selectAffectedTests(map[string]struct{}{symID: {}}, live.OverlaySyms, nil, live.ModFiles, resScope)
}

// InspectAt implements Plan 9 `acid` introspection on a live or base WorkspaceIndex
// for both `kuda acid file.kd:line` CLI calls and `acid/inspect` LSP JSON-RPC requests.
func (idx *WorkspaceIndex) InspectAt(file string, line int, live *CheckResult) (*InspectInfo, error) {
	var fi *FileIndex
	if live != nil {
		fi = live.ModFiles[file]
	}
	if fi == nil {
		fi = idx.Files[file]
	}
	if fi == nil {
		// Allow matching by suffix (e.g. relative vs full path).
		for k, candidate := range idx.Files {
			if strings.HasSuffix(k, "/"+file) || strings.HasSuffix(file, "/"+k) || filepath.Base(k) == file {
				file, fi = k, candidate
				break
			}
		}
	}
	if fi == nil || len(fi.Decls) == 0 {
		return nil, fmt.Errorf("file not indexed: %s", file)
	}
	enclosing := fi.Decls[0]
	for _, d := range fi.Decls {
		if line >= d.StartLine && line <= d.EndLine {
			enclosing = d
			break
		}
	}
	lookupSym := func(id string) *DeclHIR {
		if live != nil {
			if d, ok := live.OverlaySyms[id]; ok {
				return d
			}
		}
		return idx.Symbols[id]
	}
	getExp := func(pkg, name string) (*DeclHIR, bool) {
		if live != nil {
			for _, d := range live.OverlaySyms {
				if (d.Package == pkg || shortPkgName(d.Package) == pkg) && d.ExportName() == name && d.Kind != KindTest && d.Kind != KindVerify {
					return d, true
				}
			}
		}
		return idx.lookupExport(pkg, name)
	}

	var callees, callers []string
	resolveScope := func(fi *FileIndex, scope, name string) (*DeclHIR, bool) {
		return resolveScopeWith(fi, scope, name, getExp)
	}
	for _, cr := range callsWithMethods(enclosing, fi, resolveScope) {
		if target, ok := resolveScope(fi, cr.Scope, cr.Name); ok {
			callees = append(callees, target.ID)
		}
	}
	for _, cid := range idx.RevCallers[enclosing.ID] {
		if cd := lookupSym(cid); cd != nil {
			callers = append(callers, fmt.Sprintf("%s (%s:%d)", cd.ID, cd.File, cd.StartLine))
		}
	}
	affected := idx.AffectedTestsLive(enclosing.ID, live)
	skipPct := 100.0
	if idx.TotalTests > 0 {
		skipPct = float64(idx.TotalTests-len(affected)) * 100.0 / float64(idx.TotalTests)
	}
	fmtRows := func(rs []ir.UsesRow) []string {
		if len(rs) == 0 {
			return nil
		}
		out := make([]string, len(rs))
		for i, r := range rs {
			out[i] = r.String()
		}
		return out
	}
	declU, dirU, actU := fmtRows(enclosing.DeclaredUses), fmtRows(enclosing.DirectUses), fmtRows(enclosing.EffUses)
	sig := enclosing.FormatSignature()
	summary := fmt.Sprintf("acid %s:%d: %s [%s/%s]\n  uses:     %v (declared=%v direct=%v)\n  graph:    %d callers, %d callees\n  tests:    %d/%d affected (%.2f%% skipped)",
		file, line, sig, enclosing.SigHex(), enclosing.BodyHex(),
		actU, declU, dirU, len(callers), len(callees), len(affected), idx.TotalTests, skipPct)

	return &InspectInfo{
		File: file, Line: line, Package: fi.Package, Symbol: enclosing.ID,
		Kind: string(enclosing.Kind), Pub: enclosing.Pub, InferredSignature: sig,
		SigDigest: enclosing.SigHex(), BodyDigest: enclosing.BodyHex(),
		DeclaredUses: declU, DirectUses: dirU, ActiveUses: actU,
		Callees: callees, Callers: callers, AffectedTests: affected,
		TotalTests: idx.TotalTests, SkippedTestsPct: skipPct, AcidSummary: summary,
	}, nil
}

func (idx *WorkspaceIndex) allDiagnostics() []FileDiag {
	var out []FileDiag
	for _, list := range idx.DiagsByFile {
		out = append(out, list...)
	}
	return out
}

func computeWorkspaceMerkle(files map[string]*FileIndex) [32]byte {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	rootH := sha256.New()
	for _, p := range paths {
		fi := files[p]
		fh := sha256.New()
		fh.Write([]byte(fi.Package + "\x00"))
		for _, d := range fi.Decls {
			fh.Write(d.SigDigest[:])
			fh.Write(d.BodyDigest[:])
		}
		rootH.Write([]byte(p + "\x00"))
		rootH.Write(fh.Sum(nil))
	}
	var out [32]byte
	copy(out[:], rootH.Sum(nil))
	return out
}

func resolveTypeDecl(fi *FileIndex, t string, resolveScope func(*FileIndex, string, string) (*DeclHIR, bool)) (*DeclHIR, bool) {
	base, args := splitGenericType(unwrapTypeModifiers(t))
	if base == "" {
		return nil, false
	}
	scope, name := "", base
	if idx := strings.LastIndexByte(base, '.'); idx >= 0 {
		scope, name = base[:idx], base[idx+1:]
	}
	if scope == "" && fi != nil && len(args) > 0 {
		// Prefer exact generic arity match when a type is overloaded (e.g. Ring<T> vs Ring<T, N>).
		for _, md := range fi.Decls {
			if md != nil && md.Name == name && (md.Kind == KindStruct || md.Kind == KindEnum || md.Kind == KindAlias) && len(md.TypeParams) == len(args) {
				return md, true
			}
		}
	}
	if d, ok := resolveScope(fi, scope, name); ok && (d.Kind == KindStruct || d.Kind == KindEnum || d.Kind == KindAlias) {
		return d, true
	}
	return nil, false
}

// Diagnose inner arguments before checking the arity of the outer type,
// in the same order as frontend specialization.
func typeRefDiagnostic(t string, typeParams []string, fi *FileIndex, resolveScope memberResolver) string {
	if okTy, errTys, isU := splitErrorUnion(t); isU {
		if code := typeRefDiagnostic(okTy, typeParams, fi, resolveScope); code != "" {
			return code
		}
		for _, et := range errTys {
			if code := typeRefDiagnostic(et, typeParams, fi, resolveScope); code != "" {
				return code
			}
		}
		return ""
	}
	cur := unwrapTypeModifiers(t)
	if cur == "" || cur == "Self" || cur == "Errno" || isBuiltinType(cur) || slices.Contains(typeParams, cur) {
		return ""
	}
	if strings.HasPrefix(cur, "(") && strings.HasSuffix(cur, ")") {
		parts := splitGenericArgs(cur[1 : len(cur)-1])
		for _, p := range parts {
			if code := typeRefDiagnostic(p, typeParams, fi, resolveScope); code != "" {
				return code
			}
		}
		return ""
	}
	base, args := splitGenericType(cur)
	if base == "Grant" {
		if len(args) == 2 {
			schema := strings.TrimSpace(args[0])
			iface := strings.TrimSpace(args[1])
			schemaOK := slices.Contains(typeParams, schema)
			if !schemaOK {
				if sd, ok := resolveScope(fi, typeScope(schema), shortPkgName(schema)); ok && sd.Kind == KindCap {
					schemaOK = true
				}
			}
			ifaceOK := slices.Contains(typeParams, iface)
			if !ifaceOK {
				if id, ok := resolveScope(fi, typeScope(iface), shortPkgName(iface)); ok && id.Kind == KindCapability {
					ifaceOK = true
				}
			}
			if schemaOK && ifaceOK {
				return ""
			}
			return "KD2005"
		}
		return "KD2501"
	}
	for _, a := range args {
		if !isDigitsOrIdentConst(a) {
			if code := typeRefDiagnostic(a, typeParams, fi, resolveScope); code != "" {
				return code
			}
		}
	}
	if base == "chan" || base == "Idx" || base == "Vec" || base == "Mask" || base == "Iter" {
		return ""
	}
	decl, ok := resolveTypeDecl(fi, cur, resolveScope)
	if !ok || len(args) == 0 && len(decl.TypeParams) != 0 {
		return "KD2005"
	}
	if len(args) != len(decl.TypeParams) {
		return "KD2501"
	}
	return ""
}

func isDigitsOrIdentConst(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	allDigits := true
	for i := 0; i < len(s); i++ {
		if (s[i] < '0' || s[i] > '9') && s[i] != '_' {
			allDigits = false
			break
		}
	}
	return allDigits
}

func expandTypeAlias(fi *FileIndex, t string, resolveScope func(*FileIndex, string, string) (*DeclHIR, bool)) string {
	cur := strings.TrimSpace(t)
	for depth := 0; depth < 6 && cur != ""; depth++ {
		pfx, inner := splitLeadingTypeModifiers(cur)
		base, args := splitGenericType(inner)
		if isBuiltinType(base) || base == "chan" || base == "Idx" {
			break
		}
		scope, name := "", base
		if idx := strings.LastIndexByte(base, '.'); idx >= 0 {
			scope, name = base[:idx], base[idx+1:]
		}
		ad, ok := resolveScope(fi, scope, name)
		if !ok || ad.Kind != KindAlias || ad.ExplicitRet == "" {
			break
		}
		target := ad.ExplicitRet
		if len(ad.TypeParams) > 0 && len(args) == len(ad.TypeParams) {
			tpSet := make(map[string]bool, len(ad.TypeParams))
			bindings := make(map[string]string, len(ad.TypeParams))
			for i, tp := range ad.TypeParams {
				tpSet[tp] = true
				bindings[tp] = args[i]
			}
			target = substGenericType(target, tpSet, bindings)
		}
		next := pfx + target
		if next == cur {
			break
		}
		cur = next
	}
	return cur
}

func splitLeadingTypeModifiers(t string) (prefix, rest string) {
	rest = strings.TrimSpace(t)
	for {
		matched := false
		for _, pfx := range []string{"!", "?", "&mut ", "&", "*mut ", "*", "[]mut ", "[]"} {
			if strings.HasPrefix(rest, pfx) {
				prefix += pfx
				rest = strings.TrimSpace(strings.TrimPrefix(rest, pfx))
				matched = true
				break
			}
		}
		if !matched && strings.HasPrefix(rest, "[") && !strings.HasPrefix(rest, "[]") {
			if idx := strings.IndexByte(rest, ']'); idx >= 0 {
				prefix += rest[:idx+1]
				rest = strings.TrimSpace(rest[idx+1:])
				matched = true
			}
		}
		if !matched {
			return prefix, rest
		}
	}
}

func makeTypeParamSet(tps []string) map[string]bool {
	if len(tps) == 0 {
		return nil
	}
	m := make(map[string]bool, len(tps))
	for _, tp := range tps {
		m[tp] = true
	}
	return m
}

func containsUnboundTypeParam(t string, tpSet map[string]bool) bool {
	if len(tpSet) == 0 {
		return false
	}
	_, rest := splitLeadingTypeModifiers(t)
	base, args := splitGenericType(rest)
	if tpSet[base] {
		return true
	}
	for _, a := range args {
		if containsUnboundTypeParam(a, tpSet) {
			return true
		}
	}
	return false
}

func substGenericType(pattern string, tpSet map[string]bool, bindings map[string]string) string {
	if len(tpSet) == 0 || len(bindings) == 0 {
		return pattern
	}
	pfx, rest := splitLeadingTypeModifiers(pattern)
	base, args := splitGenericType(rest)
	if len(args) == 0 {
		if tpSet[base] {
			if bound, ok := bindings[base]; ok && bound != "" {
				return pfx + bound
			}
		}
		return pattern
	}
	subArgs := make([]string, len(args))
	for i, a := range args {
		subArgs[i] = substGenericType(a, tpSet, bindings)
	}
	return pfx + base + "<" + strings.Join(subArgs, ", ") + ">"
}

func unifyGenericType(pattern, actual string, tpSet map[string]bool, bindings map[string]string, fi *FileIndex, resolveScope func(*FileIndex, string, string) (*DeclHIR, bool)) {
	if len(tpSet) == 0 || actual == "" || actual == "any" {
		return
	}
	pattern = strings.TrimSpace(pattern)
	actual = expandTypeAlias(fi, strings.TrimSpace(actual), resolveScope)
	if tpSet[pattern] {
		if _, exists := bindings[pattern]; !exists {
			bindings[pattern] = actual
		}
		return
	}
	// Peel one outer modifier layer when compatible (including []mut T -> []P, [N]T -> []P, &mut T -> &P, *mut T -> *P).
	for _, mod := range []struct{ p, aAlt string }{
		{"!", "!"}, {"?", "?"},
		{"&mut ", "&mut "}, {"&", "&mut "}, {"&", "&"},
		{"*mut ", "*mut "}, {"*", "*mut "}, {"*", "*"},
		{"[]mut ", "[]mut "}, {"[]", "[]mut "}, {"[]", "[]"},
	} {
		if strings.HasPrefix(pattern, mod.p) && strings.HasPrefix(actual, mod.aAlt) {
			unifyGenericType(strings.TrimPrefix(pattern, mod.p), strings.TrimPrefix(actual, mod.aAlt), tpSet, bindings, fi, resolveScope)
			return
		}
	}
	if strings.HasPrefix(pattern, "[]") && !strings.HasPrefix(pattern, "[]mut ") && strings.HasPrefix(actual, "[") && !strings.HasPrefix(actual, "[]") {
		if idx := strings.IndexByte(actual, ']'); idx >= 0 {
			unifyGenericType(strings.TrimPrefix(pattern, "[]"), actual[idx+1:], tpSet, bindings, fi, resolveScope)
			return
		}
	}
	if strings.HasPrefix(pattern, "[") && !strings.HasPrefix(pattern, "[]") && strings.HasPrefix(actual, "[") && !strings.HasPrefix(actual, "[]") {
		pi, ai := strings.IndexByte(pattern, ']'), strings.IndexByte(actual, ']')
		if pi >= 0 && ai >= 0 && pattern[:pi+1] == actual[:ai+1] {
			unifyGenericType(pattern[pi+1:], actual[ai+1:], tpSet, bindings, fi, resolveScope)
			return
		}
	}
	pBase, pArgs := splitGenericType(pattern)
	aBase, aArgs := splitGenericType(actual)
	if len(pArgs) > 0 && len(pArgs) == len(aArgs) && shortPkgName(pBase) == shortPkgName(aBase) {
		for i := range pArgs {
			unifyGenericType(pArgs[i], aArgs[i], tpSet, bindings, fi, resolveScope)
		}
	}
}

type derivedSig struct {
	params        []string
	optionalParam bool
	ret           string
}

var deriveSuffixRules = []struct {
	suffix string
	derive string
	kind   string
}{
	{"_debug_fields", "Debug", "usize0"},
	{"_json_schema", "Json", "str0"},
	{"_wire_align", "Wire", "u32_0"},
	{"_wire_size", "Wire", "u32_0"},
	{"_to_json", "Json", "to_json"},
	{"_debug", "Debug", "debug"},
	{"_eq", "Eq", "eq"},
}

func resolveDerivedCall(fi *FileIndex, scope, name string, resolveScope func(*FileIndex, string, string) (*DeclHIR, bool)) (derivedSig, bool) {
	for _, rule := range deriveSuffixRules {
		if !strings.HasSuffix(name, rule.suffix) || len(name) <= len(rule.suffix) {
			continue
		}
		prefix := strings.TrimSuffix(name, rule.suffix)
		var td *DeclHIR
		var selfType string
		if d, ok := resolveScope(fi, scope, prefix); ok && (d.Kind == KindStruct || d.Kind == KindEnum) && slices.Contains(d.Derives, rule.derive) {
			td = d
			selfType = qualName(scope, d.Name)
		} else if idx := strings.Index(prefix, "__"); idx > 0 {
			baseName, mangled := prefix[:idx], prefix[idx+2:]
			if d, ok := resolveScope(fi, scope, baseName); ok && (d.Kind == KindStruct || d.Kind == KindEnum) && len(d.TypeParams) > 0 && slices.Contains(d.Derives, rule.derive) {
				td = d
				selfType = qualName(scope, d.Name)
				parts := strings.Split(mangled, "__")
				if len(parts) == len(d.TypeParams) {
					allSimple := true
					for _, p := range parts {
						if !isBuiltinType(p) {
							if _, ok2 := resolveTypeDecl(fi, p, resolveScope); !ok2 {
								allSimple = false
								break
							}
						}
					}
					if allSimple {
						selfType = selfType + "<" + strings.Join(parts, ", ") + ">"
					}
				}
			}
		}
		if td == nil {
			continue
		}
		switch rule.kind {
		case "usize0":
			return derivedSig{ret: "usize"}, true
		case "str0":
			return derivedSig{ret: "str"}, true
		case "u32_0":
			return derivedSig{ret: "u32"}, true
		case "to_json":
			return derivedSig{params: []string{selfType, "[]mut u8"}, ret: "usize"}, true
		case "debug":
			return derivedSig{params: []string{selfType}, optionalParam: true, ret: "str"}, true
		case "eq":
			return derivedSig{params: []string{selfType, selfType}, ret: "bool"}, true
		}
	}
	return derivedSig{}, false
}

func isDerivedWireSizeConst(fi *FileIndex, scope, name string, resolveScope func(*FileIndex, string, string) (*DeclHIR, bool)) bool {
	if !strings.HasSuffix(name, "_WIRE_SIZE") || len(name) <= len("_WIRE_SIZE") {
		return false
	}
	upperTarget := strings.TrimSuffix(name, "_WIRE_SIZE")
	if scope == "" || scope == fi.Package {
		for _, d := range fi.Decls {
			if d.Kind == KindStruct && slices.Contains(d.Derives, "Wire") {
				up := strings.ToUpper(d.Name)
				if up == upperTarget || (len(d.TypeParams) > 0 && strings.HasPrefix(upperTarget, up+"__")) {
					return true
				}
			}
		}
	}
	return false
}

func isCapSynthesizedConst(fi *FileIndex, scope, name string) bool {
	if scope != "" && scope != fi.Package {
		return false
	}
	for _, d := range fi.Decls {
		if d.Kind != KindCap {
			continue
		}
		if name == d.Name+"_MOUNT" {
			return true
		}
		for _, f := range d.Fields {
			if name == d.Name+"_"+f.Name+"_PATH" {
				return true
			}
		}
	}
	return false
}

func resolveGradOrCapCall(fi *FileIndex, scope, name string, resolveScope func(*FileIndex, string, string) (*DeclHIR, bool)) (derivedSig, bool) {
	// @grad-synthesized companion: <fn>_grad(params..., d_<float_param>: []mut <float_ty>...) -> <ret>.
	if strings.HasSuffix(name, "_grad") && len(name) > len("_grad") {
		baseName := strings.TrimSuffix(name, "_grad")
		if fn, ok := resolveScope(fi, scope, baseName); ok && fn.Kind == KindFn {
			hasGrad := false
			for _, a := range fn.Attrs {
				if a == "@grad" || strings.HasPrefix(a, "@grad(") {
					hasGrad = true
					break
				}
			}
			if hasGrad {
				params := make([]string, 0, len(fn.Params)*2)
				var grads []string
				for _, p := range fn.Params {
					params = append(params, p.Type)
					base := strings.TrimPrefix(strings.TrimPrefix(p.Type, "[]mut "), "[]")
					if base == "f32" || base == "f64" {
						grads = append(grads, "[]mut "+base)
					}
				}
				params = append(params, grads...)
				ret := fn.ExplicitRet
				if ret == "" {
					ret = fn.InferredRet
				}
				return derivedSig{params: params, ret: ret}, true
			}
		}
	}
	// cap-synthesized typed opener:
	//   <Cap>_open_<entry>() -> Fid
	//   <Cap>_open_<entry>_as_<Iface>() -> !Grant<Cap, Iface>
	if idx := strings.Index(name, "_open_"); idx > 0 && idx+len("_open_") < len(name) {
		capName, rest := name[:idx], name[idx+len("_open_"):]
		if cd, ok := resolveScope(fi, scope, capName); ok && cd.Kind == KindCap {
			if asIdx := strings.Index(rest, "_as_"); asIdx > 0 && asIdx+len("_as_") < len(rest) {
				entryName, ifaceName := rest[:asIdx], rest[asIdx+len("_as_"):]
				for _, f := range cd.Fields {
					if f.Name == entryName {
						return derivedSig{ret: fmt.Sprintf("!Grant<%s, %s>", qualName(scope, capName), qualName(scope, ifaceName))}, true
					}
				}
			}
			for _, f := range cd.Fields {
				if f.Name == rest {
					return derivedSig{ret: "Fid"}, true
				}
			}
		}
	}
	// @fsm-synthesized enum helpers:
	//   <E>_initial() -> <E>
	//   <E>_state_count() -> u32
	//   <E>_is_terminal(s: <E>) -> bool
	//   <E>_can_transition(from: <E>, to: <E>) -> bool
	//   <E>_transition(from: <E>, to: <E>) -> !<E>
	for _, rule := range []struct {
		suffix string
		kind   string
	}{
		{"_can_transition", "can"},
		{"_is_terminal", "term"},
		{"_state_count", "count"},
		{"_transition", "trans"},
		{"_initial", "init"},
	} {
		if !strings.HasSuffix(name, rule.suffix) || len(name) <= len(rule.suffix) {
			continue
		}
		enumName := strings.TrimSuffix(name, rule.suffix)
		ed, ok := resolveScope(fi, scope, enumName)
		if !ok || ed.Kind != KindEnum || !ed.HasFSM {
			continue
		}
		selfTy := qualName(scope, ed.Name)
		switch rule.kind {
		case "init":
			return derivedSig{ret: selfTy}, true
		case "count":
			return derivedSig{ret: "u32"}, true
		case "term":
			return derivedSig{params: []string{selfTy}, ret: "bool"}, true
		case "can":
			return derivedSig{params: []string{selfTy, selfTy}, ret: "bool"}, true
		case "trans":
			return derivedSig{params: []string{selfTy, selfTy}, ret: "!" + selfTy}, true
		}
	}
	// @wire / @bits synthesized view validator: <Struct>__validate_view(buf: []u8) -> i32.
	if strings.HasSuffix(name, "__validate_view") && len(name) > len("__validate_view") {
		structName := strings.TrimSuffix(name, "__validate_view")
		if sd, ok := resolveScope(fi, scope, structName); ok && sd.Kind == KindStruct && (sd.HasWireSize || sd.HasBitfields) {
			return derivedSig{params: []string{"[]u8"}, ret: "i32"}, true
		}
	}
	return derivedSig{}, false
}

func syntaxDiagnostics(file string, lang *gts.Language, src []byte, root *gts.Node) []FileDiag {
	w := walk.NewWalker(lang, src)
	err := w.SyntaxError(root)
	line, col := 1, 1
	gts.Walk(root, func(n *gts.Node, _ int) gts.WalkAction {
		if n.IsError() || n.IsMissing() || w.Type(n) == "ERROR" {
			line, col = w.Pos(n)
			return gts.WalkStop
		}
		return gts.WalkContinue
	})
	msg := "syntax error"
	if err != nil {
		msg = err.Error()
	}
	d := diag.Diagnostic{Code: "KD1001", Severity: diag.SeverityError, Line: line, Col: col, Message: msg, Hint: "check missing delimiter or semicolon"}
	return []FileDiag{{File: file, Diag: d, Rendered: diag.Render(src, d)}}
}

func checkDecl(d *DeclHIR, fi *FileIndex, src []byte, resolveScope memberResolver, outer []string) []FileDiag {
	var out []FileDiag
	emit := func(code string, line, col int, msg, hint string) {
		if src == nil { // dependency-only pass
			return
		}
		dg := diag.Diagnostic{Code: code, Severity: diag.SeverityError, Line: line, Col: col, Message: msg, Hint: hint}
		out = append(out, FileDiag{File: d.File, DeclID: d.ID, Diag: dg, Rendered: diag.Render(src, dg)})
	}

	switch d.Kind {
	case KindStruct:
		var wireBytes, totalBits uint32
		allPrim := true
		for _, f := range d.Fields {
			if f.Bits > 0 {
				totalBits += f.Bits
				continue
			}
			if sz, ok := fixedWirePrimitiveSize(f.Type); ok {
				wireBytes += sz
				totalBits += sz * 8
			} else {
				allPrim = false
				if typeRefDiagnostic(f.Type, d.TypeParams, fi, resolveScope) != "" {
					emit("KD2001", f.Line, f.Col, fmt.Sprintf("unknown field type %q in struct %s", f.Type, d.Name), "import or declare the type")
				}
			}
		}
		if d.HasBitfields {
			wireBytes = (totalBits + 7) / 8
		}
		if d.HasWireSize && allPrim && wireBytes != d.WireSize {
			emit("KD2101", d.NameLine, d.NameCol,
				fmt.Sprintf("@wire(size=%d) mismatch on struct %s: fields sum to %d bytes", d.WireSize, d.Name, wireBytes),
				fmt.Sprintf("update @wire(size=%d) or field widths", wireBytes))
		}
		return out
	case KindEnum, KindCap:
		members := d.Variants
		if d.Kind == KindCap {
			members = d.Fields
		}
		for _, m := range members {
			if m.Type == "" {
				continue
			}
			for _, part := range splitGenericArgs(m.Type) {
				if typeRefDiagnostic(part, d.TypeParams, fi, resolveScope) != "" {
					emit("KD2001", m.Line, m.Col, fmt.Sprintf("unknown type %q in %s %s", part, d.Kind, d.Name), "")
				}
			}
		}
		return out
	case KindGlobal:
		if newBorrowCheck(fi, resolveScope, emit).shape(d.ExplicitRet).HasLocalFields() {
			emit("KD3002", d.NameLine, d.NameCol, "global "+d.Name+" cannot hold a struct with borrowed fields", "keep structs with borrowed fields local")
		}
		if d.ConstExpr != nil && d.ConstExpr.Kind == ExprNull && fixedArrayElemType(d.ExplicitRet) != "" {
			emit("KD2004", d.NameLine, d.NameCol,
				fmt.Sprintf("cannot initialize non-nullable array %s: %s with null", d.Name, d.ExplicitRet),
				"omit initializer for auto-zero-init")
		}
		return out
	case KindConst, KindAlias, KindExtern, KindTrait:
		return out
	case KindImpl:
		for _, m := range d.Methods {
			out = append(out, checkDecl(m, fi, src, resolveScope, d.TypeParams)...)
		}
		return out
	}

	receiverParams := func(method *DeclHIR) ([]string, *DeclHIR) {
		typ := unwrapRefPtr(method.Receiver.Type)
		owner, ok := resolveTypeDecl(fi, typ, resolveScope)
		if !ok {
			return nil, nil
		}
		_, args := splitGenericType(typ)
		return frontend.ReceiverParameters(owner.TypeParams, args, method.TypeParams), owner
	}
	if d.Receiver != nil && d.Kind == KindFn {
		if params, owner := receiverParams(d); len(params) > 0 {
			if src != nil {
				other, ok := resolveScope(fi, "", d.ExportName())
				if ok && other.Receiver != nil && (other.File != d.File || other.NameByte != d.NameByte) {
					if op, oOwner := receiverParams(other); len(op) > 0 && oOwner == owner {
						emit("KD2001", d.NameLine, d.NameCol, "duplicate method "+d.ExportName(), "")
						return out
					}
				}
			}
			copyDecl := *d
			copyDecl.TypeParams = params
			if len(copyDecl.ConstParams) == 0 && owner != nil && len(owner.ConstParams) > 0 {
				copyDecl.ConstParams = owner.ConstParams
			}
			d = &copyDecl
		} else if len(d.TypeParams) > 0 {
			emit("KD2501", d.NameLine, d.NameCol, "method type parameters cannot be inferred from its receiver", "bind each receiver parameter in declaration order")
			return out
		}
	}
	if d.Kind == KindFn {
		bound := slices.Concat(outer, d.TypeParams)
		checkName := func(typ string, line, col int) {
			if typ == "&mut Bench" && slices.Contains(d.Attrs, "@bench") {
				return
			}
			switch typeRefDiagnostic(typ, bound, fi, resolveScope) {
			case "KD2501":
				emit("KD2501", line, col, fmt.Sprintf("wrong number of arguments in %q", typ), "supply one argument per type parameter")
			case "KD2005":
				emit("KD2005", line, col, fmt.Sprintf("unknown type in %q", typ), "check type names and generic parameters")
			}
		}
		if d.Receiver != nil {
			checkName(d.Receiver.Type, d.Receiver.Line, d.Receiver.Col)
		}
		for _, p := range d.Params {
			checkName(p.Type, p.Line, p.Col)
		}
		checkName(d.ExplicitRet, d.NameLine, d.NameCol)
		if len(out) > 0 {
			return out
		}
	}
	primitive := func(name string) ir.Type {
		t, _ := ir.LookupPrimitive(expandTypeAlias(fi, unwrapResultOpt(name), resolveScope))
		return t
	}
	mismatch := func(want, got string, line, col int, msg, hint string) {
		if primitive(want).IsUnit() || primitive(got).IsUnit() {
			emit("KD2101", line, col, msg, "use matching physical units or an explicit conversion")
			return
		}
		emit("KD2004", line, col, msg, hint)
	}
	var compat func(want, got string, expr *ExprHIR) bool
	compat = func(want, got string, expr *ExprHIR) bool {
		w0 := expandTypeAlias(fi, unwrapResultOpt(want), resolveScope)
		g0 := expandTypeAlias(fi, unwrapResultOpt(got), resolveScope)
		if w0 == g0 || w0 == "any" || g0 == "any" {
			return true
		}
		if isSIMDVecCompat(w0, g0) {
			return true
		}
		if strings.HasPrefix(w0, "(") && strings.HasSuffix(w0, ")") && strings.HasPrefix(g0, "(") && strings.HasSuffix(g0, ")") {
			wp := splitGenericArgs(w0[1 : len(w0)-1])
			gp := splitGenericArgs(g0[1 : len(g0)-1])
			if len(wp) == len(gp) {
				for i := range wp {
					if !compat(wp[i], gp[i], nil) {
						return false
					}
				}
				return true
			}
		}
		if wOk, wErrs, isWU := splitErrorUnion(want); isWU {
			if compat(wOk, got, expr) {
				return true
			}
			for _, we := range wErrs {
				if compat(we, got, expr) {
					return true
				}
			}
			if _, gErrs, isGU := splitErrorUnion(got); isGU {
				allSub := true
				for _, ge := range gErrs {
					found := false
					for _, we := range wErrs {
						if compat(we, ge, nil) {
							found = true
							break
						}
					}
					if !found {
						allSub = false
						break
					}
				}
				if allSub {
					return true
				}
			}
		}
		if wt, ok := ir.LookupPrimitive(w0); ok {
			if gt, ok := ir.LookupPrimitive(g0); ok {
				if wt.IsUnit() || gt.IsUnit() {
					return false
				}
				if expr != nil && ir.SameNumberFamily(wt, gt) {
					return true
				}
				return wt.EffectiveKind() == gt.EffectiveKind() && (wt.IsWireEndian() || gt.IsWireEndian())
			}
		}
		// Mutable slice -> immutable slice ([]mut T -> []U), and fixed array -> immutable slice ([N]T -> []U).
		if strings.HasPrefix(w0, "[]") && !strings.HasPrefix(w0, "[]mut ") {
			wElem := strings.TrimSpace(strings.TrimPrefix(w0, "[]"))
			if strings.HasPrefix(g0, "[]mut ") {
				return compat(wElem, strings.TrimPrefix(g0, "[]mut "), nil)
			}
			if strings.HasPrefix(g0, "[]") {
				return compat(wElem, strings.TrimPrefix(g0, "[]"), nil)
			}
			if strings.HasPrefix(g0, "[") {
				if idx := strings.IndexByte(g0, ']'); idx >= 0 {
					return compat(wElem, g0[idx+1:], nil)
				}
			}
		}
		if strings.HasPrefix(w0, "[]mut ") {
			wElem := strings.TrimSpace(strings.TrimPrefix(w0, "[]mut "))
			if strings.HasPrefix(g0, "[]mut ") {
				return compat(wElem, strings.TrimPrefix(g0, "[]mut "), nil)
			}
			if strings.HasPrefix(g0, "[") && !strings.HasPrefix(g0, "[]") {
				if idx := strings.IndexByte(g0, ']'); idx >= 0 {
					return compat(wElem, g0[idx+1:], nil)
				}
			}
		}
		// Mutable reference/pointer -> immutable reference/pointer (&mut T -> &U, *mut T -> *U).
		if strings.HasPrefix(w0, "&") && !strings.HasPrefix(w0, "&mut ") {
			if strings.HasPrefix(g0, "&mut ") {
				return compat(strings.TrimPrefix(w0, "&"), strings.TrimPrefix(g0, "&mut "), nil)
			}
			if strings.HasPrefix(g0, "&") {
				return compat(strings.TrimPrefix(w0, "&"), strings.TrimPrefix(g0, "&"), nil)
			}
		}
		if strings.HasPrefix(w0, "*") && !strings.HasPrefix(w0, "*mut ") {
			if strings.HasPrefix(g0, "*mut ") {
				return compat(strings.TrimPrefix(w0, "*"), strings.TrimPrefix(g0, "*mut "), nil)
			}
			if strings.HasPrefix(g0, "*") {
				return compat(strings.TrimPrefix(w0, "*"), strings.TrimPrefix(g0, "*"), nil)
			}
		}
		// Generic and cross-package user-defined structs/enums.
		wBase, wArgs := splitGenericType(w0)
		gBase, gArgs := splitGenericType(g0)
		sameBase := wBase == gBase
		if !sameBase && shortPkgName(wBase) == shortPkgName(gBase) {
			wd, wok := resolveTypeDecl(fi, wBase, resolveScope)
			gd, gok := resolveTypeDecl(fi, gBase, resolveScope)
			if wok && gok && wd.ID == gd.ID {
				sameBase = true
			} else if (wok || gok) && (strings.Contains(wBase, ".") != strings.Contains(gBase, ".")) {
				sameBase = true
			}
		}
		if sameBase && (len(wArgs) > 0 || len(gArgs) > 0 || wBase != gBase) {
			if len(wArgs) == 0 || len(gArgs) == 0 {
				return true
			}
			if len(wArgs) != len(gArgs) {
				return false
			}
			for i := range wArgs {
				if !compat(wArgs[i], gArgs[i], nil) {
					return false
				}
			}
			return true
		}
		return false
	}

	enforceUses := d.capabilityBoundary()
	haveUses := d.EffUses
	var reportedUses []ir.UsesRow
	soaStructs := make(map[string]map[string]string)
	soaVars := make(map[string]string)
	for _, md := range fi.Decls {
		if md.Kind == KindStruct && declHasAttr(md, "soa") {
			fmap := make(map[string]string, len(md.Fields))
			for _, f := range md.Fields {
				fmap[f.Name] = f.Type
			}
			soaStructs[md.Name] = fmap
		} else if md.Kind == KindGlobal {
			if elem := fixedArrayElemType(md.ExplicitRet); elem != "" {
				if _, ok := soaStructs[elem]; ok {
					soaVars[md.Name] = elem
				}
			}
		}
	}
	borrows := newBorrowCheck(fi, resolveScope, emit)
	mutScope := make(map[string]bool, len(d.Params)+4)
	scope := make(map[string]string, len(d.Params)+len(d.ConstParams)+12)
	if d.Receiver != nil {
		scope[d.Receiver.Name] = d.Receiver.Type
		mutScope[d.Receiver.Name] = mutableMember(*d.Receiver)
		borrows.bindings[d.Receiver.Name] = frontend.NewBorrowBinding(d.Receiver.Name, 1, frontend.BorrowValue{}, borrows.shape(d.Receiver.Type), true)
	}
	for _, cp := range d.ConstParams {
		scope[cp.Name] = cp.Type
	}
	for _, p := range d.Params {
		scope[p.Name] = p.Type
		mutScope[p.Name] = mutableMember(p)
		borrows.bindings[p.Name] = frontend.NewBorrowBinding(p.Name, 1, frontend.BorrowValue{}, borrows.shape(p.Type), true)
	}
	// Module-level consts/globals in scope.
	for _, md := range fi.Decls {
		if (md.Kind == KindConst || md.Kind == KindGlobal) && md.ExplicitRet != "" {
			scope[md.Name] = md.ExplicitRet
			if md.Kind == KindGlobal {
				mutScope[md.Name] = true
				borrows.bindings[md.Name] = frontend.NewBorrowBinding(md.Name, 0, frontend.BorrowValue{}, borrows.shape(md.ExplicitRet), false)
			}
		}
	}

	var checkStmts func([]*StmtHIR)
	// Implicit Items calls already have a checked receiver. Reuse its
	// type and borrow state without evaluating a second time.
	var evalWithReceiver func(e *ExprHIR, expected, receiver string) string
	eval := func(e *ExprHIR, expected string) string {
		return evalWithReceiver(e, expected, "")
	}
	checkInnerValue := func(stmts []*StmtHIR, tail *ExprHIR, expected string) string {
		defer borrows.enter()()
		savedScope := make(map[string]string, len(scope))
		for k, v := range scope {
			savedScope[k] = v
		}
		savedMut := make(map[string]bool, len(mutScope))
		for k, v := range mutScope {
			savedMut[k] = v
		}
		savedSOA := make(map[string]string, len(soaVars))
		for k, v := range soaVars {
			savedSOA[k] = v
		}
		checkStmts(stmts)
		var ty string
		if tail != nil {
			ty = eval(tail, expected)
			if borrows.values[tail].Escapes(borrows.level - 1) {
				emit("KD3002", tail.Line, tail.Col, "tail expression borrows storage local to this block", "borrow storage from the enclosing scope")
			}
		}
		scope = savedScope
		mutScope = savedMut
		soaVars = savedSOA
		return ty
	}
	checkInner := func(stmts []*StmtHIR) { checkInnerValue(stmts, nil, "") }
	if declHasAttr(d, "fastmath") && declHasAttr(d, "deterministic") {
		emit("KD2041", d.NameLine, d.NameCol, "function cannot be both @deterministic and @fastmath", "")
	}
	numeric := func(e *ExprHIR, sig ir.NumericSignature, start int) string {
		if len(e.Args) != len(sig.Args) {
			emit("KD2040", e.Line, e.Col, fmt.Sprintf("%s expects %d arguments, got %d", e.Name, len(sig.Args), len(e.Args)), "")
		}
		for i := start; i < len(e.Args) && i < len(sig.Args); i++ {
			want := sig.Args[i].String()
			arg, hint := e.Args[i], want
			if arg.Kind == ExprFloat && (strings.HasSuffix(arg.Text, "f32") || strings.HasSuffix(arg.Text, "f64")) ||
				arg.Kind == ExprInt && strings.ContainsAny(arg.Text, "ui") {
				hint = ""
			}
			if got := eval(arg, hint); got != "" && got != want {
				emit("KD2004", e.Line, e.Col, fmt.Sprintf("%s expects %s, got %s", e.Name, want, got), "")
			}
		}
		return sig.Result.String()
	}

	variant := func(e *ExprHIR, ed *DeclHIR, expected string) string {
		if ed == nil || ed.Kind != KindEnum {
			emit("KD2004", e.Line, e.Col, "cannot infer enum type for contextual variant ."+e.Name, "add a type annotation or qualify the variant")
			return ""
		}
		result := ed.Name
		var params map[string]bool
		var bindings map[string]string
		base, args := splitGenericType(expandTypeAlias(fi, unwrapResultOpt(expected), resolveScope))
		if shortPkgName(base) == ed.Name {
			result = expected
			if len(args) > 0 && len(args) == len(ed.TypeParams) {
				params = makeTypeParamSet(ed.TypeParams)
				bindings = make(map[string]string, len(args))
				for i, p := range ed.TypeParams {
					bindings[p] = args[i]
				}
			}
		}
		for _, v := range ed.Variants {
			if v.Name != e.Name {
				continue
			}
			fields := splitGenericArgs(v.Type)
			if len(e.Args) != len(fields) {
				emit("KD2040", e.Line, e.Col, fmt.Sprintf("%s.%s expects %d arguments, got %d", ed.Name, v.Name, len(fields), len(e.Args)), "")
			}
			for i, arg := range e.Args {
				var want string
				if i < len(fields) {
					want = fields[i]
					if params != nil {
						want = substGenericType(want, params, bindings)
					}
				}
				got := eval(arg, want)
				if want != "" && got != "" && !compat(want, got, arg) {
					code := "KD2015"
					if primitive(want).IsUnit() || primitive(got).IsUnit() {
						code = "KD2101"
					}
					emit(code, arg.Line, arg.Col, fmt.Sprintf("%s.%s expects %s, got %s", ed.Name, v.Name, want, got), "")
				}
			}
			return result
		}
		emit("KD2302", e.Line, e.Col, fmt.Sprintf("unknown variant %s.%s", ed.Name, e.Name), "")
		return result
	}
	evalWithReceiver = func(e *ExprHIR, expected, receiver string) (ty string) {
		if e == nil {
			return "void"
		}
		defer func() { borrows.record(e, ty, expected) }()
		switch e.Kind {
		case ExprInt:
			if lo, hi, suf, ok := parseCheckIntLit128(e.Text); ok {
				if suf != "" {
					checkIntLitRange128(emit, e.Line, e.Col, lo, hi, false, suf)
					return suf
				}
				if expected != "" {
					if t := primitive(expected); t.IsNumeric() && !t.IsUnit() {
						checkIntLitRange128(emit, e.Line, e.Col, lo, hi, false, t.String())
						return t.String()
					}
				}
				if hi != 0 {
					emit("KD2401", e.Line, e.Col, fmt.Sprintf("integer literal %s exceeds 64-bit default range", e.Text),
						"add an explicit `u128` or `i128` suffix or contextual type annotation")
					return "u128"
				}
			}
			return intLiteralType(e.Text)
		case ExprFloat:
			if strings.HasSuffix(e.Text, "f32") {
				return "f32"
			}
			if !strings.HasSuffix(e.Text, "f64") && primitive(expected).Kind == ir.TypeF32 {
				return "f32"
			}
			return "f64"
		case ExprUnit:
			return unitLiteralType(e.Text)
		case ExprBool:
			return "bool"
		case ExprStr:
			return "str"
		case ExprBytes:
			if e.Op == "mdpp_file" || e.Op == "embed_bytes" || e.Op == "embed_str" {
				rel := strings.TrimSpace(e.Text)
				if len(rel) >= 2 && rel[0] == '"' && rel[len(rel)-1] == '"' {
					rel = rel[1 : len(rel)-1]
				}
				base := fi.Path
				if fi.RootDir != "" && !filepath.IsAbs(base) {
					base = filepath.Join(fi.RootDir, base)
				}
				full, perr := frontend.ResolveMDPPFilePath(base, rel)
				if perr != nil {
					emit("KD5003", e.Line, e.Col, perr.Error(), "use a safe relative path inside the source directory")
				} else if _, serr := os.Stat(full); serr != nil {
					emit("KD5003", e.Line, e.Col, fmt.Sprintf("%s %q: %v", e.Op, rel, serr), "ensure the embedded file exists relative to the compiling source file")
				}
				if e.Op == "embed_str" {
					return "str"
				}
				return "[]u8"
			}
			if e.Op != "array" {
				return "[]u8"
			}
			want := expandTypeAlias(fi, unwrapResultOpt(expected), resolveScope)
			hint := fixedArrayElemType(want)
			fixed := hint != ""
			if strings.HasPrefix(want, "[]") {
				hint = strings.TrimSpace(strings.TrimPrefix(want[2:], "mut "))
			}
			// Only an explicit context types later literals. The first element
			// sets the inferred type, but must not coerce the remaining inputs.
			elemTy := hint
			for _, elem := range e.Args {
				got := expandTypeAlias(fi, eval(elem, hint), resolveScope)
				if elemTy == "" {
					elemTy = got
				} else if got != "" && !compat(elemTy, got, elem) {
					mismatch(elemTy, got, elem.Line, elem.Col, fmt.Sprintf("array element expects %s, got %s", elemTy, got), "")
				}
			}
			if fixed {
				// Preserve named and generic bounds until constant evaluation.
				bound := want[1:strings.IndexByte(want, ']')]
				if n, known := parseCheckIntLit(bound); known && n != uint64(len(e.Args)) {
					emit("KD2015", e.Line, e.Col, fmt.Sprintf("array expects %d elements, got %d", n, len(e.Args)), "")
				}
				return want
			}
			return arrayLiteralType(e, hint, elemTy)
		case ExprNull:
			return expected
		case ExprIdent:
			if t, ok := scope[e.Name]; ok {
				return t
			}
			if cd, ok := resolveScope(fi, "", e.Name); ok && (cd.Kind == KindConst || cd.Kind == KindGlobal) {
				return cd.ExplicitRet
			}
			if isDerivedWireSizeConst(fi, "", e.Name, resolveScope) {
				return "usize"
			}
			if isCapSynthesizedConst(fi, "", e.Name) {
				return "str"
			}
			emit("KD2002", e.Line, e.Col, fmt.Sprintf("undefined identifier %q", e.Name), "declare variable with let")
			return ""
		case ExprScopedIdent:
			if e.Scope == "" {
				ed, _ := resolveTypeDecl(fi, expandTypeAlias(fi, unwrapResultOpt(expected), resolveScope), resolveScope)
				return variant(e, ed, expected)
			}
			if ed, ok := resolveTypeDecl(fi, e.Scope, resolveScope); ok && ed.Kind == KindEnum {
				return variant(e, ed, expected)
			}
			if cd, ok := resolveScope(fi, e.Scope, e.Name); ok {
				return cd.ExplicitRet
			}
			if isDerivedWireSizeConst(fi, e.Scope, e.Name, resolveScope) {
				return "usize"
			}
			return e.Scope
		case ExprTuple:
			var expElems []string
			expClean := expandTypeAlias(fi, unwrapResultOpt(expected), resolveScope)
			if strings.HasPrefix(expClean, "(") && strings.HasSuffix(expClean, ")") {
				expElems = splitGenericArgs(expClean[1 : len(expClean)-1])
			}
			elemTys := make([]string, len(e.Args))
			for i, arg := range e.Args {
				hint := ""
				if i < len(expElems) {
					hint = expElems[i]
				}
				elemTys[i] = eval(arg, hint)
				if elemTys[i] == "" {
					elemTys[i] = "any"
				}
			}
			return "(" + strings.Join(elemTys, ", ") + ")"
		case ExprStructLit:
			sd, ok := resolveTypeDecl(fi, e.Name, resolveScope)
			if !ok || sd.Kind != KindStruct {
				if dot := strings.LastIndexByte(e.Name, '.'); dot > 0 && dot+1 < len(e.Name) {
					enumName, varName := e.Name[:dot], e.Name[dot+1:]
					if ed, eok := resolveTypeDecl(fi, enumName, resolveScope); eok && ed.Kind == KindEnum {
						for _, v := range ed.Variants {
							if v.Name != varName {
								continue
							}
							vTypes := splitGenericArgs(v.Type)
							for _, f := range e.Fields {
								for j, pn := range v.PayloadNames {
									if pn == f.Name && j < len(vTypes) {
										got := eval(f.Value, vTypes[j])
										if got != "" && !compat(vTypes[j], got, f.Value) {
											mismatch(vTypes[j], got, f.Line, f.Col, fmt.Sprintf("field %s.%s.%s expects %s, got %s", ed.Name, v.Name, f.Name, vTypes[j], got), "")
										}
									}
								}
							}
							if expected != "" && shortPkgName(unwrapResultOpt(expected)) == ed.Name {
								return expected
							}
							return enumName
						}
					}
				}
				emit("KD2001", e.Line, e.Col, fmt.Sprintf("unknown struct %q", e.Name), "")
				return ""
			}
			tpSet := makeTypeParamSet(sd.TypeParams)
			tpBindings := make(map[string]string, len(sd.TypeParams))
			retPrefix := e.Name
			if expExp := expandTypeAlias(fi, unwrapResultOpt(expected), resolveScope); len(sd.TypeParams) > 0 && expExp != "" {
				if eBase, eArgs := splitGenericType(expExp); len(eArgs) == len(sd.TypeParams) && shortPkgName(eBase) == sd.Name {
					retPrefix = eBase
					for i, tp := range sd.TypeParams {
						tpBindings[tp] = eArgs[i]
					}
				}
			}
			fmap := make(map[string]string, len(sd.Fields))
			for _, f := range sd.Fields {
				fmap[f.Name] = f.Type
			}
			for _, f := range e.Fields {
				rawFT, exists := fmap[f.Name]
				if !exists {
					emit("KD2003", f.Line, f.Col, fmt.Sprintf("struct %s has no field %q", sd.Name, f.Name), "")
					continue
				}
				ft := substGenericType(rawFT, tpSet, tpBindings)
				evalHint := ft
				if containsUnboundTypeParam(ft, tpSet) {
					evalHint = ""
				}
				got := eval(f.Value, evalHint)
				if evalHint == "" && got != "" {
					unifyGenericType(rawFT, got, tpSet, tpBindings, fi, resolveScope)
					ft = substGenericType(rawFT, tpSet, tpBindings)
				}
				if got != "" && !containsUnboundTypeParam(ft, tpSet) && !compat(ft, got, f.Value) {
					mismatch(ft, got, f.Line, f.Col, fmt.Sprintf("field %s.%s expects %s, got %s", sd.Name, f.Name, ft, got), "")
				}
			}
			if len(sd.TypeParams) > 0 {
				resolvedArgs := make([]string, 0, len(sd.TypeParams))
				for _, tp := range sd.TypeParams {
					if b, ok := tpBindings[tp]; ok && b != "" {
						resolvedArgs = append(resolvedArgs, b)
					}
				}
				if len(resolvedArgs) == len(sd.TypeParams) {
					base, _ := splitGenericType(retPrefix)
					return base + "<" + strings.Join(resolvedArgs, ", ") + ">"
				}
			}
			// Keep the import qualifier on inferred struct literals. Later
			// field lookups and reference arguments resolve in the caller.
			if strings.Contains(retPrefix, ".") {
				return retPrefix
			}
			return sd.Name
		case ExprField:
			if chainScope, ok := exprDotChain(e.Left); ok {
				if _, inLocal := scope[firstDotSegment(chainScope)]; !inLocal {
					if ed, ok2 := resolveTypeDecl(fi, chainScope, resolveScope); ok2 && ed.Kind == KindEnum {
						return variant(e, ed, expected)
					}
					if cd, ok2 := resolveScope(fi, chainScope, e.Name); ok2 && (cd.Kind == KindConst || cd.Kind == KindGlobal) {
						return cd.ExplicitRet
					}
					if isDerivedWireSizeConst(fi, chainScope, e.Name, resolveScope) {
						return "usize"
					}
					if isCapSynthesizedConst(fi, chainScope, e.Name) {
						return "str"
					}
					if isImported(fi, chainScope) {
						return ""
					}
				}
			}
			ot := expandTypeAlias(fi, unwrapRefPtr(eval(e.Left, "")), resolveScope)
			if ot == "" {
				return ""
			}
			if pair := ir.NumericPair(ot); pair != nil {
				for _, field := range pair.Fields {
					if e.Name == field.Name {
						return field.Type.String()
					}
				}
				emit("KD2030", e.Line, e.Col, "unknown numeric result field "+e.Name, "")
				return ""
			}
			if ot == "any" {
				return "any"
			}
			if strings.HasPrefix(ot, "[]") || strings.HasPrefix(ot, "[") || ot == "str" {
				if e.Name == "len" {
					return "usize"
				}
				if e.Name == "ptr" {
					return "*u8"
				}
				if elem := fixedArrayElemType(ot); elem != "" {
					if fmap, isSOA := soaStructs[elem]; isSOA {
						if ft, ok := fmap[e.Name]; ok {
							return "[]" + ft
						}
					}
				}
				emit("KD2030", e.Line, e.Col, fmt.Sprintf("type %s has no field %q", ot, e.Name), "")
				return ""
			}
			if ot == "mat4f" && e.Name == "col" {
				return "[4]vec4f"
			}
			if ot == "vec4f" || ot == "vec4i" || strings.HasPrefix(ot, "Vec<") {
				if len(e.Name) == 1 && strings.ContainsAny(e.Name, "xyzwrgba") {
					if ot == "vec4i" || strings.HasPrefix(ot, "Vec<i32") {
						return "i32"
					}
					if strings.HasPrefix(ot, "Vec<") {
						if _, args := splitGenericType(ot); len(args) >= 1 {
							return args[0]
						}
					}
					return "f32"
				}
				if len(e.Name) == 4 {
					allSwiz := true
					for i := 0; i < 4; i++ {
						if !strings.ContainsRune("xyzwrgba", rune(e.Name[i])) {
							allSwiz = false
							break
						}
					}
					if allSwiz {
						return ot
					}
				}
			}
			if sd, ok := resolveTypeDecl(fi, ot, resolveScope); ok && sd.Kind == KindStruct {
				var tpSet map[string]bool
				var tpBindings map[string]string
				if len(sd.TypeParams) > 0 {
					if _, tArgs := splitGenericType(ot); len(tArgs) == len(sd.TypeParams) {
						tpSet = makeTypeParamSet(sd.TypeParams)
						tpBindings = make(map[string]string, len(sd.TypeParams))
						for i, tp := range sd.TypeParams {
							tpBindings[tp] = tArgs[i]
						}
					}
				}
				for _, f := range sd.Fields {
					if f.Name == e.Name {
						sc := typeScope(ot)
						ft := qualifyType(f.Type, tpSet, fi, sc, resolveScope)
						return substGenericType(ft, tpSet, tpBindings)
					}
				}
				emit("KD2003", e.Line, e.Col, fmt.Sprintf("struct %s has no field %q", sd.Name, e.Name), "")
				return ""
			}
			if ot != "any" && ot != "vec4f" && ot != "vec4i" && ot != "mat4f" &&
				!strings.HasPrefix(ot, "Vec<") &&
				!strings.HasPrefix(ot, "!") && !strings.HasPrefix(ot, "?") &&
				!isImported(fi, ot) {
				emit("KD2030", e.Line, e.Col, fmt.Sprintf("type %s has no field %q", ot, e.Name), "")
			}
			return ""
		case ExprIndex:
			ot := expandTypeAlias(fi, eval(e.Left, ""), resolveScope)
			for _, pfx := range []string{"&mut ", "&"} {
				ot = strings.TrimPrefix(ot, pfx)
			}
			ot = strings.TrimSpace(ot)
			_ = eval(e.Right, "usize")
			if strings.HasPrefix(ot, "*mut ") {
				return strings.TrimSpace(strings.TrimPrefix(ot, "*mut "))
			}
			if strings.HasPrefix(ot, "*") {
				return strings.TrimSpace(strings.TrimPrefix(ot, "*"))
			}
			if strings.HasPrefix(ot, "[]mut ") {
				return strings.TrimPrefix(ot, "[]mut ")
			}
			if strings.HasPrefix(ot, "[]") {
				return strings.TrimPrefix(ot, "[]")
			}
			if strings.HasPrefix(ot, "[") {
				if idx := strings.IndexByte(ot, ']'); idx >= 0 {
					return ot[idx+1:]
				}
			}
			if ot == "str" || ot == "vec16u8" {
				return "u8"
			}
			if ot == "vec4f" {
				return "f32"
			}
			if ot == "vec4i" {
				return "i32"
			}
			if ot != "" && ot != "any" {
				emit("KD2004", e.Line, e.Col, fmt.Sprintf("cannot index value of type %s", ot), "")
			}
			return ""
		case ExprSlice:
			ot := eval(e.Left, "")
			if e.Right != nil {
				_ = eval(e.Right, "usize")
			}
			if e.Extra != nil {
				_ = eval(e.Extra, "usize")
			}
			if elem := fixedArrayElemType(ot); elem != "" {
				if e.Left != nil && e.Left.Kind == ExprIdent && !mutScope[e.Left.Name] {
					return "[]" + elem
				}
				return "[]mut " + elem
			}
			return ot
		case ExprCast:
			from := eval(e.Left, "")
			if expandTypeAlias(fi, e.CastType, resolveScope) == "[]mut u8" && expandTypeAlias(fi, from, resolveScope) == "[]u8" {
				emit("KD3005", e.Line, e.Col, "cannot cast []u8 to []mut u8", "borrow mutable storage directly")
			}
			return e.CastType
		case ExprTry:
			return unwrapResultOpt(eval(e.Left, ""))
		case ExprCall:
			if e.Op == "variant" {
				ed, _ := resolveTypeDecl(fi, expandTypeAlias(fi, unwrapResultOpt(expected), resolveScope), resolveScope)
				return variant(e, ed, expected)
			}
			// 1. Dotted module/enum/builtin call vs method call on value/handle receiver:
			callScope := e.Scope
			if e.Op == "." {
				isScoped := false
				if chain, ok := exprDotChain(e.Left); ok && receiver == "" {
					if _, inLocal := scope[firstDotSegment(chain)]; !inLocal {
						if ed, ok2 := resolveTypeDecl(fi, chain, resolveScope); ok2 && ed.Kind == KindEnum {
							callScope, isScoped = chain, true
						} else if _, ok2 := resolveScope(fi, chain, e.Name); ok2 {
							callScope, isScoped = chain, true
						} else if _, ok2 := resolveDerivedCall(fi, chain, e.Name, resolveScope); ok2 {
							callScope, isScoped = chain, true
						} else if _, ok2 := resolveGradOrCapCall(fi, chain, e.Name, resolveScope); ok2 {
							callScope, isScoped = chain, true
						} else if isBuiltinScope(chain) || isImported(fi, chain) {
							callScope, isScoped = chain, true
						}
					}
				}
				if !isScoped {
					rawRecvTy := receiver
					if rawRecvTy == "" {
						rawRecvTy = eval(e.Left, "")
					}
					rawRecvTy = expandTypeAlias(fi, rawRecvTy, resolveScope)
					recvTy := unwrapRefPtr(rawRecvTy)
					if strings.HasPrefix(recvTy, "[") && (e.Name == "split_at_mut_left" || e.Name == "split_at_mut_right") {
						if len(e.Args) != 1 {
							emit("KD2040", e.Line, e.Col, e.Name+" expects one split index", "")
						}
						for _, a := range e.Args {
							got := eval(a, "usize")
							if t, _ := ir.LookupPrimitive(got); got != "" && !t.IsInteger() {
								emit("KD2015", a.Line, a.Col, "expected an integer split index", "")
							}
						}
						if elem := fixedArrayElemType(recvTy); elem != "" {
							if e.Left.Kind == ExprIdent && !mutScope[e.Left.Name] {
								emit("KD3005", e.Line, e.Col, "split requires a mutable array", "")
							}
							return "[]mut " + elem
						}
						if !strings.HasPrefix(recvTy, "[]mut ") {
							emit("KD3005", e.Line, e.Col, "split requires a mutable slice", "")
						}
						return recvTy
					}
					if t, ok := ir.LookupPrimitive(recvTy); ok {
						if sig, ok := ir.IntegerSignature(e.Name, t); ok {
							return numeric(e, sig, 0)
						}
					}
					recvBase, recvArgs := splitGenericType(recvTy)
					if recvBase != "" {
						sc, nm := typeScope(recvTy), shortPkgName(recvBase)
						if md, ok := resolveScope(fi, sc, nm+"."+e.Name); ok && md.Kind == KindFn && md.Receiver != nil {
							_, args := splitGenericType(unwrapRefPtr(md.Receiver.Type))
							var names []string
							if owner, ok := resolveScope(fi, sc, nm); ok {
								names = frontend.ReceiverParameters(owner.TypeParams, args, md.TypeParams)
							}
							if len(names) == 0 && len(args) != 0 {
								// A concrete specialization such as Box<i64> cannot
								// supply a method to every instantiation of Box.
								for j, arg := range args {
									want := expandTypeAlias(fi, qualifyType(arg, nil, fi, sc, resolveScope), resolveScope)
									if len(recvArgs) != len(args) || expandTypeAlias(fi, recvArgs[j], resolveScope) != want {
										emit("KD2030", e.Line, e.Col, fmt.Sprintf("type %s has no method %q", recvTy, e.Name), "")
										return ""
									}
								}
							}
							borrows.receiver(e, rawRecvTy, recvTy, md)
							if strings.HasPrefix(md.Receiver.Type, "&mut ") {
								isRef := rawRecvTy != recvTy
								root := receiverRoot(e.Left)
								if isRef && !strings.HasPrefix(rawRecvTy, "&mut ") && !strings.HasPrefix(rawRecvTy, "*mut ") ||
									!isRef && root != "" && !mutScope[root] {
									emit("KD2015", e.Line, e.Col, "method "+e.Name+" requires a mutable receiver", "use var or a mutable reference")
								}
							}
							tpSet := makeTypeParamSet(names)
							bindings := make(map[string]string, len(names))
							if len(names) == len(recvArgs) {
								for j, name := range names {
									bindings[name] = recvArgs[j]
								}
							}
							subst := func(t string) string {
								return substGenericType(qualifyType(t, tpSet, fi, sc, resolveScope), tpSet, bindings)
							}
							if declHasAttr(d, "deterministic") && declHasAttr(md, "fastmath") {
								emit("KD2041", e.Line, e.Col, "@deterministic function cannot call @fastmath method "+e.Name, "")
							}
							if len(e.Args) != len(md.Params) {
								emit("KD2040", e.Line, e.Col,
									fmt.Sprintf("call to %s.%s expects %d args, got %d", nm, e.Name, len(md.Params), len(e.Args)),
									"signature: "+md.FormatSignature())
							}
							for i, arg := range e.Args {
								want := ""
								if i < len(md.Params) {
									want = subst(md.Params[i].Type)
								}
								if got := eval(arg, want); want != "" && got != "" && !compat(want, got, arg) {
									code := "KD2015"
									if primitive(want).IsUnit() || primitive(got).IsUnit() {
										code = "KD2101"
									}
									emit(code, arg.Line, arg.Col, fmt.Sprintf("arg %d of %s.%s expects %s, got %s", i+1, nm, e.Name, want, got), "")
								}
							}
							if enforceUses {
								for _, req := range md.EffUses {
									if !ir.UsesSubsumes(haveUses, req) {
										emit("KD4201", e.Line, e.Col,
											fmt.Sprintf("Plan 9 capability %q required by %s.%s is not authorized in %s (uses %v)", req.String(), nm, e.Name, d.Name, d.UsesStrings()),
											fmt.Sprintf("add `uses %s` to %s", req.String(), d.Name))
									}
								}
							}
							if md.ExplicitRet != "" {
								return subst(md.ExplicitRet)
							}
							return subst(md.InferredRet)
						}
					}
					for _, arg := range e.Args {
						_ = eval(arg, "")
					}
					if e.Name == "as_bytes" && (borrows.isByteArray(recvTy) || e.Left.Kind == ExprBytes && e.Left.Op == "array") {
						if len(e.Args) != 0 {
							emit("KD2040", e.Line, e.Col, fmt.Sprintf("%s.as_bytes() expects 0 arguments, got %d", recvTy, len(e.Args)), "")
						}
						if receiverRoot(e.Left) == "" {
							emit("KD3002", e.Line, e.Col, "cannot borrow a temporary array", "bind the array before calling as_bytes()")
						}
					}
					if recvBase == "Grant" && len(recvArgs) == 2 {
						ifaceName := strings.TrimSpace(recvArgs[1])
						if ifaceDecl, ok := resolveTypeDecl(fi, ifaceName, resolveScope); ok && ifaceDecl.Kind == KindCapability {
							for _, md := range ifaceDecl.Methods {
								if md.Name == e.Name {
									for _, arg := range e.Args {
										_ = eval(arg, "")
									}
									return md.ExplicitRet
								}
							}
						}
					}
					if ret, ok := lookupBuiltinMethodReturn(recvTy, e.Name, expected); ok {
						return ret
					}
					if recvTy != "" && recvTy != "any" && !isTypeParamName(d.TypeParams, recvBase) {
						emit("KD2030", e.Line, e.Col, fmt.Sprintf("type %s has no method %q", recvTy, e.Name), "")
					}
					return ""
				}
			}
			if e.Op == "indirect" {
				ct := eval(e.Left, "")
				for _, arg := range e.Args {
					_ = eval(arg, "")
				}
				if ct != "" && ct != "any" {
					emit("KD2004", e.Line, e.Col, fmt.Sprintf("cannot call non-function value of type %s", ct), "")
				}
				return ""
			}
			// 2. Builtin prelude functions (`println`, `assert`, `len`, `some`, `clunk`, `money_mul_bps`, `vec4f`, ...)
			if callScope == "" && isBuiltinFunc(e.Name) && mathcall.Arity("", e.Name) == 0 {
				var firstTy string
				for i, arg := range e.Args {
					t := eval(arg, "")
					if i == 0 {
						firstTy = t
					}
				}
				switch e.Name {
				case "len":
					return "usize"
				case "some":
					if firstTy != "" {
						return "?" + firstTy
					}
					return "any"
				case "money_mul_bps":
					return "Money"
				case "vec4f":
					return "vec4f"
				case "vec4i":
					return "vec4i"
				case "vec16u8":
					return "vec16u8"
				case "timeout":
					return "Duration"
				case "mul_hi":
					if len(e.Args) != 2 {
						emit("KD2402", e.Line, e.Col, fmt.Sprintf("mul_hi expects 2 arguments, got %d", len(e.Args)),
							"call mul_hi(a, b) with two matching integer arguments")
						return ""
					}
					if lt := eval(e.Args[0], expected); lt != "" {
						rt := eval(e.Args[1], lt)
						if lt != rt && rt != "" {
							emit("KD2402", e.Line, e.Col, fmt.Sprintf("mul_hi operands must have identical types, got %s and %s", lt, rt), "")
						}
						return lt
					}
					return ""
				case "mul_wide":
					if len(e.Args) != 2 {
						emit("KD2402", e.Line, e.Col, fmt.Sprintf("mul_wide expects 2 arguments, got %d", len(e.Args)),
							"call mul_wide(a, b) with two u64 or two i64 arguments")
						return ""
					}
					aExp := ""
					if expected == "u128" {
						aExp = "u64"
					} else if expected == "i128" {
						aExp = "i64"
					}
					lt := eval(e.Args[0], aExp)
					rt := eval(e.Args[1], lt)
					if lt != rt && lt != "" && rt != "" {
						emit("KD2402", e.Line, e.Col, fmt.Sprintf("mul_wide operands must have identical types, got %s and %s", lt, rt), "")
						return ""
					}
					switch lt {
					case "u64":
						return "u128"
					case "i64":
						return "i128"
					default:
						if lt != "" {
							emit("KD2402", e.Line, e.Col, fmt.Sprintf("mul_wide only supports u64 and i64 operands, got %s", lt), "")
						}
						return ""
					}
				default:
					return "void"
				}
			}
			// 3. Enum.Variant(payload) constructor call:
			if callScope != "" {
				if ed, ok := resolveTypeDecl(fi, callScope, resolveScope); ok && ed.Kind == KindEnum {
					return variant(e, ed, expected)
				}
			}
			// 4. Declared workspace or embedded stdlib function:
			if callee, ok := resolveScope(fi, callScope, e.Name); ok && (callee.Kind == KindFn || callee.Kind == KindExtern) {
				if declHasAttr(d, "deterministic") && declHasAttr(callee, "fastmath") {
					emit("KD2041", e.Line, e.Col, "@deterministic function cannot call @fastmath function "+e.Name, "")
				}
				if len(e.Args) != len(callee.Params) {
					emit("KD2006", e.Line, e.Col,
						fmt.Sprintf("call to %s expects %d args, got %d", callee.Name, len(callee.Params), len(e.Args)),
						"signature: "+callee.FormatSignature())
				}
				calleeRet := callee.ExplicitRet
				if calleeRet == "" {
					calleeRet = callee.InferredRet
				}
				// The signature is written in the callee's namespace. Resolve
				// exported nominal types there before checking caller expressions.
				tpSet := makeTypeParamSet(callee.TypeParams)
				qualify := func(t string) string { return qualifyType(t, tpSet, fi, callScope, resolveScope) }
				calleeRet = qualify(calleeRet)
				var tpBindings map[string]string
				if len(tpSet) > 0 {
					tpBindings = make(map[string]string, len(tpSet))
					if expected != "" && expected != "void" && calleeRet != "" {
						unifyGenericType(calleeRet, expected, tpSet, tpBindings, fi, resolveScope)
					}
				}
				for i, arg := range e.Args {
					rawWant := ""
					if i < len(callee.Params) {
						rawWant = qualify(callee.Params[i].Type)
					}
					want := substGenericType(rawWant, tpSet, tpBindings)
					evalHint := want
					if containsUnboundTypeParam(want, tpSet) {
						evalHint = ""
					}
					got := eval(arg, evalHint)
					if evalHint == "" && got != "" {
						unifyGenericType(rawWant, got, tpSet, tpBindings, fi, resolveScope)
						want = substGenericType(rawWant, tpSet, tpBindings)
					}
					if want != "" && got != "" && !containsUnboundTypeParam(want, tpSet) && !compat(want, got, arg) {
						mismatch(want, got, arg.Line, arg.Col, fmt.Sprintf("arg %d of %s expects %s, got %s", i+1, callee.Name, want, got), "")
					}
				}
				if enforceUses {
					for _, req := range callee.EffUses {
						if !ir.UsesSubsumes(haveUses, req) {
							emit("KD4201", e.Line, e.Col,
								fmt.Sprintf("Plan 9 capability %q required by %s is not authorized in %s (uses %v)", req.String(), callee.Name, d.Name, d.UsesStrings()),
								fmt.Sprintf("add `uses %s` to %s", req.String(), d.Name))
						}
					}
				}
				if len(tpSet) > 0 && calleeRet != "" {
					return substGenericType(calleeRet, tpSet, tpBindings)
				}
				return calleeRet
			}
			// 5. Synthesized @derive(Eq, Wire, Debug, Json), @grad, and cap opener helpers:
			dsig, ok := resolveDerivedCall(fi, callScope, e.Name, resolveScope)
			if !ok && (callScope == "net" || callScope == "rand") {
				dsig.params, dsig.ret, ok = frontend.NativeIOSignature(callScope, e.Name)
			}
			if !ok {
				dsig, ok = resolveGradOrCapCall(fi, callScope, e.Name, resolveScope)
			}
			if ok {
				if dsig.optionalParam {
					if len(e.Args) > 1 {
						emit("KD2006", e.Line, e.Col, fmt.Sprintf("call to %s expects 0 or 1 args, got %d", e.Name, len(e.Args)), "")
					}
					for i, arg := range e.Args {
						want := ""
						if i == 0 && len(dsig.params) > 0 {
							want = dsig.params[0]
						}
						if got := eval(arg, want); want != "" && got != "" && !compat(want, got, arg) {
							mismatch(want, got, arg.Line, arg.Col, fmt.Sprintf("arg %d of %s expects %s, got %s", i+1, e.Name, want, got), "")
						}
					}
				} else {
					if len(e.Args) != len(dsig.params) {
						emit("KD2006", e.Line, e.Col, fmt.Sprintf("call to %s expects %d args, got %d", e.Name, len(dsig.params), len(e.Args)), "")
					}
					for i, arg := range e.Args {
						want := ""
						if i < len(dsig.params) {
							want = dsig.params[i]
						}
						if got := eval(arg, want); want != "" && got != "" && !compat(want, got, arg) {
							mismatch(want, got, arg.Line, arg.Col, fmt.Sprintf("arg %d of %s expects %s, got %s", i+1, e.Name, want, got), "")
						}
					}
				}
				return dsig.ret
			}
			// Resolve declarations before prelude calls, including min and max.
			if arity := mathcall.Arity(callScope, e.Name); arity != 0 && (callScope == "" || !isImported(fi, callScope)) {
				if len(e.Args) != arity {
					emit("KD2040", e.Line, e.Col, fmt.Sprintf("%s expects %d argument(s), got %d", e.Name, arity, len(e.Args)), "")
				}
				result := ir.TyInvalid
				allInts := true
				for i, arg := range e.Args {
					if literal, integer := mathLiteral(arg); literal {
						allInts = allInts && integer
						continue
					}
					hint := ""
					if arg.Kind == ExprCall {
						hint = expected
					}
					got := expandTypeAlias(fi, eval(arg, hint), resolveScope)
					t, _ := ir.LookupPrimitive(got)
					var ok bool
					result, ok = mathcall.Promote(callScope, e.Name, result, t)
					if !ok && got != "" {
						emit("KD2015", arg.Line, arg.Col, fmt.Sprintf("invalid type %s for argument %d of %s", got, i+1, e.Name), "")
					}
				}
				if result.Kind == ir.TypeInvalid {
					want, _ := ir.LookupPrimitive(expandTypeAlias(fi, expected, resolveScope))
					result = mathcall.LiteralType(callScope, e.Name, want, allInts)
				}
				for i, arg := range e.Args {
					if literal, _ := mathLiteral(arg); literal {
						got := eval(arg, result.String())
						if got != result.String() {
							emit("KD2015", arg.Line, arg.Col, fmt.Sprintf("invalid type %s for argument %d of %s", got, i+1, e.Name), "")
						}
					}
				}
				return result.String()
			}
			// 6. Builtin standard/system intrinsic scopes (`wire.u32le`, `simd.fma`, `plan9.open`, `memfs.*`, `verify.*`, ...):
			if callScope != "" && isBuiltinScope(callScope) {
				if callScope == "math" {
					if sig, ok := ir.MathSignature(e.Name, ir.TyF64); ok {
						start := 0
						if !strings.HasPrefix(e.Name, "f32_") && !strings.HasPrefix(e.Name, "f64_") && len(e.Args) > 0 {
							if expected != "f32" && expected != "f64" {
								expected = ""
							}
							got := eval(e.Args[0], expected)
							t, _ := ir.LookupPrimitive(got)
							if t.IsFloat() {
								sig, _ = ir.MathSignature(e.Name, t)
							} else if got != "" {
								emit("KD2004", e.Line, e.Col, "math."+e.Name+" expects f32 or f64", "")
							}
							start = 1
						}
						return numeric(e, sig, start)
					}
				}
				for _, arg := range e.Args {
					_ = eval(arg, "")
				}
				return builtinScopedReturn(callScope, e.Name, expected)
			}
			if callScope != "" && !isImported(fi, callScope) && callScope != fi.Package {
				emit("KD2005", e.Line, e.Col, fmt.Sprintf("package %q is not imported in %s", callScope, d.File), "add import "+callScope)
				return ""
			}
			emit("KD2002", e.Line, e.Col, fmt.Sprintf("undefined function %s", qualName(callScope, e.Name)), "")
			return ""
		case ExprUnary:
			switch e.Op {
			case "&mut", "&":
				if e.Left != nil && e.Left.Kind == ExprIndex && e.Left.Left != nil && e.Left.Left.Kind == ExprIdent {
					if _, isSOA := soaVars[e.Left.Left.Name]; isSOA {
						emit("KD3001", e.Line, e.Col,
							fmt.Sprintf("cannot take address of @soa element %s[i]", e.Left.Left.Name),
							"use `"+e.Left.Left.Name+".field` for column slices")
					}
				}
				t := eval(e.Left, stripOneRefPtr(expected))
				if e.Op == "&mut" {
					borrows.checkMutableByteIndex(e.Left)
				}
				if t != "" {
					if e.Op == "&mut" {
						return "&mut " + t
					}
					return "&" + t
				}
				return ""
			case "*":
				t := eval(e.Left, "")
				return stripOneRefPtr(t)
			case "<-":
				ct := eval(e.Left, "")
				if strings.HasPrefix(ct, "chan<") && strings.HasSuffix(ct, ">") {
					return strings.TrimSpace(ct[len("chan<") : len(ct)-1])
				}
				if ct != "" && ct != "any" {
					emit("KD2004", e.Line, e.Col, fmt.Sprintf("cannot receive from non-channel type %s", ct),
						"receive `<-ch` requires a channel value `chan<T>`")
				}
				return ""
			case "-":
				if e.Left != nil && e.Left.Kind == ExprInt {
					if lo, hi, suf, ok := parseCheckIntLit128(e.Left.Text); ok {
						if suf != "" {
							if t := primitive(suf); t.IsSigned() && !t.IsUnit() {
								checkIntLitRange128(emit, e.Line, e.Col, lo, hi, true, t.String())
								return t.String()
							}
						} else if expected != "" {
							if t := primitive(expected); t.IsInteger() && !t.IsUnit() {
								checkIntLitRange128(emit, e.Line, e.Col, lo, hi, true, t.String())
								return t.String()
							}
						}
					}
				}
			}
			t := eval(e.Left, expected)
			if e.Op == "!" && t != "" && t != "bool" {
				emit("KD2004", e.Line, e.Col, "operator ! requires bool, got "+t, "")
				return "bool"
			}
			return t
		case ExprBinary:
			if e.Op == "??" {
				lt0 := eval(e.Left, "")
				inner := strings.TrimSpace(strings.TrimPrefix(lt0, "?"))
				rt0 := eval(e.Right, inner)
				if inner != "" && inner != lt0 {
					return inner
				}
				if rt0 != "" {
					return rt0
				}
				return lt0
			}
			lt := eval(e.Left, expected)
			rt := eval(e.Right, lt)
			if l, r := primitive(lt), primitive(rt); l.IsUnit() || r.IsUnit() {
				if lt == "" || rt == "" || lt == "any" || rt == "any" {
					return ""
				}
				if result := ir.UnitBinaryResult(e.Op, l, r); result.Kind != ir.TypeInvalid {
					return result.String()
				}
				emit("KD2101", e.Line, e.Col, fmt.Sprintf("cannot combine %s with %s using %q", lt, rt, e.Op), "use matching physical units or scale by an integer")
				return ""
			}
			switch e.Op {
			case "&&", "||":
				if (lt != "" && lt != "bool") || (rt != "" && rt != "bool") {
					emit("KD2004", e.Line, e.Col, fmt.Sprintf("logical %s requires bool operands, got %s and %s", e.Op, lt, rt), "")
				}
				return "bool"
			case "==", "!=":
				if lt != "" && rt != "" && !compat(lt, rt, e.Right) {
					mismatch(lt, rt, e.Line, e.Col, fmt.Sprintf("cannot compare %s %s %s", lt, e.Op, rt), "")
				}
				return "bool"
			case "<", "<=", ">", ">=":
				if lt != "" && rt != "" && !compat(lt, rt, e.Right) {
					mismatch(lt, rt, e.Line, e.Col, fmt.Sprintf("ordered comparison %s requires matching types, got %s and %s", e.Op, lt, rt), "")
				}
				return "bool"
			default:
				if (lt == "vec4f" || lt == "vec4i" || strings.HasPrefix(lt, "Vec<")) && (rt == lt || isSIMDVecCompat(lt, rt) || rt == "f32" || rt == "i32" || (e.Right != nil && (e.Right.Kind == ExprInt || e.Right.Kind == ExprFloat))) {
					return lt
				}
				if e.Left != nil && (e.Left.Kind == ExprInt || e.Left.Kind == ExprFloat) && isNumericType(rt) {
					return rt
				}
				if lt != "" && rt != "" && !compat(lt, rt, e.Right) {
					mismatch(lt, rt, e.Line, e.Col, fmt.Sprintf("operator %s mismatch: %s vs %s", e.Op, lt, rt), "")
				}
				return lt
			}
		case ExprIf:
			if got := eval(e.Left, "bool"); got != "" && got != "bool" {
				emit("KD2004", e.Line, e.Col, "if condition requires bool, got "+got, "")
			}
			t1 := checkInnerValue(e.Then, e.Right, expected)
			checkInnerValue(e.Else, e.Extra, expected)
			return t1
		case ExprMatch:
			st := expandTypeAlias(fi, eval(e.Left, ""), resolveScope)
			ed, _ := resolveTypeDecl(fi, st, resolveScope)
			var enumTPSet map[string]bool
			var enumTPBind map[string]string
			if ed != nil && len(ed.TypeParams) > 0 {
				if _, tArgs := splitGenericType(st); len(tArgs) == len(ed.TypeParams) {
					enumTPSet = makeTypeParamSet(ed.TypeParams)
					enumTPBind = make(map[string]string, len(ed.TypeParams))
					for i, tp := range ed.TypeParams {
						enumTPBind[tp] = tArgs[i]
					}
				}
			}
			var resTy string
			for _, arm := range e.Arms {
				binds := arm.Binds
				if len(binds) == 0 && arm.Bind != "" {
					binds = []string{arm.Bind}
				}
				type savedLocal struct {
					name string
					prev string
					had  bool
				}
				var saved []savedLocal
				bind := func(name, ty string) {
					if name == "_" { return }
					prev, had := scope[name]
					saved = append(saved, savedLocal{name: name, prev: prev, had: had})
					scope[name] = ty
				}
				targetEd := ed
				if len(binds) > 0 && targetEd == nil {
					if arm.Enum == "Result" || arm.Variant == "Ok" || arm.Variant == "Some" {
						bind(binds[0], unwrapResultOpt(st))
					} else if arm.Variant == "Errno" {
						bind(binds[0], "i32")
					} else if arm.Enum != "" {
						targetEd, _ = resolveTypeDecl(fi, arm.Enum, resolveScope)
					} else if arm.Variant != "" {
						if sd, _ := resolveTypeDecl(fi, arm.Variant, resolveScope); sd != nil && sd.Kind == KindStruct { bind(binds[0], arm.Variant) }
					}
				}
				if len(binds) > 0 && targetEd != nil && targetEd.Kind == KindEnum {
					for _, v := range targetEd.Variants {
						if v.Name != arm.Variant { continue }
						payloads := splitGenericArgs(v.Type)
						if len(binds) > len(payloads) { emit("KD2040", arm.Line, arm.Col, "too many bindings for "+targetEd.Name+"."+v.Name, ""); break }
						for i, bname := range binds {
							if bname == "_" { continue }
							if len(v.PayloadNames) != 0 {
								if i = slices.Index(v.PayloadNames, bname); i < 0 { emit("KD2302", arm.Line, arm.Col, "unknown field "+bname+" in "+targetEd.Name+"."+v.Name, ""); continue }
							}
							pt := payloads[i]
							if enumTPSet != nil { pt = substGenericType(pt, enumTPSet, enumTPBind) }
							bind(bname, pt)
						}
					}
				}
				if arm.Guard != nil {
					_ = eval(arm.Guard, "bool")
				}
				if t := checkInnerValue(arm.Body, arm.Value, expected); resTy == "" {
					resTy = t
				}
				for _, sv := range saved {
					if sv.had {
						scope[sv.name] = sv.prev
					} else {
						delete(scope, sv.name)
					}
				}
			}
			return resTy
		}
		return ""
	}

	checkStmts = func(stmts []*StmtHIR) {
		for _, s := range stmts {
			switch s.Kind {
			case StmtLet:
				mutScope[s.Name] = s.Mutable
				if elem := fixedArrayElemType(s.Type); elem != "" {
					if _, ok := soaStructs[elem]; ok {
						soaVars[s.Name] = elem
					} else {
						delete(soaVars, s.Name)
					}
				} else {
					delete(soaVars, s.Name)
				}
				if s.Expr == nil {
					borrows.bindings[s.Name] = frontend.NewBorrowBinding(s.Name, borrows.level, frontend.BorrowValue{}, borrows.shape(s.Type), false)
					if s.Type != "" {
						scope[s.Name] = s.Type
					} else {
						scope[s.Name] = "any"
					}
					continue
				}
				if s.Expr.Kind == ExprNull && strings.HasPrefix(s.Type, "[") && !strings.HasPrefix(s.Type, "[]") {
					emit("KD2004", s.Line, s.Col, fmt.Sprintf("cannot initialize non-nullable array %s: %s with null", s.Name, s.Type), "omit initializer for auto-zero-init")
					scope[s.Name] = s.Type
					continue
				}
				got := eval(s.Expr, s.Type)
				if s.Type != "" {
					if got != "" && !compat(s.Type, got, s.Expr) {
						mismatch(s.Type, got, s.Line, s.Col, fmt.Sprintf("let %s: %s initialized with %s", s.Name, s.Type, got), "")
					}
					scope[s.Name] = s.Type
				} else if got != "" {
					scope[s.Name] = got
				} else {
					scope[s.Name] = "any"
				}
				borrows.bindings[s.Name] = frontend.NewBorrowBinding(s.Name, borrows.level, borrows.values[s.Expr], borrows.shape(scope[s.Name]), false)
			case StmtAssign:
				if s.Target != nil && s.Target.Kind == ExprIdent {
					if isM, exists := mutScope[s.Target.Name]; exists && !isM {
						emit("KD3005", s.Line, s.Col,
							fmt.Sprintf("cannot assign to immutable binding %q", s.Target.Name),
							"declare `"+s.Target.Name+"` with `var` instead of `let`")
					}
				}
				want := eval(s.Target, "")
				if borrows.parallel != nil {
					borrows.checkParallelStore(s)
				}
				borrows.checkMutableByteIndex(s.Target)
				got := eval(s.Expr, want)
				borrows.store(s, want)
				if want != "" && got != "" && !compat(want, got, s.Expr) {
					mismatch(want, got, s.Line, s.Col, fmt.Sprintf("cannot assign %s to %s", got, want), "")
				}
			case StmtReturn:
				want := d.ExplicitRet
				if _, _, isU := splitErrorUnion(d.ExplicitRet); !isU {
					want = unwrapResultOpt(d.ExplicitRet)
				}
				got := "void"
				if s.Expr != nil {
					got = eval(s.Expr, want)
					borrows.returned(s.Expr, want)
				}
				if d.ExplicitRet != "" && unwrapResultOpt(d.ExplicitRet) != "void" && got != "" && !compat(want, got, s.Expr) {
					mismatch(want, got, s.Line, s.Col, fmt.Sprintf("func %s returns %s, got %s", d.Name, d.ExplicitRet, got), "")
				}
			case StmtFail:
				_ = eval(s.Expr, "")
			case StmtDefer:
				if _, _, union := splitErrorUnion(d.ExplicitRet); s.Op == "errdefer" && !union && !strings.HasPrefix(d.ExplicitRet, "!") {
					emit("KD3205", s.Line, s.Col, "errdefer requires a fallible function", "use defer for unconditional cleanup or declare a fallible return type")
				}
				checkInner(s.Body)
				if s.Expr != nil {
					_ = eval(s.Expr, "")
				}
			case StmtArena:
				_ = eval(s.Expr, "Bytes")
				prev, had := scope[s.Name]
				scope[s.Name] = "Arena"
				leave := borrows.enter()
				borrows.bindings[s.Name] = frontend.NewBorrowBinding(s.Name, borrows.level, frontend.BorrowValue{}, frontend.BorrowShape{{}}, false)
				checkInner(s.Body)
				leave()
				if had {
					scope[s.Name] = prev
				} else {
					delete(scope, s.Name)
				}
			case StmtRfork:
				_ = eval(s.Expr, "")
				checkInner(s.Body)
			case StmtMount, StmtBind:
				_ = eval(s.Expr, "")
				_ = eval(s.Target, "")
				if enforceUses && s.Target != nil && s.Target.Kind == ExprStr {
					p := strings.Trim(s.Target.Text, `"`)
					need := ir.UsesRow{Path: p, Mode: ir.CapRW}
					if strings.HasPrefix(p, "/") && !ir.UsesSubsumes(haveUses, need) {
						reportedUses = append(reportedUses, need)
						emit("KD4201", s.Line, s.Col,
							fmt.Sprintf("mount/bind target %q exceeds declared capability uses of %s", p, d.Name),
							fmt.Sprintf("add `uses %s:rw` to %s", p, d.Name))
					}
				}
			case StmtWhile:
				if got := eval(s.Expr, "bool"); got != "" && got != "bool" {
					emit("KD2004", s.Line, s.Col, "while condition requires bool, got "+got, "")
				}
				checkInner(s.Body)
			case StmtGuard:
				if got := eval(s.Expr, "bool"); got != "" && got != "bool" {
					emit("KD2004", s.Line, s.Col, "guard condition requires bool, got "+got, "")
				}
				checkInner(s.Body)
				if !checkStmtsDiverges(s.Body) {
					emit("KD2004", s.Line, s.Col, "`guard` else block must diverge on every path",
						"end the `guard ... else` block with `return`, `break`, `continue`, or `fail`")
				}
			case StmtBreak, StmtContinue:
			case StmtFor:
				if s.IndexName != "" && s.IndexName == s.Name {
					emit("KD2001", s.Line, s.Col, "duplicate loop binding "+s.Name, "give the index and element different names")
					continue
				}
				itTy := ""
				iter := s.Expr
				if s.Target == nil {
					raw := expandTypeAlias(fi, eval(iter, ""), resolveScope)
					iterTy := unwrapRefPtr(raw)
					if call := iterationCall(iter, iterTy, fi, resolveScope); call != nil {
						iter = call
						view := expandTypeAlias(fi, evalWithReceiver(call, "", raw), resolveScope)
						if strings.HasPrefix(view, "[]") && !strings.HasPrefix(view, "[]mut ") {
							iterTy = view
						}
					}
					switch {
					case strings.HasPrefix(iterTy, "[]mut "):
						itTy = strings.TrimSpace(strings.TrimPrefix(iterTy, "[]mut "))
					case strings.HasPrefix(iterTy, "[]"):
						itTy = strings.TrimSpace(strings.TrimPrefix(iterTy, "[]"))
					case strings.HasPrefix(iterTy, "["):
						if idx := strings.IndexByte(iterTy, ']'); idx >= 0 {
							itTy = strings.TrimSpace(iterTy[idx+1:])
						}
					case iterTy == "str":
						itTy = "u8"
					default:
						if iterTy != "" && iterTy != "any" {
							emit("KD2004", s.Line, s.Col, fmt.Sprintf("cannot iterate over non-iterable type %s", iterTy), "")
						}
						itTy = "any"
					}
				} else if s.Expr != nil && s.Expr.Kind == ExprInt {
					endTy := eval(s.Target, "usize")
					if endTy != "" && isNumericType(endTy) {
						itTy = endTy
					}
					_ = eval(s.Expr, itTy)
				} else {
					itTy = eval(s.Expr, "usize")
					endTy := eval(s.Target, itTy)
					if itTy == "" {
						itTy = endTy
					}
				}
				mutItem, hadMutItem := mutScope[s.Name]
				mutIndex, hadMutIndex := mutScope[s.IndexName]
				mutScope[s.Name] = false
				if s.IndexName != "" {
					mutScope[s.IndexName] = false
				}
				prevIdx, hadIdx := scope[s.IndexName]
				if s.IndexName != "" {
					scope[s.IndexName] = "usize"
				}
				prev, had := scope[s.Name]
				if itTy == "" {
					itTy = "usize"
				}
				scope[s.Name] = itTy
				leave := borrows.enter()
				var item frontend.BorrowValue
				if s.Target == nil {
					item = borrows.values[iter].Element(strings.HasPrefix(borrows.types[iter], "[]"))
				}
				borrows.bindings[s.Name] = frontend.NewBorrowBinding(s.Name, borrows.level, item, borrows.shape(itTy), false)
				if s.IndexName != "" {
					borrows.bindings[s.IndexName] = frontend.NewBorrowBinding(s.IndexName, borrows.level, frontend.BorrowValue{}, nil, false)
				}
				parent := borrows.parallel
				if s.IsPar {
					key := s.IndexName
					if s.Target != nil {
						key = s.Name
					}
					borrows.parallel = frontend.NewParallelLoop(parent, borrows.level, borrows.bindings[key])
				}
				checkInner(s.Body)
				borrows.parallel = parent
				leave()
				if had {
					scope[s.Name] = prev
				} else {
					delete(scope, s.Name)
				}
				if hadMutItem {
					mutScope[s.Name] = mutItem
				} else {
					delete(mutScope, s.Name)
				}
				if s.IndexName != "" {
					if hadMutIndex {
						mutScope[s.IndexName] = mutIndex
					} else {
						delete(mutScope, s.IndexName)
					}
					if hadIdx {
						scope[s.IndexName] = prevIdx
					} else {
						delete(scope, s.IndexName)
					}
				}
			case StmtAlt:
				switch s.Op {
				case "timeout":
					if got := eval(s.Expr, ""); got != "" && got != "Duration" {
						emit("KD2004", s.Line, s.Col, "alt timeout requires Duration, got "+got, "")
					}
					checkInner(s.Body)
				case "recv":
					chTy := eval(s.Expr, "")
					elemTy := "any"
					if strings.HasPrefix(chTy, "chan<") && strings.HasSuffix(chTy, ">") {
						elemTy = strings.TrimSpace(chTy[len("chan<") : len(chTy)-1])
					}
					prev, had := scope[s.Name]
					scope[s.Name] = elemTy
					checkInner(s.Body)
					if had {
						scope[s.Name] = prev
					} else {
						delete(scope, s.Name)
					}
				case "send":
					_ = eval(s.Expr, "")
					_ = eval(s.Target, "")
					checkInner(s.Body)
				default:
					checkInner(s.Body)
				}
			case StmtPar:
				checkInner(s.Body)
			case StmtExpr:
				if s.Target != nil {
					_ = eval(s.Target, "")
				}
				if s.Expr != nil {
					_ = eval(s.Expr, "")
				}
			}
		}
	}
	checkStmts(d.Body)
	if d.TailExpr != nil {
		want := d.ExplicitRet
		if _, _, isU := splitErrorUnion(d.ExplicitRet); !isU {
			want = unwrapResultOpt(d.ExplicitRet)
		}
		got := eval(d.TailExpr, want)
		borrows.returned(d.TailExpr, want)
		if d.ExplicitRet != "" && unwrapResultOpt(d.ExplicitRet) != "void" && got != "" && !compat(want, got, d.TailExpr) {
			mismatch(want, got, d.TailExpr.Line, d.TailExpr.Col, fmt.Sprintf("func %s tail returns %s, got %s", d.Name, d.ExplicitRet, got), "")
		}
	}
	if enforceUses {
		for _, req := range d.DirectUses {
			if !ir.UsesSubsumes(haveUses, req) && !ir.UsesSubsumes(reportedUses, req) {
				emit("KD4201", d.NameLine, d.NameCol,
					fmt.Sprintf("Plan 9 capability %q required by %s is not declared in `uses`", req.String(), d.Name),
					fmt.Sprintf("add `uses %s` to %s", req.String(), d.Name))
			}
		}
	}
	return out
}

func isImported(fi *FileIndex, scope string) bool {
	for _, im := range fi.Imports {
		if im.Alias == scope || im.Pkg == scope {
			return true
		}
	}
	return false
}

func qualName(scope, name string) string {
	if scope == "" {
		return name
	}
	return scope + "." + name
}

func fixedWirePrimitiveSize(t string) (uint32, bool) {
	t = strings.TrimSpace(t)
	if strings.HasPrefix(t, "[") && !strings.HasPrefix(t, "[]") {
		if idx := strings.IndexByte(t, ']'); idx > 1 {
			var n uint64
			for _, ch := range t[1:idx] {
				if ch == '_' {
					continue
				}
				if ch < '0' || ch > '9' {
					return 0, false
				}
				n = n*10 + uint64(ch-'0')
			}
			elemSz, ok := fixedWirePrimitiveSize(t[idx+1:])
			if !ok {
				return 0, false
			}
			return uint32(n) * elemSz, true
		}
	}
	if ty, ok := ir.LookupPrimitive(t); ok {
		sz, _, ok2 := ir.TypeSizeAlign(ty, 8, nil, nil)
		return sz, ok2
	}
	return 0, false
}

func builtinMethodReturn(recvTy, method, expected string) string {
	if method == "context" && (strings.Contains(recvTy, "!") || strings.HasPrefix(recvTy, "!")) {
		return recvTy
	}
	if strings.HasPrefix(recvTy, "?") {
		if recvTy == "str" {
			switch method {
			case "bytes", "as_bytes":
				return "[]u8"
			case "trim":
				return "str"
			case "contains", "starts_with", "ends_with":
				return "bool"
			case "len":
				return "usize"
			}
		}
		if recvTy == "[]u8" || recvTy == "[]mut u8" {
			if method == "as_str" {
				return "str"
			}
		}
		switch method {
		case "is_some", "is_none":
			return "bool"
		case "unwrap_or":
			return strings.TrimSpace(strings.TrimPrefix(recvTy, "?"))
		}
	}
	if recvTy == "Arena" {
		if recvTy == "str" {
			switch method {
			case "bytes", "as_bytes":
				return "[]u8"
			case "trim":
				return "str"
			case "contains", "starts_with", "ends_with":
				return "bool"
			case "len":
				return "usize"
			}
		}
		if recvTy == "[]u8" || recvTy == "[]mut u8" {
			if method == "as_str" {
				return "str"
			}
		}
		switch method {
		case "alloc", "alloc_zeroed", "buf":
			if expected != "" && expected != "void" {
				return expected
			}
			return "[]mut u8"
		}
	}
	if recvTy == "str" {
		switch method {
		case "bytes", "as_bytes":
			return "[]u8"
		case "trim":
			return "str"
		case "contains", "starts_with", "ends_with":
			return "bool"
		case "len":
			return "usize"
		}
	}
	if recvTy == "[]u8" || recvTy == "[]mut u8" {
		if method == "as_str" {
			return "str"
		}
	}
	switch method {
	case "as_u64":
		return "u64"
	case "as_i64":
		return "i64"
	case "as_u32":
		return "u32"
	case "as_i32":
		return "i32"
	case "as_usize":
		return "usize"
	case "as_f32":
		return "f32"
	case "as_f64":
		return "f64"
	case "as_bytes":
		return "[]u8"
	case "now":
		return "Duration"
	}
	if expected != "" && expected != "void" {
		return expected
	}
	return "any"
}

// lowerExpr already unwraps each paren_expr when building the HIR.
func mathLiteral(e *ExprHIR) (literal, integer bool) {
	if e == nil {
		return false, false
	}
	switch e.Kind {
	case ExprInt:
		_, ok := parseCheckIntLit(e.Text)
		return ok, true
	case ExprFloat:
		return !strings.HasSuffix(e.Text, "f32") && !strings.HasSuffix(e.Text, "f64"), false
	case ExprUnary:
		if e.Op == "-" {
			return mathLiteral(e.Left)
		}
	}
	return false, false
}

func builtinScopedReturn(scope, name, expected string) string {
	switch scope + "." + name {
	case "wire.u16le", "wire.u16be":
		return "u16"
	case "wire.u32le", "wire.u32be":
		return "u32"
	case "wire.u64le", "wire.u64be":
		return "u64"
	case "wire.i16le", "wire.i16be":
		return "i16"
	case "wire.i32le", "wire.i32be":
		return "i32"
	case "wire.i64le", "wire.i64be":
		return "i64"
	case "simd.dot", "simd.dot_f32", "simd.dot32_tree_f32", "simd.hsum", "simd.abs_f32", "simd.sqrt_f32", "simd.min_f32", "simd.max_f32":
		return "f32"
	case "simd.fma", "simd.splat", "simd.add", "simd.sub", "simd.mul", "simd.div", "simd.min", "simd.max", "simd.clamp":
		return "vec4f"
	case "str.eq", "str.starts_with", "str.contains":
		return "bool"
	case "str.index_of":
		return "i64"
	case "str.len":
		return "usize"
	case "str.parse_i64":
		return "?i64"
	case "str.slice", "str.split_line", "str.from_bytes":
		return "str"
	case "str.as_bytes":
		return "[]u8"
	case "os.argc", "os.cpu_count":
		return "usize"
	case "os.argv":
		return "str"
	case "os.env":
		return "?str"
	case "os.exit":
		return "void"
	case "fs.read_file":
		return "![]u8"
	case "fs.write_file", "fs.create_executable":
		return "!usize"
	case "fs.exists":
		return "bool"
	case "fs.mmap_ro":
		return "![]u8"
	case "fs.munmap":
		return "void"
	case "fs.open_append", "fs.open_rw", "fs.open_ro":
		return "!i32"
	case "fs.pread", "fs.pwrite", "fs.append":
		return "!usize"
	case "fs.fsize":
		return "!u64"
	case "fs.fsync", "fs.truncate", "fs.rename", "fs.sync_dir", "fs.mkdir_all":
		return "!void"
	case "fs.close", "net.close":
		return "void"
	case "net.listen", "net.accept", "net.accept_timeout", "net.dial":
		return "!i32"
	case "net.local_port":
		return "!u16"
	case "net.read", "net.read_timeout", "net.write":
		return "!usize"
	case "io.read_stdin":
		return "[]u8"
	case "rand.u64":
		return "u64"
	case "clock.mono_ns":
		return "Duration"
	case "clock.wall_ns":
		return "i64"
	case "atomic.load_i64", "atomic.add_i64", "atomic.sub_i64", "atomic.xchg_i64":
		return "i64"
	case "atomic.cas_i64":
		return "bool"
	case "atomic.store_i64", "atomic.fence":
		return "void"
	case "cancel.token":
		return "u64"
	case "cancel.trigger":
		return "void"
	case "cancel.is_cancelled":
		return "bool"
	case "mem.rss_bytes", "disk.bytes_written":
		return "Bytes"
	case "disk.set_write_budget":
		return "void"
	case "arena.remaining":
		return "usize"
	case "arena.alloc_bytes":
		return "[]mut u8"
	case "money.mul_bps":
		return "Money"
	case "opt.is_some", "opt.is_none":
		return "bool"
	case "opt.unwrap_or":
		if expected != "" && expected != "void" {
			return expected
		}
		return "any"
	case "p9.open":
		return "Fid"
	case "p9.read", "p9.write":
		return "i64"
	case "p9.clunk":
		return "void"
	case "plan9.open", "sys.plan9.open":
		return "!Fid"
	case "plan9.read_file", "sys.plan9.read_file":
		return "![]u8"
	case "plan9.write_all", "sys.plan9.write_all", "plan9.read", "plan9.write":
		return "!usize"
	case "plan9.ctl", "plan9.clunk", "sys.plan9.ctl", "sys.plan9.clunk":
		return "void"
	case "clock.mono", "sys.clock.mono", "sys.clock.mono_ns":
		return "!Duration"
	}
	if expected != "" && expected != "void" {
		return expected
	}
	return "any"
}

func unwrapTypeModifiers(t string) string {
	t = strings.TrimSpace(t)
	for {
		changed := false
		for _, pfx := range []string{"!", "?", "&mut ", "&", "*mut ", "*", "[]mut ", "[]"} {
			if strings.HasPrefix(t, pfx) {
				t = strings.TrimSpace(strings.TrimPrefix(t, pfx))
				changed = true
			}
		}
		if strings.HasPrefix(t, "[") && !strings.HasPrefix(t, "[]") {
			if idx := strings.IndexByte(t, ']'); idx >= 0 {
				t = strings.TrimSpace(t[idx+1:])
				changed = true
			}
		}
		if idx := strings.IndexByte(t, '<'); idx > 0 && strings.HasSuffix(t, ">") {
			base := strings.TrimSpace(t[:idx])
			if base == "chan" || base == "Idx" {
				t = strings.TrimSpace(t[idx+1 : len(t)-1])
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	return t
}

func unwrapResultOpt(t string) string {
	t = strings.TrimSpace(t)
	if okTy, _, isU := splitErrorUnion(t); isU {
		t = okTy
	}
	t = strings.TrimPrefix(t, "!")
	t = strings.TrimPrefix(t, "?")
	return strings.TrimSpace(t)
}

func unwrapRefPtr(t string) string {
	for _, pfx := range []string{"&mut ", "&", "*mut ", "*"} {
		t = strings.TrimPrefix(t, pfx)
	}
	return strings.TrimSpace(t)
}

func stripOneRefPtr(t string) string {
	t = strings.TrimSpace(t)
	for _, pfx := range []string{"&mut ", "&", "*mut ", "*"} {
		if strings.HasPrefix(t, pfx) {
			return strings.TrimSpace(strings.TrimPrefix(t, pfx))
		}
	}
	return t
}
