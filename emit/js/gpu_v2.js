const gpuMagicV2 = 0x5550474b, gpuHeaderBytesV2 = 96;
let gpuCrcTable;
const gpuCRC32C = (bytes) => {
  if (!gpuCrcTable) {
    gpuCrcTable = new Uint32Array(256);
    for (let i = 0; i < 256; i++) {
      let c = i;
      for (let j = 0; j < 8; j++) c = (c >>> 1) ^ ((c & 1) ? 0x82F63B78 : 0);
      gpuCrcTable[i] = c;
    }
  }
  let crc = -1;
  for (let i = 0; i < bytes.length; i++) {
    const b = i >= 56 && i < 60 ? 0 : bytes[i];
    crc = (crc >>> 8) ^ gpuCrcTable[(crc ^ b) & 255];
  }
  return ~crc >>> 0;
};
const validateGpuV2Header = (bytes) => {
  const n = bytes.byteLength;
  if (n > 67108864 || n < gpuHeaderBytesV2 || (n & 15) !== 0) return false;
  const h = new DataView(bytes.buffer, bytes.byteOffset, n);
  const word = (offset) => h.getUint32(offset, true);
  const bulkOffset = word(40);
  const commandEnd = gpuHeaderBytesV2 + word(36);
  return word(0) === gpuMagicV2 && h.getUint16(4, true) === 2 &&
    h.getUint16(6, true) === gpuHeaderBytesV2 && word(8) === n &&
    (word(12) & ~7) === 0 && word(60) === 0 && word(32) === gpuHeaderBytesV2 &&
    bulkOffset === Math.ceil(commandEnd / 16) * 16 && bulkOffset + word(44) === n &&
    word(56) === gpuCRC32C(bytes);
};

// Inspect all records and spans before acquiring a device. Only copy small
// descriptors. Shader and upload data remain views of the original frame.
function decodeKGPU(bytes,asset) {
  if (!validateGpuV2Header(bytes)) throw Error("invalid KGPU header or CRC32C");
  const dv = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  const u = p => dv.getUint32(p, true);
  const zero = (a,b) => {
    for (let i = a; i < b; i++) if (bytes[i]) throw Error("nonzero KGPU padding");
  };
  const bulk = u(40), end = 96 + u(36), used = new Uint8Array(u(44)/16);
  const span = (p,n) => {
    if (!p && !n) return undefined;
    if (!n || p < bulk || (p & 15) || p+n > bytes.length) throw Error("invalid KGPU bulk span");
    const padded = Math.ceil((p+n)/16)*16;
    zero(p+n,padded);
    for (let i = (p-bulk)/16; i < (padded-bulk)/16; i++) {
      if (used[i]) throw Error("overlapping KGPU bulk spans");
      used[i] = 1;
    }
    return bytes.subarray(p,p+n);
  };
  const counts = {16:3,17:4,18:4,19:5,20:8,21:8,22:9,23:1,24:1,
                  32:5,33:1,34:4,35:4,36:4,37:0,40:0,41:4,42:5,48:4,49:9,53:4};
  if (u(28)>65536 || u(48)>4096 || u(52)>65535) throw Error("KGPU limits");
  zero(end,bulk);
  const records = [];
  let passes = 0, resources = 0, pass = false, surface = 0, bound = false;
  for (let p = 96; p < end;) {
    const op = u(p), n = counts[op], size = Math.ceil((8+n*4)/8)*8;
    if (n === undefined || p+size>end || u(p+4)!==size || records.length>=u(28)) throw Error("invalid KGPU record");
    zero(p+8+n*4,p+size);
    const w = Array.from({length:n}, (_,i)=>u(p+8+i*4));
    let data, depth;
    if (op < 32 && op !== 23) resources++;
    if (op === 24) {
      if (surface || !(u(12)&1)) throw Error("invalid KGPU surface");
      surface = w[0];
    }
    if (op === 17 || op === 48) data = span(w[2],w[3]);
    if (op === 49) {
      if (asset !== undefined) throw Error("unexpected asset for inline texture");
      data = span(w[7],w[8]);
    }
    if (op === 53) {
      // x.scene3d.SceneMeshDigest, as little-endian words. Only one
      // newly created, tightly packed RGBA8 atlas is allowed per epoch.
      const profile = [0x4c3dc176,0x209a2866,0x1939006a,0x06cc0e7c,
                       0x3e574702,0xc95fa446,0x184b4019,0x4580165f];
      const [handle,id,width,height] = w;
      const tex = records.find(r=>r.op===21 && r.w[0]===handle)?.w;
      data = asset?.rgba;
      if (bound || !id || asset?.id!==id || asset.width!==width || asset.height!==height ||
          !width || width>4096 || !height || height>4096 || !ArrayBuffer.isView(data) ||
          data.BYTES_PER_ELEMENT!==1 || data.byteLength!==4*width*height ||
          !(u(12)&1) || !profile.every((word,i)=>u(64+4*i)===word) ||
          !tex || tex[1]!==width || tex[2]!==height || tex[3]!==1 || tex[4]!==1 ||
          tex[5]!==6 || tex[6]!==1 || tex[7]!==1) throw Error("invalid RGBA8 mesh asset");
      bound = true;
    }
    if (op === 19) data = span(w[4],w[3]*24);
    if (op === 34) data = span(w[3],w[2]*4);
    if (op === 32) {
      if (pass || w[0] !== ++passes) throw Error("invalid KGPU pass");
      pass = true;
      data = span(w[2],w[1]*32);
      if (w[3]) depth = span(w[3],32);
    } else if (op === 40) {
      if (pass || p+size !== end) throw Error("invalid KGPU submit");
    } else if (op < 32 || op >= 48) {
      if (pass || (passes && op !== 23)) throw Error("late KGPU resource");
    } else {
      if (!pass) throw Error("missing KGPU pass");
      if (op === 37) pass = false;
    }
    records.push({op,w,data,depth});
    p += size;
  }
  if (asset !== undefined && !bound) throw Error("unexpected RGBA8 asset");
  if (records.length !== u(28) || records.at(-1)?.op !== 40 || passes !== u(48) ||
      resources !== u(52) || !!surface !== !!(u(12)&1)) throw Error("invalid KGPU counts");
  for (let i = 0; i < used.length; i++) if (!used[i]) zero(bulk+i*16,bulk+i*16+16);
  return {records, surface, id:dv.getBigUint64(16,true), epoch:u(24), reset:!!(u(12)&4),
          u, f:p=>dv.getFloat32(p,true)};
}

