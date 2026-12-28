package frontend

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

// MDPPRenderOptions configures Markdown++ HTML rendering through m31labs.dev/mdpp
// with Kuda code fences highlighted via frontend.HighlightHTML (gotreesitter + kuda.bin).
type MDPPRenderOptions struct {
	HeadingIDs       bool
	UniqueHeadingIDs bool
	HighlightCode    bool
	Slides           bool
	UnsafeHTML       bool
	GrammarBlobPath  string
	QueryPath        string
}

// MDPPKudaFence records a fenced ```kuda or ```kd code block extracted from Markdown++ source.
type MDPPKudaFence struct {
	Language  string `json:"language"`
	Meta      string `json:"meta,omitempty"`
	Source    string `json:"source"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
}

// MDPPDiagnostic is a lint finding returned by Markdown++ linting.
type MDPPDiagnostic struct {
	Line     int    `json:"line"`
	Col      int    `json:"col"`
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Message  string `json:"message"`
}

// MDPPRenderFunc renders Markdown++ source to HTML.
type MDPPRenderFunc func(src []byte, opts MDPPRenderOptions) (string, error)

var mdppRendererHook atomic.Value // stores MDPPRenderFunc

// RegisterMDPPRenderer installs the Markdown++ rendering engine used by
// RenderMDPP and compile-time @mdpp / @mdpp_file lowering. Keeping the engine
// registration behind this hook avoids pulling the aggregate
// gotreesitter/grammars catalog (imported by m31labs.dev/mdpp) into frontend
// and downstream verification packages.
func RegisterMDPPRenderer(fn MDPPRenderFunc) {
	if fn == nil {
		mdppRendererHook.Store(MDPPRenderFunc(nil))
		return
	}
	mdppRendererHook.Store(fn)
}

// RenderMDPP renders src as safe HTML using the renderer registered via
// RegisterMDPPRenderer (typically by importing github.com/odvcencio/kuda/internal/mdppdoc).
func RenderMDPP(src []byte, opts MDPPRenderOptions) (string, error) {
	v := mdppRendererHook.Load()
	fn, ok := v.(MDPPRenderFunc)
	if !ok || fn == nil {
		return "", fmt.Errorf("markdown++ renderer not registered (import github.com/odvcencio/kuda/internal/mdppdoc)")
	}
	return fn(src, opts)
}

// ResolveMDPPFilePath validates relPath against traversal or absolute escapes
// relative to baseFile's directory and returns the resolved path.
func ResolveMDPPFilePath(baseFile, relPath string) (string, error) {
	if strings.TrimSpace(relPath) == "" {
		return "", fmt.Errorf("mdpp_file path must not be empty")
	}
	if filepath.IsAbs(relPath) {
		return "", fmt.Errorf("mdpp_file path %q must be relative", relPath)
	}
	cleaned := filepath.Clean(relPath)
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("mdpp_file path %q must not escape the source directory", relPath)
	}
	baseDir := filepath.Dir(baseFile)
	return filepath.Join(baseDir, cleaned), nil
}

// ReadEmbedFile safely resolves relPath relative to baseFile's directory and
// reads the raw file bytes for compile-time @embed_bytes / @embed_str lowering.
func ReadEmbedFile(baseFile, relPath string) ([]byte, error) {
	full, err := ResolveMDPPFilePath(baseFile, relPath)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		return nil, fmt.Errorf("read embed file %q: %w", relPath, err)
	}
	return raw, nil
}

// RenderMDPPFile safely resolves relPath relative to baseFile, reads the file,
// and renders it as HTML via RenderMDPP.
func RenderMDPPFile(baseFile, relPath string, opts MDPPRenderOptions) ([]byte, error) {
	full, err := ResolveMDPPFilePath(baseFile, relPath)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		return nil, fmt.Errorf("read mdpp_file %q: %w", relPath, err)
	}
	rendered, err := RenderMDPP(raw, opts)
	if err != nil {
		return nil, fmt.Errorf("render mdpp_file %q: %w", relPath, err)
	}
	return []byte(rendered), nil
}
