package lsp

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/odvcencio/kuda/grammar"
)

const (
	serverName       = "kuda-acid-lsp"
	serverVersion    = "0.2.0"
	positionEncoding = "utf-16"
)

func (s *Server) SnapshotID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotIDLocked()
}

func (s *Server) snapshotIDLocked() string {
	return fmt.Sprintf("snap-%d", s.snapshotSeq)
}

func (s *Server) SetTrustedWorkspace(trusted bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trustedWorkspace = trusted
}

func (s *Server) TrustedWorkspace() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.trustedWorkspace
}

type ProbeOptions struct {
	Client                 string
	Strict                 bool
	ClientCapabilitiesPath string
	WorkspaceReady         bool
}

type ProbeDiagnostic struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Feature  string `json:"feature"`
}

type ProbeProvider struct {
	Name             string `json:"name"`
	Method           string `json:"method"`
	Compiled         bool   `json:"compiled"`
	Enabled          bool   `json:"enabled"`
	Negotiated       bool   `json:"negotiated"`
	Available        bool   `json:"available"`
	ClientCapability string `json:"clientCapability"`
	Fallback         string `json:"fallback"`
	Reason           string `json:"reason"`
}

type ProbeReport struct {
	ServerName       string            `json:"serverName"`
	ServerVersion    string            `json:"serverVersion"`
	Mode             string            `json:"mode"`
	Workspace        string            `json:"workspace"`
	PositionEncoding string            `json:"positionEncoding"`
	GrammarDigest    string            `json:"grammarDigest"`
	Sync             string            `json:"sync"`
	SemanticTokens   string            `json:"semanticTokens"`
	CodeLens         string            `json:"codeLens"`
	TestExecution    string            `json:"testExecution"`
	Formatting       string            `json:"formatting"`
	ResourceLimits   map[string]int    `json:"resourceLimits"`
	Commands         []string          `json:"commands"`
	ClientProfile    string            `json:"clientProfile"`
	Providers        []ProbeProvider   `json:"providers"`
	Diagnostics      []ProbeDiagnostic `json:"diagnostics"`
	StrictOK         bool              `json:"strictOK"`
}

type provider struct {
	Name, Method, ClientCapPath, Fallback string
	Compiled, Enabled                     bool
	Commands                              []string
	advertise                             func(map[string]any)
}

func shipped(name, method, clientPath, fallback string, advertise func(map[string]any)) provider {
	return provider{Name: name, Method: method, ClientCapPath: clientPath, Fallback: fallback,
		Compiled: true, Enabled: true, advertise: advertise}
}

func planned(name, method, clientPath, fallback string, commands ...string) provider {
	return provider{Name: name, Method: method, ClientCapPath: clientPath, Fallback: fallback, Commands: commands}
}

func flagCapability(key string) func(map[string]any) {
	return func(c map[string]any) { c[key] = true }
}

func option(group, key string, value any) func(map[string]any) {
	return func(c map[string]any) {
		m, _ := c[group].(map[string]any)
		if m == nil {
			m = make(map[string]any)
			c[group] = m
		}
		m[key] = value
	}
}

