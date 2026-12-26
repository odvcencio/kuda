/*
 * scene_baseline_flat.mjs — Control Baseline A2: Hand-Tuned Zero-Alloc Flat Float32Array JS
 *
 * Eliminates all per-frame JS object/Map/Array.sort allocations using pre-allocated SoA
 * Float32Arrays and a two-word 32-bit x 8-pass LSD Radix Sort in JS, isolating V8's pure
 * scalar Float32 ceiling against freestanding wasm32+simd128 and ftlc -O3 native SIMD.
 */

const f32 = Math.fround;
import {
  SCENE_NUM_INSTANCES,
  SCENE_NUM_BVH_NODES,
  SCENE_VIS_WORDS,
  SCENE_NUM_RIGS,
  SCENE_BONES_PER_RIG,
  SCENE_NUM_JOINTS,
  SCENE_NUM_MATERIALS,
  SCENE_UNIFORM_FLOATS,
} from "./scene_baseline_gosx.mjs";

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

function mat4MulOffset(out, outOff, a, aOff, b, bOff) {
  const a0 = a[aOff], a1 = a[aOff + 1], a2 = a[aOff + 2], a3 = a[aOff + 3];
  const a4 = a[aOff + 4], a5 = a[aOff + 5], a6 = a[aOff + 6], a7 = a[aOff + 7];
  const a8 = a[aOff + 8], a9 = a[aOff + 9], a10 = a[aOff + 10], a11 = a[aOff + 11];
  const a12 = a[aOff + 12], a13 = a[aOff + 13], a14 = a[aOff + 14], a15 = a[aOff + 15];

  for (let col = 0; col < 4; col++) {
    const bo = bOff + col * 4;
    const b0 = b[bo], b1 = b[bo + 1], b2 = b[bo + 2], b3 = b[bo + 3];
    const oo = outOff + col * 4;
    out[oo + 0] = f32(f32(f32(a0 * b0) + f32(a4 * b1)) + f32(f32(a8 * b2) + f32(a12 * b3)));
    out[oo + 1] = f32(f32(f32(a1 * b0) + f32(a5 * b1)) + f32(f32(a9 * b2) + f32(a13 * b3)));
    out[oo + 2] = f32(f32(f32(a2 * b0) + f32(a6 * b1)) + f32(f32(a10 * b2) + f32(a14 * b3)));
    out[oo + 3] = f32(f32(f32(a3 * b0) + f32(a7 * b1)) + f32(f32(a11 * b2) + f32(a15 * b3)));
  }
}

