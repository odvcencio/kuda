package js

import (
	"bytes"
	"compress/gzip"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/odvcencio/kuda/attest"
)

func TestWebCodecsBridgeAuditSizeAndNodeRoundTrip(t *testing.T) {
	src := EmitWebCodecsBridgeJS(WebCodecsBridgeOptions{})
	var gzBuf bytes.Buffer
	zw := gzip.NewWriter(&gzBuf)
	_, _ = zw.Write([]byte(src))
	_ = zw.Close()

	rawLen := len(src)
	gzLen := gzBuf.Len()
	if rawLen >= 3584 || gzLen >= 1638 {
		t.Fatalf("webcodecs bridge exceeded budget: raw=%dB (<3584) gz=%dB (<1638)", rawLen, gzLen)
	}
	audit, err := attest.AuditJS(src)
	if err != nil {
		t.Fatalf("AuditJS failed: %v", err)
	}
	if !audit.OK || len(audit.Findings) != 0 {
		t.Fatalf("AuditJS findings on webcodecs bridge: %+v", audit.Findings)
	}

	node := findNode(t)
	if node == "" {
		t.Skip("node not found")
	}
	tmp := t.TempDir()
	modPath := filepath.Join(tmp, "media_bridge.mjs")
	if err := os.WriteFile(modPath, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	testScript := `
import assert from "node:assert/strict";
import { createMediaBridge } from "./media_bridge.mjs";

const configured = [];
const bridge = createMediaBridge({
  allowedCaps: [
    { path: "/media/video", mode: "ctl" },
    { path: "/media/audio", mode: "ro" },
  ],
  videoDecoder: {
    configure(buf) { configured.push(new TextDecoder().decode(buf)); },
    decode(buf) { return new Uint8Array(Array.from(buf, (b) => b ^ 0x55)); },
  },
});

// 1. Authorized coarse /media/video flow
const vctl = bridge.open("/media/video/ctl", 5);
assert.ok(vctl > 0);
assert.equal(bridge.write(vctl, new TextEncoder().encode("av1")), 3);
assert.deepEqual(configured, ["av1"]);
assert.equal(bridge.clunk(vctl), 0);

const vin = bridge.open("/media/video/in", 3);
const vout = bridge.open("/media/video/out", 2);
assert.ok(vin > 0 && vout > 0);
const pkt = new Uint8Array([0x01, 0x02, 0x03, 0x04]);
assert.equal(bridge.write(vin, pkt), 4);
assert.deepEqual(bridge.read(vout), new Uint8Array([0x54, 0x57, 0x56, 0x51]));
bridge.clunk(vin);
bridge.clunk(vout);

// 2. Strict Plan 9 capability enforcement (-EACCES = -13)
assert.equal(bridge.open("/media/audio/in", 3), -13);
assert.equal(bridge.open("/media/video/../../etc/passwd", 2), -13);
assert.equal(bridge.open("/media/video/pixel/0/0", 2), -13);

const st = bridge.stats();
assert.equal(st.activeFids, 0);
assert.equal(st.submitted, 1);
assert.ok(st.denied >= 3);
console.log("WEBCODECS_BRIDGE_OK", JSON.stringify(st));
`
	testPath := filepath.Join(tmp, "test.mjs")
	if err := os.WriteFile(testPath, []byte(testScript), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, testPath).CombinedOutput()
	if err != nil {
		t.Fatalf("node webcodecs bridge test failed: %v\n%s", err, string(out))
	}
	t.Logf("WebCodecs bridge: raw=%dB gz=%dB AuditJS=0 %s", rawLen, gzLen, string(bytes.TrimSpace(out)))
}