// Entries without an advertisement are protocol methods or share another
// method's capability (for example, didOpen and didClose share openClose).
var providers = []provider{
	shipped("initialize", "initialize", "", "", nil),
	shipped("initialized", "initialized", "", "", nil),
	shipped("shutdown", "shutdown", "", "", nil),
	shipped("exit", "exit", "", "", nil),
	shipped("didOpen", "textDocument/didOpen", "", "", option("textDocumentSync", "openClose", true)),
	shipped("didClose", "textDocument/didClose", "", "", nil),
	shipped("didChange", "textDocument/didChange", "", "", option("textDocumentSync", "change", 2)),
	shipped("didSave", "textDocument/didSave", "", "", func(c map[string]any) {
		option("textDocumentSync", "save", map[string]any{"includeText": false})(c)
	}),
	shipped("hover", "textDocument/hover", "textDocument.hover", "", flagCapability("hoverProvider")),
	shipped("completion", "textDocument/completion", "textDocument.completion", "", func(c map[string]any) {
		c["completionProvider"] = map[string]any{"triggerCharacters": []string{".", ":", "@", "/"}, "resolveProvider": false}
	}),
	shipped("definition", "textDocument/definition", "textDocument.definition", "", flagCapability("definitionProvider")),
	shipped("references", "textDocument/references", "textDocument.references", "", flagCapability("referencesProvider")),
	shipped("documentSymbol", "textDocument/documentSymbol", "textDocument.documentSymbol", "", flagCapability("documentSymbolProvider")),
	shipped("workspaceSymbol", "workspace/symbol", "workspace.symbol", "document symbols", flagCapability("workspaceSymbolProvider")),
	shipped("rename", "textDocument/rename", "textDocument.rename", "", func(c map[string]any) {
		c["renameProvider"] = map[string]any{}
	}),
	shipped("prepareRename", "textDocument/prepareRename", "textDocument.rename.prepareSupport", "rename", option("renameProvider", "prepareProvider", true)),
	shipped("formatting", "textDocument/formatting", "textDocument.formatting", "kuda fmt", flagCapability("documentFormattingProvider")),
	shipped("codeAction", "textDocument/codeAction", "textDocument.codeAction", "", func(c map[string]any) {
		option("codeActionProvider", "codeActionKinds", []string{"quickfix", "source.formatDocument", "refactor.extract"})(c)
	}),
	shipped("signatureHelp", "textDocument/signatureHelp", "textDocument.signatureHelp", "hover", func(c map[string]any) {
		option("signatureHelpProvider", "triggerCharacters", []string{"(", ","})(c)
	}),
	shipped("inlayHint", "textDocument/inlayHint", "textDocument.inlayHint", "hover", flagCapability("inlayHintProvider")),
	shipped("semanticTokens", "textDocument/semanticTokens/full", "textDocument.semanticTokens.requests.full", "syntax highlighting", func(c map[string]any) {
		c["semanticTokensProvider"] = map[string]any{"legend": map[string]any{
			"tokenTypes":     append([]string{}, semanticTokenTypes...),
			"tokenModifiers": append([]string{}, semanticTokenModifiers...),
		}, "full": true}
	}),
	shipped("acidInspect", "acid/inspect", "", "", option("experimental", "acidInspect", true)),
	shipped("highlights", "acid/highlights", "", "", option("experimental", "highlights", true)),

	shipped("didChangeConfiguration", "workspace/didChangeConfiguration", "", "", nil),
	shipped("semanticTokensDelta", "textDocument/semanticTokens/full/delta", "textDocument.semanticTokens.requests.full.delta", "full tokens", option("semanticTokensProvider", "full", map[string]any{"delta": true})),
	shipped("codeLens", "textDocument/codeLens", "textDocument.codeLens", "kuda test", option("codeLensProvider", "resolveProvider", true)),
	shipped("codeLensResolve", "codeLens/resolve", "textDocument.codeLens", "inline lens", nil),
	{Name: "executeCommand", Method: "workspace/executeCommand", ClientCapPath: "workspace.executeCommand", Fallback: "kuda test", Compiled: true, Enabled: true, Commands: testCommands, advertise: option("executeCommandProvider", "commands", testCommands)},
	shipped("typeDefinition", "textDocument/typeDefinition", "textDocument.typeDefinition", "", flagCapability("typeDefinitionProvider")),
	shipped("implementation", "textDocument/implementation", "textDocument.implementation", "", flagCapability("implementationProvider")),
	shipped("callHierarchy", "textDocument/prepareCallHierarchy", "textDocument.callHierarchy", "", flagCapability("callHierarchyProvider")),
	shipped("incomingCalls", "callHierarchy/incomingCalls", "textDocument.callHierarchy", "", nil),
	shipped("outgoingCalls", "callHierarchy/outgoingCalls", "textDocument.callHierarchy", "", nil),
	shipped("typeHierarchy", "textDocument/prepareTypeHierarchy", "textDocument.typeHierarchy", "", flagCapability("typeHierarchyProvider")),
	shipped("supertypes", "typeHierarchy/supertypes", "textDocument.typeHierarchy", "", nil),
	shipped("subtypes", "typeHierarchy/subtypes", "textDocument.typeHierarchy", "", nil),
	shipped("foldingRange", "textDocument/foldingRange", "textDocument.foldingRange", "", flagCapability("foldingRangeProvider")),
	shipped("selectionRange", "textDocument/selectionRange", "textDocument.selectionRange", "", flagCapability("selectionRangeProvider")),
	shipped("documentHighlight", "textDocument/documentHighlight", "textDocument.documentHighlight", "", flagCapability("documentHighlightProvider")),
	shipped("documentLink", "textDocument/documentLink", "textDocument.documentLink", "", option("documentLinkProvider", "resolveProvider", false)),
	planned("semanticTokensRange", "textDocument/semanticTokens/range", "textDocument.semanticTokens.requests.range", "full tokens"),
	planned("rangeFormatting", "textDocument/rangeFormatting", "textDocument.rangeFormatting", "document formatting"),
	planned("onTypeFormatting", "textDocument/onTypeFormatting", "textDocument.onTypeFormatting", "document formatting"),
}

