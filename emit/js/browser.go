package js

// BrowserCoreRuntime returns the minified standalone core browser ES module
// (GSXM, WASM slice bridge, managed navigation, live WS/SSE, lazy GPU loader).
func BrowserCoreRuntime() []byte {
	b, err := EmitBrowserCore(true)
	if err != nil {
		panic(err)
	}
	return b
}

// BrowserGPURuntime returns the minified standalone KGPU v2 decoder and WebGPU
// player ES module, loaded lazily when a page contains [data-shimu-scene].
func BrowserGPURuntime() []byte {
	b, err := EmitGPUV2(true)
	if err != nil {
		panic(err)
	}
	return b
}

// BrowserRuntime returns the minified standalone core browser ES module.
// KGPU v2 is split into BrowserGPURuntime / EmitGPUV2 and lazy-loaded on demand.
func BrowserRuntime() []byte {
	return BrowserCoreRuntime()
}
