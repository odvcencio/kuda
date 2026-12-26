/*
 * scene_baseline_gosx.mjs — Baseline A: Idiomatic GoSX TypeScript/JS 3D Scene Runtime
 *
 * Faithfully mirrors GoSX's real runtime data structures and frame loops from:
 *   - client/runtime/scene3d/gpu-bvh-wgpu.ts & bvh-refit.ts (packed Float32Array BVHNodes)
 *   - client/js/bootstrap-src/11-scene-math.ts (extractFrustumPlanesJS, sceneTRSToMat4,
 *     sceneMat4Multiply, sceneMat4MultiplyInto, sceneAffineNormalMatrix)
 *   - client/runtime/scene3d/animation.ts (sceneAnimBuildNodeTransforms Map<node, Float32Array>,
 *     sceneAnimComputeJointMatrices)
 *   - client/js/bootstrap-src/15-scene-draw-plan.ts & webgpu-passes.ts (draw entry objects +
 *     Array.prototype.sort + per-draw uniform arena slab writes)
 */

const f32 = Math.fround;

export const SCENE_NUM_INSTANCES = 16384;
export const SCENE_NUM_BVH_NODES = 32768;
export const SCENE_VIS_WORDS     = 512;
export const SCENE_NUM_RIGS      = 256;
export const SCENE_BONES_PER_RIG = 64;
export const SCENE_NUM_JOINTS    = 16384;
export const SCENE_NUM_MATERIALS = 64;
export const SCENE_UNIFORM_FLOATS = 32;

function gosxSinf(xIn) {
  const x = f32(xIn);
  const INV_TWO_PI = f32(0.159154943);
  const TWO_PI     = f32(6.28318531);
  const PI         = f32(3.14159265);
  const HALF_PI    = f32(1.57079633);
  const q = Math.trunc(f32(x * INV_TWO_PI)) | 0;
  let r = f32(x - f32(f32(q) * TWO_PI));
  if (r > PI)  r = f32(r - TWO_PI);
  if (r < -PI) r = f32(r + TWO_PI);
  if (r > HALF_PI)       r = f32(PI - r);
  else if (r < -HALF_PI) r = f32(-PI - r);
  const r2 = f32(r * r);
  const p1 = f32(f32(0.008333025) - f32(r2 * f32(0.000198074)));
  const p2 = f32(f32(-0.166666567) + f32(r2 * p1));
  const p3 = f32(f32(1.0) + f32(r2 * p2));
  return f32(r * p3);
}

function gosxCosf(xIn) {
  return gosxSinf(f32(f32(xIn) + f32(1.57079633)));
}

/* GoSX 11-scene-math.ts:360 — allocating column-major 4x4 multiply */
function sceneMat4Multiply(a, b) {
  const out = new Float32Array(16);
  for (let col = 0; col < 4; col++) {
    const bo = col * 4;
    const b0 = b[bo], b1 = b[bo + 1], b2 = b[bo + 2], b3 = b[bo + 3];
    for (let row = 0; row < 4; row++) {
      const s01 = f32(f32(a[row] * b0) + f32(a[4 + row] * b1));
      const s23 = f32(f32(a[8 + row] * b2) + f32(a[12 + row] * b3));
      out[bo + row] = f32(s01 + s23);
    }
  }
  return out;
}

/* GoSX 11-scene-math.ts:372 — non-allocating column-major 4x4 multiply */
function sceneMat4MultiplyInto(out, outBase, a, b, bBase) {
  for (let col = 0; col < 4; col++) {
    const bo = bBase + col * 4;
    const b0 = b[bo], b1 = b[bo + 1], b2 = b[bo + 2], b3 = b[bo + 3];
    const oo = outBase + col * 4;
    for (let row = 0; row < 4; row++) {
      const s01 = f32(f32(a[row] * b0) + f32(a[4 + row] * b1));
      const s23 = f32(f32(a[8 + row] * b2) + f32(a[12 + row] * b3));
      out[oo + row] = f32(s01 + s23);
    }
  }
}

