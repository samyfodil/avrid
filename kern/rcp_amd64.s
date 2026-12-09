#include "textflag.h"

// func RcpFast(x float32) float32
TEXT ·RcpFast(SB), NOSPLIT, $0-12
	MOVSS x+0(FP), X0
	RCPSS X0, X0
	MOVSS X0, ret+8(FP)
	RET
