//go:build (darwin || linux) && amd64

#include "textflag.h"

// wallTimeTrampoline implements cdm::Host::GetCurrentWallTime() (returns double in XMM0)
// for the System V AMD64 ABI. It forwards to the Go callback stored in wallTimeBitsFn
// (which returns IEEE-754 float64 bits in RAX) and moves RAX -> XMM0.
TEXT ·wallTimeTrampoline(SB), NOSPLIT|NOFRAME, $0
	SUBQ $8, SP                  // 16-byte stack alignment before CALL
	MOVQ ·wallTimeBitsFn(SB), AX
	CALL AX                      // RDI (this) preserved; result bits in RAX
	MOVQ AX, X0                  // return double in XMM0
	ADDQ $8, SP
	RET

// func wallTimeTrampolineAddr() uintptr
TEXT ·wallTimeTrampolineAddr(SB), NOSPLIT, $0-8
	LEAQ ·wallTimeTrampoline(SB), AX
	MOVQ AX, ret+0(FP)
	RET
