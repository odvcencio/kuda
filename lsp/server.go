// Package lsp implements Kuda's turnkey blob-driven UTF-16 JSON-RPC 2.0
// LSP 3.17 Language Server (`kuda lsp`) and Plan 9 `acid/inspect` endpoint.
package lsp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/overlay"
	"github.com/odvcencio/gotreesitter/taproot/walk"
	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/internal/embedded"
	"github.com/odvcencio/kuda/kdm"
	"github.com/odvcencio/kuda/x"
)

const diagDocsBaseURL = "https://github.com/odvcencio/kuda/blob/main/docs/SPEC.md#"

type Position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type Range struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

type Location struct {
	URI   string `json:"uri"`
	Range Range  `json:"range"`
}

type CodeDescription struct {
	Href string `json:"href"`
}

type Diagnostic struct {
	Range           Range            `json:"range"`
	Severity        int              `json:"severity"`
	Code            string           `json:"code"`
	CodeDescription *CodeDescription `json:"codeDescription,omitempty"`
	Source          string           `json:"source"`
	Message         string           `json:"message"`
	Hint            string           `json:"hint,omitempty"`
	Rendered        string           `json:"rendered,omitempty"`
}

type DocumentSymbol struct {
	Name           string           `json:"name"`
	Detail         string           `json:"detail,omitempty"`
	Kind           int              `json:"kind"`
	Range          Range            `json:"range"`
	SelectionRange Range            `json:"selectionRange"`
	Children       []DocumentSymbol `json:"children,omitempty"`
}

type TextEdit struct {
	Range   Range  `json:"range"`
	NewText string `json:"newText"`
}

type WorkspaceEdit struct {
	Changes map[string][]TextEdit `json:"changes,omitempty"`
}

type MarkupContent struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

type ContentChange struct {
	Range *Range `json:"range,omitempty"`
	Text  string `json:"text"`
}

type AcidInspectParams struct {
	File   string `json:"file,omitempty"`
	URI    string `json:"uri,omitempty"`
	Line   int    `json:"line,omitempty"`
	Target string `json:"target,omitempty"`
}

type docID struct {
	URI     string `json:"uri"`
	Version int    `json:"version"`
	Text    string `json:"text"`
}

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Data    any    `json:"data,omitempty"`
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type openDoc struct {
	uri, path     string
	version       int
	units         []uint16
	lineStarts    []uint32
	asiUnits      []uint16
	asiLineStarts []uint32
	tree          *gts.Tree
	index         *check.FileIndex
	isKDM         bool
	src           []byte
	kdmFile       *kdm.File
	kdmDiags      []kdm.Diagnostic
	kdmProofs     map[string]*kdm.ComponentProof
}

type stdlibCatalog struct {
	files   map[string]*check.FileIndex
	sources map[string][]byte
	symbols map[string]*check.DeclHIR
	exports map[string]map[string]string
	order   []string
}

type Server struct {
	mu                           sync.Mutex
	snapshotSeq                  uint64
	tokenSeq                     uint64
	tokenCache                   []tokenEntry
	hints                        InlayHintConfig
	trustedWorkspace             bool
	profileSnapshot, profilePath string
	profileHints                 []InlayHint
	lang                         *gts.Language
	pool                         *gts.ParserPool
	highlighter                  *gts.Highlighter
	outliner                     *gts.Outliner
	tagger                       *gts.Tagger
	baseIdx                      *check.WorkspaceIndex
	liveFork                     *overlay.Layer
	liveRes                      *check.CheckResult
	openDocs                     map[string]*openDoc
	notify                       func(method string, params any)
	stdlibOnce                   sync.Once
	stdlibCat                    *stdlibCatalog
}

// NewServer constructs a Kuda LSP 3.17 + Plan 9 /acid server using the embedded
// grammar/kuda.bin blob and .scm queries.
func NewServer(baseIdx *check.WorkspaceIndex, notify func(string, any)) (*Server, error) {
	return NewFromBlob(grammar.LanguageName, grammar.Blob(), grammar.HighlightQuery(), grammar.TagsQuery(), baseIdx, notify)
}

// NewFromBlob constructs a turnkey LSP 3.17 + Plan 9 /acid server purely from a compiled
// .bin grammar blob and .scm highlight/tags queries (zero grammargen dependency).
func NewFromBlob(name string, blob []byte, highlightsSCM, tagsSCM string, baseIdx *check.WorkspaceIndex, notify func(string, any)) (*Server, error) {
	lang, err := walk.LanguageFromBlob(name, blob)
	if err != nil {
		return nil, err
	}
	hl, err := gts.NewHighlighter(lang, highlightsSCM)
	if err != nil {
		return nil, err
	}
	ol, err := gts.NewOutliner(lang, tagsSCM)
	if err != nil {
		return nil, err
	}
	tg, err := gts.NewTagger(lang, tagsSCM)
	if err != nil {
		return nil, err
	}
	return &Server{
		snapshotSeq: 1, hints: defaultHints,
		lang: lang, pool: gts.NewParserPool(lang),
		highlighter: hl, outliner: ol, tagger: tg,
		baseIdx: baseIdx, openDocs: make(map[string]*openDoc), notify: notify,
	}, nil
}

func (s *Server) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.openDocs {
		if d.tree != nil {
			d.tree.Release()
		}
	}
	if s.liveFork != nil {
		s.liveFork.Close()
		s.liveFork = nil
	}
}

// ServeStream runs standard LSP Content-Length JSON-RPC 2.0 framing over in/out.
func (s *Server) ServeStream(in io.Reader, out io.Writer) error {
	var writeMu sync.Mutex
	send := func(msg rpcMessage) {
		msg.JSONRPC = "2.0"
		raw, _ := json.Marshal(msg)
		writeMu.Lock()
		fmt.Fprintf(out, "Content-Length: %d\r\n\r\n", len(raw))
		_, _ = out.Write(raw)
		writeMu.Unlock()
	}
	s.mu.Lock()
	s.notify = func(method string, params any) {
		p, _ := json.Marshal(params)
		send(rpcMessage{Method: method, Params: p})
	}
	s.mu.Unlock()

	br := bufio.NewReader(in)
	for {
		n := 0
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				if err == io.EOF {
					return nil
				}
				return err
			}
			line = strings.TrimSpace(line)
			if line == "" {
				break
			}
			if v, ok := strings.CutPrefix(line, "Content-Length:"); ok {
				n, _ = strconv.Atoi(strings.TrimSpace(v))
			}
		}
		if n <= 0 {
			continue
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(br, body); err != nil {
			return err
		}
		if resp, ok := s.HandleJSONRPC(body); ok {
			var m rpcMessage
			_ = json.Unmarshal(resp, &m)
			send(m)
		}
	}
}

