package host

import (
	"errors"

	"github.com/samyfodil/avrid/h264"
	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/video"
)

// VideoAccelerator is the machine's hardware video decoders, for
// video.SetAccelerator: VA-API on Linux, VideoToolbox on macOS and Media
// Foundation on Windows; nil where there are none.
func VideoAccelerator() video.Accelerator { return videoAccelerator() }

var errHWVideo = errors.New("host: hardware video decoder failed")

// surfaceAccel is an h264.Accelerator that decodes each picture slot into
// a surface the pictures are read back from.
type surfaceAccel interface {
	h264.Accelerator
	// read reads the w×h picture of slot back from its top-left, valid
	// until release.
	read(slot, w, h int) (video.HWPicture, error)
	// release ends the reads.
	release()
	close()
}

// sampler is a surfaceAccel that decodes whole access units: it is given
// each before the decoder parses it.
type sampler interface {
	sample(au []byte) error
}

// h264HW is a video.HWDecoder of an h264.Decoder whose pictures acc
// decodes, as FFmpeg's h264 decoder drives a hwaccel: the pictures come
// out in the order and at the times they do in software.
type h264HW struct {
	dec  h264.Decoder
	acc  surfaceAccel
	pics []video.HWPicture
}

func newH264HW(acc surfaceAccel, avcC []byte) (*h264HW, error) {
	d := &h264HW{acc: acc}
	d.dec.Accel = acc
	if len(avcC) > 0 && d.dec.Configure(avcC) != nil {
		acc.close()
		return nil, errHWVideo
	}
	return d, nil
}

func (d *h264HW) Decode(data []byte, tag int, pts media.Time) error {
	d.acc.release()
	d.pics = d.pics[:0]
	if s, ok := d.acc.(sampler); ok {
		if err := s.sample(data); err != nil {
			return err
		}
	}
	if err := d.dec.Decode(data, int64(tag)); err != nil {
		return err
	}
	return d.collect()
}

func (d *h264HW) Flush() error {
	d.acc.release()
	d.pics = d.pics[:0]
	d.dec.Flush()
	return d.collect()
}

func (d *h264HW) collect() error {
	for i := range d.dec.Frames() {
		f := d.dec.Frame(i)
		if f.OneField || f.ChromaFormat != 1 {
			return errHWVideo
		}
		p, err := d.acc.read(f.Slot, f.W, f.H)
		if err != nil {
			return err
		}
		p.W, p.H, p.Chroma, p.Depth, p.Tag, p.Colour = f.W, f.H, 1, f.BitDepth, int(f.Tag), f.Colour
		d.pics = append(d.pics, p)
	}
	return nil
}

func (d *h264HW) Pictures() int                 { return len(d.pics) }
func (d *h264HW) Picture(i int) video.HWPicture { return d.pics[i] }

func (d *h264HW) Reset() {
	d.acc.release()
	d.pics = d.pics[:0]
	d.dec.Reset()
}

func (d *h264HW) Close() {
	d.acc.release()
	d.pics = nil
	d.dec.Release()
	d.acc.close()
}
