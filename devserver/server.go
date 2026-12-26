// Package devserver provides Kuda's live development and production HTTP/SSE
// server for `.kdm` (Kuda Markup) applications.
//
// In production mode (`DevMode: false`, `Verify: true`), construction and
// rebuilds fail closed if any `.kdm` compile, security, A11y, reactive DAG,
// invariant, postcondition, or liveness check fails.
//
// In live dev mode (`DevMode: true`), a pure-Go polling watcher rebuilds on
// file mtime/SHA-256 changes, broadcasts `reload` or `diag` events over
// `/_kuda/events` SSE, renders a zero-XSS auto-escaped diagnostic overlay with
// exact `KDxxxx` codes and counterexample traces on failure, and refuses to
// serve unverified `.wasm` artifacts (`HTTP 409 Conflict`).
package devserver

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/kdm"
	"github.com/odvcencio/kuda/std/web"
)

const defaultWatchInterval = 150 * time.Millisecond

// Options configures a live `.kdm` dev or production server.
type Options struct {
	EntryPath      string                   // Path to a `.kdm` file, multi-route `.kdm` dir, or project dir.
	Addr           string                   // TCP listen address (defaults to "127.0.0.1:0" when empty).
	DevMode        bool                     // Enables SSE `/_kuda/events`, polling watcher, and escaped diagnostic overlay.
	Verify         bool                     // Runs `kdm.VerifyProgram` / `RouteTree.VerifyAll` safety/liveness checks.
	WatchInterval  time.Duration            // Polling interval in DevMode (defaults to 150ms).
	EntryComponent string                   // Optional root component override (single-file mode).
	ActionHandlers map[string]ActionHandler // Optional handlers for CSRF-verified POST `/_kuda/action/<name>`.
}

// Asset holds one compiled static web asset with precomputed ETag and W3C SRI digest.
type Asset struct {
	Name        string
	ContentType string
	Body        []byte
	SRI         string
	ETag        string
}

// BuildSnapshot captures one atomic compile + verify + bundle state.
type BuildSnapshot struct {
	Version         uint64
	EntryPath       string
	EntryComponent  string
	SourceSHA256    string
	BuiltAt         time.Time
	Verified        bool
	VerifyFailed    bool
	Error           string
	Diagnostics     []kdm.Diagnostic
	Counterexamples []kdm.Counterexample
	IsSite          bool
	RouteTree       *kdm.RouteTree
	SiteVerify      *kdm.SiteVerifyReport
	Program         *kdm.Program
	Bundle          *kdm.Bundle
	VerifyReport    *kdm.VerifyReport
	Proofs          []kdm.ProofReceipt
	Actions         map[string]*kdm.ActionDecl
	Assets          map[string]*Asset
	WasmAssets      map[string]*Asset
	PrimaryWasmName string
	PrimaryWasmSRI  string
	BridgeAsset     *Asset
	HydrateAsset    *Asset
	BootAsset       *Asset
	NavAsset        *Asset
	CSSAsset        *Asset
	WebMCPJSON      []byte
}

type sseMessage struct {
	event string
	data  string
}

// Server serves compiled `.kdm` applications with strict Nonce CSP Level 3,
// COOP/COEP isolation, SRI `sha384` digests, proof receipts, WebMCP manifests,
// and optional SSE hot reload.
type Server struct {
	opts      Options
	entryPath string
	isSite    bool
	csrf      *web.CSRFManager

	mu            sync.RWMutex
	snap          *BuildSnapshot
	boundAddr     string
	lastMtimeNano int64
	lastSize      int64
	lastSrcSHA    string
	versionSeq    atomic.Uint64

	subMu sync.Mutex
	subs  map[chan sseMessage]struct{}

	mux http.Handler
}

// New resolves opts.EntryPath, performs the initial compile (+ verify in Verify mode),
// and returns a ready Server. When DevMode=false and Verify=true, New fails closed
// if any compilation or verification check fails.
func New(opts Options) (*Server, error) {
	if strings.TrimSpace(opts.EntryPath) == "" {
		return nil, errors.New("devserver: EntryPath is required")
	}
	entry, isSite, err := detectSiteDir(opts.EntryPath)
	if err != nil {
		return nil, err
	}
	if opts.WatchInterval <= 0 {
		opts.WatchInterval = defaultWatchInterval
	}
	if opts.Addr == "" {
		opts.Addr = "127.0.0.1:0"
	}
	opts.EntryPath = entry

	s := &Server{
		opts:      opts,
		entryPath: entry,
		isSite:    isSite,
		csrf:      web.NewCSRFManager(nil, 0),
		subs:      make(map[chan sseMessage]struct{}),
	}
	s.mux = s.buildMux()

	if err := s.Rebuild(); err != nil {
		if !opts.DevMode {
			return nil, err
		}
		// In DevMode, keep the server alive so the diagnostic overlay and SSE stream work immediately.
	}
	return s, nil
}

