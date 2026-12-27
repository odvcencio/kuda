package js

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/odvcencio/kuda/attest"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/ir"
)

// Scene3DBrowserBundle is a static module, its freestanding WASM and a canvas page.
type Scene3DBrowserBundle struct {
	Name           string
	HTML, JS, WASM []byte
}

var sceneName = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$")

// EmitScene3DBrowserBundle accepts the checked wasm32 module of a scene package.
// Only the frame entry and its dependencies are needed in the browser.
func EmitScene3DBrowserBundle(mod *ir.Module, name string) (*Scene3DBrowserBundle, error) {
	if mod == nil || !sceneName.MatchString(name) {
		return nil, fmt.Errorf("invalid scene module or asset name %q", name)
	}
	client := mod.DCE(ir.TargetWasm32, "scene_frame")
	found := false
	for i, original := range client.Funcs {
		fn := *original
		client.Funcs[i] = &fn
		if fn.ExportName != "scene_frame" {
			fn.Pub, fn.ExportName = false, ""
			continue
		}
		if found || !fn.Ret.Equal(ir.TyU32) || len(fn.Params) != 3 || !fn.Params[0].Type.Equal(ir.TySliceMutU8) ||
			!fn.Params[1].Type.Equal(ir.TySliceU8) || !fn.Params[2].Type.Equal(ir.TySliceMutU8) {
			return nil, fmt.Errorf("expected one scene_frame([]mut u8, []u8, []mut u8) -> u32")
		}
		found = true
	}
	if !found {
		return nil, fmt.Errorf("missing @export(\"scene_frame\")")
	}
	wasm, err := wasm32.Emit(client)
	if err != nil {
		return nil, err
	}
	audit, err := attest.AuditWASM(wasm, nil)
	if err != nil {
		return nil, err
	}
	if !audit.OK || audit.Summary["import_count"] != 0 {
		return nil, fmt.Errorf("scene requires freestanding wasm32 with zero imports: %v", audit.Findings)
	}
	return &Scene3DBrowserBundle{
		Name: name, WASM: wasm,
		HTML: []byte(strings.ReplaceAll(scenePage, "$scene", name)),
		JS:   []byte(gpuV2JS + strings.ReplaceAll(sceneLoader, "$scene", name)),
	}, nil
}

func (b *Scene3DBrowserBundle) WriteDir(dir string) error {
	if !sceneName.MatchString(b.Name) {
		return fmt.Errorf("invalid scene asset name %q", b.Name)
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	for _, asset := range []struct {
		name string
		data []byte
	}{
		{b.Name + ".wasm", b.WASM}, {b.Name + ".js", b.JS}, {"index.html", b.HTML},
	} {
		if err := os.WriteFile(filepath.Join(dir, asset.name), asset.data, 0644); err != nil {
			return err
		}
	}
	return nil
}

const scenePage = `<!doctype html>
<html lang="en">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Kuda scene</title>
<style>body{margin:0;background:black;color:white}canvas{display:block;width:min(100vw,100vh);margin:auto}</style>
<canvas width="1024" height="1024" aria-label="3D scene"></canvas>
<output role="alert"></output>
<script type="module">
import {createScene} from "./$scene.js";
const error = e => { document.querySelector("output").textContent = String(e.message || e); };
try {
  const scene = await createScene({canvas:document.querySelector("canvas"),onGPUError:error});
  async function tick() {
    try { await scene.frame(); requestAnimationFrame(tick); }
    catch (e) { scene.close(); error(e); }
  }
  requestAnimationFrame(tick);
} catch (e) { error(e); }
</script>
</html>
`

const sceneLoader = `
export {createGPUPlayer};
export async function createScene(cfg = {}) {
  const source = cfg.wasm || await (await fetch(new URL("./$scene.wasm",import.meta.url))).arrayBuffer();
  const {instance} = await WebAssembly.instantiate(source);
  const {memory,scene_frame} = instance.exports;
  // Reserve fresh pages above static data and the module's arena at startup.
  const base = memory.grow(49)*65536, input = base+65536, output = input+1048576;
  const slice = (p,n) => (BigInt(n)<<32n)|BigInt(p);
  const state = slice(base,4096), frame = slice(output,2097152);
  const player = createGPUPlayer(cfg);
  let pending = false, closed = false;
  return {
    memory,
    async frame(packet) {
      if (pending || closed) throw Error("scene busy or closed");
      pending = true;
      try {
        const src = packet && new Uint8Array(packet.buffer || packet,packet.byteOffset || 0,packet.byteLength);
        const len = src?.byteLength || 0;
        if (len>1048576) throw RangeError("scene packet too large");
        if (len) new Uint8Array(memory.buffer,input,len).set(src);
        const n = scene_frame(state,slice(input,len),frame) >>> 0;
        if (!n || n>2097152) throw Error("invalid scene packet or frame");
        const result = await player.replay(new Uint8Array(memory.buffer).subarray(output,output+n));
        if (result !== n) throw Error("KGPU replay failed ("+result+")");
        return n;
      } finally { pending = false; }
    },
    close() { closed = true; player.close(); }
  };
}
`