export function createFlatZeroAllocJSEngine() {
  const matRough = new Float32Array(SCENE_NUM_MATERIALS);
  const matMetal = new Float32Array(SCENE_NUM_MATERIALS);
  const matOpac  = new Float32Array(SCENE_NUM_MATERIALS);

  const instBaseX = new Float32Array(SCENE_NUM_INSTANCES);
  const instBaseY = new Float32Array(SCENE_NUM_INSTANCES);
  const instBaseZ = new Float32Array(SCENE_NUM_INSTANCES);
  const instHalfX = new Float32Array(SCENE_NUM_INSTANCES);
  const instHalfY = new Float32Array(SCENE_NUM_INSTANCES);
  const instHalfZ = new Float32Array(SCENE_NUM_INSTANCES);
  const instInvHX = new Float32Array(SCENE_NUM_INSTANCES);
  const instInvHY = new Float32Array(SCENE_NUM_INSTANCES);
  const instInvHZ = new Float32Array(SCENE_NUM_INSTANCES);
  const instPhase = new Float32Array(SCENE_NUM_INSTANCES);
  const instPass  = new Uint8Array(SCENE_NUM_INSTANCES);
  const instPipe  = new Uint8Array(SCENE_NUM_INSTANCES);
  const instMat   = new Uint8Array(SCENE_NUM_INSTANCES);
  const instMesh  = new Uint16Array(SCENE_NUM_INSTANCES);

  const curCX = new Float32Array(SCENE_NUM_INSTANCES);
  const curCY = new Float32Array(SCENE_NUM_INSTANCES);
  const curCZ = new Float32Array(SCENE_NUM_INSTANCES);
  const curOsc = new Float32Array(SCENE_NUM_INSTANCES);
  const instDepth = new Float32Array(SCENE_NUM_INSTANCES);

  const bvhNodes   = new Float32Array(SCENE_NUM_BVH_NODES * 8);
  const visBits    = new Uint32Array(SCENE_VIS_WORDS);
  const visibleIds = new Uint32Array(SCENE_NUM_INSTANCES);

  const viewScratch   = new Float32Array(16);
  const projScratch   = new Float32Array(16);
  const vpScratch     = new Float32Array(16);
  const planesScratch = new Float32Array(24);
  const absPlanesScratch = new Float32Array(24);

  const boneParent  = new Int32Array(SCENE_BONES_PER_RIG);
  const jointRestTX = new Float32Array(SCENE_NUM_JOINTS);
  const jointRestTY = new Float32Array(SCENE_NUM_JOINTS);
  const jointRestTZ = new Float32Array(SCENE_NUM_JOINTS);
  const jointFreq   = new Float32Array(SCENE_NUM_JOINTS);
  const jointPhase  = new Float32Array(SCENE_NUM_JOINTS);
  const rigRoots    = new Float32Array(SCENE_NUM_RIGS * 16);
  const invBindMats = new Float32Array(SCENE_NUM_JOINTS * 16);
  const localMats   = new Float32Array(SCENE_NUM_JOINTS * 16);
  const worldScratch = new Float32Array(SCENE_BONES_PER_RIG * 16);

  const skinMats   = new Float32Array(SCENE_NUM_JOINTS * 16);
  const normalMats = new Float32Array(SCENE_NUM_JOINTS * 12);

  /* Split 64-bit keys into lo32/hi32 Uint32Arrays for zero-BigInt allocation radix sort */
  const keysLoA = new Uint32Array(SCENE_NUM_INSTANCES);
  const keysHiA = new Uint32Array(SCENE_NUM_INSTANCES);
  const keysLoB = new Uint32Array(SCENE_NUM_INSTANCES);
  const keysHiB = new Uint32Array(SCENE_NUM_INSTANCES);
  const radixHist = new Uint32Array(8 * 256);

  const uniformArena = new Float32Array(SCENE_NUM_INSTANCES * SCENE_UNIFORM_FLOATS);
  const drawCmds     = new Uint32Array(SCENE_NUM_INSTANCES * 4);

  const stats = {
    visibleCount: 0,
    pipelineSwitches: 0,
    materialSwitches: 0,
    worldMin: new Float32Array(4),
    worldMax: new Float32Array(4),
  };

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
      const rf = rngF32(), mf = rngF32(), of = rngF32();
      matRough[m] = f32(f32(0.08) + f32(f32(0.88) * rf));
      matMetal[m] = (m & 3) === 0 ? f32(f32(0.7) + f32(f32(0.3) * mf)) : f32(f32(0.05) * mf);
      matOpac[m]  = m >= 52 ? f32(f32(0.35) + f32(f32(0.55) * of)) : f32(1.0);
    }

    for (let i = 0; i < SCENE_NUM_INSTANCES; i++) {
      const gx = i & 31, gy = (i >>> 5) & 15, gz = (i >>> 9) & 31;
      const jx = f32(rngF32() - f32(0.5));
      const jy = f32(rngF32() - f32(0.5));
      const jz = f32(rngF32() - f32(0.5));
      instBaseX[i] = f32(f32(f32(gx - 15.5) * f32(6.0)) + f32(jx * f32(3.5)));
      instBaseY[i] = f32(f32(f32(gy - 7.5) * f32(4.0)) + f32(jy * f32(2.5)));
      instBaseZ[i] = f32(f32(f32(gz - 15.5) * f32(6.0)) + f32(jz * f32(3.5)));
      const hx = f32(f32(0.45) + f32(rngF32() * f32(1.35)));
      const hy = f32(f32(0.45) + f32(rngF32() * f32(1.65)));
      const hz = f32(f32(0.45) + f32(rngF32() * f32(1.35)));
      instHalfX[i] = hx; instHalfY[i] = hy; instHalfZ[i] = hz;
      instInvHX[i] = f32(1.0 / hx); instInvHY[i] = f32(1.0 / hy); instInvHZ[i] = f32(1.0 / hz);
      instPhase[i] = rngF32();
      const mat = rngNext() & 63;
      instMat[i]  = mat;
      instPipe[i] = (mat >>> 3) & 7;
      instPass[i] = mat >= 58 ? 2 : (mat >= 52 ? 1 : 0);
      instMesh[i] = rngNext() & 255;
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

    const restWX = new Float32Array(SCENE_BONES_PER_RIG);
    const restWY = new Float32Array(SCENE_BONES_PER_RIG);
    const restWZ = new Float32Array(SCENE_BONES_PER_RIG);

    for (let r = 0; r < SCENE_NUM_RIGS; r++) {
      const ro = r * 16;
      rigRoots.fill(0, ro, ro + 16);
      rigRoots[ro] = 1.0; rigRoots[ro + 5] = 1.0; rigRoots[ro + 10] = 1.0; rigRoots[ro + 15] = 1.0;
      rigRoots[ro + 12] = f32(f32((r & 15) - 7.5) * f32(4.0));
      rigRoots[ro + 14] = f32(f32((r >>> 4) - 7.5) * f32(4.0));

      for (let b = 0; b < SCENE_BONES_PER_RIG; b++) {
        const j = r * SCENE_BONES_PER_RIG + b;
        const lx = f32(f32(rngF32() - f32(0.5)) * f32(0.30));
        const ly = f32(f32(0.12) + f32(rngF32() * f32(0.22)));
        const lz = f32(f32(rngF32() - f32(0.5)) * f32(0.20));
        jointRestTX[j] = lx; jointRestTY[j] = ly; jointRestTZ[j] = lz;
        jointFreq[j]  = f32(f32(0.8) + f32(rngF32() * f32(2.4)));
        jointPhase[j] = f32(rngF32() * f32(6.28318531));

        const p = boneParent[b];
        if (p < 0) {
          restWX[b] = f32(rigRoots[ro + 12] + lx);
          restWY[b] = f32(rigRoots[ro + 13] + ly);
          restWZ[b] = f32(rigRoots[ro + 14] + lz);
        } else {
          restWX[b] = f32(restWX[p] + lx);
          restWY[b] = f32(restWY[p] + ly);
          restWZ[b] = f32(restWZ[p] + lz);
        }

        const io = j * 16;
        invBindMats.fill(0, io, io + 16);
        invBindMats[io] = 1.0; invBindMats[io + 5] = 1.0; invBindMats[io + 10] = 1.0;
        invBindMats[io + 12] = f32(-restWX[b]);
        invBindMats[io + 13] = f32(-restWY[b]);
        invBindMats[io + 14] = f32(-restWZ[b]);
        invBindMats[io + 15] = 1.0;
      }
    }
  }

  function kernel1BvhCull(frameIdx) {
    const t = f32(f32(frameIdx) * f32(0.016666668));
    const s1 = gosxSinf(f32(t * f32(1.70)));
    const c1 = gosxCosf(f32(t * f32(1.70)));
    const s2 = gosxSinf(f32(t * f32(2.30)));
    const c2 = gosxCosf(f32(t * f32(2.30)));

    const angle = f32(f32(t * f32(0.35)) + f32(0.40));
    const ex = f32(f32(84.0) * gosxCosf(angle));
    const ey = f32(f32(26.0) + f32(f32(10.0) * gosxSinf(f32(t * f32(0.50)))));
    const ez = f32(f32(84.0) * gosxSinf(angle));

    let fx = f32(-ex), fy = f32(-ey), fz = f32(-ez);
    const flen = f32(1.0 / f32(Math.sqrt(f32(f32(f32(fx * fx) + f32(fy * fy)) + f32(fz * fz)))));
    fx = f32(fx * flen); fy = f32(fy * flen); fz = f32(fz * flen);

    let sx = f32(-fz), sz = fx;
    const slen = f32(1.0 / f32(Math.sqrt(f32(f32(sx * sx) + f32(sz * sz)))));
    sx = f32(sx * slen); sz = f32(sz * slen);

    const ux = f32(-f32(sz * fy));
    const uy = f32(f32(sz * fx) - f32(sx * fz));
    const uz = f32(sx * fy);

    viewScratch[0] = sx; viewScratch[4] = 0.0; viewScratch[8] = sz;
    viewScratch[12] = f32(-f32(f32(sx * ex) + f32(sz * ez)));
    viewScratch[1] = ux; viewScratch[5] = uy; viewScratch[9] = uz;
    viewScratch[13] = f32(-f32(f32(f32(ux * ex) + f32(uy * ey)) + f32(uz * ez)));
    viewScratch[2] = f32(-fx); viewScratch[6] = f32(-fy); viewScratch[10] = f32(-fz);
    viewScratch[14] = f32(f32(f32(fx * ex) + f32(fy * ey)) + f32(fz * ez));
    viewScratch[3] = 0.0; viewScratch[7] = 0.0; viewScratch[11] = 0.0; viewScratch[15] = 1.0;

    projScratch.fill(0);
    projScratch[0] = f32(f32(1.7320508) / f32(1.7777778));
    projScratch[5] = f32(1.7320508);
    projScratch[10] = f32(f32(320.0) / f32(-319.0));
    projScratch[11] = f32(-1.0);
    projScratch[14] = f32(f32(320.0) / f32(-319.0));

    mat4MulOffset(vpScratch, 0, projScratch, 0, viewScratch, 0);

    const r0x = vpScratch[0], r0y = vpScratch[4], r0z = vpScratch[8],  r0w = vpScratch[12];
    const r1x = vpScratch[1], r1y = vpScratch[5], r1z = vpScratch[9],  r1w = vpScratch[13];
    const r2x = vpScratch[2], r2y = vpScratch[6], r2z = vpScratch[10], r2w = vpScratch[14];
    const r3x = vpScratch[3], r3y = vpScratch[7], r3z = vpScratch[11], r3w = vpScratch[15];

    const setPlane = (idx, nx, ny, nz, nw) => {
      const invL = f32(1.0 / f32(Math.sqrt(f32(f32(f32(nx * nx) + f32(ny * ny)) + f32(nz * nz)))));
      const px = f32(nx * invL), py = f32(ny * invL), pz = f32(nz * invL), pw = f32(nw * invL);
      const o = idx * 4;
      planesScratch[o] = px; planesScratch[o + 1] = py; planesScratch[o + 2] = pz; planesScratch[o + 3] = pw;
      absPlanesScratch[o] = Math.abs(px); absPlanesScratch[o + 1] = Math.abs(py); absPlanesScratch[o + 2] = Math.abs(pz);
    };
    setPlane(0, f32(r3x + r0x), f32(r3y + r0y), f32(r3z + r0z), f32(r3w + r0w));
    setPlane(1, f32(r3x - r0x), f32(r3y - r0y), f32(r3z - r0z), f32(r3w - r0w));
    setPlane(2, f32(r3x + r1x), f32(r3y + r1y), f32(r3z + r1z), f32(r3w + r1w));
    setPlane(3, f32(r3x - r1x), f32(r3y - r1y), f32(r3z - r1z), f32(r3w - r1w));
    setPlane(4, r2x, r2y, r2z, r2w);
    setPlane(5, f32(r3x - r2x), f32(r3y - r2y), f32(r3z - r2z), f32(r3w - r2w));

    const leafBase = SCENE_NUM_INSTANCES * 8;
    for (let i = 0; i < SCENE_NUM_INSTANCES; i++) {
      const ph = instPhase[i];
      const oma = f32(1.0 - ph);
      const osc1 = f32(f32(s1 * ph) + f32(c1 * oma));
      const osc2 = f32(f32(s2 * oma) - f32(c2 * ph));
      const cx = f32(instBaseX[i] + f32(osc1 * f32(2.25)));
      const cy = f32(instBaseY[i] + f32(osc2 * f32(1.50)));
      const cz = f32(instBaseZ[i] + f32(f32(osc1 - osc2) * f32(1.75)));
      const hx = instHalfX[i], hy = instHalfY[i], hz = instHalfZ[i];
      curCX[i] = cx; curCY[i] = cy; curCZ[i] = cz; curOsc[i] = osc1;
      const no = leafBase + i * 8;
      bvhNodes[no] = f32(cx - hx); bvhNodes[no + 1] = f32(cy - hy); bvhNodes[no + 2] = f32(cz - hz); bvhNodes[no + 3] = i;
      bvhNodes[no + 4] = f32(cx + hx); bvhNodes[no + 5] = f32(cy + hy); bvhNodes[no + 6] = f32(cz + hz); bvhNodes[no + 7] = 1.0;
    }

    for (let n = SCENE_NUM_INSTANCES - 1; n >= 1; n--) {
      const lo = (2 * n) * 8, ro = (2 * n + 1) * 8, dst = n * 8;
      bvhNodes[dst]     = bvhNodes[lo]     < bvhNodes[ro]     ? bvhNodes[lo]     : bvhNodes[ro];
      bvhNodes[dst + 1] = bvhNodes[lo + 1] < bvhNodes[ro + 1] ? bvhNodes[lo + 1] : bvhNodes[ro + 1];
      bvhNodes[dst + 2] = bvhNodes[lo + 2] < bvhNodes[ro + 2] ? bvhNodes[lo + 2] : bvhNodes[ro + 2];
      bvhNodes[dst + 3] = bvhNodes[lo + 3] < bvhNodes[ro + 3] ? bvhNodes[lo + 3] : bvhNodes[ro + 3];
      bvhNodes[dst + 4] = bvhNodes[lo + 4] > bvhNodes[ro + 4] ? bvhNodes[lo + 4] : bvhNodes[ro + 4];
      bvhNodes[dst + 5] = bvhNodes[lo + 5] > bvhNodes[ro + 5] ? bvhNodes[lo + 5] : bvhNodes[ro + 5];
      bvhNodes[dst + 6] = bvhNodes[lo + 6] > bvhNodes[ro + 6] ? bvhNodes[lo + 6] : bvhNodes[ro + 6];
      bvhNodes[dst + 7] = bvhNodes[lo + 7] > bvhNodes[ro + 7] ? bvhNodes[lo + 7] : bvhNodes[ro + 7];
    }

    stats.worldMin[0] = bvhNodes[8]; stats.worldMin[1] = bvhNodes[9]; stats.worldMin[2] = bvhNodes[10];
    stats.worldMax[0] = bvhNodes[12]; stats.worldMax[1] = bvhNodes[13]; stats.worldMax[2] = bvhNodes[14];

    const vr2x = viewScratch[2], vr2y = viewScratch[6], vr2z = viewScratch[10], vr2w = viewScratch[14];
    visBits.fill(0);
    let visCount = 0;
    for (let i = 0; i < SCENE_NUM_INSTANCES; i++) {
      const cx = curCX[i], cy = curCY[i], cz = curCZ[i];
      const hx = instHalfX[i], hy = instHalfY[i], hz = instHalfZ[i];
      instDepth[i] = f32(-f32(f32(f32(f32(vr2x * cx) + f32(vr2y * cy)) + f32(vr2z * cz)) + vr2w));

      let ok = true;
      for (let p = 0; p < 6; p++) {
        const po = p * 4;
        const dc = f32(f32(f32(f32(planesScratch[po] * cx) + f32(planesScratch[po + 1] * cy)) + f32(planesScratch[po + 2] * cz)) + planesScratch[po + 3]);
        const de = f32(f32(f32(absPlanesScratch[po] * hx) + f32(absPlanesScratch[po + 1] * hy)) + f32(absPlanesScratch[po + 2] * hz));
        if (f32(dc + de) < 0.0) { ok = false; break; }
      }
      if (ok) {
        visBits[i >>> 5] = (visBits[i >>> 5] | (1 << (i & 31))) >>> 0;
        visibleIds[visCount++] = i;
      }
    }
    stats.visibleCount = visCount;
    return visCount;
  }

  function kernel2SkeletalSkin(frameIdx) {
    const t = f32(f32(frameIdx) * f32(0.016666668));
    const sAnim = gosxSinf(f32(t * f32(2.10)));
    const cAnim = gosxCosf(f32(t * f32(2.10)));

    for (let j = 0; j < SCENE_NUM_JOINTS; j++) {
      const ph = jointPhase[j], fr = jointFreq[j];
      const wa = f32(f32(sAnim * f32(f32(0.28) * fr)) + f32(cAnim * f32(f32(f32(0.06) * ph) - f32(0.18))));
      const wb = f32(f32(cAnim * f32(f32(0.22) * fr)) - f32(sAnim * f32(f32(f32(0.05) * ph) - f32(0.15))));
      const wc = f32(f32(wa - wb) * f32(0.50));

      let qx = f32(wa * f32(0.35)), qy = f32(wb * f32(0.40)), qz = f32(wc * f32(0.30)), qw = 1.0;
      const invLen = f32(1.0 / f32(Math.sqrt(f32(f32(f32(f32(qx * qx) + f32(qy * qy)) + f32(qz * qz)) + 1.0))));
      qx = f32(qx * invLen); qy = f32(qy * invLen); qz = f32(qz * invLen); qw = f32(qw * invLen);

      const sx = f32(1.0 + f32(wa * f32(0.05)));
      const sy = f32(1.0 + f32(wb * f32(0.05)));
      const sz = f32(1.0 - f32(wc * f32(0.05)));

      const x2 = f32(qx + qx), y2 = f32(qy + qy), z2 = f32(qz + qz);
      const xx = f32(qx * x2), xy = f32(qx * y2), xz = f32(qx * z2);
      const yy = f32(qy * y2), yz = f32(qy * z2), zz = f32(qz * z2);
      const wx = f32(qw * x2), wy = f32(qw * y2), wz = f32(qw * z2);

      const lo = j * 16;
      localMats[lo]     = f32(f32(1.0 - f32(yy + zz)) * sx);
      localMats[lo + 1] = f32(f32(xy + wz) * sx);
      localMats[lo + 2] = f32(f32(xz - wy) * sx);
      localMats[lo + 3] = 0.0;
      localMats[lo + 4] = f32(f32(xy - wz) * sy);
      localMats[lo + 5] = f32(f32(1.0 - f32(xx + zz)) * sy);
      localMats[lo + 6] = f32(f32(yz + wx) * sy);
      localMats[lo + 7] = 0.0;
      localMats[lo + 8] = f32(f32(xz + wy) * sz);
      localMats[lo + 9] = f32(f32(yz - wx) * sz);
      localMats[lo + 10] = f32(f32(1.0 - f32(xx + yy)) * sz);
      localMats[lo + 11] = 0.0;
      localMats[lo + 12] = f32(jointRestTX[j] + f32(wa * f32(0.015)));
      localMats[lo + 13] = f32(jointRestTY[j] + f32(wb * f32(0.010)));
      localMats[lo + 14] = f32(jointRestTZ[j] + f32(wc * f32(0.015)));
      localMats[lo + 15] = 1.0;
    }

    for (let r = 0; r < SCENE_NUM_RIGS; r++) {
      const baseJ = r * SCENE_BONES_PER_RIG;
      mat4MulOffset(worldScratch, 0, rigRoots, r * 16, localMats, baseJ * 16);
      mat4MulOffset(skinMats, baseJ * 16, worldScratch, 0, invBindMats, baseJ * 16);
      for (let b = 1; b < SCENE_BONES_PER_RIG; b++) {
        const p = boneParent[b];
        const j = baseJ + b;
        mat4MulOffset(worldScratch, b * 16, worldScratch, p * 16, localMats, j * 16);
        mat4MulOffset(skinMats, j * 16, worldScratch, b * 16, invBindMats, j * 16);
      }
    }

    for (let j = 0; j < SCENE_NUM_JOINTS; j++) {
      const so = j * 16;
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
      normalMats[no]     = f32(c00 * invDet); normalMats[no + 1] = f32(c10 * invDet); normalMats[no + 2]  = f32(c20 * invDet); normalMats[no + 3]  = det;
      normalMats[no + 4] = f32(c01 * invDet); normalMats[no + 5] = f32(c11 * invDet); normalMats[no + 6]  = f32(c21 * invDet); normalMats[no + 7]  = 0.0;
      normalMats[no + 8] = f32(c02 * invDet); normalMats[no + 9] = f32(c12 * invDet); normalMats[no + 10] = f32(c22 * invDet); normalMats[no + 11] = 0.0;
    }
  }

  function kernel3DrawSortPack() {
    const n = stats.visibleCount;
    radixHist.fill(0);
    for (let k = 0; k < n; k++) {
      const id = visibleIds[k];
      let d = instDepth[id];
      if (d < 0.0) d = 0.0;
      if (d > 511.0) d = 511.0;
      const qdepth = Math.trunc(f32(d * f32(64.0))) >>> 0;
      const pass = instPass[id];
      const depthKey = pass === 0 ? qdepth : ((0xFFFFFF - qdepth) >>> 0);
      const lo = (((depthKey & 0x3F) << 26) | (instMesh[id] << 14) | id) >>> 0;
      const hi = ((pass << 30) | (instPipe[id] << 26) | (instMat[id] << 18) | (depthKey >>> 6)) >>> 0;
      keysLoA[k] = lo;
      keysHiA[k] = hi;

      radixHist[0 * 256 + (lo & 0xFF)]++;
      radixHist[1 * 256 + ((lo >>> 8) & 0xFF)]++;
      radixHist[2 * 256 + ((lo >>> 16) & 0xFF)]++;
      radixHist[3 * 256 + (lo >>> 24)]++;
      radixHist[4 * 256 + (hi & 0xFF)]++;
      radixHist[5 * 256 + ((hi >>> 8) & 0xFF)]++;
      radixHist[6 * 256 + ((hi >>> 16) & 0xFF)]++;
      radixHist[7 * 256 + (hi >>> 24)]++;
    }

    let srcLo = keysLoA, srcHi = keysHiA, dstLo = keysLoB, dstHi = keysHiB;
    for (let pass = 0; pass < 8; pass++) {
      const ho = pass * 256;
      let trivial = false;
      for (let b = 0; b < 256; b++) {
        if (radixHist[ho + b] === n) { trivial = true; break; }
      }
      if (trivial) continue;
      let sum = 0;
      for (let b = 0; b < 256; b++) {
        const c = radixHist[ho + b];
        radixHist[ho + b] = sum;
        sum += c;
      }
      const inHi = pass >= 4;
      const shift = (pass & 3) * 8;
      for (let i = 0; i < n; i++) {
        const word = inHi ? srcHi[i] : srcLo[i];
        const bucket = (word >>> shift) & 0xFF;
        const pos = radixHist[ho + bucket]++;
        dstLo[pos] = srcLo[i];
        dstHi[pos] = srcHi[i];
      }
      const tL = srcLo; srcLo = dstLo; dstLo = tL;
      const tH = srcHi; srcHi = dstHi; dstHi = tH;
    }

    let pipeSwitches = 0, matSwitches = 0, prevPipe = -1, prevMat = -1;
    for (let k = 0; k < n; k++) {
      const lo = srcLo[k], hi = srcHi[k];
      const id = lo & 0x3FFF;
      const pass = (hi >>> 30) & 3;
      const pipe = instPipe[id];
      const mat  = instMat[id];
      if (pipe !== prevPipe) { pipeSwitches++; prevPipe = pipe; prevMat = -1; }
      if (mat !== prevMat) { matSwitches++; prevMat = mat; }

      const u = f32(curOsc[id] * f32(0.5));
      const u2 = f32(u * u);
      const invD = f32(1.0 / f32(1.0 + u2));
      const cY = f32(f32(1.0 - u2) * invD);
      const sY = f32(f32(f32(2.0) * u) * invD);
      const hx = instHalfX[id], hy = instHalfY[id], hz = instHalfZ[id];
      const ihx = instInvHX[id], ihy = instInvHY[id], ihz = instInvHZ[id];

      const so = k * SCENE_UNIFORM_FLOATS;
      uniformArena[so]      = f32(cY * hx);  uniformArena[so + 1]  = 0.0; uniformArena[so + 2]  = f32(f32(-sY) * hx);  uniformArena[so + 3]  = 0.0;
      uniformArena[so + 4]  = 0.0;           uniformArena[so + 5]  = hy;  uniformArena[so + 6]  = 0.0;                 uniformArena[so + 7]  = 0.0;
      uniformArena[so + 8]  = f32(sY * hz);  uniformArena[so + 9]  = 0.0; uniformArena[so + 10] = f32(cY * hz);        uniformArena[so + 11] = 0.0;
      uniformArena[so + 12] = curCX[id];     uniformArena[so + 13] = curCY[id]; uniformArena[so + 14] = curCZ[id];     uniformArena[so + 15] = 1.0;

      uniformArena[so + 16] = f32(cY * ihx); uniformArena[so + 17] = 0.0; uniformArena[so + 18] = f32(f32(-sY) * ihx); uniformArena[so + 19] = f32(f32(hx * hy) * hz);
      uniformArena[so + 20] = 0.0;           uniformArena[so + 21] = ihy; uniformArena[so + 22] = 0.0;                 uniformArena[so + 23] = 0.0;
      uniformArena[so + 24] = f32(sY * ihz); uniformArena[so + 25] = 0.0; uniformArena[so + 26] = f32(cY * ihz);       uniformArena[so + 27] = 0.0;

      uniformArena[so + 28] = matRough[mat];
      uniformArena[so + 29] = matMetal[mat];
      uniformArena[so + 30] = matOpac[mat];
      uniformArena[so + 31] = instDepth[id];

      const co = k * 4;
      drawCmds[co] = id; drawCmds[co + 1] = k * 128; drawCmds[co + 2] = ((pipe << 16) | mat) >>> 0; drawCmds[co + 3] = pass;
    }

    stats.pipelineSwitches = pipeSwitches;
    stats.materialSwitches = matSwitches;
    return n;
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
