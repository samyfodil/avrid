package kern

const gaussAsm = true

// gaussBlockAsm selects gaussBlock16, which needs AVX2.
var gaussBlockAsm = avx2
