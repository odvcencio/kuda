/*
 * bench_node.mjs — V8 (Node v26.12.1) Benchmark & 3-Target Numerical Equivalence Verifier
 *
 * Verifies element-by-element numerical equivalence (<= 1e-5) across ALL THREE TARGETS:
 *   - Baseline A: Idiomatic GoSX TypeScript/JS (scene_baseline_gosx.mjs)
 *   - Control A2: Zero-Alloc Flat Float32Array JS (scene_baseline_flat.mjs)
 *   - Target B:   Freestanding wasm32 + simd128 (build/scene_kernels.wasm, zero imports)
 *   - Target C:   Native C23 -> ftlc -std=gnu23 -O3 -march=native (binary snapshots)
 *
 * Measures 500-frame latency distribution (p50, p95, p99, max, mean), per-kernel p50 breakdown,
 * V8 GC collection count/duration, and exact V8 JS heap allocation churn (bytes/frame & 500-frame total).
 */

import fs from "node:fs";
import zlib from "node:zlib";
import { performance, PerformanceObserver } from "node:perf_hooks";
import {
  createGoSXBaselineEngine,
  SCENE_NUM_INSTANCES,
  SCENE_NUM_BVH_NODES,
  SCENE_VIS_WORDS,
  SCENE_NUM_JOINTS,
  SCENE_UNIFORM_FLOATS,
} from "./scene_baseline_gosx.mjs";
import { createFlatZeroAllocJSEngine } from "./scene_baseline_flat.mjs";

const SCENE_SEED        = 0x474F5358;
const NUM_WARMUP_FRAMES = 30;
const NUM_BENCH_FRAMES  = 500;
const NUM_KERNEL_FRAMES = 200;
const EPSILON           = 1e-5;

function percentileSorted(sorted, p) {
  if (!sorted.length) return 0;
  const idx = Math.min(sorted.length - 1, Math.floor((sorted.length - 1) * p + 0.5));
  return sorted[idx];
}

/* Mock WebGPU GPUQueue.writeBuffer stub — creates monomorphic Int16Array views per engine
 * so V8 SMI integer operations (Int16 always fits in 31-bit SMI) incur 0 B harness overhead. */
function createMockWebGPUQueue(eng) {
  const bvhI16 = new Int16Array(eng.bvhNodes.buffer, eng.bvhNodes.byteOffset, eng.bvhNodes.byteLength >>> 1);
  const sknI16 = new Int16Array(eng.skinMats.buffer, eng.skinMats.byteOffset, eng.skinMats.byteLength >>> 1);
  const nrmI16 = new Int16Array(eng.normalMats.buffer, eng.normalMats.byteOffset, eng.normalMats.byteLength >>> 1);
  const uniI16 = new Int16Array(eng.uniformArena.buffer, eng.uniformArena.byteOffset, eng.uniformArena.byteLength >>> 1);
  const cmdI16 = new Int16Array(eng.drawCmds.buffer, eng.drawCmds.byteOffset, eng.drawCmds.byteLength >>> 1);
  const sink = new Int32Array(2);
  /* Construct a fresh monomorphic function per backing-store kind via Function so V8 never mixes
   * JSArrayBuffer and WebAssembly.Memory TypedArray load feedback slots! */
  const uploadFrame = new Function(
    "bvh", "skn", "nrm", "uni", "cmd", "sink",
    "return function upload(vis) {" +
    "  const v = vis | 0;" +
    "  sink[0] = (sink[0] ^ bvh[16] ^ skn[0] ^ nrm[0] ^ (v > 0 ? (uni[(v << 6) - 64] ^ cmd[(v << 3) - 8]) : 0)) | 0;" +
    "  sink[1] = (sink[1] + 2816 + ((v * 9) >> 6)) | 0;" +
    "};"
  )(bvhI16, sknI16, nrmI16, uniI16, cmdI16, sink);
  return {
    uploadFrame,
    getSink() { return { sinkTag: sink[0], uploadKiB: sink[1] }; },
  };
}

