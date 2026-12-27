package devserver_test

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/devserver"
)

func gzipSize(b []byte) int {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write(b)
	_ = zw.Close()
	return buf.Len()
}

func TestKudaBoardFullStackEndToEnd(t *testing.T) {
	boardDir := filepath.Clean(filepath.Join("..", "examples", "kuda_board"))
	if _, err := os.Stat(filepath.Join(boardDir, "node_modules")); err == nil {
		t.Fatalf("examples/kuda_board must contain zero node_modules")
	}

	srv, err := devserver.New(devserver.Options{
		EntryPath: boardDir,
		DevMode:   false,
		Verify:    true,
	})
	if err != nil {
		t.Fatalf("devserver.New(kuda_board): %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Live SSR on /, /tasks/42, and /stats (with latency measurement).
	for _, tc := range []struct {
		path      string
		wantParts []string
		wantNoJS  bool
	}{
		{
			path: "/",
			wantParts: []string{
				"Sprint Operations Board",
				">25%</strong>",
				">14 pts</strong>",
				"Audit parser spans",
				"Verify FSM transitions",
				`href="/tasks/42"`,
				`data-kd-island="BoardControls"`,
				`data-kd-wasm="/assets/BoardControls.wasm"`,
				`class="task-card"`,
				`data-kd-s="`,
				`name="_kd_csrf"`,
			},
		},
		{
			path: "/tasks/42",
			wantParts: []string{
				"Task #42",
				"Verify FSM transitions",
				`data-kd-island="TaskFlow"`,
				`data-kd-wasm="/assets/TaskFlow.wasm"`,
				"Back to board",
			},
		},
		{
			path: "/stats",
			wantParts: []string{
				"Sprint Velocity",
				">25%<",
				">14 pts<",
				">85<",
				"Verify FSM transitions",
			},
			wantNoJS: true,
		},
	} {
		t0 := time.Now()
		resp, err := http.Get(ts.URL + tc.path)
		if err != nil {
			t.Fatalf("GET %s: %v", tc.path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		elapsed := time.Since(t0)

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", tc.path, resp.StatusCode, body)
		}
		if resp.Header.Get("X-Kuda-Verify") != "verified" {
			t.Fatalf("GET %s expected X-Kuda-Verify=verified, got %q", tc.path, resp.Header.Get("X-Kuda-Verify"))
		}
		html := string(body)
		for _, want := range tc.wantParts {
			if !strings.Contains(html, want) {
				t.Errorf("GET %s missing %q:\n%s", tc.path, want, html)
			}
		}
		if tc.wantNoJS {
			if strings.Contains(html, "<script") {
				t.Fatalf("static route %s must emit 0 <script> tags", tc.path)
			}
			if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "script-src 'none'") {
				t.Fatalf("static route %s weak CSP: %s", tc.path, resp.Header.Get("Content-Security-Policy"))
			}
		}
		t.Logf("SSR %s -> 200 OK (%d B, %v, verify=%s)", tc.path, len(body), elapsed, resp.Header.Get("X-Kuda-Verify"))
	}

	// 2. Progressive CSRF action guardrail on create_task.
	badResp, err := http.PostForm(ts.URL+"/_kuda/action/create_task", url.Values{"title": {"x"}})
	if err != nil {
		t.Fatal(err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusForbidden {
		t.Fatalf("POST without CSRF expected 403, got %d", badResp.StatusCode)
	}
	idxResp, _ := http.Get(ts.URL + "/")
	idxBody, _ := io.ReadAll(idxResp.Body)
	idxResp.Body.Close()
	var sid *http.Cookie
	for _, c := range idxResp.Cookies() {
		if c.Name == "_kd_sid" {
			sid = c
		}
	}
	tokMatch := regexp.MustCompile(`name="_kd_csrf" value="([^"]+)"`).FindSubmatch(idxBody)
	if sid == nil || tokMatch == nil {
		t.Fatalf("missing session cookie or CSRF token on /")
	}
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/_kuda/action/create_task",
		strings.NewReader(url.Values{"_kd_csrf": {string(tokMatch[1])}, "title": {"Ship board"}, "weight": {"4"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(sid)
	okResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK {
		t.Fatalf("valid CSRF POST create_task expected 200, got %d", okResp.StatusCode)
	}

	// 3. Fetch compiled freestanding WASM32 islands and enforce < 4 KB raw / < 2 KB gz budgets.
	fetchAsset := func(name string) []byte {
		r, err := http.Get(ts.URL + "/assets/" + name)
		if err != nil {
			t.Fatalf("GET /assets/%s: %v", name, err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		if r.StatusCode != http.StatusOK {
			t.Fatalf("GET /assets/%s status=%d", name, r.StatusCode)
		}
		return b
	}
	bcWasm := fetchAsset("BoardControls.wasm")
	tfWasm := fetchAsset("TaskFlow.wasm")
	bcGz := gzipSize(bcWasm)
	tfGz := gzipSize(tfWasm)
	t.Logf("BoardControls.wasm: %d B raw / %d B gz | TaskFlow.wasm: %d B raw / %d B gz", len(bcWasm), bcGz, len(tfWasm), tfGz)
	if len(bcWasm) >= 4096 || bcGz >= 2048 {
		t.Fatalf("BoardControls.wasm exceeds budget: %d B raw / %d B gz", len(bcWasm), bcGz)
	}
	if len(tfWasm) >= 4096 || tfGz >= 2048 {
		t.Fatalf("TaskFlow.wasm exceeds budget: %d B raw / %d B gz", len(tfWasm), tfGz)
	}

	// 4. Execute BoardControls.wasm live in Node: Backlog(0) -> Active(1) -> Review(2) -> Done(3),
	//    verifying model.kd priority_score updates inside batched GSXM patch frames!
	node := findNodeBin(t)
	wasmFile := filepath.Join(t.TempDir(), "BoardControls.wasm")
	if err := os.WriteFile(wasmFile, bcWasm, 0o644); err != nil {
		t.Fatal(err)
	}
	js := `
const fs = require("node:fs");
const wasm = fs.readFileSync(process.argv[1]);
const dec = new TextDecoder();
let mem, nextFid = 1;
const frames = [];
const imports = {
  p9: {
    open() { return nextFid++; },
    write(fid, ptr, len) {
      const buf = new Uint8Array(mem.buffer, ptr, len).slice();
      const dv = new DataView(buf.buffer);
      if (dv.getUint32(0, true) !== 0x4d585347) throw new Error("invalid GSXM magic");
      let p = 24;
      const rs = () => { const n = dv.getUint32(p, true); p += 4; const s = dec.decode(buf.subarray(p, p+n)); p += n; return s; };
      const island = rs();
      const cnt = dv.getUint32(p, true); p += 4;
      const vals = [];
      for (let i = 0; i < cnt; i++) {
        p += 1;
        rs(); rs();
        vals.push(rs());
        rs();
        p += 4;
      }
      frames.push({ island, vals });
      return len;
    },
    clunk() {}
  }
};
(async () => {
  const { instance } = await WebAssembly.instantiate(wasm, imports);
  mem = instance.exports.memory;
  const seq = [
    Number(instance.exports.advance()),     // 0 -> 1 (Active, pri=65)
    Number(instance.exports.advance()),     // 1 -> 2 (Review, pri=85)
    Number(instance.exports.rewind()),      // 2 -> 1 (Active, pri=65)
    Number(instance.exports.advance()),     // 1 -> 2 (Review, pri=85)
    Number(instance.exports.advance()),     // 2 -> 3 (Done, pri=0)
    Number(instance.exports.advance()),     // terminal stays 3
    Number(instance.exports.rewind()),      // terminal stays 3
  ];
  console.log(JSON.stringify({ seq, frames }));
})().catch(e => { console.error(e); process.exit(1); });
`
	cmd := exec.Command(node, "-e", js, wasmFile)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node failed: %v\n%s", err, out)
	}
	var got struct {
		Seq    []int64 `json:"seq"`
		Frames []struct {
			Island string   `json:"island"`
			Vals   []string `json:"vals"`
		} `json:"frames"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("unmarshal %s: %v", out, err)
	}
	wantSeq := []int64{1, 2, 1, 2, 3, 3, 3}
	for i, w := range wantSeq {
		if i >= len(got.Seq) || got.Seq[i] != w {
			t.Fatalf("unexpected FSM seq: got %v want %v", got.Seq, wantSeq)
		}
	}
	// Check live derived priority scores computed by model.priority_score(status, 3):
	// status=1 -> 65, status=2 -> 85, status=1 -> 65, status=2 -> 85, status=3 -> 0.
	wantPr := []string{"65", "85", "65", "85", "0"}
	for i, wp := range wantPr {
		if i >= len(got.Frames) || len(got.Frames[i].Vals) < 2 || got.Frames[i].Vals[1] != wp {
			t.Fatalf("frame %d priority mismatch: got %+v want %q", i, got.Frames, wp)
		}
	}
	t.Logf("KudaBoard live Node WASM transitions OK: seq=%v frames=%d", got.Seq, len(got.Frames))
}

func findNodeBin(t *testing.T) string {
	t.Helper()
	if p, err := exec.LookPath("node"); err == nil {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil {
		matches, _ := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin", "node"))
		if len(matches) > 0 {
			return matches[len(matches)-1]
		}
	}
	t.Skip("node not available")
	return ""
}
