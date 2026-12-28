// /scene3d host: pure-Kuda client.wasm (0 imports) -> KGPU v2 -> gpu.js.
import { createGPUPlayer, decodeKGPU } from "/gpu.js?v=8";

const $ = (id) => document.getElementById(id);
const canvas = $("scene-canvas");
const stage = canvas?.closest(".scene-stage");
const presetEl = $("ctrl-preset"), instEl = $("ctrl-instances"), speedEl = $("ctrl-speed");
const scaleEl = $("ctrl-scale"), finishEl = $("ctrl-finish"), wireEl = $("ctrl-wireframe");
const orbitEl = $("ctrl-autoorbit"), pauseBtn = $("ctrl-pause");
const pills = [...document.querySelectorAll("[data-scene-preset]")];

let preset = +(presetEl?.value || 0), yaw = 0.42, pitch = 0.28, zoom = 6.2;
let t = 0, pulse = 0, paused = false, drag = false, lx = 0, ly = 0;
let last = performance.now(), frames = 0, fAcc = 0, wAcc = 0, busy = false, fb = null;

const setText = (id, v) => { const el = $(id); if (el) el.textContent = v; };
const syncPills = () => {
  for (const b of pills) {
    const on = +(b.dataset.scenePreset || 0) === preset;
    b.classList.toggle("active", on);
    b.setAttribute("aria-pressed", String(on));
  }
  if (presetEl) presetEl.value = String(preset);
};
const state = () => {
  if (presetEl) preset = +presetEl.value || 0;
  const raw = instEl ? +instEl.value : (preset === 2 ? 144 : 96);
  return {
    preset,
    n: Math.max(32, Math.min(144, Number.isFinite(raw) ? raw : 96)),
    speed: +(speedEl?.value ?? 1) || 0,
    scale: +(scaleEl?.value ?? 1) || 1,
    finish: +(finishEl?.value || 0),
    wire: !!wireEl?.checked,
    orbit: orbitEl ? !!orbitEl.checked : true,
  };
};
const fmtUs = (u) => (u >= 1000 ? `${(u / 1000).toFixed(2)} ms` : `${Math.round(u)} us`);
const copy = (ex, n) => { const a = new Uint8Array(n); for (let i = 0; i < n; i++) a[i] = ex.scene_frame_byte(i); return a; };

function showFallback(ex, imp, bytes, us) {
  if (!fb && stage) {
    canvas.hidden = true;
    fb = document.createElement("div");
    fb.className = "scene-fallback";
    fb.innerHTML =
      '<div class="scene-fallback-card"><h2>WebGPU required for live 3D rendering</h2>' +
      '<p>Pure-Kuda <code>client.wasm</code> is running live with zero imports.</p>' +
      '<dl class="scene-fallback-stats">' +
      '<div><dt>Imports</dt><dd data-fb="i"></dd></div><div><dt>KGPU v2</dt><dd data-fb="b"></dd></div>' +
      '<div><dt>Instances</dt><dd data-fb="n"></dd></div><div><dt>Tris</dt><dd data-fb="t"></dd></div>' +
      '<div><dt>Wasm</dt><dd data-fb="u"></dd></div></dl></div>';
    stage.prepend(fb);
  }
  if (!fb) return;
  const put = (k, v) => { const el = fb.querySelector(`[data-fb="${k}"]`); if (el) el.textContent = v; };
  put("i", imp); put("b", `${bytes} B`); put("n", ex.scene_instance_count());
  put("t", ex.scene_tri_count?.() ?? 0); put("u", fmtUs(us));
}

function bindUI() {
  canvas.addEventListener("pointerdown", (e) => { drag = true; lx = e.clientX; ly = e.clientY; canvas.setPointerCapture(e.pointerId); });
  canvas.addEventListener("pointermove", (e) => {
    if (!drag) return;
    yaw += (e.clientX - lx) * 0.008;
    pitch = Math.max(-1.25, Math.min(1.25, pitch + (e.clientY - ly) * 0.008));
    lx = e.clientX; ly = e.clientY;
  });
  for (const ev of ["pointerup", "pointercancel"]) canvas.addEventListener(ev, () => { drag = false; });
  canvas.addEventListener("wheel", (e) => { e.preventDefault(); zoom = Math.max(2.6, Math.min(10.5, zoom + e.deltaY * 0.003)); }, { passive: false });
  for (const b of pills) b.addEventListener("click", () => { preset = +(b.dataset.scenePreset || 0); if (instEl && preset === 2) instEl.value = "144"; syncPills(); });
  presetEl?.addEventListener("change", () => { preset = +presetEl.value || 0; syncPills(); });
  $("ctrl-pulse")?.addEventListener("click", () => { pulse = 1; });
  $("ctrl-reset")?.addEventListener("click", () => { yaw = 0.42; pitch = 0.28; zoom = 6.2; });
  pauseBtn?.addEventListener("click", () => { paused = !paused; pauseBtn.textContent = paused ? "Resume" : "Pause"; });
  syncPills();
}

