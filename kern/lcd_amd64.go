package kern

// lcdAsm selects BlendLCD's kernel, which gathers with AVX2.
var lcdAsm = avx2

const lcdBlock = 8
