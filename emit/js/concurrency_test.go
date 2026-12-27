package js

import (
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func TestCapBridgeSparseSlotFidAccountingInNode(t *testing.T) {
	nodeBin := findNode(t)
	mod := ir.NewModule("sparse_fid_test")
	mod.Caps = []*ir.CapDecl{{Name: "dom", MountPath: "/dom"}}
	bridgeJS, err := EmitCapBridge(mod, true)
	if err != nil {
		t.Fatalf("EmitCapBridge: %v", err)
	}

	// Build 3 DomOpInsertNode commands using sparse SlotFids: 0 (auto -> 1), 5, 17.
	tag := []byte("div")
	const cmdLen = 3 * 20
	stream := make([]byte, cmdLen+len(tag))
	copy(stream[cmdLen:], tag)
	for i, slot := range []uint32{0, 5, 17} {
		off := i * 20
		w0 := uint32(DomOpInsertNode) | (uint32(DomNodeHTML) << 8) | (uint32(len(tag)) << 16)
		binary.LittleEndian.PutUint32(stream[off:], w0)
		binary.LittleEndian.PutUint32(stream[off+4:], 0) // parentFd
		binary.LittleEndian.PutUint32(stream[off+8:], slot)
		binary.LittleEndian.PutUint32(stream[off+12:], 0) // beforeFd
		binary.LittleEndian.PutUint32(stream[off+16:], uint32(cmdLen))
	}

	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "bridge.mjs"), bridgeJS, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "sparse.bin"), stream, 0o644); err != nil {
		t.Fatal(err)
	}

	runner := `
import fs from "node:fs";
import assert from "node:assert/strict";
import { createCapBridge } from "./bridge.mjs";

const makeEl = (tag) => ({
  tagName: tag.toUpperCase(),
  childNodes: [],
  parentNode: null,
  addEventListener() {},
  removeEventListener() {},
  appendChild(c) { c.parentNode = this; this.childNodes.push(c); },
  removeChild(c) { this.childNodes = this.childNodes.filter(x => x !== c); c.parentNode = null; },
});
const mockDoc = {
  createElement: (tag) => makeEl(tag),
  createElementNS: (_ns, tag) => makeEl(tag),
  createTextNode: (t) => ({ nodeType: 3, textContent: t }),
};
const mem = new WebAssembly.Memory({ initial: 1 });
const bin = fs.readFileSync(new URL("./sparse.bin", import.meta.url));
new Uint8Array(mem.buffer).set(bin, 0);

const bridge = createCapBridge({ doc: mockDoc, memory: mem });
assert.equal(bridge.stats().activeHandles, 0);

// Insert sparse SlotFids: 0 (alloc -> 1), 5, 17 -> MUST report exactly 3 active handles!
const n = bridge.imports.p9_dom.write(0, 0, 60);
assert.equal(n, 3);
assert.equal(bridge.stats().activeHandles, 3, "sparse slots must not inflate activeHandles");
assert.ok(bridge.get(1) && bridge.get(5) && bridge.get(17));
assert.equal(bridge.get(2), null);
assert.equal(bridge.get(16), null);

// Allocating another handle reuses a gap slot -> activeHandles becomes 4!
const reused = bridge.mountNode(makeEl("span"));
assert.ok(reused >= 2 && reused <= 16, "expected gap slot reuse, got " + reused);
assert.equal(bridge.stats().activeHandles, 4);

// Overwriting live slot 5 via putFid must NOT double-count activeHandles!
const ov = new Uint8Array(mem.buffer);
const dv = new DataView(mem.buffer);
dv.setUint32(0, 0x04 | (1 << 8) | (3 << 16), true);
dv.setUint32(4, 0, true);
dv.setUint32(8, 5, true);
dv.setUint32(12, 0, true);
dv.setUint32(16, 60, true);
assert.equal(bridge.imports.p9_dom.write(0, 0, 20), 1);
assert.equal(bridge.stats().activeHandles, 4, "overwriting live slot 5 must keep activeHandles at 4");

// Double-clunking slot 5 must return -1 and keep activeHandles at 3!
assert.equal(bridge.imports.p9_dom.close(5), 0);
assert.equal(bridge.stats().activeHandles, 3);
assert.equal(bridge.imports.p9_dom.close(5), -1);
assert.equal(bridge.stats().activeHandles, 3);

// Close remaining handles -> activeHandles MUST be 0!
assert.equal(bridge.imports.p9_dom.close(1), 0);
assert.equal(bridge.imports.p9_dom.close(17), 0);
assert.equal(bridge.imports.p9_dom.close(reused), 0);
assert.equal(bridge.stats().activeHandles, 0);
assert.equal(bridge.stats().freeCount, bridge.stats().slabSize - 1);
console.log("SPARSE_FID_OK");
`
	if err := os.WriteFile(filepath.Join(tmp, "run_sparse.mjs"), []byte(runner), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, nodeBin, filepath.Join(tmp, "run_sparse.mjs")).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "SPARSE_FID_OK") {
		t.Fatalf("sparse Fid Node test failed: %v\n%s", err, string(out))
	}
}