/* GoSX 11-scene-math.ts:441 & 458 — allocating TRS -> Float32Array(16) */
function sceneTRSToMat4(tx, ty, tz, qx, qy, qz, qw, sx, sy, sz) {
  const out = new Float32Array(16);
  const x2 = f32(qx + qx), y2 = f32(qy + qy), z2 = f32(qz + qz);
  const xx = f32(qx * x2), xy = f32(qx * y2), xz = f32(qx * z2);
  const yy = f32(qy * y2), yz = f32(qy * z2), zz = f32(qz * z2);
  const wx = f32(qw * x2), wy = f32(qw * y2), wz = f32(qw * z2);

  out[0]  = f32(f32(1.0 - f32(yy + zz)) * sx);
  out[1]  = f32(f32(xy + wz) * sx);
  out[2]  = f32(f32(xz - wy) * sx);
  out[3]  = 0.0;

  out[4]  = f32(f32(xy - wz) * sy);
  out[5]  = f32(f32(1.0 - f32(xx + zz)) * sy);
  out[6]  = f32(f32(yz + wx) * sy);
  out[7]  = 0.0;

  out[8]  = f32(f32(xz + wy) * sz);
  out[9]  = f32(f32(yz - wx) * sz);
  out[10] = f32(f32(1.0 - f32(xx + yy)) * sz);
  out[11] = 0.0;

  out[12] = tx;
  out[13] = ty;
  out[14] = tz;
  out[15] = 1.0;
  return out;
}

/* GoSX 11-scene-math.ts:764 — Gribb-Hartmann WebGPU [0,1] frustum planes */
function extractFrustumPlanesJS(vp) {
  const r0 = [vp[0], vp[4], vp[8],  vp[12]];
  const r1 = [vp[1], vp[5], vp[9],  vp[13]];
  const r2 = [vp[2], vp[6], vp[10], vp[14]];
  const r3 = [vp[3], vp[7], vp[11], vp[15]];

  const addRow = (a, b) => [f32(a[0] + b[0]), f32(a[1] + b[1]), f32(a[2] + b[2]), f32(a[3] + b[3])];
  const subRow = (a, b) => [f32(a[0] - b[0]), f32(a[1] - b[1]), f32(a[2] - b[2]), f32(a[3] - b[3])];
  const norm = (p) => {
    const sq = f32(f32(f32(p[0] * p[0]) + f32(p[1] * p[1])) + f32(p[2] * p[2]));
    const invL = f32(1.0 / f32(Math.sqrt(sq)));
    return [f32(p[0] * invL), f32(p[1] * invL), f32(p[2] * invL), f32(p[3] * invL)];
  };

  return [
    norm(addRow(r3, r0)),
    norm(subRow(r3, r0)),
    norm(addRow(r3, r1)),
    norm(subRow(r3, r1)),
    norm(r2),
    norm(subRow(r3, r2)),
  ];
}

function compareDrawEntries(a, b) {
  if (a.pass !== b.pass) return a.pass - b.pass;
  if (a.pipeline !== b.pipeline) return a.pipeline - b.pipeline;
  if (a.material !== b.material) return a.material - b.material;
  if (a.depthKey !== b.depthKey) return a.depthKey - b.depthKey;
  if (a.mesh !== b.mesh) return a.mesh - b.mesh;
  return a.id - b.id;
}

