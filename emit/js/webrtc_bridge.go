package js

import "fmt"

// WebRTCBridgeOptions configures the micro-ES2022 Plan 9 /net/rtc WebRTC DataChannel bridge.
type WebRTCBridgeOptions struct {
	MaxPeers int
	Minify   bool
}

const webrtcBridgeSource = `// Kuda Plan 9 /net/rtc micro-ES2022 WebRTC DataChannel bridge (zero deps).
const EACCES = -13, ENOENT = -2, EINVAL = -22, EAGAIN = -11;
const dec = new TextDecoder(), enc = new TextEncoder();
const rePath = /^\/net\/rtc\/([a-zA-Z0-9_-]+)\/(ctl|data|stats)$/;

export function createWebRTCBridge(opts = {}) {
  const PeerCtor = opts.RTCPeerConnection || (typeof RTCPeerConnection === "function" ? RTCPeerConnection : null);
  const maxPeers = opts.maxPeers || 16;
  const peers = new Map();
  const fids = new Map();
  let nextFid = 1;

  function ensurePeer(id) {
    let p = peers.get(id);
    if (p) return p;
    if (peers.size >= maxPeers) return null;
    p = { id, pc: null, dc: null, mode: "unreliable", rxData: [], rxCtl: [], tx: 0, rx: 0, loss: 0, rttMs: 0, refs: 0 };
    peers.set(id, p);
    return p;
  }

  const toU8 = (d) => d instanceof Uint8Array ? d : d instanceof ArrayBuffer ? new Uint8Array(d) : ArrayBuffer.isView(d) ? new Uint8Array(d.buffer, d.byteOffset, d.byteLength) : enc.encode(String(d));

  function wireDC(p, dc) {
    p.dc = dc;
    dc.binaryType = "arraybuffer";
    dc.onmessage = (ev) => {
      p.rxData.push(toU8(ev && ev.data));
      p.rx++;
    };
  }

  function ensurePC(p) {
    if (p.pc) return p.pc;
    if (!PeerCtor) return null;
    const pc = new PeerCtor({ iceServers: opts.iceServers || [] });
    pc.onicecandidate = (ev) => {
      if (ev && ev.candidate) p.rxCtl.push("ice " + JSON.stringify(ev.candidate));
    };
    pc.ondatachannel = (ev) => {
      if (ev && ev.channel) wireDC(p, ev.channel);
    };
    p.pc = pc;
    return pc;
  }

  function open(path, mode = "rw") {
    const m = rePath.exec(path);
    if (!m) return ENOENT;
    const [, peerId, file] = m;
    if (file === "stats" && mode !== "ro" && mode !== "r" && mode !== 0) return EACCES;
    const p = ensurePeer(peerId);
    if (!p) return EINVAL;
    const fid = nextFid++;
    p.refs++;
    fids.set(fid, { p, file, mode });
    return fid;
  }

  function write(fid, data) {
    const h = fids.get(fid);
    if (!h) return ENOENT;
    if (h.file === "stats" || h.mode === "ro" || h.mode === "r" || h.mode === 0) return EACCES;
    const p = h.p;
    if (h.file === "data") {
      if (!p.dc) return EAGAIN;
      const u8 = toU8(data);
      p.dc.send(u8);
      p.tx++;
      return u8.byteLength;
    }
    const cmd = typeof data === "string" ? data : dec.decode(toU8(data));
    if (cmd === "mode unreliable") { p.mode = "unreliable"; return 0; }
    if (cmd === "mode ordered") { p.mode = "ordered"; return 0; }
    if (cmd === "connect") {
      const pc = ensurePC(p);
      if (!pc) return EINVAL;
      const chCfg = p.mode === "ordered" ? { ordered: true } : { ordered: false, maxRetransmits: 0 };
      wireDC(p, pc.createDataChannel("kuda-rtc", chCfg));
      return 0;
    }
    if (cmd.startsWith("offer ") || cmd.startsWith("answer ")) {
      const pc = ensurePC(p);
      if (!pc) return EINVAL;
      const idx = cmd.indexOf(" ");
      pc.setRemoteDescription({ type: cmd.slice(0, idx), sdp: cmd.slice(idx + 1) });
      return 0;
    }
    if (cmd.startsWith("ice ")) {
      const pc = ensurePC(p);
      if (!pc) return EINVAL;
      pc.addIceCandidate(JSON.parse(cmd.slice(4)));
      return 0;
    }
    return EINVAL;
  }

  function read(fid) {
    const h = fids.get(fid);
    if (!h) return null;
    const p = h.p;
    if (h.file === "data") return p.rxData.length ? p.rxData.shift() : null;
    if (h.file === "ctl") return p.rxCtl.length ? enc.encode(p.rxCtl.shift()) : null;
    return enc.encode("rtt_ms=" + p.rttMs + ",loss=" + p.loss + ",rx=" + p.rx + ",tx=" + p.tx + ",mode=" + p.mode);
  }

  function close(fid) {
    const h = fids.get(fid);
    if (!h) return ENOENT;
    fids.delete(fid);
    const p = h.p;
    if (--p.refs <= 0) {
      if (p.dc && typeof p.dc.close === "function") p.dc.close();
      if (p.pc && typeof p.pc.close === "function") p.pc.close();
      peers.delete(p.id);
    }
    return 0;
  }

  return { open, write, read, close, stats: () => ({ activeHandles: fids.size, activePeers: peers.size }) };
}
`

// EmitWebRTCBridgeJS emits the zero-dependency ES2022 WebRTC DataChannel bridge
// mapping browser RTCPeerConnection + RTCDataChannel({ordered:false,maxRetransmits:0})
// onto Plan 9 /net/rtc/<peer>/{ctl,data,stats}.
func EmitWebRTCBridgeJS(opts WebRTCBridgeOptions) ([]byte, error) {
	if opts.MaxPeers < 0 {
		return nil, fmt.Errorf("js: negative MaxPeers %d", opts.MaxPeers)
	}
	src := []byte(webrtcBridgeSource)
	if opts.Minify {
		src = []byte(MinifyES2022(string(src)))
	}
	return src, nil
}
