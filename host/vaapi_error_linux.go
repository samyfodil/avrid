//go:build linux && (amd64 || arm64)

package host

import (
	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/video"
)

// vaDecoder has a decoder's failures logged as VaapiVideoDecoder logs a
// kDecodeError of its AcceleratedVideoDecoder: SetErrorState's message,
// which the element's MediaError then gives.
type vaDecoder struct{ video.HWDecoder }

func (d vaDecoder) Decode(data []byte, tag int, pts media.Time) error {
	return vaFailed(d.HWDecoder.Decode(data, tag, pts))
}

func (d vaDecoder) Flush() error { return vaFailed(d.HWDecoder.Flush()) }

func vaFailed(err error) error {
	if err == nil {
		return nil
	}
	return &video.LoggedError{Log: "VaapiVideoDecoder: error decoding stream", Err: err}
}