export function createGoSXBaselineEngine() {
  const materials = new Array(SCENE_NUM_MATERIALS);
  const instances = new Array(SCENE_NUM_INSTANCES);
  const bvhNodes  = new Float32Array(SCENE_NUM_BVH_NODES * 8);
  const visBits   = new Uint32Array(SCENE_VIS_WORDS);
  const visibleIds = new Uint32Array(SCENE_NUM_INSTANCES);

  const boneParent = new Int32Array(SCENE_BONES_PER_RIG);
  const rigs = new Array(SCENE_NUM_RIGS);
  const nodeTransforms = new Map(); /* animation.ts:20 _nodeTransforms = new Map() */
  const skinMats   = new Float32Array(SCENE_NUM_JOINTS * 16);
  const normalMats = new Float32Array(SCENE_NUM_JOINTS * 12);

  const uniformArena = new Float32Array(SCENE_NUM_INSTANCES * SCENE_UNIFORM_FLOATS);
  const drawCmds     = new Uint32Array(SCENE_NUM_INSTANCES * 4);

  const stats = {
    visibleCount: 0,
    pipelineSwitches: 0,
    materialSwitches: 0,
    worldMin: new Float32Array(4),
    worldMax: new Float32Array(4),
  };

  let visibleObjects = [];

  function init(seed = 0x474F5358) {
    let rng = (seed >>> 0) || 0x474F5358;
    const rngNext = () => {
      let x = rng >>> 0;
      x = (x ^ (x << 13)) >>> 0;
      x = (x ^ (x >>> 17)) >>> 0;
      x = (x ^ (x << 5)) >>> 0;
      rng = x;
      return x;
    };
    const rngF32 = () => f32((rngNext() >>> 8) * (1.0 / 16777216.0));

    for (let m = 0; m < SCENE_NUM_MATERIALS; m++) {
      const rf = rngF32();
      const mf = rngF32();
      const of = rngF32();
      materials[m] = {
        roughness: f32(f32(0.08) + f32(f32(0.88) * rf)),
        metalness: (m & 3) === 0 ? f32(f32(0.7) + f32(f32(0.3) * mf)) : f32(f32(0.05) * mf),
        opacity: m >= 52 ? f32(f32(0.35) + f32(f32(0.55) * of)) : f32(1.0),
      };
    }

    for (let i = 0; i < SCENE_NUM_INSTANCES; i++) {
      const gx = i & 31;
      const gy = (i >>> 5) & 15;
      const gz = (i >>> 9) & 31;
      const jx = f32(rngF32() - f32(0.5));
      const jy = f32(rngF32() - f32(0.5));
      const jz = f32(rngF32() - f32(0.5));

      const baseX = f32(f32(f32(gx - 15.5) * f32(6.0)) + f32(jx * f32(3.5)));
      const baseY = f32(f32(f32(gy - 7.5) * f32(4.0)) + f32(jy * f32(2.5)));
      const baseZ = f32(f32(f32(gz - 15.5) * f32(6.0)) + f32(jz * f32(3.5)));

      const hx = f32(f32(0.45) + f32(rngF32() * f32(1.35)));
      const hy = f32(f32(0.45) + f32(rngF32() * f32(1.65)));
      const hz = f32(f32(0.45) + f32(rngF32() * f32(1.35)));
      const invHX = f32(1.0 / hx);
      const invHY = f32(1.0 / hy);
      const invHZ = f32(1.0 / hz);
      const phase = rngF32();

      const mat = rngNext() & 63;
      const pipe = (mat >>> 3) & 7;
      const pass = mat >= 58 ? 2 : (mat >= 52 ? 1 : 0);
      const mesh = rngNext() & 255;

      instances[i] = {
        id: i, baseX, baseY, baseZ, halfX: hx, halfY: hy, halfZ: hz,
        invHX, invHY, invHZ, phase, material: mat, pipeline: pipe, pass, mesh,
        cx: 0.0, cy: 0.0, cz: 0.0, osc: 0.0, depth: 0.0,
      };
    }

    bvhNodes.fill(0, 0, 8);

    boneParent[0] = -1;
    for (let b = 1; b <= 5; b++) boneParent[b] = b - 1;
    boneParent[6] = 5; boneParent[7] = 6; boneParent[8] = 7;
    boneParent[9] = 7; boneParent[10] = 7; boneParent[11] = 7;
    boneParent[12] = 5; boneParent[13] = 12; boneParent[14] = 13; boneParent[15] = 14;
    for (let f = 0; f < 5; f++) {
      const base = 16 + f * 3;
      boneParent[base] = 15; boneParent[base + 1] = base; boneParent[base + 2] = base + 1;
    }
    boneParent[31] = 13; boneParent[32] = 14; boneParent[33] = 4;
    boneParent[34] = 5; boneParent[35] = 34; boneParent[36] = 35; boneParent[37] = 36;
    for (let f = 0; f < 5; f++) {
      const base = 38 + f * 3;
      boneParent[base] = 37; boneParent[base + 1] = base; boneParent[base + 2] = base + 1;
    }
    boneParent[53] = 35; boneParent[54] = 36; boneParent[55] = 33;
    boneParent[56] = 0; boneParent[57] = 56; boneParent[58] = 57; boneParent[59] = 58;
    boneParent[60] = 0; boneParent[61] = 60; boneParent[62] = 61; boneParent[63] = 62;

    for (let r = 0; r < SCENE_NUM_RIGS; r++) {
      const rootTransform = new Float32Array(16);
      rootTransform[0] = 1.0; rootTransform[5] = 1.0; rootTransform[10] = 1.0; rootTransform[15] = 1.0;
      rootTransform[12] = f32(f32((r & 15) - 7.5) * f32(4.0));
      rootTransform[13] = 0.0;
      rootTransform[14] = f32(f32((r >>> 4) - 7.5) * f32(4.0));

      const bones = new Array(SCENE_BONES_PER_RIG);
      const inverseBindMatrices = new Float32Array(SCENE_BONES_PER_RIG * 16);
      const restWX = new Float32Array(SCENE_BONES_PER_RIG);
      const restWY = new Float32Array(SCENE_BONES_PER_RIG);
      const restWZ = new Float32Array(SCENE_BONES_PER_RIG);

      for (let b = 0; b < SCENE_BONES_PER_RIG; b++) {
        const lx = f32(f32(rngF32() - f32(0.5)) * f32(0.30));
        const ly = f32(f32(0.12) + f32(rngF32() * f32(0.22)));
        const lz = f32(f32(rngF32() - f32(0.5)) * f32(0.20));
        const freq = f32(f32(0.8) + f32(rngF32() * f32(2.4)));
        const ph   = f32(rngF32() * f32(6.28318531));

        const p = boneParent[b];
        if (p < 0) {
          restWX[b] = f32(rootTransform[12] + lx);
          restWY[b] = f32(rootTransform[13] + ly);
          restWZ[b] = f32(rootTransform[14] + lz);
        } else {
          restWX[b] = f32(restWX[p] + lx);
          restWY[b] = f32(restWY[p] + ly);
          restWZ[b] = f32(restWZ[p] + lz);
        }

        const io = b * 16;
        inverseBindMatrices[io + 0]  = 1.0;
        inverseBindMatrices[io + 5]  = 1.0;
        inverseBindMatrices[io + 10] = 1.0;
        inverseBindMatrices[io + 12] = f32(-restWX[b]);
        inverseBindMatrices[io + 13] = f32(-restWY[b]);
        inverseBindMatrices[io + 14] = f32(-restWZ[b]);
        inverseBindMatrices[io + 15] = 1.0;

        bones[b] = { parent: p, restTX: lx, restTY: ly, restTZ: lz, freq, phase: ph };
      }

      rigs[r] = { rootTransform, bones, inverseBindMatrices };
    }
  }

  function kernel1BvhCull(frameIdx) {
    const t = f32(f32(frameIdx) * f32(0.016666668));
    const s1 = gosxSinf(f32(t * f32(1.70)));
    const c1 = gosxCosf(f32(t * f32(1.70)));
    const s2 = gosxSinf(f32(t * f32(2.30)));
    const c2 = gosxCosf(f32(t * f32(2.30)));

    /* Build camera View-Projection + Gribb-Hartmann planes */
    const angle = f32(f32(t * f32(0.35)) + f32(0.40));
    const ex = f32(f32(84.0) * gosxCosf(angle));
    const ey = f32(f32(26.0) + f32(f32(10.0) * gosxSinf(f32(t * f32(0.50)))));
    const ez = f32(f32(84.0) * gosxSinf(angle));

    let fx = f32(-ex), fy = f32(-ey), fz = f32(-ez);
    const fsq = f32(f32(f32(fx * fx) + f32(fy * fy)) + f32(fz * fz));
    const flen = f32(1.0 / f32(Math.sqrt(fsq)));
    fx = f32(fx * flen); fy = f32(fy * flen); fz = f32(fz * flen);

    let sx = f32(-fz), sy = 0.0, sz = fx;
    const ssq = f32(f32(sx * sx) + f32(sz * sz));
    const slen = f32(1.0 / f32(Math.sqrt(ssq)));
    sx = f32(sx * slen); sz = f32(sz * slen);

    const ux = f32(f32(sy * fz) - f32(sz * fy));
    const uy = f32(f32(sz * fx) - f32(sx * fz));
    const uz = f32(f32(sx * fy) - f32(sy * fx));

    const view = new Float32Array(16);
    view[0] = sx; view[4] = sy; view[8]  = sz; view[12] = f32(-f32(f32(f32(sx * ex) + f32(sy * ey)) + f32(sz * ez)));
    view[1] = ux; view[5] = uy; view[9]  = uz; view[13] = f32(-f32(f32(f32(ux * ex) + f32(uy * ey)) + f32(uz * ez)));
    view[2] = f32(-fx); view[6] = f32(-fy); view[10] = f32(-fz); view[14] = f32(f32(f32(fx * ex) + f32(fy * ey)) + f32(fz * ez));
    view[15] = 1.0;

    const proj = new Float32Array(16);
    const focal = f32(1.7320508), aspect = f32(1.7777778), nearZ = f32(1.0), farZ = f32(320.0);
    proj[0]  = f32(focal / aspect);
    proj[5]  = focal;
    proj[10] = f32(farZ / f32(nearZ - farZ));
    proj[11] = f32(-1.0);
    proj[14] = f32(f32(nearZ * farZ) / f32(nearZ - farZ));

    const vp = sceneMat4Multiply(proj, view);
    const planes = extractFrustumPlanesJS(vp);

    /* Update leaf AABBs in BVH [16384..32767] */
    const leafBase = SCENE_NUM_INSTANCES * 8;
    for (let i = 0; i < SCENE_NUM_INSTANCES; i++) {
      const inst = instances[i];
      const ph = inst.phase;
      const oma = f32(1.0 - ph);
      const osc1 = f32(f32(s1 * ph) + f32(c1 * oma));
      const osc2 = f32(f32(s2 * oma) - f32(c2 * ph));
      const cx = f32(inst.baseX + f32(osc1 * f32(2.25)));
      const cy = f32(inst.baseY + f32(osc2 * f32(1.50)));
      const cz = f32(inst.baseZ + f32(f32(osc1 - osc2) * f32(1.75)));
      inst.cx = cx; inst.cy = cy; inst.cz = cz; inst.osc = osc1;

      const no = leafBase + i * 8;
      bvhNodes[no + 0] = f32(cx - inst.halfX);
      bvhNodes[no + 1] = f32(cy - inst.halfY);
      bvhNodes[no + 2] = f32(cz - inst.halfZ);
      bvhNodes[no + 3] = i;
      bvhNodes[no + 4] = f32(cx + inst.halfX);
      bvhNodes[no + 5] = f32(cy + inst.halfY);
      bvhNodes[no + 6] = f32(cz + inst.halfZ);
      bvhNodes[no + 7] = 1.0;
    }

    /* Bottom-up refit across 16,383 interior BVH nodes */
    for (let n = SCENE_NUM_INSTANCES - 1; n >= 1; n--) {
      const lo = (2 * n) * 8;
      const ro = (2 * n + 1) * 8;
      const dst = n * 8;
      for (let k = 0; k < 4; k++) {
        const a = bvhNodes[lo + k], b = bvhNodes[ro + k];
        bvhNodes[dst + k] = a < b ? a : b;
        const c = bvhNodes[lo + 4 + k], d = bvhNodes[ro + 4 + k];
        bvhNodes[dst + 4 + k] = c > d ? c : d;
      }
    }

    stats.worldMin[0] = bvhNodes[8]; stats.worldMin[1] = bvhNodes[9]; stats.worldMin[2] = bvhNodes[10];
    stats.worldMax[0] = bvhNodes[12]; stats.worldMax[1] = bvhNodes[13]; stats.worldMax[2] = bvhNodes[14];

    /* 6-plane frustum visibility bitset + visible object compaction */
    const r2x = view[2], r2y = view[6], r2z = view[10], r2w = view[14];
    visibleObjects = [];
    visBits.fill(0);
    let visCount = 0;

    for (let i = 0; i < SCENE_NUM_INSTANCES; i++) {
      const inst = instances[i];
      const cx = inst.cx, cy = inst.cy, cz = inst.cz;
      const hx = inst.halfX, hy = inst.halfY, hz = inst.halfZ;
      inst.depth = f32(-f32(f32(f32(f32(r2x * cx) + f32(r2y * cy)) + f32(r2z * cz)) + r2w));

      let minD = Infinity;
      for (let p = 0; p < 6; p++) {
        const pl = planes[p];
        const dc = f32(f32(f32(f32(pl[0] * cx) + f32(pl[1] * cy)) + f32(pl[2] * cz)) + pl[3]);
        const de = f32(f32(f32(Math.abs(pl[0]) * hx) + f32(Math.abs(pl[1]) * hy)) + f32(Math.abs(pl[2]) * hz));
        const d = f32(dc + de);
        if (d < minD) minD = d;
      }
      if (minD >= 0.0) {
        visBits[i >>> 5] = (visBits[i >>> 5] | (1 << (i & 31))) >>> 0;
        visibleIds[visCount++] = i;
        visibleObjects.push(inst);
      }
    }
    stats.visibleCount = visCount;
    return visCount;
  }

  function kernel2SkeletalSkin(frameIdx) {
    const t = f32(f32(frameIdx) * f32(0.016666668));
    const sAnim = gosxSinf(f32(t * f32(2.10)));
    const cAnim = gosxCosf(f32(t * f32(2.10)));

    /* GoSX animation.ts:31-130 — walk node hierarchy with Map<bone, Float32Array(16)> */
    for (let r = 0; r < SCENE_NUM_RIGS; r++) {
      const rig = rigs[r];
      const bones = rig.bones;
      const ibms = rig.inverseBindMatrices;
      const baseJ = r * SCENE_BONES_PER_RIG;
      nodeTransforms.clear();

      for (let b = 0; b < SCENE_BONES_PER_RIG; b++) {
        const bone = bones[b];
        const ph = bone.phase, fr = bone.freq;
        const wa = f32(f32(sAnim * f32(f32(0.28) * fr)) + f32(cAnim * f32(f32(f32(0.06) * ph) - f32(0.18))));
        const wb = f32(f32(cAnim * f32(f32(0.22) * fr)) - f32(sAnim * f32(f32(f32(0.05) * ph) - f32(0.15))));
        const wc = f32(f32(wa - wb) * f32(0.50));

        let qx = f32(wa * f32(0.35));
        let qy = f32(wb * f32(0.40));
        let qz = f32(wc * f32(0.30));
        let qw = f32(1.0);
        const qsq = f32(f32(f32(f32(qx * qx) + f32(qy * qy)) + f32(qz * qz)) + f32(qw * qw));
        const invLen = f32(1.0 / f32(Math.sqrt(qsq)));
        qx = f32(qx * invLen); qy = f32(qy * invLen); qz = f32(qz * invLen); qw = f32(qw * invLen);

        const sx = f32(1.0 + f32(wa * f32(0.05)));
        const sy = f32(1.0 + f32(wb * f32(0.05)));
        const sz = f32(1.0 - f32(wc * f32(0.05)));

        const tx = f32(bone.restTX + f32(wa * f32(0.015)));
        const ty = f32(bone.restTY + f32(wb * f32(0.010)));
        const tz = f32(bone.restTZ + f32(wc * f32(0.015)));

        const local = sceneTRSToMat4(tx, ty, tz, qx, qy, qz, qw, sx, sy, sz);
        const parentWorld = bone.parent < 0 ? rig.rootTransform : nodeTransforms.get(bone.parent);
        const world = sceneMat4Multiply(parentWorld, local);
        nodeTransforms.set(b, world);

        const j = baseJ + b;
        const so = j * 16;
        sceneMat4MultiplyInto(skinMats, so, world, ibms, b * 16);

        /* Cofactor normal matrix pack (11-scene-math.ts:386) */
        const m00 = skinMats[so], m10 = skinMats[so + 1], m20 = skinMats[so + 2];
        const m01 = skinMats[so + 4], m11 = skinMats[so + 5], m21 = skinMats[so + 6];
        const m02 = skinMats[so + 8], m12 = skinMats[so + 9], m22 = skinMats[so + 10];

        const c00 = f32(f32(m11 * m22) - f32(m21 * m12));
        const c10 = f32(f32(m21 * m02) - f32(m01 * m22));
        const c20 = f32(f32(m01 * m12) - f32(m11 * m02));

        const c01 = f32(f32(m12 * m20) - f32(m22 * m10));
        const c11 = f32(f32(m22 * m00) - f32(m02 * m20));
        const c21 = f32(f32(m02 * m10) - f32(m12 * m00));

        const c02 = f32(f32(m10 * m21) - f32(m20 * m11));
        const c12 = f32(f32(m20 * m01) - f32(m00 * m21));
        const c22 = f32(f32(m00 * m11) - f32(m10 * m01));

        const det = f32(f32(f32(m00 * c00) + f32(m10 * c10)) + f32(m20 * c20));
        const invDet = f32(1.0 / det);

        const no = j * 12;
        normalMats[no + 0]  = f32(c00 * invDet);
        normalMats[no + 1]  = f32(c10 * invDet);
        normalMats[no + 2]  = f32(c20 * invDet);
        normalMats[no + 3]  = det;
        normalMats[no + 4]  = f32(c01 * invDet);
        normalMats[no + 5]  = f32(c11 * invDet);
        normalMats[no + 6]  = f32(c21 * invDet);
        normalMats[no + 7]  = 0.0;
        normalMats[no + 8]  = f32(c02 * invDet);
        normalMats[no + 9]  = f32(c12 * invDet);
        normalMats[no + 10] = f32(c22 * invDet);
        normalMats[no + 11] = 0.0;
      }
    }
  }

  function kernel3DrawSortPack() {
    const visCount = visibleObjects.length;
    /* GoSX 15-scene-draw-plan.ts:107-143 — create draw pass entry objects & Array.prototype.sort */
    const entries = new Array(visCount);
    for (let k = 0; k < visCount; k++) {
      const inst = visibleObjects[k];
      let d = inst.depth;
      if (d < 0.0) d = 0.0;
      if (d > 511.0) d = 511.0;
      const qdepth = Math.trunc(f32(d * f32(64.0))) >>> 0;
      const depthKey = inst.pass === 0 ? qdepth : (0xFFFFFF - qdepth);
      entries[k] = {
        inst,
        id: inst.id,
        pass: inst.pass,
        pipeline: inst.pipeline,
        material: inst.material,
        depthKey,
        mesh: inst.mesh,
      };
    }

    entries.sort(compareDrawEntries);

    let pipeSwitches = 0;
    let matSwitches  = 0;
    let prevPipe = -1;
    let prevMat  = -1;

    for (let k = 0; k < visCount; k++) {
      const e = entries[k];
      const inst = e.inst;
      if (e.pipeline !== prevPipe) {
        pipeSwitches++;
        prevPipe = e.pipeline;
        prevMat = -1;
      }
      if (e.material !== prevMat) {
        matSwitches++;
        prevMat = e.material;
      }

      const u = f32(inst.osc * f32(0.5));
      const u2 = f32(u * u);
      const invD = f32(1.0 / f32(1.0 + u2));
      const cY = f32(f32(1.0 - u2) * invD);
      const sY = f32(f32(f32(2.0) * u) * invD);

      const hx = inst.halfX, hy = inst.halfY, hz = inst.halfZ;
      const ihx = inst.invHX, ihy = inst.invHY, ihz = inst.invHZ;
      const matObj = materials[e.material];

      const so = k * SCENE_UNIFORM_FLOATS;
      uniformArena[so + 0]  = f32(cY * hx);  uniformArena[so + 1]  = 0.0; uniformArena[so + 2]  = f32(f32(-sY) * hx);  uniformArena[so + 3]  = 0.0;
      uniformArena[so + 4]  = 0.0;           uniformArena[so + 5]  = hy;  uniformArena[so + 6]  = 0.0;                 uniformArena[so + 7]  = 0.0;
      uniformArena[so + 8]  = f32(sY * hz);  uniformArena[so + 9]  = 0.0; uniformArena[so + 10] = f32(cY * hz);        uniformArena[so + 11] = 0.0;
      uniformArena[so + 12] = inst.cx;       uniformArena[so + 13] = inst.cy; uniformArena[so + 14] = inst.cz;         uniformArena[so + 15] = 1.0;

      uniformArena[so + 16] = f32(cY * ihx); uniformArena[so + 17] = 0.0; uniformArena[so + 18] = f32(f32(-sY) * ihx); uniformArena[so + 19] = f32(f32(hx * hy) * hz);
      uniformArena[so + 20] = 0.0;           uniformArena[so + 21] = ihy; uniformArena[so + 22] = 0.0;                 uniformArena[so + 23] = 0.0;
      uniformArena[so + 24] = f32(sY * ihz); uniformArena[so + 25] = 0.0; uniformArena[so + 26] = f32(cY * ihz);       uniformArena[so + 27] = 0.0;

      uniformArena[so + 28] = matObj.roughness;
      uniformArena[so + 29] = matObj.metalness;
      uniformArena[so + 30] = matObj.opacity;
      uniformArena[so + 31] = inst.depth;

      const co = k * 4;
      drawCmds[co + 0] = e.id;
      drawCmds[co + 1] = k * 128;
      drawCmds[co + 2] = ((e.pipeline << 16) | e.material) >>> 0;
      drawCmds[co + 3] = e.pass;
    }

    stats.pipelineSwitches = pipeSwitches;
    stats.materialSwitches = matSwitches;
    return visCount;
  }

  function stepFrame(frameIdx) {
    kernel1BvhCull(frameIdx);
    kernel2SkeletalSkin(frameIdx);
    return kernel3DrawSortPack();
  }

  return {
    init,
    kernel1BvhCull,
    kernel2SkeletalSkin,
    kernel3DrawSortPack,
    stepFrame,
    stats,
    bvhNodes,
    visBits,
    visibleIds,
    skinMats,
    normalMats,
    uniformArena,
    drawCmds,
  };
}