// Handler returns the HTTP handler suitable for http.Server or httptest.NewServer.
func (s *Server) Handler() http.Handler {
	return s.mux
}

// Addr returns the bound TCP address (after ListenAndServe starts listening) or the configured Addr.
func (s *Server) Addr() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.boundAddr != "" {
		return s.boundAddr
	}
	return s.opts.Addr
}

// Snapshot returns the current immutable BuildSnapshot.
func (s *Server) Snapshot() *BuildSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snap
}

// ListenAndServe binds TCP opts.Addr, runs the pure-Go polling watcher in DevMode,
// and gracefully shuts down both the HTTP server and watcher when ctx is canceled.
func (s *Server) ListenAndServe(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.opts.Addr)
	if err != nil {
		return fmt.Errorf("devserver: listen %s: %w", s.opts.Addr, err)
	}
	s.mu.Lock()
	s.boundAddr = ln.Addr().String()
	s.mu.Unlock()

	httpSrv := &http.Server{
		Handler:           s.mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	var wg sync.WaitGroup
	watchCtx, cancelWatch := context.WithCancel(ctx)
	defer cancelWatch()
	if s.opts.DevMode {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.watchLoop(watchCtx)
		}()
	}

	errCh := make(chan error, 1)
	go func() {
		err := httpSrv.Serve(ln)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	var serveErr error
	select {
	case serveErr = <-errCh:
	case <-ctx.Done():
		cancelWatch()
		s.closeAllSubscribers()
		shutCtx, cancelShut := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelShut()
		_ = httpSrv.Shutdown(shutCtx)
		serveErr = <-errCh
	}

	cancelWatch()
	s.closeAllSubscribers()
	wg.Wait()
	return serveErr
}