func (s *Server) HasMethod(method string) bool {
	for _, p := range providers {
		if p.Method == method {
			return p.Compiled && p.Enabled
		}
	}
	return false
}

func (s *Server) InitializeCapabilities() map[string]any {
	c := map[string]any{"positionEncoding": positionEncoding}
	for _, p := range providers {
		if p.Enabled && p.Compiled && p.advertise != nil {
			p.advertise(c)
		}
	}
	return c
}

// Version 1 assumes the same baseline for all four editors. Keep the
// baseline explicit so adding a provider cannot silently expand a profile.
var baselineV1 = map[string]any{
	"workspace": map[string]any{"symbol": true, "executeCommand": true},
	"textDocument": map[string]any{
		"typeDefinition": true, "implementation": true, "callHierarchy": true, "typeHierarchy": true,
		"foldingRange": true, "selectionRange": true, "documentHighlight": true, "documentLink": true, "codeLens": true,
		"hover": true, "completion": true, "definition": true, "references": true,
		"documentSymbol": true, "rename": map[string]any{"prepareSupport": true},
		"formatting": true, "codeAction": true, "signatureHelp": true, "inlayHint": true,
		"semanticTokens": map[string]any{"requests": map[string]any{"full": map[string]any{"delta": true}}},
	},
}

var clientProfiles = map[string]struct {
	name string
	caps map[string]any
}{
	"":       {"default-v1", baselineV1},
	"neovim": {"neovim-v1", baselineV1},
	"helix":  {"helix-v1", baselineV1},
	"vscode": {"vscode-v1", baselineV1},
	"zed":    {"zed-v1", baselineV1},
}

func probeClient(opts ProbeOptions) (string, map[string]any, error) {
	profile, ok := clientProfiles[strings.ToLower(opts.Client)]
	if !ok {
		return "", nil, fmt.Errorf("unknown LSP client %q", opts.Client)
	}
	if opts.ClientCapabilitiesPath == "" {
		return profile.name, profile.caps, nil
	}
	// A capture replaces all profile assumptions, including omitted fields.
	data, err := os.ReadFile(opts.ClientCapabilitiesPath)
	if err != nil {
		return "", nil, err
	}
	var caps map[string]any
	if err := json.Unmarshal(data, &caps); err != nil {
		return "", nil, fmt.Errorf("invalid client capabilities: %w", err)
	}
	if wrapped, ok := caps["capabilities"]; ok {
		caps, _ = wrapped.(map[string]any)
	}
	if caps == nil {
		return "", nil, fmt.Errorf("expected a client capabilities object")
	}
	for _, key := range []string{"textDocument", "workspace", "general"} {
		if v, ok := caps[key]; ok {
			if _, ok := v.(map[string]any); !ok {
				return "", nil, fmt.Errorf("expected an object for %s", key)
			}
		}
	}
	return "custom", caps, nil
}