func TestAlefConcurrencyParChanAltFromKDInNode(t *testing.T) {
	nodeBin := findNode(t)
	const src = `pkg alef_js_demo

@target(js)
@export("producer_consumer_sum")
func producer_consumer_sum() -> i64 {
    let ch = chan<i64>(2);
    var total: i64 = 0;
    par {
        {
            for i in 1..=10 {
                ch <- i;
            }
        }
        {
            var k: i64 = 0;
            while k < 10 {
                let v = <-ch;
                total = total + v;
                k = k + 1;
            }
        }
    }
    return total;
}

@target(js)
@export("rendezvous_unbuffered")
func rendezvous_unbuffered() -> i64 {
    let ch = chan<i64>(0);
    var out: i64 = 0;
    par {
        {
            ch <- 19;
            ch <- 23;
        }
        {
            let a = <-ch;
            let b = <-ch;
            out = a + b;
        }
    }
    return out;
}

@target(js)
@export("alt_select_and_default")
func alt_select_and_default() -> i64 {
    let c1 = chan<i64>(1);
    let c2 = chan<i64>(1);
    var acc: i64 = 0;

    // 1. Both empty -> default arm fires immediately without hanging.
    alt {
        x := <-c1 => {
            acc = acc + x;
        }
        y := <-c2 => {
            acc = acc + y;
        }
        _ => {
            acc = acc + 100;
        }
    }

    // 2. Concurrent send into c2 wakes blocked alt without stealing from c1.
    par {
        {
            c2 <- 7;
        }
        {
            alt {
                x := <-c1 => {
                    acc = acc + x;
                }
                y := <-c2 => {
                    acc = acc + y;
                }
            }
        }
    }

    // 3. Value sent to c1 after winning c2 must remain intact (no Promise.race drop!).
    c1 <- 35;
    let left = <-c1;
    acc = acc + left;
    return acc;
}

@target(js)
@export("alt_send_arm")
func alt_send_arm() -> i64 {
    let ch = chan<i64>(0);
    var g1: i64 = 0;
    var g2: i64 = 0;
    par {
        {
            alt {
                ch <- 77 => {
                    g1 = 1;
                }
            }
        }
        {
            let v = <-ch;
            g2 = v;
        }
    }
    return g1 + g2;
}

@target(js)
@export("transitive_async_caller")
func transitive_async_caller() -> i64 {
    return producer_consumer_sum() + rendezvous_unbuffered();
}
`
	mod, diags, err := frontend.Compile("alef_js_demo.kd", []byte(src))
	if err != nil {
		t.Fatalf("frontend.Compile failed: %v\ndiags=%+v", err, diags)
	}

	for _, minify := range []bool{false, true} {
		mode := "unminified"
		if minify {
			mode = "minified"
		}
		bundle, err := EmitWithReceipt(mod, Options{Minify: minify})
		if err != nil {
			t.Fatalf("EmitWithReceipt(%s): %v", mode, err)
		}
		if !strings.Contains(string(bundle.JS), "__KudaChan") || !strings.Contains(string(bundle.JS), "__kudaAlt") {
			t.Fatalf("expected __KudaChan and __kudaAlt in %s JS output:\n%s", mode, string(bundle.JS))
		}
		t.Logf("alef_js_demo.kd (%s): raw=%d B gzip=%d B", mode, len(bundle.JS), len(bundle.Gzip))

		tmp := t.TempDir()
		if err := os.WriteFile(filepath.Join(tmp, "alef.mjs"), bundle.JS, 0o644); err != nil {
			t.Fatal(err)
		}
		runner := `
import assert from "node:assert/strict";
import {
  producer_consumer_sum,
  rendezvous_unbuffered,
  alt_select_and_default,
  alt_send_arm,
  transitive_async_caller,
} from "./alef.mjs";

assert.equal(await producer_consumer_sum(), 55n);
assert.equal(await rendezvous_unbuffered(), 42n);
assert.equal(await alt_select_and_default(), 142n);
assert.equal(await alt_send_arm(), 78n);
assert.equal(await transitive_async_caller(), 97n);
console.log("ALEF_JS_CONCURRENCY_OK");
`
		if err := os.WriteFile(filepath.Join(tmp, "run_alef.mjs"), []byte(runner), 0o644); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		out, err := exec.CommandContext(ctx, nodeBin, filepath.Join(tmp, "run_alef.mjs")).CombinedOutput()
		cancel()
		if err != nil || !strings.Contains(string(out), "ALEF_JS_CONCURRENCY_OK") {
			t.Fatalf("Alef concurrency Node test (%s) failed: %v\n%s\nJS:\n%s", mode, err, string(out), string(bundle.JS))
		}
	}
}

