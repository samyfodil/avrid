#include "textflag.h"

// func RcpFast(x float32) float32
TEXT ·RcpFast(SB), NOSPLIT, $0-12
	FMOVS x+0(FP), F0
	WORD  $0x5EA1D801 // FRECPE S1, S0
	WORD  $0x5E21FC02 // FRECPS S2, S0, S1
	FMULS F1, F2, F2
	FMOVS F2, ret+8(FP)
	RET