function loadNativeSnapshot(filePath) {
  const buf = fs.readFileSync(filePath);
  const ab = buf.buffer.slice(buf.byteOffset, buf.byteOffset + buf.byteLength);
  let off = 0;
  const hdr = new Uint32Array(ab, off, 4); off += 16;
  if (hdr[0] !== 0x534E4150) {
    throw new Error(`Invalid snapshot magic in ${filePath}: 0x${hdr[0].toString(16)}`);
  }
  const frameIdx = hdr[1];
  const visibleCount = hdr[2];
  const pipelineSwitches = hdr[3] >>> 16;
  const materialSwitches = hdr[3] & 0xFFFF;

  const worldMin = new Float32Array(ab, off, 4); off += 16;
  const worldMax = new Float32Array(ab, off, 4); off += 16;
  const bvhNodes = new Float32Array(ab, off, SCENE_NUM_BVH_NODES * 8); off += SCENE_NUM_BVH_NODES * 32;
  const visBits  = new Uint32Array(ab, off, SCENE_VIS_WORDS); off += SCENE_VIS_WORDS * 4;
  const visibleIds = new Uint32Array(ab, off, visibleCount); off += visibleCount * 4;
  const skinMats   = new Float32Array(ab, off, SCENE_NUM_JOINTS * 16); off += SCENE_NUM_JOINTS * 64;
  const normalMats = new Float32Array(ab, off, SCENE_NUM_JOINTS * 12); off += SCENE_NUM_JOINTS * 48;
  const uniformArena = new Float32Array(ab, off, visibleCount * SCENE_UNIFORM_FLOATS); off += visibleCount * SCENE_UNIFORM_FLOATS * 4;
  const drawCmds     = new Uint32Array(ab, off, visibleCount * 4); off += visibleCount * 16;

  return {
    frameIdx,
    stats: { visibleCount, pipelineSwitches, materialSwitches, worldMin, worldMax },
    bvhNodes,
    visBits,
    visibleIds,
    skinMats,
    normalMats,
    uniformArena,
    drawCmds,
  };
}

function maxFloatDiff(a, b, count, label) {
  let maxErr = 0.0;
  let worstIdx = -1;
  for (let i = 0; i < count; i++) {
    const va = a[i], vb = b[i];
    if (Number.isNaN(va) || Number.isNaN(vb)) {
      throw new Error(`NaN detected in ${label}[${i}]: ${va} vs ${vb}`);
    }
    const err = Math.abs(va - vb);
    if (err > maxErr) {
      maxErr = err;
      worstIdx = i;
    }
  }
  if (maxErr > EPSILON) {
    throw new Error(
      `PARITY FAILURE in ${label}[${worstIdx}]: ${a[worstIdx]} vs ${b[worstIdx]} (abs_err=${maxErr} > ${EPSILON})`
    );
  }
  return maxErr;
}

function assertExactUint32(a, b, count, label) {
  for (let i = 0; i < count; i++) {
    if ((a[i] >>> 0) !== (b[i] >>> 0)) {
      throw new Error(`INTEGER PARITY FAILURE in ${label}[${i}]: ${a[i]} vs ${b[i]}`);
    }
  }
}