func TestNoConcurrencyBloatOnExistingBundles(t *testing.T) {
	nav, err := EmitNavLoader(true)
	if err != nil {
		t.Fatalf("EmitNavLoader: %v", err)
	}
	navGz, err := GzipBest(nav)
	if err != nil {
		t.Fatalf("GzipBest: %v", err)
	}
	if strings.Contains(string(nav), "__KudaChan") || strings.Contains(string(nav), "__kudaAlt") {
		t.Fatalf("nav_loader must not include Alef concurrency runtime")
	}
	if len(nav) >= 2662 || len(navGz) >= 1331 {
		t.Fatalf("nav_loader exceeded hardened 2.6 KiB / 1.3 KiB budget: raw=%d B, gzip=%d B", len(nav), len(navGz))
	}

	islPath := filepath.Join("..", "..", "examples", "gosx_island.kd")
	src, err := os.ReadFile(islPath)
	if err != nil {
		t.Fatalf("read gosx_island.kd: %v", err)
	}
	mod, diags, err := frontend.Compile(islPath, src)
	if err != nil {
		t.Fatalf("frontend.Compile gosx_island.kd: %v (%+v)", err, diags)
	}
	bundle, err := EmitWithReceipt(mod, Options{Minify: true, WasmBridge: true})
	if err != nil {
		t.Fatalf("EmitWithReceipt gosx_island.kd: %v", err)
	}
	if strings.Contains(string(bundle.JS), "__KudaChan") || strings.Contains(string(bundle.JS), "__kudaAlt") {
		t.Fatalf("gosx_island.kd must not include Alef concurrency runtime")
	}
	t.Logf("nav_loader=%d B (%d B gz); gosx_island=%d B (%d B gz)", len(nav), len(navGz), len(bundle.JS), len(bundle.Gzip))
}