// Rebuild recompiles (and optionally verifies) EntryPath atomically, updates the
// active snapshot, and broadcasts `reload` or `diag` over SSE in DevMode.
func (s *Server) Rebuild() error {
	if s.isSite {
		return s.rebuildSite(s.versionSeq.Add(1))
	}
	src, err := os.ReadFile(s.entryPath)
	if err != nil {
		return s.storeFailure(nil, nil, fmt.Sprintf("read %s: %v", filepath.Base(s.entryPath), err), "")
	}
	info, _ := os.Stat(s.entryPath)
	srcSHA := sha256Hex(src)

	s.mu.Lock()
	if info != nil {
		s.lastMtimeNano = info.ModTime().UnixNano()
		s.lastSize = info.Size()
	}
	s.lastSrcSHA = srcSHA
	s.mu.Unlock()

	ver := s.versionSeq.Add(1)
	prog, diags, compErr := kdm.Compile(s.entryPath, src)
	if compErr != nil {
		return s.storeFailure(diags, nil, compErr.Error(), srcSHA)
	}

	entryComp := selectEntryComponent(prog, s.opts.EntryComponent)
	if entryComp == "" {
		return s.storeFailure(diags, nil, "devserver: no component declared in "+filepath.Base(s.entryPath), srcSHA)
	}

	bundle, berr := kdm.CompileBundle(prog)
	if berr != nil {
		return s.storeFailure(diags, nil, fmt.Sprintf("bundle failed: %v", berr), srcSHA)
	}

	var vRep *kdm.VerifyReport
	var proofs []kdm.ProofReceipt
	var cx []kdm.Counterexample
	verified := false

	if s.opts.Verify {
		wasmMap := make(map[string]*kdm.IslandArtifact, len(bundle.Islands))
		for _, art := range bundle.Islands {
			wasmMap[art.Name] = art
		}
		vRep = kdm.VerifyProgram(prog, src, kdm.VerifyOptions{
			WasmArtifacts:   wasmMap,
			ValidateLeanCST: true,
		})
		for _, cp := range vRep.Components {
			proofs = append(proofs, cp.Receipt)
			diags = append(diags, cp.Diagnostics...)
			cx = append(cx, cp.Counterexamples...)
		}
		if !vRep.Verified {
			msg := formatVerifyFailureSummary(vRep)
			snap := &BuildSnapshot{
				Version:         ver,
				EntryPath:       s.entryPath,
				EntryComponent:  entryComp,
				SourceSHA256:    srcSHA,
				BuiltAt:         time.Now().UTC(),
				Verified:        false,
				VerifyFailed:    true,
				Error:           msg,
				Diagnostics:     diags,
				Counterexamples: cx,
				VerifyReport:    vRep,
				Proofs:          proofs,
			}
			s.setSnapshot(snap)
			if s.opts.DevMode {
				s.broadcastSSE("diag", marshalDiagPayload(snap))
			}
			return errors.New(msg)
		}
		verified = true
	}

	minify := !s.opts.DevMode
	wasmAssets := make(map[string]*Asset, len(bundle.Islands))
	var primaryWasmName, primaryWasmSRI string
	mergedMod := ir.NewModule(prog.Package)
	seenUse := make(map[string]bool)
	for _, isl := range bundle.Islands {
		name := isl.Name + ".wasm"
		asset := makeAsset(name, "application/wasm", isl.Wasm)
		asset.SRI = isl.SRI
		wasmAssets[name] = asset
		if primaryWasmName == "" {
			primaryWasmName = name
			primaryWasmSRI = isl.SRI
		}
		if len(isl.Uses) > 0 {
			usesCopy := make([]ir.UsesRow, 0, len(isl.Uses))
			for _, u := range isl.Uses {
				k := u.String()
				if !seenUse[k] {
					seenUse[k] = true
					usesCopy = append(usesCopy, u)
				}
			}
			if len(usesCopy) > 0 {
				mergedMod.Funcs = append(mergedMod.Funcs, &ir.Func{
					Name:    isl.Name,
					Uses:    usesCopy,
					Targets: ir.TargetWasm32,
				})
			}
		}
	}

	bridgeAsset, hydrateAsset, bootAsset, navAsset, err := buildClientAssets(mergedMod, minify)
	if err != nil {
		return s.storeFailure(diags, nil, err.Error(), srcSHA)
	}
	cssAsset := makeAsset("scoped.css", "text/css; charset=utf-8", []byte(bundle.ScopedCSS))

	assets := map[string]*Asset{
		"bridge.js":  bridgeAsset,
		"hydrate.js": hydrateAsset,
		"boot.js":    bootAsset,
		"nav.js":     navAsset,
		"scoped.css": cssAsset,
	}
	for k, v := range wasmAssets {
		assets[k] = v
	}

	actions := make(map[string]*kdm.ActionDecl, len(prog.File.Actions))
	for _, act := range prog.File.Actions {
		actions[act.Name] = act
	}
	webMCP := buildWebMCPManifest(prog, bundle, entryComp, verified, primaryWasmName, primaryWasmSRI)

	snap := &BuildSnapshot{
		Version:         ver,
		EntryPath:       s.entryPath,
		EntryComponent:  entryComp,
		SourceSHA256:    srcSHA,
		BuiltAt:         time.Now().UTC(),
		Verified:        verified,
		VerifyFailed:    false,
		Diagnostics:     diags,
		Program:         prog,
		Bundle:          bundle,
		VerifyReport:    vRep,
		Proofs:          proofs,
		Actions:         actions,
		Assets:          assets,
		WasmAssets:      wasmAssets,
		PrimaryWasmName: primaryWasmName,
		PrimaryWasmSRI:  primaryWasmSRI,
		BridgeAsset:     bridgeAsset,
		HydrateAsset:    hydrateAsset,
		BootAsset:       bootAsset,
		NavAsset:        navAsset,
		CSSAsset:        cssAsset,
		WebMCPJSON:      webMCP,
	}
	s.setSnapshot(snap)
	if s.opts.DevMode {
		payload, _ := json.Marshal(map[string]any{
			"version":   snap.Version,
			"verified":  snap.Verified,
			"component": snap.EntryComponent,
			"sha256":    snap.SourceSHA256,
		})
		s.broadcastSSE("reload", string(payload))
	}
	return nil
}