func (s *Server) HandleJSONRPC(raw []byte) ([]byte, bool) {
	var req rpcMessage
	if err := json.Unmarshal(raw, &req); err != nil {
		b, _ := json.Marshal(rpcMessage{JSONRPC: "2.0", Error: &rpcError{Code: -32700, Message: err.Error()}})
		return b, true
	}
	res, rpcErr := s.dispatch(req.Method, req.Params)
	if len(req.ID) == 0 {
		return nil, false
	}
	b, _ := json.Marshal(rpcMessage{JSONRPC: "2.0", ID: req.ID, Result: res, Error: rpcErr})
	return b, true
}

func decodeRPC[T any](raw json.RawMessage) (T, *rpcError) {
	var v T
	if len(raw) == 0 {
		return v, &rpcError{Code: -32602, Message: "missing params"}
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, &rpcError{Code: -32602, Message: err.Error()}
	}
	return v, nil
}

func (s *Server) dispatch(method string, params json.RawMessage) (any, *rpcError) {
	if !s.HasMethod(method) {
		return nil, &rpcError{Code: -32601, Message: "unknown method: " + method}
	}
	switch method {
	case "initialize":
		var p struct {
			Options json.RawMessage `json:"initializationOptions"`
		}
		var options struct {
			Hints            json.RawMessage `json:"inlayHints"`
			TrustedWorkspace bool            `json:"trustedWorkspace"`
		}
		if len(params) > 0 && json.Unmarshal(params, &p) != nil {
			return nil, &rpcError{Code: -32602, Message: "invalid initialize params"}
		}
		s.SetTrustedWorkspace(json.Unmarshal(p.Options, &options) == nil && options.TrustedWorkspace)
		s.configureHints(options.Hints)
		return map[string]any{
			"capabilities": s.InitializeCapabilities(),
			"serverInfo":   map[string]any{"name": serverName, "version": serverVersion},
		}, nil
	case "initialized", "shutdown", "exit":
		return map[string]any{}, nil
	case "textDocument/didOpen":
		p, rerr := decodeRPC[struct {
			TextDocument docID `json:"textDocument"`
		}](params)
		if rerr != nil {
			return nil, rerr
		}
		if err := s.didOpen(p.TextDocument.URI, p.TextDocument.Version, p.TextDocument.Text); err != nil {
			return nil, &rpcError{Code: -32603, Message: err.Error()}
		}
		return nil, nil
	case "textDocument/didChange":
		p, rerr := decodeRPC[struct {
			TextDocument   docID           `json:"textDocument"`
			ContentChanges []ContentChange `json:"contentChanges"`
		}](params)
		if rerr != nil {
			return nil, rerr
		}
		if err := s.didChange(p.TextDocument.URI, p.TextDocument.Version, p.ContentChanges); err != nil {
			return nil, &rpcError{Code: -32603, Message: err.Error()}
		}
		return nil, nil
	case "textDocument/didClose":
		p, rerr := decodeRPC[struct {
			TextDocument docID `json:"textDocument"`
		}](params)
		if rerr != nil {
			return nil, rerr
		}
		s.didClose(p.TextDocument.URI)
		return nil, nil
	case "textDocument/didSave":
		return nil, nil
	case "textDocument/documentSymbol":
		p, rerr := decodeRPC[struct {
			TextDocument docID `json:"textDocument"`
		}](params)
		if rerr != nil {
			return nil, rerr
		}
		res, err := s.documentSymbols(p.TextDocument.URI)
		if err != nil {
			return nil, &rpcError{Code: -32603, Message: err.Error()}
		}
		return res, nil
	case "textDocument/definition":
		p, rerr := decodeRPC[struct {
			TextDocument docID    `json:"textDocument"`
			Position     Position `json:"position"`
		}](params)
		if rerr != nil {
			return nil, rerr
		}
		res, err := s.definition(p.TextDocument.URI, p.Position)
		if err != nil {
			return nil, &rpcError{Code: -32603, Message: err.Error()}
		}
		return res, nil
	case "textDocument/hover":
		p, rerr := decodeRPC[struct {
			TextDocument docID    `json:"textDocument"`
			Position     Position `json:"position"`
		}](params)
		if rerr != nil {
			return nil, rerr
		}
		res, err := s.hover(p.TextDocument.URI, p.Position)
		if err != nil {
			return nil, &rpcError{Code: -32603, Message: err.Error()}
		}
		return res, nil
	case "textDocument/completion":
		p, rerr := decodeRPC[struct {
			TextDocument docID    `json:"textDocument"`
			Position     Position `json:"position"`
		}](params)
		if rerr != nil {
			return nil, rerr
		}
		res, err := s.completion(p.TextDocument.URI, p.Position)
		if err != nil {
			return nil, &rpcError{Code: -32603, Message: err.Error()}
		}
		return res, nil
	case "textDocument/references":
		p, rerr := decodeRPC[struct {
			TextDocument docID    `json:"textDocument"`
			Position     Position `json:"position"`
			Context      struct {
				IncludeDeclaration bool `json:"includeDeclaration"`
			} `json:"context"`
		}](params)
		if rerr != nil {
			return nil, rerr
		}
		res, err := s.references(p.TextDocument.URI, p.Position, p.Context.IncludeDeclaration)
		if err != nil {
			return nil, &rpcError{Code: -32603, Message: err.Error()}
		}
		return res, nil
	case "textDocument/prepareRename":
		p, rerr := decodeRPC[struct {
			TextDocument docID    `json:"textDocument"`
			Position     Position `json:"position"`
		}](params)
		if rerr != nil {
			return nil, rerr
		}
		res, err := s.prepareRename(p.TextDocument.URI, p.Position)
		if err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		return res, nil
	case "textDocument/rename":
		p, rerr := decodeRPC[struct {
			TextDocument docID    `json:"textDocument"`
			Position     Position `json:"position"`
			NewName      string   `json:"newName"`
		}](params)
		if rerr != nil {
			return nil, rerr
		}
		res, err := s.rename(p.TextDocument.URI, p.Position, p.NewName)
		if err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		return res, nil
	case "textDocument/formatting":
		p, rerr := decodeRPC[struct {
			TextDocument docID `json:"textDocument"`
		}](params)
		if rerr != nil {
			return nil, rerr
		}
		res, err := s.formatting(p.TextDocument.URI)
		if err != nil {
			return nil, &rpcError{Code: -32603, Message: err.Error()}
		}
		return res, nil
	case "textDocument/codeAction":
		p, rerr := decodeRPC[CodeActionParams](params)
		if rerr != nil {
			return nil, rerr
		}
		res, err := s.codeAction(p)
		if err != nil {
			return nil, &rpcError{Code: -32603, Message: err.Error()}
		}
		return res, nil
	case "textDocument/signatureHelp":
		p, rerr := decodeRPC[struct {
			TextDocument docID    `json:"textDocument"`
			Position     Position `json:"position"`
		}](params)
		if rerr != nil {
			return nil, rerr
		}
		res, err := s.signatureHelp(p.TextDocument.URI, p.Position)
		if err != nil {
			return nil, &rpcError{Code: -32603, Message: err.Error()}
		}
		return res, nil
	case "workspace/didChangeConfiguration":
		var p struct {
			Settings struct {
				Kuda struct{ InlayHints json.RawMessage }
			}
		}
		if json.Unmarshal(params, &p) != nil {
			return nil, &rpcError{Code: -32602, Message: "invalid settings"}
		}
		s.configureHints(p.Settings.Kuda.InlayHints)
		return nil, nil
	case "workspace/executeCommand":
		return s.executeCommand(params)
	case "codeLens/resolve":
		return decodeRPC[CodeLens](params)
	case "textDocument/typeDefinition", "textDocument/implementation",
		"textDocument/prepareCallHierarchy", "callHierarchy/incomingCalls", "callHierarchy/outgoingCalls",
		"textDocument/prepareTypeHierarchy", "typeHierarchy/supertypes", "typeHierarchy/subtypes",
		"textDocument/foldingRange", "textDocument/selectionRange", "textDocument/documentHighlight",
		"textDocument/documentLink", "textDocument/codeLens":
		return s.navigation(method, params)
	case "textDocument/semanticTokens/full", "textDocument/semanticTokens/full/delta":
		p, rerr := decodeRPC[struct {
			PreviousResultID string
			TextDocument     docID `json:"textDocument"`
		}](params)
		if rerr != nil {
			return nil, rerr
		}
		if method == "textDocument/semanticTokens/full" {
			p.PreviousResultID = ""
		}
		res, err := s.semanticTokens(p.TextDocument.URI, p.PreviousResultID)
		if err != nil {
			return nil, &rpcError{Code: -32603, Message: err.Error()}
		}
		return res, nil
	case "textDocument/inlayHint":
		p, rerr := decodeRPC[struct {
			TextDocument docID  `json:"textDocument"`
			Range        *Range `json:"range,omitempty"`
		}](params)
		if rerr != nil {
			return nil, rerr
		}
		res, err := s.inlayHints(p.TextDocument.URI, p.Range)
		if err != nil {
			return nil, &rpcError{Code: -32603, Message: err.Error()}
		}
		return res, nil
	case "workspace/symbol":
		var p struct {
			Query string `json:"query"`
		}
		if len(params) > 0 {
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, &rpcError{Code: -32602, Message: err.Error()}
			}
		}
		return s.workspaceSymbols(p.Query), nil
	case "acid/inspect":
		p, rerr := decodeRPC[AcidInspectParams](params)
		if rerr != nil {
			return nil, rerr
		}
		res, err := s.AcidInspect(p)
		if err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		return res, nil
	case "acid/highlights":
		p, _ := decodeRPC[struct {
			URI string `json:"uri"`
		}](params)
		return s.highlightCount(p.URI), nil
	default:
		return nil, &rpcError{Code: -32601, Message: "unknown method: " + method}
	}
}