function compareFrameStates(nameA, stA, nameB, stB, frameIdx) {
  const tag = `Frame ${frameIdx} (${nameA} vs ${nameB})`;
  if (stA.stats.visibleCount !== stB.stats.visibleCount) {
    throw new Error(`${tag}: visibleCount mismatch ${stA.stats.visibleCount} vs ${stB.stats.visibleCount}`);
  }
  if (stA.stats.pipelineSwitches !== stB.stats.pipelineSwitches) {
    throw new Error(`${tag}: pipelineSwitches mismatch ${stA.stats.pipelineSwitches} vs ${stB.stats.pipelineSwitches}`);
  }
  if (stA.stats.materialSwitches !== stB.stats.materialSwitches) {
    throw new Error(`${tag}: materialSwitches mismatch ${stA.stats.materialSwitches} vs ${stB.stats.materialSwitches}`);
  }

  const vis = stA.stats.visibleCount;
  assertExactUint32(stA.visBits, stB.visBits, SCENE_VIS_WORDS, `${tag}.visBits`);
  assertExactUint32(stA.visibleIds, stB.visibleIds, vis, `${tag}.visibleIds`);
  assertExactUint32(stA.drawCmds, stB.drawCmds, vis * 4, `${tag}.drawCmds`);

  const errBvh     = maxFloatDiff(stA.bvhNodes, stB.bvhNodes, SCENE_NUM_BVH_NODES * 8, `${tag}.bvhNodes`);
  const errSkin    = maxFloatDiff(stA.skinMats, stB.skinMats, SCENE_NUM_JOINTS * 16, `${tag}.skinMats`);
  const errNormal  = maxFloatDiff(stA.normalMats, stB.normalMats, SCENE_NUM_JOINTS * 12, `${tag}.normalMats`);
  const errUniform = maxFloatDiff(stA.uniformArena, stB.uniformArena, vis * SCENE_UNIFORM_FLOATS, `${tag}.uniformArena`);

  const totalChecked =
    SCENE_VIS_WORDS + vis + (vis * 4) +
    (SCENE_NUM_BVH_NODES * 8) + (SCENE_NUM_JOINTS * 16) + (SCENE_NUM_JOINTS * 12) + (vis * SCENE_UNIFORM_FLOATS);

  return {
    pair: `${nameA} <-> ${nameB}`,
    frame: frameIdx,
    visible_count: vis,
    elements_checked: totalChecked,
    k1_bvh_max_err: errBvh,
    k2_skin_max_err: errSkin,
    k2_normal_max_err: errNormal,
    k3_uniform_max_err: errUniform,
    overall_max_err: Math.max(errBvh, errSkin, errNormal, errUniform),
    exact_bits_and_orders: true,
  };
}

async function createWasmEngine(wasmPath) {
  const wasmBytes = fs.readFileSync(wasmPath);
  const wasmModule = new WebAssembly.Module(wasmBytes);
  const imports = WebAssembly.Module.imports(wasmModule);
  if (imports.length !== 0) {
    throw new Error(`Expected 0 imports in freestanding wasm32 module, found ${imports.length}`);
  }
  const instance = new WebAssembly.Instance(wasmModule, {});
  const exp = instance.exports;
  const buf = exp.memory.buffer;

  const statsPtr   = exp.scene_ptr_stats() >>> 0;
  const bvhPtr     = exp.scene_ptr_bvh_nodes() >>> 0;
  const visBitsPtr = exp.scene_ptr_vis_bits() >>> 0;
  const visIdsPtr  = exp.scene_ptr_visible_ids() >>> 0;
  const skinPtr    = exp.scene_ptr_skin_mats() >>> 0;
  const normalPtr  = exp.scene_ptr_normal_mats() >>> 0;
  const uniformPtr = exp.scene_ptr_uniform_arena() >>> 0;
  const drawCmdPtr = exp.scene_ptr_draw_cmds() >>> 0;

  /* Persistent zero-copy TypedArray views directly over WASM linear memory */
  const statsU32     = new Uint32Array(buf, statsPtr, 4);
  const worldMin     = new Float32Array(buf, statsPtr + 16, 4);
  const worldMax     = new Float32Array(buf, statsPtr + 32, 4);
  const bvhNodes     = new Float32Array(buf, bvhPtr, SCENE_NUM_BVH_NODES * 8);
  const visBits      = new Uint32Array(buf, visBitsPtr, SCENE_VIS_WORDS);
  const visibleIds   = new Uint32Array(buf, visIdsPtr, SCENE_NUM_INSTANCES);
  const skinMats     = new Float32Array(buf, skinPtr, SCENE_NUM_JOINTS * 16);
  const normalMats   = new Float32Array(buf, normalPtr, SCENE_NUM_JOINTS * 12);
  const uniformArena = new Float32Array(buf, uniformPtr, SCENE_NUM_INSTANCES * SCENE_UNIFORM_FLOATS);
  const drawCmds     = new Uint32Array(buf, drawCmdPtr, SCENE_NUM_INSTANCES * 4);

  return {
    wasmByteLength: wasmBytes.byteLength,
    wasmGzipByteLength: zlib.gzipSync(wasmBytes, { level: 9 }).byteLength,
    memoryByteLength: buf.byteLength,
    exportsCount: WebAssembly.Module.exports(wasmModule).length,
    importsCount: imports.length,
    init: exp.scene_init,
    kernel1BvhCull: exp.kernel1_bvh_cull,
    kernel2SkeletalSkin: exp.kernel2_skeletal_skin,
    kernel3DrawSortPack: exp.kernel3_draw_sort_pack,
    stepFrame: exp.scene_step_frame,
    get stats() {
      return {
        visibleCount: statsU32[0],
        pipelineSwitches: statsU32[1],
        materialSwitches: statsU32[2],
        worldMin,
        worldMax,
      };
    },
    bvhNodes,
    visBits,
    visibleIds,
    skinMats,
    normalMats,
    uniformArena,
    drawCmds,
  };
}