func (s *Server) storeFailure(diags []kdm.Diagnostic, cx []kdm.Counterexample, msg, srcSHA string) error {
	snap := &BuildSnapshot{
		Version:         s.versionSeq.Add(1),
		EntryPath:       s.entryPath,
		SourceSHA256:    srcSHA,
		BuiltAt:         time.Now().UTC(),
		Verified:        false,
		VerifyFailed:    true,
		Error:           msg,
		Diagnostics:     diags,
		Counterexamples: cx,
	}
	s.setSnapshot(snap)
	if s.opts.DevMode {
		s.broadcastSSE("diag", marshalDiagPayload(snap))
	}
	return errors.New(msg)
}

func (s *Server) setSnapshot(snap *BuildSnapshot) {
	s.mu.Lock()
	s.snap = snap
	s.mu.Unlock()
}

func (s *Server) watchLoop(ctx context.Context) {
	ticker := time.NewTicker(s.opts.WatchInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if s.isSite {
				fp, err := snapshotDirFingerprint(s.entryPath)
				if err != nil {
					continue
				}
				s.mu.RLock()
				prevSHA := s.lastSrcSHA
				s.mu.RUnlock()
				if fp == prevSHA {
					continue
				}
				_ = s.Rebuild()
				continue
			}
			info, err := os.Stat(s.entryPath)
			if err != nil {
				continue
			}
			s.mu.RLock()
			prevMtime := s.lastMtimeNano
			prevSize := s.lastSize
			prevSHA := s.lastSrcSHA
			s.mu.RUnlock()

			// Check mtime/size first, then confirm SHA-256 to avoid duplicate reloads on no-op saves.
			if info.ModTime().UnixNano() == prevMtime && info.Size() == prevSize {
				continue
			}
			src, rerr := os.ReadFile(s.entryPath)
			if rerr != nil {
				continue
			}
			curSHA := sha256Hex(src)
			if curSHA == prevSHA {
				s.mu.Lock()
				s.lastMtimeNano = info.ModTime().UnixNano()
				s.lastSize = info.Size()
				s.mu.Unlock()
				continue
			}
			_ = s.Rebuild()
		}
	}
}

func (s *Server) buildMux() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/assets/", s.handleAsset)
	mux.HandleFunc("/_kuda/action/", s.handleAction)
	mux.HandleFunc("/_kuda/proof.json", s.handleProofJSON)
	mux.HandleFunc("/_kuda/events", s.handleEvents)
	mux.HandleFunc("/webmcp.json", s.handleWebMCP)
	return mux
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	snap := s.Snapshot()
	if snap == nil || snap.VerifyFailed || (!snap.IsSite && snap.Program == nil) || (snap.IsSite && snap.RouteTree == nil) {
		s.serveDiagnosticOverlay(w, r, snap)
		return
	}
	if snap.IsSite {
		s.handleSiteRoute(w, r, snap)
		return
	}
	if r.URL.Path != "/" && r.URL.Path != "/index.html" {
		http.NotFound(w, r)
		return
	}

	_, csrfTok := s.ensureSessionAndCSRF(w, r)
	styleNonce, err := newNonce()
	if err != nil {
		http.Error(w, "nonce generation failed", http.StatusInternalServerError)
		return
	}
	scriptNonce, err := newNonce()
	if err != nil {
		http.Error(w, "nonce generation failed", http.StatusInternalServerError)
		return
	}

	hasIslands := snap.Program.Stats.Islands > 0
	opts := kdm.PageOptions{
		Title:       snap.EntryComponent,
		StyleNonce:  styleNonce,
		ScriptNonce: scriptNonce,
		CSRFToken:   csrfTok,
	}
	if hasIslands {
		opts.ClientJSURL = "/assets/boot.js"
		opts.ClientJSSRI = snap.BootAsset.SRI
		opts.ClientJSBytes = len(snap.BootAsset.Body) + len(snap.HydrateAsset.Body) + len(snap.BridgeAsset.Body)
	}
	if snap.PrimaryWasmName != "" {
		opts.WasmURL = "/assets/" + snap.PrimaryWasmName
		opts.WasmSRI = snap.PrimaryWasmSRI
		if wa := snap.WasmAssets[snap.PrimaryWasmName]; wa != nil {
			opts.ClientWasmBytes = len(wa.Body)
		}
	}
	if snap.Program.Stats.HasManagedNav {
		opts.NavLoaderURL = "/assets/nav.js"
	}

	var buf bytes.Buffer
	pageRes, err := kdm.RenderPage(&buf, snap.Program, snap.EntryComponent, nil, opts)
	if err != nil {
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}

	csp := upgradeStrictDynamicCSP(pageRes.CSPHeader, hasIslands, scriptNonce)
	htmlBytes := buf.Bytes()
	if s.opts.DevMode {
		// Ensure the injected SSE live-reload script uses the exact per-request nonce.
		if !strings.Contains(csp, "'nonce-"+scriptNonce+"'") {
			csp = strings.Replace(csp, "script-src 'none'", "script-src 'nonce-"+scriptNonce+"'", 1)
		}
		reloadSnippet := fmt.Sprintf(
			`<script nonce="%s">(()=>{const e=new EventSource("/_kuda/events");e.addEventListener("reload",()=>location.reload());e.addEventListener("diag",()=>location.reload());})();</script>`,
			html.EscapeString(scriptNonce),
		)
		if idx := bytes.LastIndex(htmlBytes, []byte("</body>")); idx >= 0 {
			var out bytes.Buffer
			out.Write(htmlBytes[:idx])
			out.WriteString(reloadSnippet)
			out.Write(htmlBytes[idx:])
			htmlBytes = out.Bytes()
		}
	}

	setSecurityHeaders(w.Header(), csp)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if snap.Verified {
		w.Header().Set("X-Kuda-Verify", "verified")
	} else {
		w.Header().Set("X-Kuda-Verify", "unchecked")
	}
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(htmlBytes)
	}
}