func (s *Server) getStdlibLocked() *stdlibCatalog {
	s.stdlibOnce.Do(func() {
		cat := &stdlibCatalog{
			files:   make(map[string]*check.FileIndex, 8),
			sources: make(map[string][]byte, 8),
			symbols: make(map[string]*check.DeclHIR, 96),
			exports: make(map[string]map[string]string, 8),
		}
		p := gts.NewParser(s.lang)
		for path, src := range embedded.All {
			asiSrc := frontend.InsertSemicolons(src)
			tree, err := p.Parse(asiSrc)
			if err != nil || tree == nil {
				continue
			}
			fi := check.LowerFile(path, s.lang, asiSrc, tree.RootNode(), nil, nil)
			tree.Release()
			cat.files[fi.Package] = fi
			cat.order = append(cat.order, fi.Package)
			cat.sources[path] = src
			exp := cat.exports[fi.Package]
			if exp == nil {
				exp = make(map[string]string, len(fi.Decls))
				cat.exports[fi.Package] = exp
			}
			for _, d := range fi.Decls {
				cat.symbols[d.ID] = d
				if d.Kind != check.KindTest && d.Kind != check.KindVerify {
					exp[d.Name] = d.ID
				}
			}
		}
		s.stdlibCat = cat
	})
	return s.stdlibCat
}

func (s *Server) resolveWorkspacePathLocked(uri string) string {
	p := strings.TrimPrefix(uri, "file://")
	p = strings.TrimPrefix(p, "/workspace/")
	p = filepath.ToSlash(p)
	if s.baseIdx != nil {
		if _, ok := s.baseIdx.Files[p]; ok {
			return p
		}
		trimmed := strings.TrimPrefix(p, "/")
		if _, ok := s.baseIdx.Files[trimmed]; ok {
			return trimmed
		}
		for k := range s.baseIdx.Files {
			if strings.HasSuffix(p, "/"+k) {
				return k
			}
		}
	}
	return strings.TrimPrefix(p, "/")
}

func isEmbeddedPath(path string) bool {
	// Leave unrelated workspace files under x/ editable.
	if file, ok := strings.CutPrefix(path, "x/"); ok {
		name, kd := strings.CutSuffix(file, ".kd")
		return kd && slices.Contains(x.Modules(), name)
	}
	return strings.HasPrefix(path, "stdlib/")
}

func pathToURI(path string) string {
	if strings.HasPrefix(path, "file://") || strings.HasPrefix(path, "kuda://") {
		return path
	}
	if isEmbeddedPath(path) {
		return "kuda://" + path
	}
	return "file:///workspace/" + strings.TrimPrefix(filepath.ToSlash(path), "/")
}

func buildLineStartsUTF16(units []uint16) []uint32 {
	starts := make([]uint32, 1, len(units)/32+2)
	for i, u := range units {
		if u == '\n' {
			starts = append(starts, uint32(i+1))
		}
	}
	return starts
}

func (d *openDoc) offsetUTF16(pos Position) uint32 {
	return offsetUTF16In(d.units, d.lineStarts, pos)
}

func (d *openDoc) treeOffsetUTF16(pos Position) uint32 {
	if len(d.asiLineStarts) == 0 {
		return d.offsetUTF16(pos)
	}
	return offsetUTF16In(d.asiUnits, d.asiLineStarts, pos)
}

