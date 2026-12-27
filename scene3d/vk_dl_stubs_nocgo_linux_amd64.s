//go:build linux && amd64 && !cgo && !kuda_static

#include "textflag.h"

GLOBL ·vkDlopenABI0(SB), NOPTR|RODATA, $8
DATA  ·vkDlopenABI0(SB)/8, $vkDlopenStub(SB)
TEXT vkDlopenStub(SB), NOSPLIT|NOFRAME, $0-0
	JMP kuda_vk_dlopen(SB)

GLOBL ·vkDlsymABI0(SB), NOPTR|RODATA, $8
DATA  ·vkDlsymABI0(SB)/8, $vkDlsymStub(SB)
TEXT vkDlsymStub(SB), NOSPLIT|NOFRAME, $0-0
	JMP kuda_vk_dlsym(SB)

GLOBL ·vkDlcloseABI0(SB), NOPTR|RODATA, $8
DATA  ·vkDlcloseABI0(SB)/8, $vkDlcloseStub(SB)
TEXT vkDlcloseStub(SB), NOSPLIT|NOFRAME, $0-0
	JMP kuda_vk_dlclose(SB)
