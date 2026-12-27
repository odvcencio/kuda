package kdm_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/kdm"
)

func writeComposeFile(t *testing.T, root, rel, content string) string {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", rel, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
	return full
}

func hasComposeDiagCode(diags []kdm.Diagnostic, code string) bool {
	for _, d := range diags {
		if d.Code == code {
			return true
		}
	}
	return false
}

func TestComposeKDModuleAndChildComponentEndToEnd(t *testing.T) {
	dir := t.TempDir()

	writeComposeFile(t, dir, "model.kd", `pkg app

@fsm(initial = Backlog, terminal = "Done")
@transition("Backlog -> Active", "Active -> Review | Backlog", "Review -> Done | Active")
pub enum Stage : u8 {
    Backlog = 0,
    Active = 1,
    Review = 2,
    Done = 3,
}

func to_stage(s: i64) -> Stage {
    if s <= 0 { return Stage.Backlog }
    if s == 1 { return Stage.Active }
    if s == 2 { return Stage.Review }
    return Stage.Done
}

func helper_bonus(w: i64) -> i64 {
    return w * 10
}

pub func next_stage(cur: i64) -> i64 {
    let st: Stage = to_stage(cur)
    if cur == 0 && Stage_can_transition(st, Stage.Active) { return 1 }
    if cur == 1 && Stage_can_transition(st, Stage.Review) { return 2 }
    if cur == 2 && Stage_can_transition(st, Stage.Done) { return 3 }
    return 3
}

pub func prev_stage(cur: i64) -> i64 {
    let st: Stage = to_stage(cur)
    if cur == 2 && Stage_can_transition(st, Stage.Active) { return 1 }
    if cur == 1 && Stage_can_transition(st, Stage.Backlog) { return 0 }
    if cur <= 0 { return 0 }
    return cur
}

pub func score(status: i64, weight: i64) -> i64 {
    return helper_bonus(weight) + status * 5
}

func private_secret(x: i64) -> i64 {
    return x + 1
}
`)

	writeComposeFile(t, dir, "components/task_card.kdm", `package app

pub component TaskCard(title: str, status: str, priority: i64) {
  <style>
    .card { border: 1px solid #cbd5e1; padding: 0.75rem; }
  </style>
  <article class="card">
    <h3>{title}</h3>
    <span class="st">{status}</span>
    <strong class="pr">{priority}</strong>
  </article>
}
`)

	entryPath := writeComposeFile(t, dir, "page.kdm", `package app

import "./model.kd"
import "./components/task_card.kdm"

pub component Page() {
  <section>
    <TaskCard title="Ship v0.9" status="Active" priority={model.score(1, 3)} />
    <BoardWidget />
  </section>
}

@island pub component BoardWidget() uses /dom/boardwidget:rw {
  signal stage: i64 = 0
  signal weight: i64 = 3
  signal reworks: i64 = 0
  derived priority: i64 = model.score(stage, weight)
  @invariant(stage >= 0 && stage <= 3)
  @invariant(weight >= 1 && weight <= 5)
  @invariant(reworks >= 0 && reworks <= 2)
  @eventually(stage == 3)
  @fair(advance)
  func advance() {
    stage = model.next_stage(stage)
  }
  func rewind() {
    if (reworks < 2 && stage > 0 && stage < 3) {
      reworks = reworks + 1
      stage = model.prev_stage(stage)
    }
  }

  <div class="widget">
    <span class="stage">{stage}</span>
    <span class="priority">{priority}</span>
    <button type="button" @click={advance}>Next</button>
    <button type="button" @click={rewind}>Back</button>
  </div>
}
`)

	prog, diags, err := kdm.CompileFile(entryPath)
	if err != nil {
		t.Fatalf("CompileFile failed: %v\ndiags:\n%s", err, kdm.RenderDiagnostics(diags))
	}
	if _, ok := prog.KDModules["model"]; !ok {
		t.Fatalf("expected loaded KDModule 'model'")
	}
	if !strings.Contains(prog.AllCSS, ".card[data-kd-s=") {
		t.Fatalf("expected merged scoped CSS from TaskCard, got:\n%s", prog.AllCSS)
	}

	// Verify SSR executes model.score(1, 3) == 35 and renders child TaskCard with scope hash.
	var html bytes.Buffer
	if err := kdm.RenderSSR(&html, prog, "Page", nil, nil); err != nil {
		t.Fatalf("RenderSSR failed: %v", err)
	}
	out := html.String()
	for _, want := range []string{`Ship v0.9`, `Active`, `class="pr">35</strong>`, `data-kd-s="`, `data-kd-island="BoardWidget"`} {
		if !strings.Contains(out, want) {
			t.Errorf("SSR output missing %q:\n%s", want, out)
		}
	}

	// Compile into ONE freestanding WASM32 island and verify Lean 4 CST + model checking!
	bundle, err := kdm.CompileBundle(prog)
	if err != nil {
		t.Fatalf("CompileBundle failed: %v", err)
	}
	if len(bundle.Islands) != 1 {
		t.Fatalf("expected 1 island, got %d", len(bundle.Islands))
	}
	isl := bundle.Islands[0]
	if isl.WasmBytes >= 4096 {
		t.Fatalf("island wasm %d B exceeds 4096 B budget", isl.WasmBytes)
	}
	src, _ := os.ReadFile(entryPath)
	vrep := kdm.VerifyProgram(prog, src, kdm.VerifyOptions{
		ValidateLeanCST: true,
		WasmArtifacts:   map[string]*kdm.IslandArtifact{isl.Name: isl},
	})
	if !vrep.Verified {
		t.Fatalf("VerifyProgram failed: %+v\n%s", vrep.Components, kdm.RenderDiagnostics(vrep.Diagnostics))
	}
	if !vrep.Components[0].LeanCSTValid {
		t.Fatalf("Lean 4 CST validation failed: %s\n%s", vrep.Components[0].LeanCSTError, vrep.Components[0].Lean)
	}

	// Verify live execution in Node: model.next_stage / prev_stage / score inside single WASM32 island!
	node := findNode(t)
	wasmPath := filepath.Join(t.TempDir(), "BoardWidget.wasm")
	if err := os.WriteFile(wasmPath, isl.Wasm, 0o644); err != nil {
		t.Fatal(err)
	}
	js := `
const fs = require("node:fs");
const wasm = fs.readFileSync(process.argv[1]);
const dec = new TextDecoder();
let mem;
let frames = [];
let nextFid = 1;
const imports = {
  p9: {
    open(ptr, len, mode) { return nextFid++; },
    write(fid, ptr, len, off) {
      const buf = new Uint8Array(mem.buffer, ptr, len).slice();
      const dv = new DataView(buf.buffer);
      const magic = dv.getUint32(0, true);
      if (magic !== 0x4d585347) throw new Error("bad magic " + magic.toString(16));
      let p = 24;
      const readStr = () => { const n = dv.getUint32(p, true); p += 4; const s = dec.decode(buf.subarray(p, p+n)); p += n; return s; };
      const island = readStr();
      const cnt = dv.getUint32(p, true); p += 4;
      const vals = [];
      for (let i = 0; i < cnt; i++) {
        p += 1; // kind
        const path = readStr();
        readStr(); // tag
        vals.push(readStr());
        readStr(); // attr
        p += 4;
      }
      frames.push({ island, vals });
      return len;
    },
    clunk(fid) {}
  }
};
(async () => {
  const { instance } = await WebAssembly.instantiate(wasm, imports);
  mem = instance.exports.memory;
  const s1 = Number(instance.exports.advance());
  const s2 = Number(instance.exports.advance());
  const s3 = Number(instance.exports.advance());
  const s4 = Number(instance.exports.advance()); // terminal stays 3
  const r1 = Number(instance.exports.rewind());  // terminal stays 3
  console.log(JSON.stringify({ states: [s1, s2, s3, s4, r1], frames }));
})().catch(e => { console.error(e); process.exit(1); });
`
	cmd := exec.Command(node, "-e", js, wasmPath)
	outBytes, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node execution failed: %v\n%s", err, outBytes)
	}
	var parsed struct {
		States []int64 `json:"states"`
		Frames []struct {
			Island string   `json:"island"`
			Vals   []string `json:"vals"`
		} `json:"frames"`
	}
	if err := json.Unmarshal(outBytes, &parsed); err != nil {
		t.Fatalf("decode node output %s: %v", outBytes, err)
	}
	wantStates := []int64{1, 2, 3, 3, 3}
	for i, w := range wantStates {
		if i >= len(parsed.States) || parsed.States[i] != w {
			t.Fatalf("unexpected states: got %v want %v", parsed.States, wantStates)
		}
	}
	// At stage=1,weight=3 -> score=35; stage=2 -> 40; stage=3 -> 45.
	if len(parsed.Frames) < 3 || parsed.Frames[0].Vals[1] != "35" || parsed.Frames[1].Vals[1] != "40" || parsed.Frames[2].Vals[1] != "45" {
		t.Fatalf("unexpected GSXM patch frames: %+v", parsed.Frames)
	}
	t.Logf("Composed WASM32 island=%d B LeanCST=true states=%v frames=%d", isl.WasmBytes, parsed.States, len(parsed.Frames))
}