func offsetUTF16In(units []uint16, lineStarts []uint32, pos Position) uint32 {
	if pos.Line < 0 || pos.Line == 0 && pos.Character <= 0 {
		return 0
	}
	if pos.Line >= len(lineStarts) {
		return uint32(len(units))
	}
	start, limit := int(lineStarts[pos.Line]), len(units)
	if pos.Line+1 < len(lineStarts) {
		limit = int(lineStarts[pos.Line+1])
	}
	return uint32(min(limit, max(start, start+pos.Character)))
}

func (d *openDoc) byteForUTF16(cu uint32) uint32 {
	return byteForUTF16In(d.units, cu)
}

func (d *openDoc) treeByteForUTF16(cu uint32) uint32 {
	if len(d.asiUnits) == 0 {
		return d.byteForUTF16(cu)
	}
	return byteForUTF16In(d.asiUnits, cu)
}

func byteForUTF16In(units []uint16, cu uint32) uint32 {
	limit := min(int(cu), len(units))
	var byteOff uint32
	for i := 0; i < limit; i++ {
		u1 := units[i]
		if u1 >= 0xD800 && u1 <= 0xDBFF && i+1 < limit {
			u2 := units[i+1]
			if u2 >= 0xDC00 && u2 <= 0xDFFF {
				byteOff += 4
				i++
				continue
			}
		}
		switch {
		case u1 < 0x80:
			byteOff++
		case u1 < 0x800:
			byteOff += 2
		default:
			byteOff += 3
		}
	}
	return byteOff
}

func (d *openDoc) endPositionUTF16() Position {
	lastLine := max(0, len(d.lineStarts)-1)
	return Position{
		Line:      lastLine,
		Character: len(d.units) - int(d.lineStarts[lastLine]),
	}
}

func (d *openDoc) linePrefixAtUTF16(pos Position) string {
	if pos.Line < 0 || pos.Line >= len(d.lineStarts) {
		return ""
	}
	start := d.lineStarts[pos.Line]
	cur := d.offsetUTF16(pos)
	if cur < start {
		return ""
	}
	return string(utf16.Decode(d.units[start:cur]))
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

func isIdentChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func isValidIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		if i == 0 && b >= '0' && b <= '9' {
			return false
		}
		if !isIdentChar(b) {
			return false
		}
	}
	return !slices.Contains(kudaKeywords, s)
}

func (s *Server) didOpen(uri string, version int, text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshotSeq++
	units := utf16.Encode([]rune(text))
	path := s.resolveWorkspacePathLocked(uri)
	if isKDMURI(uri) {
		if old, ok := s.openDocs[uri]; ok && old.tree != nil {
			old.tree.Release()
		}
		doc := &openDoc{
			uri: uri, path: path, version: version,
			units: units, lineStarts: buildLineStartsUTF16(units),
			isKDM: true, src: []byte(text),
		}
		s.openDocs[uri] = doc
		s.refreshKDMDocLocked(doc)
		return nil
	}
	rawSrc := []byte(text)
	asiSrc := frontend.InsertSemicolons(rawSrc)
	asiUnits := units
	if !bytes.Equal(asiSrc, rawSrc) {
		asiUnits = utf16.Encode([]rune(string(asiSrc)))
	}
	tree, err := s.pool.ParseUTF16(asiUnits)
	if err != nil {
		return err
	}
	if old, ok := s.openDocs[uri]; ok && old.tree != nil {
		old.tree.Release()
	}
	doc := &openDoc{
		uri: uri, path: path, version: version,
		units: units, lineStarts: buildLineStartsUTF16(units),
		asiUnits: asiUnits, asiLineStarts: buildLineStartsUTF16(asiUnits),
		src: rawSrc, tree: tree,
	}
	s.openDocs[uri] = doc
	return s.refreshWorkspaceAndPublishLocked(doc)
}

func (s *Server) didClose(uri string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshotSeq++
	if old, ok := s.openDocs[uri]; ok {
		if old.tree != nil {
			old.tree.Release()
		}
		delete(s.openDocs, uri)
		if !old.isKDM && s.liveFork != nil {
			s.liveFork.Close()
			s.liveFork, s.liveRes = nil, nil
			for _, od := range s.openDocs {
				if !od.isKDM {
					_ = s.refreshWorkspaceAndPublishLocked(od)
					break
				}
			}
		}
	}
}

func (s *Server) didChange(uri string, version int, changes []ContentChange) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.openDocs[uri]
	if !ok {
		return fmt.Errorf("document not open: %s", uri)
	}
	s.snapshotSeq++
	for _, ch := range changes {
		ins := utf16.Encode([]rune(ch.Text))
		if ch.Range == nil {
			if doc.isKDM {
				doc.units, doc.lineStarts, doc.src = ins, buildLineStartsUTF16(ins), []byte(ch.Text)
				continue
			}
			rawSrc := []byte(ch.Text)
			asiSrc := frontend.InsertSemicolons(rawSrc)
			asiUnits := ins
			if !bytes.Equal(asiSrc, rawSrc) {
				asiUnits = utf16.Encode([]rune(string(asiSrc)))
			}
			newTree, err := s.pool.ParseUTF16(asiUnits)
			if err != nil {
				return err
			}
			doc.tree.Release()
			doc.units, doc.lineStarts = ins, buildLineStartsUTF16(ins)
			doc.asiUnits, doc.asiLineStarts = asiUnits, buildLineStartsUTF16(asiUnits)
			doc.src, doc.tree = rawSrc, newTree
			continue
		}
		startCU := doc.offsetUTF16(ch.Range.Start)
		oldEndCU := max(startCU, doc.offsetUTF16(ch.Range.End))
		newEndCU := startCU + uint32(len(ins))
		newUnits := make([]uint16, int(startCU)+len(ins)+(len(doc.units)-int(oldEndCU)))
		copy(newUnits, doc.units[:startCU])
		copy(newUnits[startCU:], ins)
		copy(newUnits[newEndCU:], doc.units[oldEndCU:])

		if doc.isKDM {
			doc.units, doc.lineStarts = newUnits, buildLineStartsUTF16(newUnits)
			doc.src = []byte(string(utf16.Decode(newUnits)))
			continue
		}
		rawSrc := []byte(string(utf16.Decode(newUnits)))
		asiSrc := frontend.InsertSemicolons(rawSrc)
		asiUnits := newUnits
		noASI := bytes.Equal(asiSrc, rawSrc)
		if !noASI {
			asiUnits = utf16.Encode([]rune(string(asiSrc)))
		}
		var newTree *gts.Tree
		var err error
		if noASI && len(doc.asiUnits) == len(doc.units) && bytes.Equal(doc.src, doc.tree.Source()) &&
			doc.tree.EditUTF16(gts.UTF16Edit{StartCodeUnit: startCU, OldEndCodeUnit: oldEndCU, NewEndCodeUnit: newEndCU}, asiUnits) {
			newTree, err = s.pool.ParseIncrementalUTF16(asiUnits, doc.tree)
		} else {
			newTree, err = s.pool.ParseUTF16(asiUnits)
		}
		if err != nil {
			return err
		}
		if newTree != doc.tree {
			doc.tree.Release()
		}
		doc.units, doc.lineStarts = newUnits, buildLineStartsUTF16(newUnits)
		doc.asiUnits, doc.asiLineStarts = asiUnits, buildLineStartsUTF16(asiUnits)
		doc.src, doc.tree = rawSrc, newTree
	}
	doc.version = version
	if doc.isKDM {
		s.refreshKDMDocLocked(doc)
		return nil
	}
	return s.refreshWorkspaceAndPublishLocked(doc)
}

