package devserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	emitjs "github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/kdm"
)

const (
	sessionCookieName = "_kd_sid"
	csrfFieldName     = "_kd_csrf"
	csrfHeaderName    = "X-KD-CSRF"
	bootModuleJS      = `import { createCapBridge } from "/assets/bridge.js";
import { hydrateKDM } from "/assets/hydrate.js";
const run = () => hydrateKDM({ root: document, createBridge: createCapBridge });
if (document.readyState === "loading") {
  document.addEventListener("DOMContentLoaded", run, { once: true });
} else {
  run();
}
`
)

// ActionHandler handles a CSRF-verified POST `/_kuda/action/<name>` submission.
type ActionHandler func(ctx context.Context, form url.Values) (status int, body string, err error)

// detectSiteDir classifies EntryPath as either a multi-route `.kdm` site directory
// (containing top-level `.kdm` files or a `routes/` subdirectory with `.kdm` files)
// or a single `.kdm` entry file (`src/app.kdm` / `app.kdm`).
func detectSiteDir(p string) (resolved string, isSite bool, err error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", false, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", false, fmt.Errorf("devserver: stat %s: %w", p, err)
	}
	if !info.IsDir() {
		return abs, false, nil
	}
	if dirHasKDM(abs) {
		return abs, true, nil
	}
	routesDir := filepath.Join(abs, "routes")
	if st, serr := os.Stat(routesDir); serr == nil && st.IsDir() && dirHasKDM(routesDir) {
		return routesDir, true, nil
	}
	for _, cand := range []string{
		filepath.Join(abs, "src", "app.kdm"),
		filepath.Join(abs, "app.kdm"),
	} {
		if st, serr := os.Stat(cand); serr == nil && !st.IsDir() {
			return cand, false, nil
		}
	}
	return "", false, fmt.Errorf("devserver: no .kdm route files, routes/*.kdm, src/app.kdm, or app.kdm found in %s", p)
}

func dirHasKDM(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".kdm") {
			return true
		}
	}
	return false
}