func TestComposeModuleBareAndStdlibImport(t *testing.T) {
	dir := t.TempDir()
	writeComposeFile(t, dir, "helpers.kd", `pkg app
pub func triple(x: i64) -> i64 { return x * 3 }
`)
	entry := writeComposeFile(t, dir, "page.kdm", `package app
import helpers
import std.decimal

pub component View() {
  <p>{helpers.triple(7)}</p>
}
`)
	prog, diags, err := kdm.CompileFile(entry)
	if err != nil {
		t.Fatalf("CompileFile failed: %v\n%s", err, kdm.RenderDiagnostics(diags))
	}
	var buf bytes.Buffer
	if err := kdm.RenderSSR(&buf, prog, "View", nil, nil); err != nil {
		t.Fatalf("RenderSSR failed: %v", err)
	}
	if buf.String() != "<p>21</p>" {
		t.Fatalf("got %q, want <p>21</p>", buf.String())
	}
	if _, ok := prog.KDModules["decimal"]; !ok {
		t.Fatalf("expected std.decimal loaded")
	}
}

func TestComposeFailClosedDiagnostics(t *testing.T) {
	dir := t.TempDir()
	outsideDir := t.TempDir()
	outsideFile := writeComposeFile(t, outsideDir, "secret.kd", `pkg app
pub func leak(x: i64) -> i64 { return x }
`)
	if err := os.Symlink(outsideFile, filepath.Join(dir, "link.kd")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	writeComposeFile(t, dir, "capmod.kd", `pkg app
pub func read_secret(x: i64) -> i64 uses /fs/secret:ro {
    return x + 1
}
func hidden_fn(x: i64) -> i64 {
    return x
}
`)
	writeComposeFile(t, dir, "card.kdm", `package app
pub component Card(title: str, priority: i64) {
  <div>{title}:{priority}</div>
}
`)
	writeComposeFile(t, dir, "cyc_a.kdm", `package app
import "./cyc_b.kdm"
pub component CycA() { <CycB /> }
`)
	writeComposeFile(t, dir, "cyc_b.kdm", `package app
import "./cyc_a.kdm"
pub component CycB() { <CycA /> }
`)

	cases := []struct {
		name string
		root string
		src  string
		want string
	}{
		{
			name: "missing_import",
			root: dir,
			src:  "package app\nimport \"./nope.kd\"\npub component P() { <p>ok</p> }\n",
			want: "KD6009",
		},
		{
			name: "root_escape_blocked",
			root: dir,
			src:  "package app\nimport \"../outside.kd\"\npub component P() { <p>ok</p> }\n",
			want: "KD6009",
		},
		{
			name: "symlink_escape_blocked",
			root: dir,
			src:  "package app\nimport \"./link.kd\"\npub component P() { <p>ok</p> }\n",
			want: "KD6009",
		},
		{
			name: "symlink_module_escape_blocked",
			root: dir,
			src:  "package app\nimport link\npub component P() { <p>ok</p> }\n",
			want: "KD6009",
		},
		{
			name: "missing_kd_func_ssr_rejected",
			root: dir,
			src:  "package app\nimport \"./capmod.kd\"\npub component P() { <p>{capmod.no_such_fn(1)}</p> }\n",
			want: "KD6009",
		},
		{
			name: "missing_kd_func_island_rejected",
			root: dir,
			src: `package app
import "./capmod.kd"
@island pub component P() uses /dom/p:rw {
  signal n: i64 = 0
  func bad() { n = capmod.no_such_fn(n) }
  <button type="button" @click={bad}>{n}</button>
}
`,
			want: "KD6009",
		},
		{
			name: "cyclic_kdm_import",
			root: dir,
			src:  "package app\nimport \"./cyc_a.kdm\"\npub component P() { <CycA /> }\n",
			want: "KD6009",
		},
		{
			name: "private_kd_func_rejected",
			root: dir,
			src:  "package app\nimport \"./capmod.kd\"\npub component P() { <p>{capmod.hidden_fn(1)}</p> }\n",
			want: "KD6009",
		},
		{
			name: "wrong_prop_type_str_for_i64",
			root: dir,
			src:  "package app\nimport \"./card.kdm\"\npub component P() { <Card title=\"Hi\" priority=\"high\" /> }\n",
			want: "KD6010",
		},
		{
			name: "wrong_prop_type_i64_for_str",
			root: dir,
			src:  "package app\nimport \"./card.kdm\"\npub component P() { <Card title={42} priority={1} /> }\n",
			want: "KD6010",
		},
		{
			name: "unknown_prop_rejected",
			root: dir,
			src:  "package app\nimport \"./card.kdm\"\npub component P() { <Card title=\"Hi\" priority={1} bogus=\"x\" /> }\n",
			want: "KD6010",
		},
		{
			name: "missing_required_prop_rejected",
			root: dir,
			src:  "package app\nimport \"./card.kdm\"\npub component P() { <Card title=\"Hi\" /> }\n",
			want: "KD6010",
		},
		{
			name: "undeclared_uses_cap_rejected",
			root: dir,
			src: `package app
import "./capmod.kd"
@island pub component P() uses /dom/p:rw {
  signal n: i64 = 0
  func go_read() { n = capmod.read_secret(n) }
  <button type="button" @click={go_read}>{n}</button>
}
`,
			want: "KD6006",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, diags, err := kdm.CompileWithOptions("test.kdm", []byte(tc.src), kdm.CompileOptions{
				BaseDir: dir,
				RootDir: tc.root,
			})
			if err == nil || !hasComposeDiagCode(diags, tc.want) {
				t.Fatalf("expected error with %s, got err=%v diags=\n%s", tc.want, err, kdm.RenderDiagnostics(diags))
			}
		})
	}
}