func (s *Server) refreshWorkspaceAndPublishLocked(doc *openDoc) error {
	diags := []Diagnostic{}
	if s.baseIdx == nil {
		doc.index = check.LowerFile(doc.path, s.lang, doc.tree.Source(), doc.tree.RootNode(), nil, nil)
	} else {
		fork, err := s.baseIdx.Layer.Fork()
		if err != nil {
			return err
		}
		for _, od := range s.openDocs {
			if od.isKDM || od.tree == nil {
				continue
			}
			if err := fork.Put(od.path, overlay.Document{Language: s.lang, Source: od.src}); err != nil {
				fork.Close()
				return err
			}
		}
		res, err := s.baseIdx.CheckFork(fork)
		if err != nil {
			fork.Close()
			return err
		}
		if s.liveFork != nil {
			s.liveFork.Close()
		}
		s.liveFork, s.liveRes = fork, res
		src := doc.tree.Source()
		for _, fd := range res.Diagnostics {
			if fd.File == doc.path {
				p := lineCol1ToUTF16Pos(src, doc.tree, fd.Diag.Line, fd.Diag.Col)
				var desc *CodeDescription
				if fd.Diag.Code != "" {
					desc = &CodeDescription{Href: diagDocsBaseURL + fd.Diag.Code}
				}
				diags = append(diags, Diagnostic{
					Range:           Range{Start: p, End: Position{Line: p.Line, Character: p.Character + 1}},
					Severity:        1,
					Code:            fd.Diag.Code,
					CodeDescription: desc,
					Source:          "kuda-check",
					Message:         fd.Diag.Message,
					Hint:            fd.Diag.Hint,
					Rendered:        fd.Rendered,
				})
			}
		}
	}
	if s.notify != nil {
		s.notify("textDocument/publishDiagnostics", map[string]any{"uri": doc.uri, "version": doc.version, "diagnostics": diags})
	}
	return nil
}

func lineCol1ToUTF16Pos(src []byte, tree *gts.Tree, line1, col1 int) Position {
	lineStart := 0
	for cur := 1; cur < max(1, line1) && lineStart < len(src); cur++ {
		if idx := bytes.IndexByte(src[lineStart:], '\n'); idx >= 0 {
			lineStart += idx + 1
		} else {
			lineStart = len(src)
		}
	}
	byteOff := min(len(src), lineStart+max(0, col1-1))
	if tree != nil {
		if pt, ok := tree.UTF16PointForByte(uint32(byteOff)); ok {
			return Position{Line: int(pt.Row), Character: int(pt.Column)}
		}
	}
	return byteOffsetToUTF16Pos(src, byteOff)
}

func byteOffsetToUTF16Pos(src []byte, off int) Position {
	off = min(len(src), max(0, off))
	lineStart := bytes.LastIndexByte(src[:off], '\n') + 1
	row, col := bytes.Count(src[:lineStart], []byte{'\n'}), 0
	for p := lineStart; p < off; {
		r, sz := utf8.DecodeRune(src[p:off])
		if sz == 0 {
			break
		}
		if r > 0xFFFF {
			col += 2
		} else {
			col++
		}
		p += sz
	}
	return Position{Line: row, Character: col}
}

func byteRangeToUTF16Range(src []byte, tree *gts.Tree, startB, endB uint32) Range {
	if tree != nil {
		if ur, ok := tree.UTF16RangeForByteRange(startB, endB); ok {
			return ptRange(ur.StartPoint, ur.EndPoint)
		}
	}
	return Range{
		Start: byteOffsetToUTF16Pos(src, int(startB)),
		End:   byteOffsetToUTF16Pos(src, int(endB)),
	}
}

func ptRange(sp, ep gts.Point) Range {
	return Range{Start: Position{Line: int(sp.Row), Character: int(sp.Column)}, End: Position{Line: int(ep.Row), Character: int(ep.Column)}}
}

func (s *Server) documentSymbols(uri string) ([]DocumentSymbol, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.openDocs[uri]
	if !ok {
		return nil, fmt.Errorf("document not open: %s", uri)
	}
	if doc.isKDM {
		return kdmDocumentSymbols(doc), nil
	}
	rawSyms, _ := s.outliner.OutlineTree(doc.tree)
	syms := convertOutlineSymbols(doc.tree, rawSyms)
	// Attach receiver metadata to inherent method symbols and include any methods missing from tags.scm.
	if fi := s.fileIndexLocked(doc.path); fi != nil {
		methodByLine := make(map[int]*check.DeclHIR)
		for _, d := range fi.Decls {
			if d.Receiver != nil {
				methodByLine[d.NameLine] = d
			}
			switch d.Kind {
			case check.KindTrait, check.KindImpl, check.KindTest, check.KindVerify:
				item := s.hierarchyItem(d)
				sym := DocumentSymbol{Name: d.Name, Kind: item.Kind, Range: item.Range, SelectionRange: item.SelectionRange}
				for _, m := range d.Methods {
					mi := s.hierarchyItem(m)
					child := DocumentSymbol{Name: m.Name, Detail: m.FormatSignature(), Kind: 6, Range: mi.Range, SelectionRange: mi.SelectionRange}
					if d.Kind == check.KindImpl {
						child.Detail = d.FormatSignature()
						// Retain flat method entries for existing outline consumers.
						syms = append(syms, child)
					}
					sym.Children = append(sym.Children, child)
				}
				syms = append(syms, sym)
			}
		}
		for i := range syms {
			if md := methodByLine[syms[i].SelectionRange.Start.Line+1]; md != nil && md.Name == syms[i].Name {
				syms[i].Detail = "(" + md.Receiver.Name + ": " + md.Receiver.Type + ")"
				syms[i].Kind = 6 // Method
			}
		}
	}
	return syms, nil
}

