//go:build !(linux && (amd64 || arm64)) && !darwin && !windows

package host

import "github.com/samyfodil/avrid/video"

func videoAccelerator() video.Accelerator { return nil }