async function boot() {
  if (!canvas) return;
  bindUI();
  const res = await fetch("/client.wasm?v=8");
  if (!res.ok) throw new Error(`client.wasm ${res.status}`);
  const mod = await WebAssembly.compile(await res.arrayBuffer());
  const imp = WebAssembly.Module.imports(mod).length;
  const ex = (await WebAssembly.instantiate(mod, {})).exports;
  if (ex.memory?.buffer.byteLength < 1048576) ex.memory.grow(Math.ceil((1048576 - ex.memory.buffer.byteLength) / 65536));
  setText("hud-imports", imp);

  const resize = () => {
    const dpr = Math.min(devicePixelRatio || 1, 2), r = canvas.getBoundingClientRect();
    const w = Math.min(1920, Math.max(320, Math.round(r.width * dpr)));
    const h = Math.min(1200, Math.max(240, Math.round(r.height * dpr)));
    if (canvas.width !== w || canvas.height !== h) { canvas.width = w; canvas.height = h; }
    return [w, h];
  };
  const [iw, ih] = resize(), s0 = state();
  ex.scene_set_surface?.(iw, ih);
  ex.scene_set_params?.(s0.n, pulse, s0.wire ? 1 : 0);
  let bytes = ex.scene_init(0, yaw, pitch, zoom, s0.speed, s0.scale, s0.finish, s0.preset);
  let player = null, gpu = false, dead = false;
  const fail = (err) => {
    if (dead) return;
    dead = true; gpu = false; try { player?.close?.(); } catch {} player = null;
    if (err) console.warn("Scene3D WebGPU unavailable:", err);
    setText("hud-renderer", "WebGPU required"); showFallback(ex, imp, bytes, 0);
  };
  const timed = (p) => Promise.race([p, new Promise((_, r) => setTimeout(() => r(new Error("timeout")), 3000))]);
  if (navigator.gpu) try {
    const ad = await timed(navigator.gpu.requestAdapter());
    const dev = ad && (await timed(ad.requestDevice()));
    const ctx = dev && canvas.getContext("webgpu");
    if (ctx) {
      const fmt = navigator.gpu.getPreferredCanvasFormat();
      ctx.configure({ device: dev, format: fmt, alphaMode: "opaque" });
      player = createGPUPlayer({ gpuDevice: dev, gpuContext: ctx, gpuFormat: fmt, onGPUError: fail });
      const f = copy(ex, bytes);
      if (decodeKGPU(f) && !dead && (await player.replay(f)) >= 0) gpu = true;
    }
  } catch (e) { fail(e); }
  if (!gpu) fail();
  setText("hud-renderer", gpu ? "WebGPU (KGPU v2)" : "WebGPU required");

  const tick = (ts) => {
    const dt = Math.min(0.05, Math.max(0.001, (ts - last) / 1000)); last = ts;
    const s = state();
    if (!paused) { t += dt; if (s.orbit && !drag) yaw += dt * 0.14; }
    if (pulse > 0) pulse = Math.max(0, pulse - dt * 1.15);
    const [w, h] = resize();
    ex.scene_set_surface?.(w, h); ex.scene_set_params?.(s.n, pulse, s.wire ? 1 : 0);
    const t0 = performance.now();
    bytes = ex.scene_step(t, yaw, pitch, zoom, s.speed, s.scale, s.finish, s.preset);
    wAcc += (performance.now() - t0) * 1000;
    if (gpu && player && !busy) {
      busy = true;
      Promise.resolve(player.replay(copy(ex, bytes)))
        .then((r) => { if (typeof r === "number" && r < 0) fail(new Error(`KGPU ${r}`)); })
        .catch(fail).finally(() => { busy = false; });
    }
    frames++; fAcc += dt;
    if (fAcc >= 0.4) {
      const us = wAcc / frames;
      setText("hud-fps", Math.round(frames / fAcc)); setText("hud-bytes", `${bytes} B`);
      setText("hud-instances", ex.scene_instance_count()); setText("hud-tris", ex.scene_tri_count?.() ?? 0);
      setText("hud-wasm-us", fmtUs(us));
      if (!gpu) showFallback(ex, imp, bytes, us);
      frames = fAcc = wAcc = 0;
    }
    requestAnimationFrame(tick);
  };
  requestAnimationFrame(tick);
}

boot().catch((e) => { setText("hud-renderer", "Unavailable"); console.error(e); });