func convertOutlineSymbols(tree *gts.Tree, syms []gts.OutlineSymbol) []DocumentSymbol {
	out := make([]DocumentSymbol, 0, len(syms))
	toR := func(r gts.Range) Range {
		if ur, ok := tree.UTF16RangeForRange(r); ok {
			return ptRange(ur.StartPoint, ur.EndPoint)
		}
		return ptRange(r.StartPoint, r.EndPoint)
	}
	for _, s := range syms {
		kind := 12
		switch s.Kind {
		case "module":
			kind = 2
		case "interface":
			kind = 11
		case "class", "struct", "record", "type":
			kind = 23
		case "enum":
			kind = 10
		case "constant":
			kind = 14
		case "variable":
			kind = 8
		}
		ds := DocumentSymbol{Name: strings.Trim(s.Name, `"`), Kind: kind, Range: toR(s.Range), SelectionRange: toR(s.NameRange)}
		if len(s.Children) > 0 {
			ds.Children = convertOutlineSymbols(tree, s.Children)
		}
		out = append(out, ds)
	}
	return out
}

func identNodeAtUTF16(doc *openDoc, pos Position, w *walk.Walker) *gts.Node {
	cu := doc.treeOffsetUTF16(pos)
	node := doc.tree.NamedDescendantForUTF16Range(cu, cu)
	if (node == nil || w.Type(node) != "identifier") && cu > 0 {
		if prev := doc.tree.NamedDescendantForUTF16Range(cu-1, cu-1); prev != nil && w.Type(prev) == "identifier" {
			node = prev
		}
	}
	for node != nil && w.Type(node) != "identifier" && node.NamedChildCount() > 0 {
		node = node.NamedChild(0)
	}
	if node == nil || w.Type(node) != "identifier" {
		return nil
	}
	return node
}

func (s *Server) definition(uri string, pos Position) (*Location, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.openDocs[uri]
	if !ok {
		return nil, fmt.Errorf("document not open: %s", uri)
	}
	if doc.isKDM {
		return kdmDefinition(doc, pos), nil
	}
	w := walk.NewWalker(s.lang, doc.tree.Source())
	node := identNodeAtUTF16(doc, pos, w)
	if node == nil {
		return nil, nil
	}
	ident := w.Text(node)

	// 1. Scoped or qualified identifier (`pkg_00.compute_fn0`, `core.ClampI64`, or `Enum.Variant`) and struct field (`frame.seq`).
	if parent := node.Parent(); parent != nil {
		switch w.Type(parent) {
		case "scoped_identifier":
			sc, nm := w.Field(parent, "scope"), w.Field(parent, "name")
			if nm == node && sc != nil {
				scopeStr := strings.TrimSpace(w.Text(sc))
				if ed := s.resolveFileTypeLocked(doc.path, scopeStr); ed != nil && ed.Kind == check.KindEnum {
					for _, v := range ed.Variants {
						if v.Name == ident {
							return s.fileByteSpanToLocationLocked(ed.File, v.Byte, v.Byte+uint32(len(v.Name)), v.Line), nil
						}
					}
				}
				if target := s.resolveScopeExportLocked(doc.path, scopeStr, ident); target != nil {
					return s.fileByteSpanToLocationLocked(target.File, target.NameByte, target.NameEndB, target.NameLine), nil
				}
			}
		case "field_expr":
			tg, fld := w.Field(parent, "target"), w.Field(parent, "field")
			if fld == node && tg != nil {
				objName := strings.TrimSpace(w.Text(tg))
				isLocalShadow := false
				if w.Type(tg) == "identifier" {
					if fnNode := curEnclosingDecl(node, w); fnNode != nil {
						if defNode, _ := findLocalInFn(fnNode, objName, tg.StartByte(), w); defNode != nil {
							isLocalShadow = true
						}
					}
				}
				if !isLocalShadow {
					if ed := s.resolveFileTypeLocked(doc.path, objName); ed != nil && ed.Kind == check.KindEnum {
						for _, v := range ed.Variants {
							if v.Name == ident {
								return s.fileByteSpanToLocationLocked(ed.File, v.Byte, v.Byte+uint32(len(v.Name)), v.Line), nil
							}
						}
					}
					if target := s.resolveScopeExportLocked(doc.path, objName, ident); target != nil {
						return s.fileByteSpanToLocationLocked(target.File, target.NameByte, target.NameEndB, target.NameLine), nil
					}
				}
				stName := s.inferExprTypeLocked(doc.path, curEnclosingDecl(node, w), tg, w)
				if md := s.resolveFileMethodLocked(doc.path, stName, ident); md != nil {
					return s.fileByteSpanToLocationLocked(md.File, md.NameByte, md.NameEndB, md.NameLine), nil
				}
				if sd := s.resolveFileTypeLocked(doc.path, stName); sd != nil && sd.Kind == check.KindStruct {
					for _, f := range sd.Fields {
						if f.Name == ident {
							return s.fileByteSpanToLocationLocked(sd.File, f.Byte, f.Byte+uint32(len(f.Name)), f.Line), nil
						}
					}
				}
			}
		}
	}

	// 2. Lexical local binding (param, let_stmt, var_stmt, for_stmt, arena_stmt, match/alt binding).
	if fnNode := curEnclosingDecl(node, w); fnNode != nil {
		if defNode, _ := findLocalInFn(fnNode, ident, node.StartByte(), w); defNode != nil {
			if ur, ok := doc.tree.UTF16RangeForNode(defNode); ok {
				return &Location{URI: doc.uri, Range: ptRange(ur.StartPoint, ur.EndPoint)}, nil
			}
		}
	}

	// 3. Same-file tags query (@definition.*) via gotreesitter.Tagger.
	for _, tag := range s.tagger.TagTreeUTF16(doc.tree) {
		if strings.HasPrefix(tag.Kind, "definition.") && tag.Name == ident {
			return &Location{URI: doc.uri, Range: ptRange(tag.NameRange.StartPoint, tag.NameRange.EndPoint)}, nil
		}
	}

	// 4. Same-package or imported workspace / stdlib declaration.
	if target := s.resolveScopeExportLocked(doc.path, "", ident); target != nil {
		return s.fileByteSpanToLocationLocked(target.File, target.NameByte, target.NameEndB, target.NameLine), nil
	}
	if fi := s.fileIndexLocked(doc.path); fi != nil {
		for _, im := range fi.Imports {
			if target := s.resolveScopeExportLocked(doc.path, im.Alias, ident); target != nil {
				return s.fileByteSpanToLocationLocked(target.File, target.NameByte, target.NameEndB, target.NameLine), nil
			}
		}
	}
	return nil, nil
}

func curEnclosingDecl(n *gts.Node, w *walk.Walker) *gts.Node {
	for cur := n; cur != nil; cur = cur.Parent() {
		switch w.Type(cur) {
		case "fn_decl", "test_decl", "verify_decl":
			return cur
		}
	}
	return nil
}

