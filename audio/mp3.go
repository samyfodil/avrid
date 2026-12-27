package audio

import "github.com/samyfodil/avrid/mp3"

// mp3Decoder is FFmpeg's fixed-point mp3 decoder, its 16-bit samples
// made float as AudioBuffer does.
type mp3Decoder struct {
	d *mp3.Decoder
	// avRate is AVCodecContext.sample_rate, which a frame takes when it
	// gets its buffer, before decode_frame sets it to the frame's rate;
	// frameRate is what the last frames took.
	avRate, frameRate int
	out               [][]float32
}

func newMP3Decoder(rate int) *mp3Decoder {
	return &mp3Decoder{d: mp3.NewDecoder(), avRate: rate, frameRate: rate}
}

func (m *mp3Decoder) Decode(pkt []byte) ([][]float32, error) {
	pcm, err := m.d.Decode(pkt)
	if err != nil || len(pcm) == 0 {
		return nil, err
	}
	m.frameRate, m.avRate = m.avRate, m.d.Rate()
	m.out = m.out[:0]
	for c, p := range pcm {
		if c == cap(m.out) {
			m.out = append(m.out, nil)
		}
		m.out = m.out[:c+1]
		o := m.out[c][:0]
		for _, v := range p {
			o = append(o, s16Float(v))
		}
		m.out[c] = o
	}
	return m.out, nil
}

func (m *mp3Decoder) Reset() { m.d.Reset() }

func (m *mp3Decoder) rate() int { return m.frameRate }