func (s *Server) rebuildSite(ver uint64) error {
	dirFP, err := snapshotDirFingerprint(s.entryPath)
	if err != nil {
		return s.storeFailure(nil, nil, fmt.Sprintf("scan %s: %v", filepath.Base(s.entryPath), err), "")
	}
	s.mu.Lock()
	s.lastSrcSHA = dirFP
	s.mu.Unlock()

	tree, loadErr := kdm.LoadRoutesDir(s.entryPath)
	if loadErr != nil {
		return s.storeFailure(nil, nil, loadErr.Error(), dirFP)
	}

	var allDiags []kdm.Diagnostic
	var allCX []kdm.Counterexample
	var proofs []kdm.ProofReceipt
	var siteRep *kdm.SiteVerifyReport
	verified := false

	if s.opts.Verify {
		siteRep = tree.VerifyAll(kdm.VerifyOptions{ValidateLeanCST: true})
		allDiags = append(allDiags, siteRep.Diagnostics...)

		keys := make([]string, 0, len(siteRep.Routes))
		for k := range siteRep.Routes {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			vrep := siteRep.Routes[k]
			for _, cp := range vrep.Components {
				proofs = append(proofs, cp.Receipt)
				allCX = append(allCX, cp.Counterexamples...)
			}
		}
		if !siteRep.Verified {
			msg := formatSiteVerifyFailure(siteRep)
			snap := &BuildSnapshot{
				Version:         ver,
				EntryPath:       s.entryPath,
				SourceSHA256:    dirFP,
				BuiltAt:         time.Now().UTC(),
				Verified:        false,
				VerifyFailed:    true,
				Error:           msg,
				Diagnostics:     allDiags,
				Counterexamples: allCX,
				IsSite:          true,
				RouteTree:       tree,
				SiteVerify:      siteRep,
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
	wasmAssets := make(map[string]*Asset, len(tree.Islands))
	var primaryWasmName, primaryWasmSRI string
	mergedMod := ir.NewModule(filepath.Base(s.entryPath))
	seenUse := make(map[string]bool)

	islNames := make([]string, 0, len(tree.Islands))
	for name := range tree.Islands {
		islNames = append(islNames, name)
	}
	sort.Strings(islNames)
	for _, islName := range islNames {
		isl := tree.Islands[islName]
		name := isl.Name + ".wasm"
		asset := makeAsset(name, "application/wasm", isl.Wasm)
		asset.SRI = isl.SRI
		wasmAssets[name] = asset
		if primaryWasmName == "" {
			primaryWasmName = name
			primaryWasmSRI = isl.SRI
		}
		if len(isl.Uses) > 0 {
			var usesCopy []ir.UsesRow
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

	var cssBuf bytes.Buffer
	seenCSS := make(map[string]bool)
	addCSS := func(e *kdm.RouteEntry) {
		if e == nil || e.Program == nil || e.Program.AllCSS == "" || seenCSS[e.RelPath] {
			return
		}
		seenCSS[e.RelPath] = true
		cssBuf.WriteString(e.Program.AllCSS)
	}
	for _, l := range tree.Layouts {
		addCSS(l)
	}
	for _, r := range tree.Routes {
		addCSS(r)
	}
	addCSS(tree.NotFound)

	bridgeAsset, hydrateAsset, bootAsset, navAsset, err := buildClientAssets(mergedMod, minify)
	if err != nil {
		return s.storeFailure(allDiags, allCX, err.Error(), dirFP)
	}
	cssAsset := makeAsset("scoped.css", "text/css; charset=utf-8", cssBuf.Bytes())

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

	actions := make(map[string]*kdm.ActionDecl, len(tree.Actions))
	for k, v := range tree.Actions {
		actions[k] = v
	}
	webMCP := buildSiteWebMCPManifest(tree, verified)

	snap := &BuildSnapshot{
		Version:         ver,
		EntryPath:       s.entryPath,
		EntryComponent:  "/",
		SourceSHA256:    dirFP,
		BuiltAt:         time.Now().UTC(),
		Verified:        verified,
		VerifyFailed:    false,
		Diagnostics:     allDiags,
		IsSite:          true,
		RouteTree:       tree,
		SiteVerify:      siteRep,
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
			"version":  snap.Version,
			"verified": snap.Verified,
			"routes":   len(tree.Routes),
			"sha256":   snap.SourceSHA256,
		})
		s.broadcastSSE("reload", string(payload))
	}
	return nil
}

func buildClientAssets(mergedMod *ir.Module, minify bool) (bridge, hydrate, boot, nav *Asset, err error) {
	bridgeJS, err := emitjs.EmitCapBridge(mergedMod, minify)
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("emit cap bridge: %w", err)
	}
	rawHydrate, minHydrate, err := emitjs.EmitKDMHydrator(emitjs.HydratorOptions{DisableAutoBoot: true})
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("emit kdm hydrator: %w", err)
	}
	hydrateSrc := rawHydrate
	if minify {
		hydrateSrc = minHydrate
	}
	navJS, err := emitjs.EmitNavLoader(minify)
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("emit nav loader: %w", err)
	}
	return makeAsset("bridge.js", "text/javascript; charset=utf-8", bridgeJS),
		makeAsset("hydrate.js", "text/javascript; charset=utf-8", []byte(hydrateSrc)),
		makeAsset("boot.js", "text/javascript; charset=utf-8", []byte(bootModuleJS)),
		makeAsset("nav.js", "text/javascript; charset=utf-8", navJS),
		nil
}

func (s *Server) ensureSessionAndCSRF(w http.ResponseWriter, r *http.Request) (sid, csrfTok string) {
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		sid = c.Value
	} else {
		sid, _ = newNonce()
		http.SetCookie(w, &http.Cookie{
			Name:     sessionCookieName,
			Value:    sid,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
		})
	}
	return sid, s.csrf.Issue(sid)
}

