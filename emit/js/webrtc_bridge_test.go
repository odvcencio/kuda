package js

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/attest"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
)

func findPortableNode(t *testing.T) string {
	t.Helper()
	for _, env := range []string{"KUDA_NODE", "NODE"} {
		if p := strings.TrimSpace(os.Getenv(env)); p != "" {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	}
	if p, err := exec.LookPath("node"); err == nil {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil {
		matches, _ := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin", "node"))
		if len(matches) > 0 {
			return matches[len(matches)-1]
		}
	}
	t.Skip("node unavailable")
	return ""
}

func TestEmitWebRTCBridgeBudgetAuditAndLiveNodeLoopback(t *testing.T) {
	raw, err := EmitWebRTCBridgeJS(WebRTCBridgeOptions{Minify: true})
	if err != nil {
		t.Fatalf("EmitWebRTCBridgeJS: %v", err)
	}
	var gzBuf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&gzBuf, gzip.BestCompression)
	_, _ = zw.Write(raw)
	_ = zw.Close()

	t.Logf("WEBRTC_BRIDGE size raw=%d B (< 3584) gz=%d B (< 1638)", len(raw), gzBuf.Len())
	if len(raw) >= 3584 {
		t.Fatalf("WebRTC bridge raw size %d B exceeds 3584 B budget", len(raw))
	}
	if gzBuf.Len() >= 1638 {
		t.Fatalf("WebRTC bridge gzip size %d B exceeds 1638 B budget", gzBuf.Len())
	}

	audit, err := attest.AuditJS(string(raw))
	if err != nil {
		t.Fatalf("attest.AuditJS: %v", err)
	}
	if !audit.OK || len(audit.Findings) != 0 {
		t.Fatalf("attest.AuditJS failed: %+v", audit)
	}

	// Compile real Kuda @step rollback kernel -> freestanding wasm32 (0 imports).
	stepKD := `
pkg rtc_step_demo

@export("step_hash")
func step_hash(h: u64, frame: u32, ax: i16, ay: i16, buttons: u16) -> u64 {
    let prime: u64 = 1099511628211;
    var x: u64 = (h ^ (frame as u64)) * prime;
    x = (x ^ ((buttons & 255) as u64)) * prime;
    x = (x ^ ((ax & 255) as u64)) * prime;
    x = (x ^ ((ay & 255) as u64)) * prime;
    return x;
}
`
	mod, diags, err := frontend.Compile("rtc_step_demo.kd", []byte(stepKD))
	if err != nil {
		t.Fatalf("frontend.Compile: %v\n%s", err, frontend.RenderDiagnostics([]byte(stepKD), diags))
	}
	wasmBytes, err := wasm32.Emit(mod)
	if err != nil {
		t.Fatalf("wasm32.Emit: %v", err)
	}

	node := findPortableNode(t)
	tmp := t.TempDir()
	bridgePath := filepath.Join(tmp, "webrtc_bridge.mjs")
	wasmPath := filepath.Join(tmp, "step.wasm")
	_ = os.WriteFile(bridgePath, raw, 0o600)
	_ = os.WriteFile(wasmPath, wasmBytes, 0o600)

	runner := fmt.Sprintf(`
import fs from "node:fs";
import { createWebRTCBridge } from %q;

const wasmBytes = fs.readFileSync(%q);
const wMod = new WebAssembly.Module(wasmBytes);
const w0 = new WebAssembly.Instance(wMod, {}).exports;
const w1 = new WebAssembly.Instance(wMod, {}).exports;

// In-process mock RTCPeerConnection/RTCDataChannel loopback wired peer0 <-> peer1.
const pairs = [];
class MockDC {
  constructor(label, opts, owner) {
    this.label = label; this.opts = opts; this.owner = owner;
    this.onmessage = null; this.closed = false; this.peer = null;
  }
  send(data) {
    if (this.peer && this.peer.onmessage) this.peer.onmessage({ data: new Uint8Array(data) });
  }
  close() { this.closed = true; }
}
class MockPC {
  constructor() { this.ondatachannel = null; this.onicecandidate = null; this.dc = null; this.closed = false; pairs.push(this); }
  createDataChannel(label, opts) {
    const dc = new MockDC(label, opts, this);
    this.dc = dc;
    if (opts.ordered !== false || opts.maxRetransmits !== 0) {
      throw new Error("expected unreliable unordered DataChannel defaults");
    }
    const other = pairs.find(x => x !== this);
    if (other) {
      const remoteDC = new MockDC(label, opts, other);
      dc.peer = remoteDC; remoteDC.peer = dc;
      if (other.ondatachannel) other.ondatachannel({ channel: remoteDC });
    }
    return dc;
  }
  setRemoteDescription() {}
  addIceCandidate() {}
  close() { this.closed = true; }
}

const b0 = createWebRTCBridge({ RTCPeerConnection: MockPC });
const b1 = createWebRTCBridge({ RTCPeerConnection: MockPC });

// Enforce -EACCES (-13) when opening/writing read-only stats file.
if (b0.open("/net/rtc/peer1/stats", "rw") !== -13) throw new Error("expected -EACCES on rw open stats");
const s0 = b0.open("/net/rtc/peer1/stats", "ro");
if (b0.write(s0, "spoof") !== -13) throw new Error("expected -EACCES on write stats");

const c0 = b0.open("/net/rtc/peer1/ctl", "rw");
const d0 = b0.open("/net/rtc/peer1/data", "rw");
const c1 = b1.open("/net/rtc/peer0/ctl", "rw");
const d1 = b1.open("/net/rtc/peer0/data", "rw");

b1.write(c1, "offer v=0");
b0.write(c0, "mode unreliable");
b0.write(c0, "connect");

// Exchange 16 frames of bit-packed InputFrame bytes across /net/rtc/*/data and step real Kuda wasm32!
let h0 = 14695981039346656037n, h1 = 14695981039346656037n;
for (let f = 0; f < 16; f++) {
  const pkt0 = new Uint8Array([0, 0, f & 3, 0, (f - 5) & 255, ((f - 5) >> 8) & 255, 1, 0]);
  const pkt1 = new Uint8Array([1, 0, (f * 2) & 3, 0, (3 - f) & 255, ((3 - f) >> 8) & 255, 2, 0]);
  b0.write(d0, pkt0);
  b1.write(d1, pkt1);
  const rx0 = b0.read(d0);
  const rx1 = b1.read(d1);
  if (!rx0 || !rx1 || rx0.byteLength !== 8 || rx1.byteLength !== 8) throw new Error("missing datagram at frame " + f);

  // Combine both peers' inputs identically in both WASM instances.
  const dv0 = new DataView(pkt0.buffer), dv1 = new DataView(pkt1.buffer);
  const rdv0 = new DataView(rx0.buffer), rdv1 = new DataView(rx1.buffer);
  h0 = w0.step_hash(h0, f, dv0.getInt16(4, true), dv0.getInt16(6, true), dv0.getUint16(2, true));
  h0 = w0.step_hash(h0, f, rdv0.getInt16(4, true), rdv0.getInt16(6, true), rdv0.getUint16(2, true));

  h1 = w1.step_hash(h1, f, rdv1.getInt16(4, true), rdv1.getInt16(6, true), rdv1.getUint16(2, true));
  h1 = w1.step_hash(h1, f, dv1.getInt16(4, true), dv1.getInt16(6, true), dv1.getUint16(2, true));
}
if (h0 !== h1) throw new Error("WASM peer state hash mismatch: " + h0 + " != " + h1);

const statsText = new TextDecoder().decode(b0.read(s0));
if (!statsText.includes("tx=16") || !statsText.includes("rx=16") || !statsText.includes("mode=unreliable")) {
  throw new Error("unexpected stats: " + statsText);
}

// Verify ArrayBuffer, Int16Array, and subarray Uint8Array round-trip as raw bytes (never "[object ArrayBuffer]").
const rawAB = new ArrayBuffer(4);
new Uint8Array(rawAB).set([0xde, 0xad, 0xbe, 0xef]);
if (b0.write(d0, rawAB) !== 4) throw new Error("expected ArrayBuffer byteLength 4");
const rxAB = b1.read(d1);
if (!(rxAB instanceof Uint8Array) || rxAB.byteLength !== 4 || rxAB[0] !== 0xde || rxAB[3] !== 0xef) {
  throw new Error("ArrayBuffer corrupted on send: " + Array.from(rxAB || []));
}
const backing = new Uint8Array([0x00, 0x11, 0x22, 0x33, 0x44]);
const subView = new DataView(backing.buffer, 1, 3);
if (b0.write(d0, subView) !== 3) throw new Error("expected DataView byteLength 3");
const rxSub = b1.read(d1);
if (rxSub.byteLength !== 3 || rxSub[0] !== 0x11 || rxSub[2] !== 0x33) {
  throw new Error("DataView view corrupted on send: " + Array.from(rxSub || []));
}
const ctlBuf = new TextEncoder().encode("mode ordered").buffer;
if (b0.write(c0, ctlBuf) !== 0) throw new Error("expected ArrayBuffer ctl command to succeed");

for (const fid of [s0, c0, d0]) b0.close(fid);
for (const fid of [c1, d1]) b1.close(fid);
if (b0.stats().activeHandles !== 0 || b1.stats().activeHandles !== 0) {
  throw new Error("Fid handle leak: " + JSON.stringify([b0.stats(), b1.stats()]));
}
console.log("WEBRTC_NODE_OK hash=" + h0.toString(16) + " stats=" + statsText);
`, bridgePath, wasmPath)

	rp := filepath.Join(tmp, "run_rtc.mjs")
	_ = os.WriteFile(rp, []byte(runner), 0o600)
	out, err := exec.Command(node, rp).CombinedOutput()
	if err != nil {
		t.Fatalf("node WebRTC loopback failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "WEBRTC_NODE_OK") {
		t.Fatalf("unexpected node output: %s", string(out))
	}
	t.Log(strings.TrimSpace(string(out)))
}