func (s *Server) serveDiagnosticOverlay(w http.ResponseWriter, r *http.Request, snap *BuildSnapshot) {
	styleNonce, _ := newNonce()
	scriptNonce, _ := newNonce()
	var csp strings.Builder
	csp.WriteString("default-src 'none'; style-src 'nonce-")
	csp.WriteString(styleNonce)
	csp.WriteString("'; connect-src 'self'; ")
	if s.opts.DevMode {
		csp.WriteString("script-src 'nonce-")
		csp.WriteString(scriptNonce)
		csp.WriteString("'; ")
	} else {
		csp.WriteString("script-src 'none'; ")
	}
	csp.WriteString("base-uri 'none'; object-src 'none'; frame-ancestors 'none'; form-action 'self'")

	setSecurityHeaders(w.Header(), csp.String())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Kuda-Verify", "failed")
	w.WriteHeader(http.StatusInternalServerError)
	if r.Method == http.MethodHead {
		return
	}

	var b strings.Builder
	fmt.Fprintf(&b, `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Kuda Verify Failed</title><style nonce="%s">body{margin:0;padding:2rem;font-family:ui-monospace,SFMono-Regular,Menlo,monospace;background:#0b1020;color:#e5e7eb}h1{color:#f87171;margin:0 0 1rem}section{background:#111827;border:1px solid #374151;border-radius:8px;padding:1rem;margin:1rem 0}.code{color:#fbbf24;font-weight:700}.trace{color:#93c5fd;white-space:pre-wrap}</style></head><body>`, html.EscapeString(styleNonce))
	b.WriteString("<h1>Kuda Build / Verification Failed</h1>")
	if snap != nil {
		fmt.Fprintf(&b, "<p>Entry: %s</p>", html.EscapeString(filepath.Base(snap.EntryPath)))
		if len(snap.Diagnostics) > 0 {
			b.WriteString("<section><h2>Diagnostics</h2><ul>")
			for _, d := range snap.Diagnostics {
				fmt.Fprintf(&b, `<li><span class="code">%s</span> [%s] %d:%d %s`,
					html.EscapeString(d.Code),
					html.EscapeString(d.Severity),
					d.Pos.Line, d.Pos.Col,
					html.EscapeString(d.Message),
				)
				if d.Hint != "" {
					fmt.Fprintf(&b, " — %s", html.EscapeString(d.Hint))
				}
				b.WriteString("</li>")
			}
			b.WriteString("</ul></section>")
		}
		if len(snap.Counterexamples) > 0 {
			b.WriteString("<section><h2>Counterexamples</h2>")
			for _, cx := range snap.Counterexamples {
				fmt.Fprintf(&b, "<h3>%s: %s</h3><p>%s</p>",
					html.EscapeString(cx.Kind),
					html.EscapeString(cx.Property),
					html.EscapeString(cx.Message),
				)
				if len(cx.Steps) > 0 {
					fmt.Fprintf(&b, `<pre class="trace">%s</pre>`, html.EscapeString(strings.Join(cx.Steps, " -> ")))
				}
				if len(cx.LassoStem) > 0 || len(cx.LassoCycle) > 0 {
					fmt.Fprintf(&b, `<pre class="trace">stem: %s | cycle: %s</pre>`,
						html.EscapeString(strings.Join(cx.LassoStem, " -> ")),
						html.EscapeString(strings.Join(cx.LassoCycle, " -> ")),
					)
				}
			}
			b.WriteString("</section>")
		}
		if len(snap.Diagnostics) == 0 && len(snap.Counterexamples) == 0 && snap.Error != "" {
			fmt.Fprintf(&b, `<section><pre class="trace">%s</pre></section>`, html.EscapeString(snap.Error))
		}
	}
	if s.opts.DevMode {
		fmt.Fprintf(&b, `<script nonce="%s">(()=>{const e=new EventSource("/_kuda/events");e.addEventListener("reload",()=>location.reload());})();</script>`, html.EscapeString(scriptNonce))
	}
	b.WriteString("</body></html>")
	_, _ = w.Write([]byte(b.String()))
}

