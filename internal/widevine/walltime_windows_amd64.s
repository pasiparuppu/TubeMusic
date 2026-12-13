//go:build windows && amd64

#include "textflag.h"

// wallTimeTrampoline implements cdm::Host::GetCurrentWallTime() (returns double in XMM0)
// for the Microsoft x64 ABI. It forwards to the Go callback stored in wallTimeBitsFn
// (which returns IEEE-754 float64 bits in RAX) and moves RAX -> XMM0.
TEXT ·wallTimeTrampoline(SB), NOSPLIT|NOFRAME, $0
	SUBQ $40, SP                 // 8-byte alignment + 32-byte MS x64 shadow space
	MOVQ ·wallTimeBitsFn(SB), AX
	CALL AX                      // RCX (this) preserved; result bits in RAX
	MOVQ AX, X0                  // return double in XMM0
	ADDQ $40, SP
	RET

// func wallTimeTrampolineAddr() uintptr
TEXT ·wallTimeTrampolineAddr(SB), NOSPLIT, $0-8
	LEAQ ·wallTimeTrampoline(SB), AX
	MOVQ AX, ret+0(FP)
	RET