func (s *Server) handleSiteRoute(w http.ResponseWriter, r *http.Request, snap *BuildSnapshot) {
	match, found := snap.RouteTree.Match(r.URL.Path)
	if match == nil || match.Route == nil {
		http.NotFound(w, r)
		return
	}
	status := http.StatusOK
	if !found || match.Status == http.StatusNotFound {
		status = http.StatusNotFound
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

	hasIslands := len(match.Route.Islands) > 0 || (match.Layout != nil && len(match.Layout.Islands) > 0)
	opts := kdm.PageOptions{
		Title:       match.Route.Component,
		StyleNonce:  styleNonce,
		ScriptNonce: scriptNonce,
		CSRFToken:   csrfTok,
	}
	if hasIslands {
		opts.HasIslands = true
		opts.ClientJSURL = "/assets/boot.js"
		opts.ClientJSSRI = snap.BootAsset.SRI
		opts.ClientJSBytes = len(snap.BootAsset.Body) + len(snap.HydrateAsset.Body) + len(snap.BridgeAsset.Body)
		if match.Route.Program.Stats.HasManagedNav || (match.Layout != nil && match.Layout.Program.Stats.HasManagedNav) {
			opts.NavLoaderURL = "/assets/nav.js"
		}
	}

	var buf bytes.Buffer
	pageRes, err := snap.RouteTree.RenderRoute(&buf, r.URL.Path, opts)
	if err != nil {
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}

	csp := upgradeStrictDynamicCSP(pageRes.CSPHeader, hasIslands, scriptNonce)
	htmlBytes := buf.Bytes()
	// Keep static routes strictly zero-<script> / script-src 'none'.
	if s.opts.DevMode && hasIslands {
		reloadSnippet := fmt.Sprintf(
			`<script nonce="%s">(()=>{const e=new EventSource("/_kuda/events");e.addEventListener("reload",()=>location.reload());e.addEventListener("diag",()=>location.reload());})();</script>`,
			scriptNonce,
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
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(htmlBytes)
	}
}

func (s *Server) handleAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/_kuda/action/")
	if name == "" || strings.ContainsAny(name, `/\`) {
		http.NotFound(w, r)
		return
	}

	snap := s.Snapshot()
	if snap == nil || snap.VerifyFailed {
		w.Header().Set("X-Kuda-Verify", "failed")
		http.Error(w, "actions unavailable while verification failed", http.StatusConflict)
		return
	}
	if _, ok := snap.Actions[name]; !ok {
		http.NotFound(w, r)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form body", http.StatusBadRequest)
		return
	}

	var sid string
	if c, err := r.Cookie(sessionCookieName); err == nil {
		sid = c.Value
	}
	tok := r.FormValue(csrfFieldName)
	if tok == "" {
		tok = r.Header.Get(csrfHeaderName)
	}
	if sid == "" || !s.csrf.Verify(sid, tok) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"invalid or missing CSRF token"}` + "\n"))
		return
	}

	if s.opts.ActionHandlers != nil {
		if fn, ok := s.opts.ActionHandlers[name]; ok && fn != nil {
			status, body, err := fn(r.Context(), r.Form)
			if err != nil {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.WriteHeader(http.StatusUnprocessableEntity)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
				return
			}
			if status == 0 {
				status = http.StatusOK
			}
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
			return
		}
	}

	// Default progressive handler: 303 redirect for HTML forms, 200 JSON for fetch/API callers.
	accept := strings.ToLower(r.Header.Get("Accept"))
	if strings.Contains(accept, "text/html") && !strings.Contains(accept, "application/json") {
		http.Redirect(w, r, "/?action="+url.QueryEscape(name), http.StatusSeeOther)
		return
	}
	fields := make(map[string]string)
	for k, vs := range r.Form {
		if k == csrfFieldName || len(vs) == 0 {
			continue
		}
		fields[k] = vs[0]
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":     true,
		"action": name,
		"fields": fields,
	})
}

func upgradeStrictDynamicCSP(csp string, hasIslands bool, scriptNonce string) string {
	if !hasIslands || scriptNonce == "" {
		return csp
	}
	want := "'nonce-" + scriptNonce + "' 'strict-dynamic' 'wasm-unsafe-eval'"
	if strings.Contains(csp, "'strict-dynamic'") {
		return csp
	}
	old := "'nonce-" + scriptNonce + "' 'wasm-unsafe-eval'"
	if strings.Contains(csp, old) {
		return strings.Replace(csp, old, want, 1)
	}
	return csp
}

