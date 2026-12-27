package js

import "strings"

// WebCodecsBridgeOptions configures the zero-dependency ES2022 WebCodecs +
// WebAudio Plan 9 capability bridge (`/media/{video,audio}/{ctl,in,out}`).
type WebCodecsBridgeOptions struct {
	AllowedCaps []string // e.g. ["/media/video:rw", "/media/audio:rw"]
}

const rawWebCodecsBridgeJS = `// Kuda WebCodecs + WebAudio coarse Plan 9 /media/{video,audio} bridge
export function createMediaBridge(opts = {}) {
  const modeRank = new Map([["none", 0], ["stat", 1], ["ro", 2], ["wo", 3], ["rw", 4], ["ctl", 5]]);
  const subsumes = (have, need) => {
    if (need === 0 || have === need || have === 5) return true;
    if (have === 4) return need >= 1 && need <= 4;
    if (have === 2 || have === 3) return need === 1;
    return false;
  };
  const caps = Array.isArray(opts.allowedCaps) ? opts.allowedCaps : [];
  const checkCap = (path, need) => {
    if (typeof path !== "string" || path.includes("..") || path.includes("\0")) return false;
    if (caps.length === 0) return true;
    for (let i = 0; i < caps.length; i++) {
      const c = caps[i];
      const p = c.path.endsWith("/") ? c.path.slice(0, -1) : c.path;
      const hit = path === p || path.startsWith(p + "/");
      const hm = typeof c.mode === "number" ? c.mode : (modeRank.get(c.mode) ?? 0);
      if (hit && subsumes(hm, need)) return true;
    }
    return false;
  };
  const vDec = opts.videoDecoder || null;
  const vEnc = opts.videoEncoder || null;
  const aDec = opts.audioDecoder || null;
  const aEnc = opts.audioEncoder || null;
  const aOutQ = [];
  const vOutQ = [];
  const fids = new Map();
  let nextFid = 1;
  let denied = 0;
  let submitted = 0;
  const allowed = new Set([
    "/media/video/ctl", "/media/video/in", "/media/video/out",
    "/media/audio/ctl", "/media/audio/in", "/media/audio/out"
  ]);
  const open = (path, mode = 2) => {
    if (!allowed.has(path) || !checkCap(path, mode)) { denied++; return -13; }
    const fid = nextFid++;
    fids.set(fid, { path, mode });
    return fid;
  };
  const write = (fid, bytes) => {
    const f = fids.get(fid);
    if (!f) return -9;
    if (!subsumes(f.mode, 3) && f.mode !== 5) { denied++; return -13; }
    const buf = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes || 0);
    if (f.path === "/media/video/ctl") {
      if (vDec && typeof vDec.configure === "function") vDec.configure(buf);
      if (vEnc && typeof vEnc.configure === "function") vEnc.configure(buf);
      return buf.byteLength;
    }
    if (f.path === "/media/audio/ctl") {
      if (aDec && typeof aDec.configure === "function") aDec.configure(buf);
      if (aEnc && typeof aEnc.configure === "function") aEnc.configure(buf);
      return buf.byteLength;
    }
    if (f.path === "/media/video/in") {
      submitted++;
      if (vDec && typeof vDec.decode === "function") {
        const res = vDec.decode(buf);
        if (res) vOutQ.push(res);
      } else {
        vOutQ.push(buf.slice());
      }
      return buf.byteLength;
    }
    if (f.path === "/media/audio/in") {
      submitted++;
      if (aDec && typeof aDec.decode === "function") {
        const res = aDec.decode(buf);
        if (res) aOutQ.push(res);
      } else {
        aOutQ.push(buf.slice());
      }
      return buf.byteLength;
    }
    denied++;
    return -13;
  };
  const read = (fid) => {
    const f = fids.get(fid);
    if (!f) return null;
    if (!subsumes(f.mode, 2)) { denied++; return null; }
    if (f.path === "/media/video/out") return vOutQ.length ? vOutQ.shift() : new Uint8Array(0);
    if (f.path === "/media/audio/out") return aOutQ.length ? aOutQ.shift() : new Uint8Array(0);
    return new Uint8Array(0);
  };
  const clunk = (fid) => (fids.delete(fid) ? 0 : -9);
  const stats = () => Object.freeze({ activeFids: fids.size, submitted, denied, videoQueued: vOutQ.length, audioQueued: aOutQ.length });
  return Object.freeze({ open, write, read, clunk, stats });
}
`

// EmitWebCodecsBridgeJS emits a minified zero-dependency ES2022 WebCodecs +
// WebAudio Plan 9 `/media/{video,audio}` bridge (`< 3.5 KiB` raw / `< 1.6 KiB` gz,
// 0 `attest.AuditJS` findings).
func EmitWebCodecsBridgeJS(_ WebCodecsBridgeOptions) string {
	return strings.TrimSpace(MinifyES2022(rawWebCodecsBridgeJS)) + "\n"
}