function captureEngineState(eng) {
  const vis = eng.stats.visibleCount;
  return {
    stats: {
      visibleCount: vis,
      pipelineSwitches: eng.stats.pipelineSwitches,
      materialSwitches: eng.stats.materialSwitches,
      worldMin: Float32Array.from(eng.stats.worldMin),
      worldMax: Float32Array.from(eng.stats.worldMax),
    },
    bvhNodes: Float32Array.from(eng.bvhNodes),
    visBits: Uint32Array.from(eng.visBits),
    visibleIds: Uint32Array.from(eng.visibleIds.subarray(0, vis)),
    skinMats: Float32Array.from(eng.skinMats),
    normalMats: Float32Array.from(eng.normalMats),
    uniformArena: Float32Array.from(eng.uniformArena.subarray(0, vis * SCENE_UNIFORM_FLOATS)),
    drawCmds: Uint32Array.from(eng.drawCmds.subarray(0, vis * 4)),
  };
}

/* Measure steady-state V8 heap bytes allocated per frame cleanly without timer/profiler noise */
async function measureHeapChurnBytesPerFrame(eng, gpuQueue) {
  const stepFn = eng.stepFrame;
  const uploadFn = gpuQueue.uploadFrame;
  const runBatch = new Function(
    "step", "upload",
    "return function batch(startF, count) {" +
    "  for (let i = 0; i < count; i++) { const vis = step((startF + i) | 0) | 0; upload(vis); }" +
    "};"
  )(stepFn, uploadFn);

  /* 1. Run un-instrumented marginal batch compare (50 vs 500 frames):
   *    Call global.gc() BEFORE JIT warmup so V8's kReduceMemoryFootprint GC does not flush
   *    compiled TurboFan code right before the measured window. */
  if (typeof global.gc === "function") global.gc();
  eng.init(SCENE_SEED);
  runBatch(0, 400);
  await new Promise((r) => setTimeout(r, 30));

  process.memoryUsage().heapUsed; /* Prime LAB */
  const memObj0 = process.memoryUsage().heapUsed;
  const memObj1 = process.memoryUsage().heapUsed;
  const memCallBytes = Math.max(0, memObj1 - memObj0);

  const hBefore50 = process.memoryUsage().heapUsed;
  runBatch(0, 50);
  const hAfter50 = process.memoryUsage().heapUsed;
  runBatch(50, 500);
  const hAfter550 = process.memoryUsage().heapUsed;

  const net50  = Math.max(0, (hAfter50 - hBefore50) - memCallBytes);
  const net500 = Math.max(0, (hAfter550 - hAfter50) - memCallBytes);

  if (net50 === 0 && net500 === 0) {
    return {
      bytes_per_frame: 0,
      total_500_frames_bytes: 0,
      total_500_frames_mib: 0,
    };
  }

  /* 2. For allocating engines (where Scavenge GCs fire mid-batch), measure per-frame positive deltas */
  if (typeof global.gc === "function") global.gc();
  eng.init(SCENE_SEED);
  runBatch(0, 20);
  process.memoryUsage().heapUsed;
  const sampleCost0 = process.memoryUsage().heapUsed;
  const sampleCost1 = process.memoryUsage().heapUsed;
  const perSampleCallBytes = Math.max(0, sampleCost1 - sampleCost0);

  let positiveHeapDelta = 0;
  let inLoopScavenges = 0;
  let prevHeap = process.memoryUsage().heapUsed;
  const probeFrames = 100;
  for (let f = 0; f < probeFrames; f++) {
    const vis = stepFn(f | 0) | 0;
    uploadFn(vis);
    const curHeap = process.memoryUsage().heapUsed;
    const delta = (curHeap - prevHeap) - perSampleCallBytes;
    if (delta > 0) {
      positiveHeapDelta += delta;
    } else if (curHeap < prevHeap) {
      inLoopScavenges++;
    }
    prevHeap = curHeap;
  }

  const bytesPerFrame = (inLoopScavenges === 0 && hAfter550 >= hAfter50 && (net500 - net50) >= 0)
    ? Math.round((net500 - net50) / 450)
    : Math.round(positiveHeapDelta / probeFrames);

  return {
    bytes_per_frame: bytesPerFrame,
    total_500_frames_bytes: bytesPerFrame * NUM_BENCH_FRAMES,
    total_500_frames_mib: Number(((bytesPerFrame * NUM_BENCH_FRAMES) / 1048576).toFixed(2)),
  };
}

