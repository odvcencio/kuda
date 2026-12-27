//go:build linux && amd64 && cgo && !kuda_static

package scene3d

/*
#cgo LDFLAGS: -ldl
#include <dlfcn.h>
#include <stdint.h>

typedef uintptr_t (*vk_fn10_t)(uintptr_t, uintptr_t, uintptr_t, uintptr_t, uintptr_t,
                               uintptr_t, uintptr_t, uintptr_t, uintptr_t, uintptr_t);

static uintptr_t kuda_vk_call10(uintptr_t fn,
                                uintptr_t a1, uintptr_t a2, uintptr_t a3, uintptr_t a4, uintptr_t a5,
                                uintptr_t a6, uintptr_t a7, uintptr_t a8, uintptr_t a9, uintptr_t a10) {
  return ((vk_fn10_t)fn)(a1, a2, a3, a4, a5, a6, a7, a8, a9, a10);
}

static uintptr_t kuda_vk_dlsym(uintptr_t h, const char *name) {
  return (uintptr_t)dlsym((void *)h, name);
}

static void kuda_vk_dlclose(uintptr_t h) {
  dlclose((void *)h);
}
*/
import "C"
import "unsafe"

func vkCall(fn uintptr, args ...uintptr) uintptr {
	var a [10]uintptr
	copy(a[:], args)
	return uintptr(C.kuda_vk_call10(
		C.uintptr_t(fn),
		C.uintptr_t(a[0]), C.uintptr_t(a[1]), C.uintptr_t(a[2]), C.uintptr_t(a[3]), C.uintptr_t(a[4]),
		C.uintptr_t(a[5]), C.uintptr_t(a[6]), C.uintptr_t(a[7]), C.uintptr_t(a[8]), C.uintptr_t(a[9]),
	))
}

func vkDlopen(name string) uintptr {
	b := append([]byte(name), 0)
	return uintptr(C.dlopen((*C.char)(unsafe.Pointer(&b[0])), C.RTLD_NOW))
}

func vkDlsym(handle uintptr, name string) uintptr {
	b := append([]byte(name), 0)
	return uintptr(C.kuda_vk_dlsym(C.uintptr_t(handle), (*C.char)(unsafe.Pointer(&b[0]))))
}

func vkDlclose(handle uintptr) {
	if handle != 0 {
		C.kuda_vk_dlclose(C.uintptr_t(handle))
	}
}
