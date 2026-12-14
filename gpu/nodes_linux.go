//go:build linux && !android

package gpu

import (
	"os"
	"path/filepath"
)

// mayHaveGPU reports whether the system has a device node a GPU's driver
// draws through: a DRM render node, NVIDIA's control device or WSL's
// DirectX one. Without one, every Vulkan or GL device runs on the CPU.
func mayHaveGPU() bool {
	if m, _ := filepath.Glob("/dev/dri/renderD*"); len(m) > 0 {
		return true
	}
	for _, p := range []string{"/dev/nvidiactl", "/dev/dxg"} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}