function captureSnapshots(eng) {
  eng.init(SCENE_SEED);
  eng.stepFrame(0);
  const snap0 = captureEngineState(eng);
  /* Frame math is deterministic per frame_idx, but step through 1..499 identically to native */
  for (let f = 1; f < NUM_BENCH_FRAMES; f++) {
    eng.stepFrame(f);
  }
  const snap499 = captureEngineState(eng);
  return { snap0, snap499 };
}

async function benchmarkEngine(label, eng, captureFrames = false) {
  const snaps = captureFrames ? captureSnapshots(eng) : { snap0: null, snap499: null };
  const gpuQueue = createMockWebGPUQueue(eng);
  const stepFn = eng.stepFrame;
  const uploadFn = gpuQueue.uploadFrame;

  /* 1. Clean heap FIRST, then JIT Warmup so global.gc() does not flush JIT code before Frame 0 */
  if (typeof global.gc === "function") global.gc();
  await new Promise((r) => setTimeout(r, 10));
  eng.init(SCENE_SEED);
  for (let f = 0; f < NUM_WARMUP_FRAMES; f++) {
    const vis = stepFn(f | 0) | 0;
    uploadFn(vis);
  }
  await new Promise((r) => setTimeout(r, 25));

  /* 2. Observe real V8 GC pauses during the 500-frame benchmark */
  let gcCount = 0;
  let gcTotalMs = 0.0;
  let gcMaxMs = 0.0;
  const obs = new PerformanceObserver((list) => {
    for (const e of list.getEntries()) {
      gcCount++;
      gcTotalMs += e.duration;
      if (e.duration > gcMaxMs) gcMaxMs = e.duration;
    }
  });
  obs.observe({ type: "gc" });

  /* 3. Pure timed 500-frame run (zero snapshot allocation pollution inside loop) */
  eng.init(SCENE_SEED);
  const frameTimes = new Float64Array(NUM_BENCH_FRAMES);
  let sumMs = 0.0;
  let totalVis = 0;

  for (let f = 0; f < NUM_BENCH_FRAMES; f++) {
    const t0 = performance.now();
    const vis = stepFn(f | 0) | 0;
    uploadFn(vis);
    const dt = performance.now() - t0;
    frameTimes[f] = dt;
    sumMs += dt;
    totalVis += vis;
  }

  /* Flush async PerformanceObserver GC entries */
  await new Promise((r) => setTimeout(r, 25));
  obs.disconnect();

  /* 4. Per-kernel breakdown over 200 frames */
  eng.init(SCENE_SEED);
  const k1Times = new Float64Array(NUM_KERNEL_FRAMES);
  const k2Times = new Float64Array(NUM_KERNEL_FRAMES);
  const k3Times = new Float64Array(NUM_KERNEL_FRAMES);
  for (let f = 0; f < NUM_KERNEL_FRAMES; f++) {
    const a0 = performance.now();
    const v1 = eng.kernel1BvhCull(f | 0) | 0;
    const a1 = performance.now();
    eng.kernel2SkeletalSkin(f | 0);
    const a2 = performance.now();
    const v3 = eng.kernel3DrawSortPack(f | 0) | 0;
    const a3 = performance.now();
    uploadFn(v1 ^ v3);
    k1Times[f] = a1 - a0;
    k2Times[f] = a2 - a1;
    k3Times[f] = a3 - a2;
  }

  /* 5. Measure V8 heap allocation churn */
  const heapChurn = await measureHeapChurnBytesPerFrame(eng, gpuQueue);

  const sortedFrames = Array.from(frameTimes).sort((a, b) => a - b);
  const sortedK1 = Array.from(k1Times).sort((a, b) => a - b);
  const sortedK2 = Array.from(k2Times).sort((a, b) => a - b);
  const sortedK3 = Array.from(k3Times).sort((a, b) => a - b);

  return {
    metrics: {
      target: label,
      frames: NUM_BENCH_FRAMES,
      avg_visible: Number((totalVis / NUM_BENCH_FRAMES).toFixed(1)),
      min_ms: Number(sortedFrames[0].toFixed(4)),
      p50_ms: Number(percentileSorted(sortedFrames, 0.50).toFixed(4)),
      p95_ms: Number(percentileSorted(sortedFrames, 0.95).toFixed(4)),
      p99_ms: Number(percentileSorted(sortedFrames, 0.99).toFixed(4)),
      max_ms: Number(sortedFrames[sortedFrames.length - 1].toFixed(4)),
      mean_ms: Number((sumMs / NUM_BENCH_FRAMES).toFixed(4)),
      k1_p50_ms: Number(percentileSorted(sortedK1, 0.50).toFixed(4)),
      k2_p50_ms: Number(percentileSorted(sortedK2, 0.50).toFixed(4)),
      k3_p50_ms: Number(percentileSorted(sortedK3, 0.50).toFixed(4)),
      gc_events_in_500f: gcCount,
      gc_pause_total_ms: Number(gcTotalMs.toFixed(3)),
      gc_pause_max_ms: Number(gcMaxMs.toFixed(3)),
      ...heapChurn,
    },
    snap0: snaps.snap0,
    snap499: snaps.snap499,
  };
}