func (s *Server) handleAsset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/assets/")
	if name == "" || strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		http.NotFound(w, r)
		return
	}

	snap := s.Snapshot()
	if snap == nil || snap.VerifyFailed || (!snap.IsSite && snap.Program == nil) || (snap.IsSite && snap.RouteTree == nil) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Kuda-Verify", "failed")
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "refusing to serve assets while verification failed", http.StatusConflict)
		return
	}

	asset, ok := snap.Assets[name]
	if !ok {
		http.NotFound(w, r)
		return
	}

	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("Content-Type", asset.ContentType)
	w.Header().Set("ETag", asset.ETag)
	w.Header().Set("X-Kuda-SRI", asset.SRI)
	if s.opts.DevMode {
		w.Header().Set("Cache-Control", "no-store")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	if inm := r.Header.Get("If-None-Match"); inm != "" && inm == asset.ETag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(asset.Body)
	}
}

func (s *Server) handleProofJSON(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	snap := s.Snapshot()
	proofs := []kdm.ProofReceipt{}
	verifyState := "unchecked"
	if snap != nil {
		if snap.Proofs != nil {
			proofs = snap.Proofs
		}
		if snap.VerifyFailed {
			verifyState = "failed"
		} else if snap.Verified {
			verifyState = "verified"
		}
	}
	raw, err := json.MarshalIndent(proofs, "", "  ")
	if err != nil {
		http.Error(w, "marshal proofs failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Kuda-Verify", verifyState)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(append(raw, '\n'))
	}
}

func (s *Server) handleWebMCP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	snap := s.Snapshot()
	if snap == nil || snap.VerifyFailed || len(snap.WebMCPJSON) == 0 {
		w.Header().Set("X-Kuda-Verify", "failed")
		http.Error(w, "webmcp manifest unavailable while verification failed", http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(snap.WebMCPJSON)
	}
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	if !s.opts.DevMode {
		http.NotFound(w, r)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	ch := make(chan sseMessage, 16)
	s.subMu.Lock()
	s.subs[ch] = struct{}{}
	s.subMu.Unlock()
	defer func() {
		s.subMu.Lock()
		delete(s.subs, ch)
		s.subMu.Unlock()
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(": connected\n\n"))
	flusher.Flush()

	for {
		select {
		case <-r.Context().Done():
			return
		case msg, open := <-ch:
			if !open {
				return
			}
			ev := sanitizeSSE(msg.event)
			data := strings.ReplaceAll(msg.data, "\r", "")
			fmt.Fprintf(w, "event: %s\n", ev)
			for _, line := range strings.Split(data, "\n") {
				fmt.Fprintf(w, "data: %s\n", line)
			}
			_, _ = w.Write([]byte("\n"))
			flusher.Flush()
		}
	}
}

func (s *Server) broadcastSSE(event, data string) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	msg := sseMessage{event: event, data: data}
	for ch := range s.subs {
		select {
		case ch <- msg:
		default:
			// Drop oldest event by not blocking slow clients.
		}
	}
}

func (s *Server) closeAllSubscribers() {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	for ch := range s.subs {
		close(ch)
		delete(s.subs, ch)
	}
}

func setSecurityHeaders(hdr http.Header, csp string) {
	hdr.Set("Content-Security-Policy", csp)
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	hdr.Set("Cross-Origin-Opener-Policy", "same-origin")
	hdr.Set("Cross-Origin-Embedder-Policy", "require-corp")
	hdr.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
}

