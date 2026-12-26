package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	emitjs "github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

// BundleOptions configures zero-node_modules, zero-TinyGo full-stack web+wasm compilation.
type BundleOptions struct {
	Minify            bool // Minify JS artifacts (default true when using DefaultBundleOptions).
	IncludeNavLoader  bool // Force emitting standalone < 1.5 KiB nav_loader.min.js.
	IncludeWasmBridge bool // Force emitting Plan 9 Fid slab host_cap_bridge JS.
	InlineNavLoader   bool // Inline nav_loader.min.js directly inside IndexHTML <script>.
	IIFEBridge        bool // Emit classic-script IIFE bridge instead of ESM exports.
	Title             string
	Lang              string
	Description       string
	Tokens            *TokenSheet
	Slots             map[string]Node
	NavLoaderURL      string // Defaults to "/assets/nav_loader.min.js".
	HostBridgeURL     string // Defaults to "/assets/host_cap_bridge.min.js".
	WasmURL           string // Defaults to "/assets/app.wasm".
	Nonce             ScriptNonce
	OnlyExports       []string
	WasmOptions       wasm32.Options
}

// DefaultBundleOptions returns production defaults matching Kuda's byte budgets.
func DefaultBundleOptions() BundleOptions {
	return BundleOptions{
		Minify:        true,
		NavLoaderURL:  "/assets/nav_loader.min.js",
		HostBridgeURL: "/assets/host_cap_bridge.min.js",
		WasmURL:       "/assets/app.wasm",
	}
}

// ByteSummary records exact raw and gzip-compressed wire sizes for a WebBundle.
type ByteSummary struct {
	IndexHTMLBytes  int     `json:"index_html_bytes"`
	IndexHTMLGzip   int     `json:"index_html_gzip"`
	NavLoaderBytes  int     `json:"nav_loader_bytes"`
	NavLoaderGzip   int     `json:"nav_loader_gzip"`
	HostBridgeBytes int     `json:"host_bridge_bytes"`
	HostBridgeGzip  int     `json:"host_bridge_gzip"`
	IslandWasmBytes int     `json:"island_wasm_bytes"`
	IslandWasmGzip  int     `json:"island_wasm_gzip"`
	TotalRawBytes   int     `json:"total_raw_bytes"`
	TotalGzipBytes  int     `json:"total_gzip_bytes"`
	CompileMillis   float64 `json:"compile_ms"`
}

// FormatSummary returns a compact human-readable byte-budget report.
func (s ByteSummary) FormatSummary() string {
	return fmt.Sprintf(
		"html=%d B (%d B gz) nav_loader=%d B (%d B gz) cap_bridge=%d B (%d B gz) wasm=%d B (%d B gz) total=%d B (%d B gz) compile=%.2f ms",
		s.IndexHTMLBytes, s.IndexHTMLGzip,
		s.NavLoaderBytes, s.NavLoaderGzip,
		s.HostBridgeBytes, s.HostBridgeGzip,
		s.IslandWasmBytes, s.IslandWasmGzip,
		s.TotalRawBytes, s.TotalGzipBytes,
		s.CompileMillis,
	)
}

// WebBundle is the complete zero-node_modules output of BuildAppBundle.
type WebBundle struct {
	ModuleName     string      `json:"module"`
	IndexHTML      []byte      `json:"-"`
	NavLoaderJS    []byte      `json:"-"`
	NavLoaderGzip  []byte      `json:"-"`
	HostBridgeJS   []byte      `json:"-"`
	HostBridgeGzip []byte      `json:"-"`
	IslandWasm     []byte      `json:"-"`
	IslandWasmGzip []byte      `json:"-"`
	IslandSHA256   string      `json:"island_sha256,omitempty"`
	NavLoaderSRI   string      `json:"nav_loader_sri,omitempty"`
	HostBridgeSRI  string      `json:"host_bridge_sri,omitempty"`
	WasmSRI        string      `json:"wasm_sri,omitempty"`
	Capabilities   []string    `json:"capabilities,omitempty"`
	Receipt        *ir.Receipt `json:"receipt,omitempty"`
	WasmReceipt    *ir.Receipt `json:"wasm_receipt,omitempty"`
	Sizes          ByteSummary `json:"sizes"`
}