function createGPUPlayer(cfg = {}) {
  const formats = ["","rgba8unorm","bgra8unorm","rgba16float","r32uint","depth24plus",
                   "depth24plus-stencil8","depth32float","rgba8unorm-srgb","bgra8unorm-srgb"];
  const dimensions = ["","2d","2d-array","cube","cube-array"];
  const compare = [undefined,"never","less","less-equal","equal","greater","greater-equal","not-equal","always"];
  const filter = ["nearest","linear"], address = ["clamp-to-edge","repeat","mirror-repeat"];
  const load = ["clear","load"], store = ["store","discard"];
  const report = cfg.onGPUError || (error => console.error(error));
  let device = cfg.gpuDevice, context = cfg.gpuContext, format = cfg.gpuFormat || "bgra8unorm";
  let ready, observed, owned = false, closed = false, lost = false, busy = false;
  let live = new Map(), generations = new Map(), epoch, last = -1n, transition = false;

  function drop() {
    const old = live;
    live = new Map();
    generations = new Map();
    for (const entry of old.values()) entry.object.destroy?.();
  }
  function failed(error) {
    if (closed || lost) return;
    lost = true;
    drop();
    report(error);
  }
  function observe() {
    if (observed === device) return;
    observed = device;
    const dev = device;
    dev.lost?.then(info => { if (device === dev) failed(info); });
    dev.addEventListener?.("uncapturederror", e => { if (device === dev) failed(e.error); });
  }
  async function acquire() {
    const adapter = await globalThis.navigator?.gpu?.requestAdapter();
    if (!adapter) throw Error("WebGPU unavailable");
    const dev = await adapter.requestDevice();
    if (closed) { dev.destroy(); return; }
    owned = true;
    device = dev;
    observe();
  }
  function surfaceView() {
    if (!context) {
      const canvas = cfg.canvas || (cfg.doc || globalThis.document)?.querySelector("canvas");
      context = canvas?.getContext("webgpu");
      if (!context) throw Error("missing WebGPU canvas");
      context.configure({device,format,alphaMode:"opaque"});
    }
    return context.getCurrentTexture().createView();
  }
  function pipeline(shader,id) {
    const custom = cfg.gpuPipelines?.[id];
    if (custom) return device.createRenderPipeline(custom(device,shader,format));
    // Scene descriptors use the low byte for the instance stride. Profile
    // zero is the original triangle. Meshes use 1 (opaque) or 2 (alpha).
    const stride = id & 255, profile = id >>> 8;
    if (profile > 2 || (stride !== 64 && stride !== 80)) throw Error("unknown KGPU pipeline descriptor");
    if (profile && format !== "bgra8unorm") throw Error("mesh profile requires bgra8unorm");
    const entries = [
      {binding:0,visibility:1,buffer:{type:"uniform",hasDynamicOffset:true,minBindingSize:240}},
      {binding:1,visibility:2,texture:{}},
      {binding:2,visibility:2,sampler:{}}
    ];
    const layout = device.createPipelineLayout({bindGroupLayouts:[device.createBindGroupLayout({entries})]});
    const buffers = [];
    if (profile) buffers.push({arrayStride:32,stepMode:"vertex",attributes:[
      {shaderLocation:0,offset:0,format:"float32x3"},
      {shaderLocation:1,offset:12,format:"float32x3"},
      {shaderLocation:2,offset:24,format:"float32x2"}
    ]});
    const attributes = Array.from({length:stride/16},(_,i)=>({shaderLocation:i+(profile?3:0),offset:i*16,format:"float32x4"}));
    buffers.push({arrayStride:stride,stepMode:"instance",attributes});
    const target = {format};
    if (profile === 2) target.blend = {
      color:{srcFactor:"src-alpha",dstFactor:"one-minus-src-alpha"},
      alpha:{srcFactor:"one",dstFactor:"one-minus-src-alpha"}
    };
    const desc = {layout,vertex:{module:shader,entryPoint:"vs"+stride,buffers},
      fragment:{module:shader,entryPoint:"fs",targets:[target]}};
    if (profile) desc.depthStencil = {format:"depth24plus",depthCompare:"less",depthWriteEnabled:profile===1};
    return device.createRenderPipeline(desc);
  }

  function execute(frame) {
    const {u,f,surface} = frame;
    const get = h => {
      const entry = live.get(h);
      if (!entry) throw Error("missing KGPU resource");
      return entry.object;
    };
    let pass, encoder;
    const retired = [];
    for (const {op,w,data} of frame.records) {
      const [h,a,b,c,d,e,g,k,j] = w;
      if (op < 32 && op !== 23) {
        const slot = h & 65535, gen = h >>> 16, previous = generations.get(slot) || 0;
        if (!slot || gen <= previous || live.has(previous*65536+slot)) throw Error("stale KGPU handle");
        generations.set(slot,gen);
      }
      let object;
      switch (op) {
      case 16: object = device.createBuffer({size:a,usage:b}); break;
      case 17: object = device.createShaderModule({code:new TextDecoder("utf-8",{fatal:true}).decode(data)}); break;
      case 18:
        if (a) throw Error("expected render pipeline");
        object = pipeline(get(b),c);
        break;
      case 19: {
        const entries = [];
        for (let i=0; i<c; i++) {
          const p=d+i*24, kind=u(p+4), resource=get(u(p+8));
          entries.push({binding:u(p),resource:kind>=4 ? resource : {buffer:resource,offset:u(p+12),size:u(p+16)}});
        }
        object = device.createBindGroup({layout:get(a).getBindGroupLayout(b),entries});
        break;
      }
      case 20:
        object = get(a).createView({dimension:dimensions[b],format:formats[c],baseMipLevel:d,
          mipLevelCount:e,baseArrayLayer:g,arrayLayerCount:k});
        break;
      case 21:
        object = device.createTexture({size:[a,b,c],format:formats[d],usage:e,mipLevelCount:g,sampleCount:k});
        break;
      case 22:
        object = device.createSampler({magFilter:filter[a],minFilter:filter[b],mipmapFilter:filter[c],
          addressModeU:address[d],addressModeV:address[e],addressModeW:address[g],compare:compare[k],maxAnisotropy:j||1});
        break;
      case 23: retired.push(h); break;
      case 24: object = surfaceView(); break;
      case 48: device.queue.writeBuffer(get(h),a,data); break;
      case 49: device.queue.writeTexture({texture:get(h),mipLevel:a,origin:[0,0,b]},data,
                 {bytesPerRow:e,rowsPerImage:g},[c,d,1]); break;
      case 53: device.queue.writeTexture({texture:get(h)},data,
                 {bytesPerRow:4*b,rowsPerImage:c},[b,c,1]); break;
      case 32: {
        encoder ||= device.createCommandEncoder();
        const colorAttachments = [];
        for (let i=0; i<a; i++) {
          const p=b+32*i;
          colorAttachments.push({view:get(u(p)),resolveTarget:u(p+4)?get(u(p+4)):undefined,
            loadOp:load[u(p+8)],storeOp:store[u(p+12)],clearValue:[f(p+16),f(p+20),f(p+24),f(p+28)]});
        }
        const desc = {colorAttachments};
        if (c) {
          const flags = u(c+4), z = {view:get(u(c)),depthReadOnly:!(flags&1)||!!(flags&4),stencilReadOnly:!(flags&2)||!!(flags&8)};
          if (!z.depthReadOnly) Object.assign(z,{depthLoadOp:load[u(c+8)],depthStoreOp:store[u(c+12)],depthClearValue:f(c+16)});
          if (!z.stencilReadOnly) Object.assign(z,{stencilLoadOp:load[u(c+20)],stencilStoreOp:store[u(c+24)],stencilClearValue:u(c+28)});
          desc.depthStencilAttachment = z;
        }
        pass = encoder.beginRenderPass(desc);
        break;
      }
      case 33: pass.setPipeline(get(h)); break;
      case 34: pass.setBindGroup(h,get(a),Array.from({length:b},(_,i)=>u(c+i*4))); break;
      case 35: pass.setVertexBuffer(h,get(a),b,c); break;
      case 36: pass.draw(h,a,b,c); break;
      case 37: pass.end(); break;
      case 41: pass.setIndexBuffer(get(h),a?"uint32":"uint16",b,c); break;
      case 42: pass.drawIndexed(h,a,b,c|0,d); break;
      case 40: device.queue.submit(encoder?[encoder.finish()]:[]); break;
      }
      if (object) live.set(h,{object});
    }
    if (surface) live.delete(surface);
    for (const h of retired) {
      const obj = get(h);
      live.delete(h);
      obj.destroy?.();
    }
  }

  function replay(bytes,meta,asset) {
    if (closed || lost || busy) return -5;
    let frame;
    try { frame = decodeKGPU(bytes,asset); } catch { return -22; }
    const change = epoch !== undefined && frame.epoch > epoch;
    if (asset !== undefined && last >= 0n && !change && !transition) return -22;
    if (frame.id <= last || frame.epoch < epoch || (change !== frame.reset && !transition)) return -22;
    if (!device) {
      ready ||= acquire().catch(error => { failed(error); throw error; });
      // Synchronous capability writers retry once ready. Never hold a borrowed
      // WASM view across an await on their behalf.
      if (meta) { ready.catch(()=>{}); return -11; }
      return ready.then(()=>replay(bytes,undefined,asset));
    }
    busy = true;
    try {
      observe();
      if (change) drop();
      if (closed || lost) return -5;
      execute(frame);
      epoch = frame.epoch;
      last = frame.id;
      transition = false;
      return bytes.length;
    } catch (error) {
      failed(error);
      return -5;
    } finally { busy = false; }
  }
  return {
    replay,
    replayWithTextureAsset(bytes,asset) { return replay(bytes,undefined,asset); },
    get ready() { return ready; },
    mount(dev) {
      if (closed || busy || ready || live.size) throw Error("GPU player in use");
      device = dev;
    },
    reset(value) {
      if (closed || busy || lost || value <= epoch) return -22;
      transition = epoch !== undefined;
      epoch = value;
      drop();
      return 0;
    },
    close() {
      if (closed) return;
      closed = true;
      const dev = device;
      device = null;
      drop();
      if (owned) dev?.destroy();
    }
  };
}