func snapshotDirFingerprint(dir string) (string, error) {
	h := sha256.New()
	var paths []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			base := d.Name()
			if base != "." && (strings.HasPrefix(base, ".") || base == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".kdm") || strings.HasSuffix(d.Name(), ".kd") {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(paths)
	for _, p := range paths {
		rel, _ := filepath.Rel(dir, p)
		raw, err := os.ReadFile(p)
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(raw)
		_, _ = h.Write([]byte(filepath.ToSlash(rel)))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write(sum[:])
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func formatSiteVerifyFailure(rep *kdm.SiteVerifyReport) string {
	var parts []string
	keys := make([]string, 0, len(rep.Routes))
	for k := range rep.Routes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		vr := rep.Routes[k]
		if vr.Verified {
			continue
		}
		parts = append(parts, k+": "+formatVerifyFailureSummary(vr))
	}
	if len(parts) == 0 {
		return "kdm site verification failed"
	}
	return strings.Join(parts, "; ")
}

func buildSiteWebMCPManifest(tree *kdm.RouteTree, verified bool) []byte {
	type routeInfo struct {
		Pattern   string `json:"pattern"`
		Component string `json:"component"`
		IsDynamic bool   `json:"is_dynamic"`
		HasIsland bool   `json:"has_island"`
	}
	type actionInfo struct {
		Name   string   `json:"name"`
		Method string   `json:"method"`
		Path   string   `json:"path"`
		Uses   []string `json:"uses,omitempty"`
	}
	type islandInfo struct {
		Name    string   `json:"name"`
		WasmURL string   `json:"wasm_url"`
		WasmSRI string   `json:"wasm_sri"`
		Uses    []string `json:"uses,omitempty"`
		Events  []string `json:"events,omitempty"`
	}

	routes := make([]routeInfo, 0, len(tree.Routes))
	for _, r := range tree.Routes {
		routes = append(routes, routeInfo{
			Pattern:   r.URLPattern,
			Component: r.Component,
			IsDynamic: r.IsDynamic,
			HasIsland: len(r.Islands) > 0,
		})
	}

	actNames := make([]string, 0, len(tree.Actions))
	for n := range tree.Actions {
		actNames = append(actNames, n)
	}
	sort.Strings(actNames)
	actions := make([]actionInfo, 0, len(actNames))
	for _, n := range actNames {
		a := tree.Actions[n]
		uses := make([]string, 0, len(a.Uses))
		for _, u := range a.Uses {
			uses = append(uses, u.String())
		}
		sort.Strings(uses)
		actions = append(actions, actionInfo{
			Name:   a.Name,
			Method: "POST",
			Path:   "/_kuda/action/" + a.Name,
			Uses:   uses,
		})
	}

	islNames := make([]string, 0, len(tree.Islands))
	for n := range tree.Islands {
		islNames = append(islNames, n)
	}
	sort.Strings(islNames)
	islands := make([]islandInfo, 0, len(islNames))
	for _, n := range islNames {
		isl := tree.Islands[n]
		uses := make([]string, 0, len(isl.Uses))
		for _, u := range isl.Uses {
			uses = append(uses, u.String())
		}
		sort.Strings(uses)
		var evs []string
		for _, ev := range isl.Events {
			evs = append(evs, ev.Handler)
		}
		islands = append(islands, islandInfo{
			Name:    isl.Name,
			WasmURL: "/assets/" + isl.Name + ".wasm",
			WasmSRI: isl.SRI,
			Uses:    uses,
			Events:  evs,
		})
	}

	raw, _ := json.MarshalIndent(map[string]any{
		"schema":   "webmcp/1.0",
		"verified": verified,
		"routes":   routes,
		"actions":  actions,
		"islands":  islands,
	}, "", "  ")
	return append(raw, '\n')
}
