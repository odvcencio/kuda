//go:build linux && amd64 && !cgo && !kuda_static

package scene3d

import (
	"runtime"
	"unsafe"

	_ "github.com/odvcencio/kuda/scene3d/internal/fakecgo"
)

// Dynamic linker imports under CGO_ENABLED=0 (zero CGo, zero external Go deps).
//
//go:cgo_import_dynamic kuda_vk_dlopen dlopen "libdl.so.2"
//go:cgo_import_dynamic kuda_vk_dlsym dlsym "libdl.so.2"
//go:cgo_import_dynamic kuda_vk_dlclose dlclose "libdl.so.2"
//go:cgo_import_dynamic _ _ "libdl.so.2"

//go:linkname runtimeCgocall runtime.cgocall
func runtimeCgocall(fn uintptr, arg unsafe.Pointer) int32

var (
	vkCallSysVABI0 uintptr
	vkDlopenABI0   uintptr
	vkDlsymABI0    uintptr
	vkDlcloseABI0  uintptr
)

type vkSysVArgs struct {
	fn  uintptr
	a1  uintptr
	a2  uintptr
	a3  uintptr
	a4  uintptr
	a5  uintptr
	a6  uintptr
	a7  uintptr
	a8  uintptr
	a9  uintptr
	a10 uintptr
	ret uintptr
}

func vkCall(fn uintptr, args ...uintptr) uintptr {
	var a vkSysVArgs
	a.fn = fn
	switch len(args) {
	case 10:
		a.a10 = args[9]
		fallthrough
	case 9:
		a.a9 = args[8]
		fallthrough
	case 8:
		a.a8 = args[7]
		fallthrough
	case 7:
		a.a7 = args[6]
		fallthrough
	case 6:
		a.a6 = args[5]
		fallthrough
	case 5:
		a.a5 = args[4]
		fallthrough
	case 4:
		a.a4 = args[3]
		fallthrough
	case 3:
		a.a3 = args[2]
		fallthrough
	case 2:
		a.a2 = args[1]
		fallthrough
	case 1:
		a.a1 = args[0]
	}
	runtimeCgocall(vkCallSysVABI0, unsafe.Pointer(&a))
	return a.ret
}

func vkDlopen(name string) uintptr {
	b := append([]byte(name), 0)
	// RTLD_NOW = 2
	h := vkCall(vkDlopenABI0, uintptr(unsafe.Pointer(&b[0])), 2)
	runtime.KeepAlive(b)
	return h
}

func vkDlsym(handle uintptr, name string) uintptr {
	b := append([]byte(name), 0)
	sym := vkCall(vkDlsymABI0, handle, uintptr(unsafe.Pointer(&b[0])))
	runtime.KeepAlive(b)
	return sym
}

func vkDlclose(handle uintptr) {
	if handle != 0 {
		vkCall(vkDlcloseABI0, handle)
	}
}
