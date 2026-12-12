package kern

// NEON, which the arm64 kernels use, is mandatory on arm64.
const (
	gradAsm       = true
	fullRunAsm    = true
	gaussAsm      = true
	gaussBlockAsm = true
)
