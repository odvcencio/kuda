package devserver_test

import (
	"bufio"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/devserver"
	"github.com/odvcencio/kuda/kdm"
)

func checkoutPath() string {
	return filepath.Join("..", "examples", "verified_checkout.kdm")
}

func sha384SRI(b []byte) string {
	sum := sha512.Sum384(b)
	return "sha384-" + base64.StdEncoding.EncodeToString(sum[:])
}

func TestDevServerProductionVerifiedCheckout(t *testing.T) {
	srv, err := devserver.New(devserver.Options{
		EntryPath: checkoutPath(),
		DevMode:   false,
		Verify:    true,
	})
	if err != nil {
		t.Fatalf("devserver.New: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Two GET / requests must emit distinct 128-bit CSP nonces + all defense-in-depth headers.
	resp1, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body1, _ := io.ReadAll(resp1.Body)
	resp1.Body.Close()

	resp2, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()

	if resp1.StatusCode != http.StatusOK {
		t.Fatalf("GET / status=%d body=%s", resp1.StatusCode, body1)
	}
	if resp1.Header.Get("X-Kuda-Verify") != "verified" {
		t.Fatalf("expected X-Kuda-Verify=verified, got %q", resp1.Header.Get("X-Kuda-Verify"))
	}
	csp1 := resp1.Header.Get("Content-Security-Policy")
	csp2 := resp2.Header.Get("Content-Security-Policy")
	if csp1 == "" || csp1 == csp2 {
		t.Fatalf("expected distinct per-request CSP nonces: %q vs %q", csp1, csp2)
	}
	nonceRe := regexp.MustCompile(`'nonce-([0-9a-f]{32})'`)
	if !nonceRe.MatchString(csp1) {
		t.Fatalf("CSP missing 128-bit nonce: %s", csp1)
	}
	for hdr, want := range map[string]string{
		"X-Content-Type-Options":       "nosniff",
		"Referrer-Policy":              "strict-origin-when-cross-origin",
		"Cross-Origin-Opener-Policy":   "same-origin",
		"Cross-Origin-Embedder-Policy": "require-corp",
		"Permissions-Policy":           "camera=(), microphone=(), geolocation=()",
	} {
		if got := resp1.Header.Get(hdr); got != want {
			t.Fatalf("header %s=%q, want %q", hdr, got, want)
		}
	}

	htmlStr := string(body1)
	if !strings.Contains(htmlStr, `integrity="sha384-`) || !strings.Contains(htmlStr, `data-kd-wasm="/assets/Checkout.wasm"`) || !strings.Contains(htmlStr, `data-kd-wasm-sri="sha384-`) {
		t.Fatalf("HTML missing Checkout.wasm link or SRI tags:\n%s", htmlStr)
	}

	// 2. GET /assets/Checkout.wasm serves exact verified binary matching X-Kuda-SRI and proof.json.
	wResp, err := http.Get(ts.URL + "/assets/Checkout.wasm")
	if err != nil {
		t.Fatal(err)
	}
	wasmBytes, _ := io.ReadAll(wResp.Body)
	wResp.Body.Close()
	if wResp.StatusCode != http.StatusOK {
		t.Fatalf("GET Checkout.wasm status=%d", wResp.StatusCode)
	}
	if wResp.Header.Get("Content-Type") != "application/wasm" {
		t.Fatalf("unexpected wasm Content-Type: %q", wResp.Header.Get("Content-Type"))
	}
	wantSRI := sha384SRI(wasmBytes)
	if got := wResp.Header.Get("X-Kuda-SRI"); got != wantSRI {
		t.Fatalf("X-Kuda-SRI mismatch: %q != %q", got, wantSRI)
	}
	if len(wasmBytes) != 1277 {
		t.Fatalf("expected Checkout.wasm = 1277 B, got %d B", len(wasmBytes))
	}

	// ETag 304 check.
	etagReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/assets/Checkout.wasm", nil)
	etagReq.Header.Set("If-None-Match", wResp.Header.Get("ETag"))
	etagResp, err := http.DefaultClient.Do(etagReq)
	if err != nil {
		t.Fatal(err)
	}
	etagResp.Body.Close()
	if etagResp.StatusCode != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified on ETag match, got %d", etagResp.StatusCode)
	}

	// Verify static CSS / bridge / nav assets serve cleanly with SRI.
	for _, tc := range []struct{ path, ctype string }{
		{"/assets/scoped.css", "text/css; charset=utf-8"},
		{"/assets/bridge.js", "text/javascript; charset=utf-8"},
		{"/assets/nav.js", "text/javascript; charset=utf-8"},
	} {
		ar, err := http.Get(ts.URL + tc.path)
		if err != nil {
			t.Fatal(err)
		}
		ab, _ := io.ReadAll(ar.Body)
		ar.Body.Close()
		if ar.StatusCode != http.StatusOK || ar.Header.Get("Content-Type") != tc.ctype || ar.Header.Get("X-Kuda-SRI") != sha384SRI(ab) {
			t.Fatalf("asset %s failed: status=%d ctype=%q sri=%q", tc.path, ar.StatusCode, ar.Header.Get("Content-Type"), ar.Header.Get("X-Kuda-SRI"))
		}
	}

	// 3. GET /_kuda/proof.json reports verified=true, states_explored=21, exact wasm_sri.
	pResp, err := http.Get(ts.URL + "/_kuda/proof.json")
	if err != nil {
		t.Fatal(err)
	}
	pBody, _ := io.ReadAll(pResp.Body)
	pResp.Body.Close()
	if pResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /_kuda/proof.json status=%d", pResp.StatusCode)
	}
	var proofs []kdm.ProofReceipt
	if err := json.Unmarshal(pBody, &proofs); err != nil {
		t.Fatalf("unmarshal proof.json: %v", err)
	}
	if len(proofs) != 1 || !proofs[0].Verified || proofs[0].StatesExplored != 21 || proofs[0].WasmSRI != wantSRI {
		t.Fatalf("unexpected proof receipt: %+v", proofs)
	}

	// 4. GET /webmcp.json returns valid JSON manifest.
	mResp, err := http.Get(ts.URL + "/webmcp.json")
	if err != nil {
		t.Fatal(err)
	}
	mBody, _ := io.ReadAll(mResp.Body)
	mResp.Body.Close()
	var manifest map[string]any
	if mResp.StatusCode != http.StatusOK || json.Unmarshal(mBody, &manifest) != nil || manifest["verified"] != true {
		t.Fatalf("unexpected webmcp.json: status=%d body=%s", mResp.StatusCode, mBody)
	}

	// 5. SSE endpoint must be disabled (404) in production mode.
	evResp, err := http.Get(ts.URL + "/_kuda/events")
	if err != nil {
		t.Fatal(err)
	}
	evResp.Body.Close()
	if evResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected /_kuda/events 404 in prod mode, got %d", evResp.StatusCode)
	}

	// 6. Production mode must fail closed on broken @invariant.
	origSrc, err := os.ReadFile(checkoutPath())
	if err != nil {
		t.Fatal(err)
	}
	brokenSrc := strings.Replace(string(origSrc), "if (!locked && step == 0 && items > 0)", "if (!locked && step == 0)", 1)
	brokenPath := filepath.Join(t.TempDir(), "broken.kdm")
	if err := os.WriteFile(brokenPath, []byte(brokenSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := devserver.New(devserver.Options{EntryPath: brokenPath, DevMode: false, Verify: true}); err == nil {
		t.Fatal("expected production devserver.New to fail closed on violated @invariant")
	}
}

func TestDevServerLiveReloadDiagOverlayAndNoLeak(t *testing.T) {
	baseGoroutines := runtime.NumGoroutine()
	dir := t.TempDir()
	entry := filepath.Join(dir, "app.kdm")
	origSrc, err := os.ReadFile(checkoutPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry, origSrc, 0o644); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	srv, err := devserver.New(devserver.Options{
		EntryPath:     entry,
		Addr:          "127.0.0.1:0",
		DevMode:       true,
		Verify:        true,
		WatchInterval: 40 * time.Millisecond,
	})
	if err != nil {
		cancel()
		t.Fatalf("devserver.New(dev): %v", err)
	}

	srvDone := make(chan error, 1)
	go func() {
		srvDone <- srv.ListenAndServe(ctx)
	}()

	// Wait briefly for listener to bind.
	var addr string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		addr = srv.Addr()
		if !strings.HasSuffix(addr, ":0") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	baseURL := "http://" + addr

	// Subscribe to SSE /_kuda/events.
	sseReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/_kuda/events", nil)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		cancel()
		t.Fatalf("connect SSE: %v", err)
	}
	eventsCh := make(chan string, 16)
	go func() {
		sc := bufio.NewScanner(sseResp.Body)
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "event: ") {
				eventsCh <- strings.TrimPrefix(line, "event: ")
			}
		}
	}()

	waitEvent := func(want string) {
		t.Helper()
		timer := time.NewTimer(3 * time.Second)
		defer timer.Stop()
		for {
			select {
			case ev := <-eventsCh:
				if ev == want {
					return
				}
			case <-timer.C:
				t.Fatalf("timed out waiting for SSE event %q", want)
			}
		}
	}

	// Break submit() by removing `&& items > 0` so @invariant(step != 2 || items > 0) fails!
	brokenSrc := strings.Replace(string(origSrc), "if (!locked && step == 0 && items > 0)", "if (!locked && step == 0)", 1)
	if err := os.WriteFile(entry, []byte(brokenSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	waitEvent("diag")

	// GET / must render escaped diagnostic overlay with KD6008 + counterexample trace and X-Kuda-Verify: failed.
	dResp, err := http.Get(baseURL + "/")
	if err != nil {
		t.Fatal(err)
	}
	dBody, _ := io.ReadAll(dResp.Body)
	dResp.Body.Close()
	if dResp.StatusCode != http.StatusInternalServerError || dResp.Header.Get("X-Kuda-Verify") != "failed" {
		t.Fatalf("expected 500 + X-Kuda-Verify=failed on broken file, got status=%d hdr=%q", dResp.StatusCode, dResp.Header.Get("X-Kuda-Verify"))
	}
	ds := string(dBody)
	if !strings.Contains(ds, "KD6008") || !strings.Contains(ds, "remove_item") || !strings.Contains(ds, "submit") {
		t.Fatalf("diagnostic overlay missing KD6008 or counterexample trace:\n%s", ds)
	}

	// GET /assets/Checkout.wasm must return 409 Conflict (never serve unverified .wasm!).
	wBad, err := http.Get(baseURL + "/assets/Checkout.wasm")
	if err != nil {
		t.Fatal(err)
	}
	wBad.Body.Close()
	if wBad.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for unverified Checkout.wasm, got %d", wBad.StatusCode)
	}

	// Restore valid file -> watch loop broadcasts SSE reload and 200 OK returns.
	if err := os.WriteFile(entry, origSrc, 0o644); err != nil {
		t.Fatal(err)
	}
	waitEvent("reload")

	okResp, err := http.Get(baseURL + "/")
	if err != nil {
		t.Fatal(err)
	}
	okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK || okResp.Header.Get("X-Kuda-Verify") != "verified" {
		t.Fatalf("expected 200 + verified after restore, got status=%d hdr=%q", okResp.StatusCode, okResp.Header.Get("X-Kuda-Verify"))
	}

	// Shutdown cleanly and confirm no goroutine leak.
	sseResp.Body.Close()
	cancel()
	if err := <-srvDone; err != nil {
		t.Fatalf("ListenAndServe shutdown error: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	afterGoroutines := runtime.NumGoroutine()
	if afterGoroutines > baseGoroutines+1 {
		t.Fatalf("possible goroutine leak: before=%d after=%d", baseGoroutines, afterGoroutines)
	}
}

func TestDevServerHygiene(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	forbidden := []string{"/" + "home/" + "draco", "anti" + "gravity", "scratch/" + "bin"}
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".go") {
			continue
		}
		raw, err := os.ReadFile(ent.Name())
		if err != nil {
			t.Fatal(err)
		}
		s := string(raw)
		for _, bad := range forbidden {
			if strings.Contains(s, bad) {
				t.Fatalf("%s contains forbidden host path fragment %q", ent.Name(), bad)
			}
		}
	}
}