func supports(caps map[string]any, path string) bool {
	if path == "" {
		return true
	}
	var value any = caps
	for _, key := range strings.Split(path, ".") {
		obj, _ := value.(map[string]any)
		value = obj[key]
	}
	switch v := value.(type) {
	case bool:
		return v
	case map[string]any:
		return true
	}
	return false
}

// ProbeDefault needs neither a parser nor a workspace index.
func ProbeDefault(opts ProbeOptions) (*ProbeReport, error) {
	return (&Server{}).Probe(opts)
}

func (s *Server) Probe(opts ProbeOptions) (*ProbeReport, error) {
	profile, caps, err := probeClient(opts)
	if err != nil {
		return nil, err
	}
	r := &ProbeReport{
		ServerName: serverName, ServerVersion: serverVersion, Mode: "probe", Workspace: "ready",
		PositionEncoding: positionEncoding, GrammarDigest: fmt.Sprintf("%x", sha256.Sum256(grammar.Blob())),
		Sync: "incremental", SemanticTokens: "unavailable", CodeLens: "disabled", TestExecution: "disabled", Formatting: "unavailable",
		ResourceLimits: map[string]int{}, Commands: []string{}, ClientProfile: profile,
		Diagnostics: []ProbeDiagnostic{}, StrictOK: true,
	}
	warn := func(feature, message string) {
		r.Diagnostics = append(r.Diagnostics, ProbeDiagnostic{Code: "KD8214", Severity: "warning", Feature: feature, Message: message})
		r.StrictOK = false
	}
	if !opts.WorkspaceReady {
		r.Workspace = "unavailable"
		warn("workspace", "Workspace directory is missing or invalid.")
	}
	for _, p := range providers {
		v := ProbeProvider{Name: p.Name, Method: p.Method, Compiled: p.Compiled, Enabled: p.Enabled,
			ClientCapability: p.ClientCapPath, Fallback: p.Fallback}
		v.Negotiated = p.Compiled && p.Enabled && supports(caps, p.ClientCapPath)
		v.Available = v.Negotiated
		switch {
		case !p.Compiled:
			v.Reason = "handler not implemented"
		case !p.Enabled:
			v.Reason = "disabled"
		case !v.Negotiated:
			v.Reason = "client lacks " + p.ClientCapPath
			warn(p.Name, v.Reason)
		default:
			r.Commands = append(r.Commands, p.Commands...)
			switch p.Method {
			case "textDocument/semanticTokens/full":
				r.SemanticTokens = "full"
			case "textDocument/semanticTokens/full/delta":
				r.SemanticTokens = "full+delta"
			case "textDocument/formatting":
				r.Formatting = "document"
			case "textDocument/codeLens":
				r.CodeLens = "enabled"
			case "workspace/executeCommand":
				if s.TrustedWorkspace() && opts.WorkspaceReady {
					r.TestExecution = "enabled"
				}
			}
		}
		r.Providers = append(r.Providers, v)
	}
	return r, nil
}

func FormatProbeText(r *ProbeReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Kuda LSP %s (%s)\nClient profile: %s\nWorkspace: %s\nPosition encoding: %s\nDocument synchronization: %s\nSemantic tokens: %s\nCodeLens: %s\nTest execution: %s\nFormatting: %s\nGrammar digest: %s\nProviders:\n",
		r.ServerVersion, r.ServerName, r.ClientProfile, r.Workspace, r.PositionEncoding, r.Sync, r.SemanticTokens, r.CodeLens, r.TestExecution, r.Formatting, r.GrammarDigest)
	for _, p := range r.Providers {
		status := "available"
		if !p.Available {
			status = p.Reason
			if p.Fallback != "" {
				status += " (fallback: " + p.Fallback + ")"
			}
		}
		fmt.Fprintf(&b, "  %s: %s\n", p.Method, status)
	}
	for _, d := range r.Diagnostics {
		fmt.Fprintf(&b, "%s %s [%s]: %s\n", d.Code, d.Severity, d.Feature, d.Message)
	}
	return b.String()
}
