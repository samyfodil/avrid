package host

import "github.com/samyfodil/avrid/audio"

func audioDevice() audio.Device { return pulseDevice{} }
