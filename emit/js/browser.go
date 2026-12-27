package js

import _ "embed"

//go:embed browser.js
var browserJS string

// BrowserRuntime is a single dependency-free ES module. The player and the
// standalone scene loader deliberately share the same KGPU decoder.
func BrowserRuntime() []byte {
	return []byte(gpuV2JS + "\n" + browserJS)
}
