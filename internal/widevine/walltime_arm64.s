//go:build (windows || darwin || linux) && arm64

#include "textflag.h"

// wallTimeTrampoline implements cdm::Host::GetCurrentWallTime() (returns double in D0)
// for AAPCS64 (Windows ARM64, macOS ARM64, Linux ARM64). It forwards to the Go callback
// stored in wallTimeBitsFn (which returns IEEE-754 float64 bits in R0) and moves R0 -> F0.
TEXT ·wallTimeTrampoline(SB), NOSPLIT|NOFRAME, $0
	STP.W (R29, R30), -32(RSP)   // save FP/LR on 16-byte aligned stack
	MOVD RSP, R29
	MOVD R27, 16(RSP)            // preserve callee-saved R27 (Go assembler REGTMP)
	MOVD ·wallTimeBitsFn(SB), R9 // R0 (this) preserved
	CALL (R9)                    // result bits in R0
	FMOVD R0, F0                 // return double in D0
	MOVD 16(RSP), R27
	LDP.P 32(RSP), (R29, R30)
	RET

// func wallTimeTrampolineAddr() uintptr
TEXT ·wallTimeTrampolineAddr(SB), NOSPLIT, $0-8
	MOVD $·wallTimeTrampoline(SB), R0
	MOVD R0, ret+0(FP)
	RET
