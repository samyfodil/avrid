package kern

import "golang.org/x/sys/cpu"

// gradAsm selects GradientRow's kernel, which needs AVX2 and FMA3.
var gradAsm = cpu.X86.HasAVX2 && cpu.X86.HasFMA

// fullRunAsm selects FullRun's kernel, which needs SSE2 only.
const fullRunAsm = true