func findLocalInFn(fnNode *gts.Node, ident string, limitByte uint32, w *walk.Walker) (*gts.Node, string) {
	nm, _, ty := findLocalBindingNode(fnNode, ident, limitByte, w)
	return nm, ty
}

func visibleAt(n *gts.Node, off uint32, w *walk.Walker) bool {
	if n.StartByte() > off {
		return false
	}
	if w.Type(n) == "var_spec" {
		if v := w.Field(n, "value"); v != nil && off >= v.StartByte() && off < v.EndByte() {
			return false
		}
	}
	for p := n; p != nil; p = p.Parent() {
		switch w.Type(p) {
		case "block", "for_stmt", "alt_arm", "arena_stmt", "fn_decl":
			return off < p.EndByte()
		}
	}
	return true
}

func findLocalBindingNode(fnNode *gts.Node, ident string, limitByte uint32, w *walk.Walker) (*gts.Node, *gts.Node, string) {
	if fnNode == nil {
		return nil, nil, ""
	}
	var nameNode, initNode *gts.Node
	var declTyp string
	gts.Walk(fnNode, func(n *gts.Node, _ int) gts.WalkAction {
		if visibleAt(n, limitByte, w) {
			switch w.Type(n) {
			case "fn_decl":
				if rc := w.Field(n, "receiver"); rc != nil {
					if nm := w.Field(rc, "name"); nm != nil && w.Text(nm) == ident {
						nameNode, initNode = nm, nil
						if tp := w.Field(rc, "type"); tp != nil {
							declTyp = cleanTypeText(w.Text(tp))
						} else {
							declTyp = ""
						}
					}
				}
			case "param":
				if nm := w.Field(n, "name"); nm != nil && w.Text(nm) == ident {
					nameNode, initNode = nm, nil
					if tp := w.Field(n, "type"); tp != nil {
						declTyp = cleanTypeText(w.Text(tp))
					} else {
						declTyp = ""
					}
				}
			case "var_spec":
				if nm := w.Field(n, "name"); nm != nil && w.Text(nm) == ident {
					nameNode, initNode = nm, w.Field(n, "value")
					if tp := w.Field(n, "type"); tp != nil {
						declTyp = cleanTypeText(w.Text(tp))
					} else {
						declTyp = ""
					}
				}
			case "arena_stmt":
				if nm := w.Field(n, "name"); nm != nil && w.Text(nm) == ident {
					nameNode, initNode, declTyp = nm, nil, "Arena"
				}
			case "for_stmt":
				if it := w.Field(n, "item"); it != nil && w.Text(it) == ident {
					nameNode, initNode, declTyp = it, w.Field(n, "start"), "i32"
				}
			case "alt_arm":
				if bd := w.Field(n, "binding"); bd != nil && w.Text(bd) == ident {
					nameNode, initNode, declTyp = bd, nil, ""
				}
			}
		}
		return gts.WalkContinue
	})
	return nameNode, initNode, declTyp
}

func (s *Server) highlightCount(uri string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if doc, ok := s.openDocs[uri]; ok && !doc.isKDM && doc.tree != nil {
		return len(s.highlighter.HighlightTreeUTF16(doc.tree))
	}
	return 0
}

func (s *Server) uriLocked(path string) string {
	for uri, doc := range s.openDocs {
		if doc.path == path {
			return uri
		}
	}
	return pathToURI(path)
}

func (s *Server) fileSourceLocked(path string) ([]byte, bool) {
	if isEmbeddedPath(path) {
		src, ok := s.getStdlibLocked().sources[path]
		return src, ok
	}
	uri := s.uriLocked(path)
	if od, ok := s.openDocs[uri]; ok {
		return od.src, true
	}
	if s.liveFork != nil {
		if src, ok := s.liveFork.Source(path); ok {
			return src, true
		}
	}
	if s.baseIdx != nil && s.baseIdx.Layer != nil {
		return s.baseIdx.Layer.Source(path)
	}
	return nil, false
}