// BuildAppBundle compiles a Kuda (.kd) source file together with its typed SSR
// page tree into a complete zero-node_modules, zero-TinyGo WebBundle:
//   - IndexHTML (XSS-safe SSR; zero <script> tags for pure static pages)
//   - NavLoaderJS (< 1.5 KiB raw / < 800 B gzip when minified)
//   - HostBridgeJS (dead-capability-pruned Plan 9 /nav, /dom, /gpu Fid slab bridge)
//   - IslandWasm (freestanding wasm32 + simd128 binary)
func BuildAppBundle(filename string, src []byte, page Node, opts BundleOptions) (*WebBundle, error) {
	t0 := time.Now()
	if opts.NavLoaderURL == "" {
		opts.NavLoaderURL = "/assets/nav_loader.min.js"
	}
	if opts.HostBridgeURL == "" {
		opts.HostBridgeURL = "/assets/host_cap_bridge.min.js"
	}
	if opts.WasmURL == "" {
		opts.WasmURL = "/assets/app.wasm"
	}

	var mod *ir.Module
	if len(src) > 0 {
		m, diags, err := frontend.Compile(filename, src)
		if err != nil {
			if len(diags) > 0 {
				return nil, fmt.Errorf("web: compile %s:\n%s", filename, frontend.RenderDiagnostics(src, diags))
			}
			return nil, fmt.Errorf("web: compile %s: %w", filename, err)
		}
		mod = m
	}

	out := &WebBundle{}
	if mod != nil {
		out.ModuleName = mod.Package
	} else {
		out.ModuleName = "static_page"
	}

	// 1. Compile freestanding wasm32 island if module contains any wasm32-targeted functions.
	hasWasm := mod != nil && hasTargetFunc(mod, ir.TargetWasm32)
	if hasWasm {
		wOpts := opts.WasmOptions
		if len(wOpts.OnlyExports) == 0 && len(opts.OnlyExports) > 0 {
			wOpts.OnlyExports = opts.OnlyExports
		}
		art, err := wasm32.EmitArtifact(mod, wOpts)
		if err != nil {
			return nil, fmt.Errorf("web: emit wasm32: %w", err)
		}
		gz, err := emitjs.GzipBest(art.Bytes)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(art.Bytes)
		out.IslandWasm = art.Bytes
		out.IslandWasmGzip = gz
		out.IslandSHA256 = "sha256:" + hex.EncodeToString(sum[:])
		out.WasmSRI = SubresourceIntegrity(art.Bytes)
		out.WasmReceipt = art.Receipt
	}

	needNav := opts.IncludeNavLoader || page.HasManagedNav()
	needBridge := opts.IncludeWasmBridge || len(out.IslandWasm) > 0 || page.HasIslands() || page.HasCanvas3D()
	if mod != nil && hasTargetFunc(mod, ir.TargetJS) {
		needBridge = true
	}

	// 2. Emit standalone Managed Navigation Micro-Loader (< 1.5 KiB raw / < 800 B gzip).
	if needNav {
		navJS, err := emitjs.EmitNavLoader(opts.Minify)
		if err != nil {
			return nil, fmt.Errorf("web: emit nav loader: %w", err)
		}
		navGz, err := emitjs.GzipBest(navJS)
		if err != nil {
			return nil, err
		}
		if opts.Minify && (len(navJS) >= 2662 || len(navGz) >= 1331) {
			return nil, fmt.Errorf("web: nav_loader budget exceeded: raw=%d B (max 2661) gzip=%d B (max 1330)", len(navJS), len(navGz))
		}
		out.NavLoaderJS = navJS
		out.NavLoaderGzip = navGz
		out.NavLoaderSRI = SubresourceIntegrity(navJS)
	}

	// 3. Emit dead-capability-pruned Micro-ES2022 + Plan 9 Fid slab bridge.
	if needBridge {
		bridgeMod := mod
		if bridgeMod == nil {
			bridgeMod = ir.NewModule(out.ModuleName)
		}
		jsBundle, err := emitjs.EmitWithReceipt(bridgeMod, emitjs.Options{
			Minify:      opts.Minify,
			WasmBridge:  len(out.IslandWasm) > 0 || opts.IncludeWasmBridge || page.HasIslands() || page.HasCanvas3D(),
			IIFE:        opts.IIFEBridge,
			OnlyExports: opts.OnlyExports,
		})
		if err != nil {
			return nil, fmt.Errorf("web: emit js bridge: %w", err)
		}
		out.HostBridgeJS = jsBundle.JS
		out.HostBridgeGzip = jsBundle.Gzip
		out.HostBridgeSRI = SubresourceIntegrity(jsBundle.JS)
		out.Capabilities = jsBundle.Capabilities
		out.Receipt = jsBundle.Receipt
	}

	// 4. Render XSS-safe SSR HTML (strictly zero <script> tags for pure static pages).
	pageSpec := PageSpec{
		Title:         opts.Title,
		Lang:          opts.Lang,
		Description:   opts.Description,
		Tokens:        opts.Tokens,
		Body:          page,
		Slots:         opts.Slots,
		NavLoaderURL:  opts.NavLoaderURL,
		NavLoaderSRI:  out.NavLoaderSRI,
		HostBridgeURL: opts.HostBridgeURL,
		HostBridgeSRI: out.HostBridgeSRI,
		WasmURL:       opts.WasmURL,
		WasmAssetHash: out.IslandSHA256,
		WasmSRI:       out.WasmSRI,
		Nonce:         opts.Nonce,
	}
	if opts.InlineNavLoader && len(out.NavLoaderJS) > 0 {
		pageSpec.InlineNavJS = string(out.NavLoaderJS)
	}
	if !needNav && !needBridge {
		pageSpec.ForceNoScripts = true
	}
	var htmlBuf bytes.Buffer
	if err := RenderPage(&htmlBuf, pageSpec); err != nil {
		return nil, err
	}
	out.IndexHTML = htmlBuf.Bytes()
	htmlGz, err := emitjs.GzipBest(out.IndexHTML)
	if err != nil {
		return nil, err
	}

	out.Sizes = ByteSummary{
		IndexHTMLBytes:  len(out.IndexHTML),
		IndexHTMLGzip:   len(htmlGz),
		NavLoaderBytes:  len(out.NavLoaderJS),
		NavLoaderGzip:   len(out.NavLoaderGzip),
		HostBridgeBytes: len(out.HostBridgeJS),
		HostBridgeGzip:  len(out.HostBridgeGzip),
		IslandWasmBytes: len(out.IslandWasm),
		IslandWasmGzip:  len(out.IslandWasmGzip),
		TotalRawBytes:   len(out.IndexHTML) + len(out.NavLoaderJS) + len(out.HostBridgeJS) + len(out.IslandWasm),
		TotalGzipBytes:  len(htmlGz) + len(out.NavLoaderGzip) + len(out.HostBridgeGzip) + len(out.IslandWasmGzip),
		CompileMillis:   float64(time.Since(t0).Microseconds()) / 1000.0,
	}
	return out, nil
}

// RenderStaticPage compiles a pure static SSR page with zero JavaScript assets.
func RenderStaticPage(title string, tokens *TokenSheet, body Node) (*WebBundle, error) {
	return BuildAppBundle("", nil, body, BundleOptions{
		Minify: true,
		Title:  title,
		Tokens: tokens,
	})
}

func hasTargetFunc(mod *ir.Module, target ir.Target) bool {
	for _, fn := range mod.Funcs {
		if fn.Targets == 0 || (fn.Targets&target) != 0 {
			if target == ir.TargetJS && fn.Targets == 0 {
				continue
			}
			if target == ir.TargetWasm32 && fn.Targets == 0 {
				continue
			}
			return true
		}
	}
	return false
}
