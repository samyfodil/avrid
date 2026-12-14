//go:build !linux || android

package gpu

func mayHaveGPU() bool { return true }
