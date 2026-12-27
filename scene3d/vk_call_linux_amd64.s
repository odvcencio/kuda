//go:build linux && amd64 && !cgo && !kuda_static

#include "textflag.h"

// sysvArgs layout (matches vkSysVArgs in vk_dl_linux_amd64.go):
//   0:  fn
//   8:  a1 (DI)
//   16: a2 (SI)
//   24: a3 (DX)
//   32: a4 (CX)
//   40: a5 (R8)
//   48: a6 (R9)
//   56: a7 ([SP+0])
//   64: a8 ([SP+8])
//   72: a9 ([SP+16])
//   80: a10 ([SP+24])
//   88: ret (AX)
//
// Called on g0 stack via runtime.cgocall(vkCallSysVABI0, &args).
// Guarantees 16-byte SysV stack alignment before CALL.
GLOBL ·vkCallSysVABI0(SB), NOPTR|RODATA, $8
DATA  ·vkCallSysVABI0(SB)/8, $vkCallSysV(SB)

TEXT vkCallSysV(SB), NOSPLIT|NOFRAME, $0
	PUSHQ BP
	MOVQ  SP, BP
	SUBQ  $48, SP
	ANDQ  $-16, SP

	MOVQ DI, 32(SP)    // save &args across call
	MOVQ DI, R11

	MOVQ 8(R11), DI    // a1
	MOVQ 16(R11), SI   // a2
	MOVQ 24(R11), DX   // a3
	MOVQ 32(R11), CX   // a4
	MOVQ 40(R11), R8   // a5
	MOVQ 48(R11), R9   // a6

	MOVQ 56(R11), R10
	MOVQ R10, 0(SP)    // a7
	MOVQ 64(R11), R10
	MOVQ R10, 8(SP)    // a8
	MOVQ 72(R11), R10
	MOVQ R10, 16(SP)   // a9
	MOVQ 80(R11), R10
	MOVQ R10, 24(SP)   // a10

	MOVQ 0(R11), R10   // fn
	XORL AX, AX        // 0 vector args (non-vararg safety)
	CALL R10

	MOVQ 32(SP), R11
	MOVQ AX, 88(R11)   // ret
	XORL AX, AX
	MOVQ BP, SP
	POPQ BP
	RET