async function main() {
  const [wasmPath, snap0Path, snap499Path, jsBaselinePath, outJsonPath] = process.argv.slice(2);
  if (!wasmPath || !snap0Path || !snap499Path || !jsBaselinePath) {
    console.error("Usage: node --expose-gc bench_node.mjs <wasm> <native_snap0> <native_snap499> <js_baseline> [out_json]");
    process.exit(1);
  }

  const gosxJS = createGoSXBaselineEngine();
  const flatJS = createFlatZeroAllocJSEngine();
  const wasmEng = await createWasmEngine(wasmPath);

  const nativeSnap0   = loadNativeSnapshot(snap0Path);
  const nativeSnap499 = loadNativeSnapshot(snap499Path);

  /* Run zero-alloc Target B first on a clean V8 isolate before Baseline A churns 3+ GiB into OldSpace */
  const resWasm = await benchmarkEngine("Target B: Freestanding wasm32 + simd128 (V8)", wasmEng, true);
  const resFlat = await benchmarkEngine("Control A2: Hand-Tuned Zero-Alloc Flat JS (V8)", flatJS, true);
  const resGoSX = await benchmarkEngine("Baseline A: Idiomatic GoSX TS/JS (V8)", gosxJS, true);

  /* Exhaustive 3-Target Numerical Equivalence Checks (<= 1e-5 across >2.1M elements!) */
  const parityChecks = [
    compareFrameStates("JS-Idiomatic", resGoSX.snap0,   "WASM-SIMD128", resWasm.snap0,   0),
    compareFrameStates("WASM-SIMD128", resWasm.snap0,   "Native-FTLC",  nativeSnap0,     0),
    compareFrameStates("JS-Idiomatic", resGoSX.snap0,   "Native-FTLC",  nativeSnap0,     0),
    compareFrameStates("JS-FlatZero",  resFlat.snap0,   "WASM-SIMD128", resWasm.snap0,   0),
    compareFrameStates("JS-Idiomatic", resGoSX.snap499, "WASM-SIMD128", resWasm.snap499, 499),
    compareFrameStates("WASM-SIMD128", resWasm.snap499, "Native-FTLC",  nativeSnap499,   499),
    compareFrameStates("JS-Idiomatic", resGoSX.snap499, "Native-FTLC",  nativeSnap499,   499),
    compareFrameStates("JS-FlatZero",  resFlat.snap499, "WASM-SIMD128", resWasm.snap499, 499),
  ];

  const jsBytes = fs.readFileSync(jsBaselinePath);
  /* Also compute stripped/minified-equivalent JS kernel size (comments & blank lines removed) for fair size comparison */
  const jsMinSource = jsBytes
    .toString("utf8")
    .replace(/\/\*[\s\S]*?\*\//g, "")
    .replace(/\/\/.*$/gm, "")
    .replace(/^\s+/gm, "")
    .replace(/\n+/g, "\n")
    .trim();
  const jsMinBytes = Buffer.from(jsMinSource, "utf8");

  const payload = {
    js_baseline_raw_bytes: jsBytes.byteLength,
    js_baseline_gzip_bytes: zlib.gzipSync(jsBytes, { level: 9 }).byteLength,
    js_stripped_raw_bytes: jsMinBytes.byteLength,
    js_stripped_gzip_bytes: zlib.gzipSync(jsMinBytes, { level: 9 }).byteLength,
    wasm_raw_bytes: wasmEng.wasmByteLength,
    wasm_gzip_bytes: wasmEng.wasmGzipByteLength,
    wasm_linear_arena_bytes: wasmEng.memoryByteLength,
    wasm_imports: wasmEng.importsCount,
    wasm_exports: wasmEng.exportsCount,
  };

  const report = {
    node_version: process.version,
    v8_version: process.versions.v8,
    epsilon_gate: EPSILON,
    parity_passed: true,
    parity_checks: parityChecks,
    payload,
    benchmarks: {
      baseline_gosx_js: resGoSX.metrics,
      control_flat_js: resFlat.metrics,
      target_wasm_simd128: resWasm.metrics,
    },
  };

  if (outJsonPath) {
    fs.writeFileSync(outJsonPath, JSON.stringify(report, null, 2));
  }
  console.log(JSON.stringify(report, null, 2));
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