func selectEntryComponent(prog *kdm.Program, requested string) string {
	if requested != "" {
		if _, ok := prog.Components[requested]; ok {
			return requested
		}
		return ""
	}
	for _, name := range prog.Order {
		if cp := prog.Components[name]; cp != nil && cp.Pub {
			return name
		}
	}
	if len(prog.Order) > 0 {
		return prog.Order[0]
	}
	return ""
}

func makeAsset(name, contentType string, body []byte) *Asset {
	sum := sha512.Sum384(body)
	sri := "sha384-" + base64.StdEncoding.EncodeToString(sum[:])
	tag := `"` + hex.EncodeToString(sum[:12]) + `"`
	return &Asset{
		Name:        name,
		ContentType: contentType,
		Body:        body,
		SRI:         sri,
		ETag:        tag,
	}
}

func newNonce() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func sanitizeSSE(s string) string {
	return strings.NewReplacer("\r", "", "\n", "").Replace(s)
}

func formatVerifyFailureSummary(rep *kdm.VerifyReport) string {
	var parts []string
	for _, cp := range rep.Components {
		if cp.Verified {
			continue
		}
		for _, d := range cp.Diagnostics {
			parts = append(parts, fmt.Sprintf("%s %s: %s", cp.Component, d.Code, d.Message))
		}
		for _, cx := range cp.Counterexamples {
			parts = append(parts, fmt.Sprintf("%s %s (%s): %s", cp.Component, cx.Kind, cx.Property, cx.Message))
		}
	}
	if len(parts) == 0 {
		return "kdm verification failed"
	}
	return strings.Join(parts, "; ")
}

func marshalDiagPayload(snap *BuildSnapshot) string {
	codes := make([]string, 0, len(snap.Diagnostics))
	for _, d := range snap.Diagnostics {
		codes = append(codes, d.Code)
	}
	raw, _ := json.Marshal(map[string]any{
		"version":         snap.Version,
		"error":           snap.Error,
		"codes":           codes,
		"counterexamples": snap.Counterexamples,
	})
	return string(raw)
}

func buildWebMCPManifest(prog *kdm.Program, bundle *kdm.Bundle, entryComp string, verified bool, primaryWasm, primarySRI string) []byte {
	type actionInfo struct {
		Name  string `json:"name"`
		Event string `json:"event,omitempty"`
	}
	type compInfo struct {
		Name    string       `json:"name"`
		Island  bool         `json:"island"`
		Uses    []string     `json:"uses,omitempty"`
		WasmURL string       `json:"wasm_url,omitempty"`
		WasmSRI string       `json:"wasm_sri,omitempty"`
		Actions []actionInfo `json:"actions,omitempty"`
	}
	artByName := make(map[string]*kdm.IslandArtifact, len(bundle.Islands))
	for _, a := range bundle.Islands {
		artByName[a.Name] = a
	}
	comps := make([]compInfo, 0, len(prog.Order))
	for _, name := range prog.Order {
		cp := prog.Components[name]
		if cp == nil {
			continue
		}
		uses := make([]string, 0, len(cp.Uses))
		for _, u := range cp.Uses {
			uses = append(uses, u.String())
		}
		sort.Strings(uses)
		ci := compInfo{
			Name:   name,
			Island: cp.Island,
			Uses:   uses,
		}
		if art, ok := artByName[name]; ok {
			ci.WasmURL = "/assets/" + name + ".wasm"
			ci.WasmSRI = art.SRI
			for _, ev := range art.Events {
				ci.Actions = append(ci.Actions, actionInfo{Name: ev.Handler, Event: ev.Event})
			}
		}
		comps = append(comps, ci)
	}
	manifest := map[string]any{
		"schema":   "webmcp/1.0",
		"package":  prog.Package,
		"entry":    entryComp,
		"verified": verified,
		"routes": []map[string]string{
			{"method": "GET", "path": "/", "content_type": "text/html"},
			{"method": "GET", "path": "/_kuda/proof.json", "content_type": "application/json"},
			{"method": "GET", "path": "/webmcp.json", "content_type": "application/json"},
		},
		"wasm_url":   "",
		"wasm_sri":   primarySRI,
		"components": comps,
	}
	if primaryWasm != "" {
		manifest["wasm_url"] = "/assets/" + primaryWasm
	}
	raw, _ := json.MarshalIndent(manifest, "", "  ")
	return append(raw, '\n')
}