func TestComposeExhaustiveLinkerAndLeanBoolAxioms(t *testing.T) {
	dir := t.TempDir()

	writeComposeFile(t, dir, "rich.kd", `pkg app

struct Pair {
    lo: i64
    hi: i64
}

var g_defer_ticks: i64 = 0

func bump_tick() {
    g_defer_ticks += 1
}

pub func is_ok_tag(raw: []u8) -> bool {
    let sub = raw[1..3]
    return sub == b"OK"
}

pub func can_step(cur: i64) -> bool {
    return cur >= 0 && cur < 3
}

pub func step_score(cur: i64, bonus: i64) -> i64 {
    defer bump_tick()
    let p = Pair.{ lo: cur + 1, hi: bonus * 2 }
    if !can_step(cur) {
        return p.lo
    }
    if is_ok_tag(b"XOKZ") {
        return p.lo * 10 + p.hi + g_defer_ticks
    }
    return 0
}
`)

	entryPath := writeComposeFile(t, dir, "rich.kdm", `package app

import "./rich.kd"

pub component RichPage() {
  <RichWidget />
}

@island pub component RichWidget() uses /dom/richwidget:rw {
  signal step: i64 = 0
  signal score: i64 = 0
  @invariant(step >= 0 && step <= 3)
  @invariant(score >= 0 && score <= 100)
  func advance() {
    guard rich.can_step(step) else {
      return
    }
    score = rich.step_score(step, 5)
    step = step + 1
  }

  <div class="rich">
    <span class="step">{step}</span>
    <span class="score">{score}</span>
    <button type="button" @click={advance}>Go</button>
  </div>
}
`)

	prog, diags, err := kdm.CompileFile(entryPath)
	if err != nil {
		t.Fatalf("CompileFile failed: %v\n%s", err, kdm.RenderDiagnostics(diags))
	}
	bundle, err := kdm.CompileBundle(prog)
	if err != nil {
		t.Fatalf("CompileBundle failed: %v", err)
	}
	if len(bundle.Islands) != 1 {
		t.Fatalf("expected 1 island, got %d", len(bundle.Islands))
	}
	isl := bundle.Islands[0]

	src, _ := os.ReadFile(entryPath)
	vrep := kdm.VerifyProgram(prog, src, kdm.VerifyOptions{
		ValidateLeanCST: true,
		WasmArtifacts:   map[string]*kdm.IslandArtifact{isl.Name: isl},
	})
	if !vrep.Verified {
		t.Fatalf("VerifyProgram failed:\n%s", kdm.RenderDiagnostics(vrep.Diagnostics))
	}
	leanSrc := vrep.Components[0].Lean
	if !vrep.Components[0].LeanCSTValid {
		t.Fatalf("Lean 4 CST invalid: %s\n%s", vrep.Components[0].LeanCSTError, leanSrc)
	}
	if !strings.Contains(leanSrc, "axiom rich_can_step : Int -> Bool") {
		t.Fatalf("expected typed Bool Lean axiom for rich.can_step, got:\n%s", leanSrc)
	}
	if !strings.Contains(leanSrc, "axiom rich_step_score : Int -> Int -> Int") {
		t.Fatalf("expected typed Int Lean axiom for rich.step_score, got:\n%s", leanSrc)
	}

	// Execute single freestanding WASM32 island live in Node.
	node := findNode(t)
	wasmPath := filepath.Join(t.TempDir(), "RichWidget.wasm")
	if err := os.WriteFile(wasmPath, isl.Wasm, 0o644); err != nil {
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
      if (dv.getUint32(0, true) !== 0x4d585347) throw new Error("bad magic");
      let p = 24;
      const rs = () => { const n = dv.getUint32(p, true); p += 4; const s = dec.decode(buf.subarray(p, p+n)); p += n; return s; };
      rs();
      const cnt = dv.getUint32(p, true); p += 4;
      const vals = [];
      for (let i = 0; i < cnt; i++) { p += 1; rs(); rs(); vals.push(rs()); rs(); p += 4; }
      frames.push(vals);
      return len;
    },
    clunk() {}
  }
};
(async () => {
  const { instance } = await WebAssembly.instantiate(wasm, imports);
  mem = instance.exports.memory;
  const s1 = Number(instance.exports.advance());
  const s2 = Number(instance.exports.advance());
  const s3 = Number(instance.exports.advance());
  const s4 = Number(instance.exports.advance()); // guarded: stays 3
  console.log(JSON.stringify({ steps: [s1, s2, s3, s4], frames }));
})().catch(e => { console.error(e); process.exit(1); });
`
	outBytes, err := exec.Command(node, "-e", js, wasmPath).CombinedOutput()
	if err != nil {
		t.Fatalf("node execution failed: %v\n%s", err, outBytes)
	}
	var parsed struct {
		Steps  []int64    `json:"steps"`
		Frames [][]string `json:"frames"`
	}
	if err := json.Unmarshal(outBytes, &parsed); err != nil {
		t.Fatalf("decode node output %s: %v", outBytes, err)
	}
	wantSteps := []int64{1, 2, 3, 3}
	for i, w := range wantSteps {
		if i >= len(parsed.Steps) || parsed.Steps[i] != w {
			t.Fatalf("unexpected steps: got %v want %v", parsed.Steps, wantSteps)
		}
	}
	// step_score(cur, 5): cur=0 -> 1*10+10+0=20 (defer bumps g_defer_ticks to 1);
	// cur=1 -> 2*10+10+1=31 (defer bumps to 2); cur=2 -> 3*10+10+2=42 (defer bumps to 3).
	wantScores := []string{"20", "31", "42", "42"}
	for i, ws := range wantScores {
		if i >= len(parsed.Frames) || len(parsed.Frames[i]) < 2 || parsed.Frames[i][1] != ws {
			t.Fatalf("frame %d score mismatch: got %+v want %q", i, parsed.Frames, ws)
		}
	}
	t.Logf("Rich composed WASM32 island=%d B steps=%v scores=%v LeanCST=true", isl.WasmBytes, parsed.Steps, wantScores)
}