func (s *Server) workspacePathsLocked() []string {
	seen := make(map[string]struct{})
	if s.baseIdx != nil {
		for p := range s.baseIdx.Files {
			seen[p] = struct{}{}
		}
	}
	for _, od := range s.openDocs {
		seen[od.path] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func (s *Server) fileIndexLocked(path string) *check.FileIndex {
	if isEmbeddedPath(path) {
		cat := s.getStdlibLocked()
		for _, fi := range cat.files {
			if fi.Path == path {
				return fi
			}
		}
		return nil
	}
	if s.liveRes != nil {
		if fi, ok := s.liveRes.ModFiles[path]; ok {
			return fi
		}
	}
	if s.baseIdx != nil {
		return s.baseIdx.Files[path]
	}
	for _, od := range s.openDocs {
		if od.path == path {
			return od.index
		}
	}
	return nil
}

func (s *Server) lookupPkgExportLocked(pkg, name string) *check.DeclHIR {
	if s.liveRes != nil {
		for _, d := range s.liveRes.OverlaySyms {
			if d.Package == pkg && d.ExportName() == name && d.Kind != check.KindTest && d.Kind != check.KindVerify {
				return d
			}
		}
	}
	if s.baseIdx != nil {
		id := s.baseIdx.PkgExports[pkg][name]
		if id == "" {
			id = s.baseIdx.PkgExports[s.baseIdx.ShortPkg[pkg]][name]
		}
		if d := s.baseIdx.Symbols[id]; d != nil {
			if s.liveRes != nil {
				if live := s.liveRes.OverlaySyms[id]; live != nil {
					return live
				}
				if s.liveRes.ModFiles[d.File] != nil {
					return nil
				}
			}
			return d
		}
	} else {
		for _, od := range s.openDocs {
			if od.index != nil && od.index.Package == pkg {
				for _, d := range od.index.Decls {
					if d.ExportName() == name {
						return d
					}
				}
			}
		}
	}
	if embedded.IsImport(pkg) {
		cat := s.getStdlibLocked()
		if m, ok := cat.exports[pkg]; ok {
			if id, ok := m[name]; ok {
				return cat.symbols[id]
			}
		}
	}
	return nil
}

func (s *Server) resolveScopeExportLocked(path, scope, name string) *check.DeclHIR {
	fi := s.fileIndexLocked(path)
	if fi != nil {
		if scope == "" || scope == fi.Package {
			if d := s.lookupPkgExportLocked(fi.Package, name); d != nil {
				return d
			}
			if scope == "" {
				for _, im := range fi.Imports {
					if slices.Contains(im.Items, name) {
						return s.lookupPkgExportLocked(im.Pkg, name)
					}
				}
			}
		} else {
			for _, im := range fi.Imports {
				if im.Alias == scope || im.Pkg == scope {
					if d := s.lookupPkgExportLocked(im.Pkg, name); d != nil {
						return d
					}
				}
			}
		}
	}
	if scope != "" {
		if d := s.lookupPkgExportLocked(scope, name); d != nil {
			return d
		}
		if !strings.Contains(scope, ".") {
			for _, prefix := range []string{"std.", "x."} {
				if d := s.lookupPkgExportLocked(prefix+scope, name); d != nil {
					return d
				}
			}
		}
	}
	return nil
}

func (s *Server) resolveFileMethodLocked(path, recvType, methodName string) *check.DeclHIR {
	base := stripTypeModifiers(recvType)
	if lt := strings.IndexByte(base, '<'); lt > 0 {
		base = strings.TrimSpace(base[:lt])
	}
	if base == "" || methodName == "" {
		return nil
	}
	scope, name := "", base
	if idx := strings.LastIndexByte(base, '.'); idx >= 0 {
		scope, name = base[:idx], base[idx+1:]
	}
	key := name + "." + methodName
	if d := s.resolveScopeExportLocked(path, scope, key); d != nil && d.Receiver != nil {
		return d
	}
	if typ := s.resolveFileTypeLocked(path, base); typ != nil {
		for _, d := range s.workspaceDeclsLocked() {
			match := d.Kind == check.KindTrait && d.ID == typ.ID
			if d.Kind == check.KindImpl {
				recv := s.resolveFileTypeLocked(d.File, d.TargetType)
				match = recv != nil && recv.ID == typ.ID
			}
			if match {
				for _, m := range d.Methods {
					if m.Name == methodName {
						return m
					}
				}
			}
		}
	}
	if fi := s.fileIndexLocked(path); fi != nil && scope == "" {
		for _, im := range fi.Imports {
			if d := s.lookupPkgExportLocked(im.Pkg, key); d != nil && d.Receiver != nil {
				return d
			}
		}
	}
	return nil
}

func (s *Server) resolveFileTypeLocked(path, typeName string) *check.DeclHIR {
	base := stripTypeModifiers(typeName)
	if lt := strings.IndexByte(base, '<'); lt > 0 {
		base = strings.TrimSpace(base[:lt])
	}
	if base == "" {
		return nil
	}
	scope, name := "", base
	if idx := strings.LastIndexByte(base, '.'); idx >= 0 {
		scope, name = base[:idx], base[idx+1:]
	}
	if d := s.resolveScopeExportLocked(path, scope, name); d != nil {
		return d
	}
	if fi := s.fileIndexLocked(path); fi != nil && scope == "" {
		for _, im := range fi.Imports {
			if d := s.lookupPkgExportLocked(im.Pkg, name); d != nil {
				return d
			}
		}
	}
	return nil
}

func (s *Server) allDeclsLocked(includeStdlib bool) []*check.DeclHIR {
	seen := make(map[string]*check.DeclHIR)
	if s.baseIdx != nil {
		for id, d := range s.baseIdx.Symbols {
			if s.liveRes == nil || s.liveRes.ModFiles[d.File] == nil {
				seen[id] = d
			}
		}
	} else {
		for _, od := range s.openDocs {
			if od.index != nil {
				for _, d := range od.index.Decls {
					seen[d.ID] = d
				}
			}
		}
	}
	if s.liveRes != nil {
		for id, d := range s.liveRes.OverlaySyms {
			seen[id] = d
		}
	}
	if includeStdlib {
		cat := s.getStdlibLocked()
		for id, d := range cat.symbols {
			if _, exists := seen[id]; !exists {
				seen[id] = d
			}
		}
	}
	out := make([]*check.DeclHIR, 0, len(seen))
	for _, d := range seen {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (s *Server) fileByteSpanToLocationLocked(file string, startB, endB uint32, fallbackLine1 int) *Location {
	uri := s.uriLocked(file)
	if od, ok := s.openDocs[uri]; ok && od.tree != nil {
		if ur, ok2 := od.tree.UTF16RangeForByteRange(startB, endB); ok2 {
			return &Location{URI: uri, Range: ptRange(ur.StartPoint, ur.EndPoint)}
		}
	}
	if src, ok := s.fileSourceLocked(file); ok {
		asiSrc := frontend.InsertSemicolons(src)
		return &Location{URI: uri, Range: Range{Start: byteOffsetToUTF16Pos(asiSrc, int(startB)), End: byteOffsetToUTF16Pos(asiSrc, int(endB))}}
	}
	return &Location{URI: uri, Range: Range{Start: Position{Line: max(0, fallbackLine1-1), Character: 0}, End: Position{Line: max(0, fallbackLine1-1), Character: 1}}}
}

// AcidInspect implements the Plan 9 `acid` agent-native + human-steerable query:
// given file:line, returns enclosing signature, active Plan 9 capability uses,
// callers/callees, and exact affected tests in < 1 ms!
func (s *Server) AcidInspect(p AcidInspectParams) (*check.InspectInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.baseIdx == nil {
		return nil, fmt.Errorf("no workspace indexed")
	}
	file, line := p.File, p.Line
	if p.Target != "" {
		if idx := strings.LastIndexByte(p.Target, ':'); idx > 0 {
			file = p.Target[:idx]
			line, _ = strconv.Atoi(p.Target[idx+1:])
		}
	}
	if file == "" && p.URI != "" {
		file = s.resolveWorkspacePathLocked(p.URI)
	} else {
		file = s.resolveWorkspacePathLocked(file)
	}
	return s.baseIdx.InspectAt(file, line, s.liveRes)
}

func cleanTypeText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func stripTypeModifiers(t string) string {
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
		if !changed {
			break
		}
	}
	return t
}

func docCommentAbove(src []byte, declStartLine1 int) string {
	if len(src) == 0 || declStartLine1 <= 1 {
		return ""
	}
	lines := strings.Split(string(src), "\n")
	i := min(len(lines)-1, declStartLine1-2)
	// Skip attributes directly above the declaration.
	for i >= 0 && strings.HasPrefix(strings.TrimSpace(lines[i]), "@") {
		i--
	}
	var rev []string
	for i >= 0 {
		t := strings.TrimSpace(lines[i])
		switch {
		case strings.HasPrefix(t, "///"):
			rev = append(rev, strings.TrimSpace(strings.TrimPrefix(t, "///")))
		case strings.HasPrefix(t, "//"):
			rev = append(rev, strings.TrimSpace(strings.TrimPrefix(t, "//")))
		default:
			i = -1
			continue
		}
		i--
	}
	if len(rev) == 0 {
		return ""
	}
	slices.Reverse(rev)
	return strings.Join(rev, "\n")
}
