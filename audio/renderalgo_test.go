package audio

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// rateClip is the test signal, stereo at 44100 Hz: in each channel two
// triangle waves gliding in pitch and some noise, in 16-bit steps so
// every sample is exact.
func rateClip(frames int) [][]float32 {
	tri := func(ph uint32) int32 {
		x := int32(ph >> 16)
		if x >= 32768 {
			x = 65535 - x
		}
		return 2*x - 32768
	}
	out := newPlanes(2, frames)
	seed := uint32(12345)
	for c := range 2 {
		var ph1, ph2 uint32
		for n := range frames {
			ph1 += uint32(21426000 + c*9000000 + n*150)
			ph2 += uint32(64000000 - c*11000000 - n*90)
			seed = seed*1664525 + 1013904223
			noise := int32(seed>>16) - 32768
			s := (tri(ph1)*10 + tri(ph2)*6 + noise*2) / 20
			out[c][n] = float32(s) / 32768
		}
	}
	return out
}

// writeFloatWAV writes planes as a 32-bit float WAV at rate.
func writeFloatWAV(path string, planes [][]float32, rate int) error {
	ch, frames := len(planes), len(planes[0])
	b := make([]byte, 44+frames*ch*4)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(36+frames*ch*4))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 3)
	binary.LittleEndian.PutUint16(b[22:], uint16(ch))
	binary.LittleEndian.PutUint32(b[24:], uint32(rate))
	binary.LittleEndian.PutUint32(b[28:], uint32(rate*ch*4))
	binary.LittleEndian.PutUint16(b[32:], uint16(ch*4))
	binary.LittleEndian.PutUint16(b[34:], 32)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(frames*ch*4))
	for n := range frames {
		for c := range ch {
			binary.LittleEndian.PutUint32(b[44+(n*ch+c)*4:], math.Float32bits(planes[c][n]))
		}
	}
	return os.WriteFile(path, b, 0o644)
}

// TestRateClip writes the clip the Chrome captures were made from to
// $AVRID_RATE_CLIP_DIR: clip.wav, and clip48.wav, its first channel
// at 48000 Hz.
func TestRateClip(t *testing.T) {
	dir := os.Getenv("AVRID_RATE_CLIP_DIR")
	if dir == "" {
		t.Skip("AVRID_RATE_CLIP_DIR not set")
	}
	if err := writeFloatWAV(filepath.Join(dir, "clip.wav"), rateClip(rateClipFrames), 44100); err != nil {
		t.Fatal(err)
	}
	if err := writeFloatWAV(filepath.Join(dir, "clip48.wav"), rateClip(48000)[:1], 48000); err != nil {
		t.Fatal(err)
	}
}

const rateClipFrames = 44100

type rateStep struct {
	quantum   int
	rate      float64
	keepPitch bool
}

// playSchedule plays in, at sampleRate, through a RendererAlgorithm, 128
// frames at a time as Web Audio pulls a media element, to the end of the
// stream, changing the rate and preservesPitch before the quanta steps
// give.
func playSchedule(in [][]float32, sampleRate int, steps []rateStep) [][]float32 {
	a := NewRendererAlgorithm(DefaultAlgorithmParams)
	a.Initialize(len(in), sampleRate, sampleRate/50, false)
	for off := 0; off < len(in[0]); off += 4096 {
		enqueue(a, in, off, 4096)
	}
	a.MarkEndOfStream()
	out := make([][]float32, len(in))
	buf := newPlanes(len(in), 128)
	rate := 1.0
	for q := 0; ; q++ {
		for len(steps) > 0 && steps[0].quantum <= q {
			rate = steps[0].rate
			a.SetPreservesPitch(steps[0].keepPitch)
			steps = steps[1:]
		}
		n := a.FillBuffer(buf, 0, 128, rate)
		if n == 0 {
			return out
		}
		for c := range out {
			out[c] = append(out[c], buf[c][:n]...)
		}
	}
}

func enqueue(a *RendererAlgorithm, in [][]float32, off, n int) {
	n = min(n, len(in[0])-off)
	p := make([][]float32, len(in))
	for c := range in {
		p[c] = in[c][off : off+n]
	}
	a.EnqueueBuffer(p, n, framesToTime(int64(off), a.SampleRate()))
}

func hashPlanes(p [][]float32, n int) string {
	h := sha256.New()
	var b [4]byte
	for _, c := range p {
		for _, v := range c[:n] {
			binary.LittleEndian.PutUint32(b[:], math.Float32bits(v))
			h.Write(b[:])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func silent(p [][]float32, i int) bool {
	for _, c := range p {
		if c[i] != 0 {
			return false
		}
	}
	return true
}

func TestRendererAlgorithmChrome(t *testing.T) {
	data, err := os.ReadFile("testdata/renderalgo.txt")
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(data)) {
		if strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		var sampleRate, channels int
		if _, err := fmt.Sscanf(f[0], "%dx%d", &sampleRate, &channels); err != nil {
			t.Fatal(err)
		}
		in := rateClip(sampleRate)[:channels]
		f = f[1:]
		var steps []rateStep
		for _, s := range strings.Split(f[0], ",") {
			var st rateStep
			var keep int
			if _, err := fmt.Sscanf(s, "%d:%g:%d", &st.quantum, &st.rate, &keep); err != nil {
				t.Fatal(err)
			}
			st.keepPitch = keep != 0
			steps = append(steps, st)
		}
		frames, _ := strconv.Atoi(f[1])
		total, _ := strconv.Atoi(f[2])
		out := playSchedule(in, sampleRate, steps)
		lead := 0
		for lead < len(out[0]) && silent(out, lead) {
			lead++
		}
		got := make([][]float32, channels)
		for c := range got {
			got[c] = out[c][lead:]
		}
		if len(got[0]) < frames {
			t.Errorf("%s: %d frames, Chrome has %d", f[0], len(got[0]), total)
			continue
		}
		if h := hashPlanes(got, frames); h != f[3] {
			t.Errorf("%s: the first %d frames differ from Chrome's: hash %s", f[0], frames, h)
		}
		if frames < total {
			continue
		}
		for c := range got {
			for i, v := range got[c][frames:] {
				if v != 0 {
					t.Errorf("%s: frame %d is %g past Chrome's last sound", f[0], frames+i, v)
					break
				}
			}
		}
	}
}

func TestRendererAlgorithmPassthrough(t *testing.T) {
	in := rateClip(10000)
	for _, rate := range []float64{1, 1.0011, 0.9989} {
		a := NewRendererAlgorithm(DefaultAlgorithmParams)
		a.Initialize(2, 44100, 882, false)
		enqueue(a, in, 0, 10000)
		out := newPlanes(2, 10100)
		n := a.FillBuffer(out, 100, 10000, rate)
		if n != 10000 || a.lastMode != fillPassthrough || a.EffectivePlaybackRate() != 1 {
			t.Fatalf("rate %v: %d frames in mode %d at %v", rate, n, a.lastMode, a.EffectivePlaybackRate())
		}
		for c := range in {
			for i := range in[c] {
				if out[c][100+i] != in[c][i] {
					t.Fatalf("rate %v: frame %d of channel %d is %g, not %g", rate, i, c, out[c][100+i], in[c][i])
				}
			}
		}
		if a.FillBuffer(out, 0, 128, rate) != 0 {
			t.Fatalf("rate %v: frames past the end", rate)
		}
	}
	a := NewRendererAlgorithm(DefaultAlgorithmParams)
	a.Initialize(2, 44100, 882, false)
	if a.chooseBufferMode(1.0012) != fillWSOLA || a.chooseBufferMode(0.9988) != fillWSOLA {
		t.Error("rates outside 881/882 to 882/881 pass through")
	}
	enqueue(a, in, 0, 10000)
	if a.FillBuffer(newPlanes(2, 128), 0, 128, 0) != 0 || a.BufferedFrames() != 10000 {
		t.Error("rate 0 plays")
	}
}

func TestRendererAlgorithmLengths(t *testing.T) {
	in := rateClip(rateClipFrames)
	for _, rate := range []float64{0.5, 0.8, 1.3, 2.5} {
		for _, keep := range []bool{true, false} {
			out := playSchedule(in, 44100, []rateStep{{0, rate, keep}})
			ratio := float64(len(out[0])) * rate / rateClipFrames
			if ratio < 0.97 || ratio > 1.03 {
				t.Errorf("rate %v keep pitch %v: %d frames for %d", rate, keep, len(out[0]), rateClipFrames)
			}
		}
	}
}

func TestRendererAlgorithmQueue(t *testing.T) {
	a := NewRendererAlgorithm(DefaultAlgorithmParams)
	a.Initialize(2, 44100, 882, false)
	if a.QueueCapacity() != 8820 || a.QueuePlaybackThreshold() != 8820 {
		t.Fatalf("capacity %d threshold %d", a.QueueCapacity(), a.QueuePlaybackThreshold())
	}
	in := rateClip(rateClipFrames)
	enqueue(a, in, 0, 8819)
	if a.IsQueueFull() || a.IsQueueAdequateForPlayback() {
		t.Error("8819 frames fill the queue")
	}
	enqueue(a, in, 8819, 1)
	if !a.IsQueueFull() || !a.IsQueueAdequateForPlayback() {
		t.Error("8820 frames do not fill the queue")
	}
	if ts, ok := a.FrontTimestamp(); !ok || ts != 0 {
		t.Errorf("front timestamp %v %v", ts, ok)
	}
	a.FillBuffer(newPlanes(2, 8819), 0, 8819, 1)
	if ts, ok := a.FrontTimestamp(); !ok || ts != framesToTime(8819, 44100) {
		t.Errorf("front timestamp %v %v", ts, ok)
	}
	for _, want := range []int{17640, 35280, 70560, 132300, 132300} {
		a.IncreasePlaybackThreshold()
		if a.QueueCapacity() != want || a.QueuePlaybackThreshold() != want {
			t.Errorf("capacity %d, want %d", a.QueueCapacity(), want)
		}
	}
	a.FlushBuffers()
	if a.QueueCapacity() != 8820 || a.BufferedFrames() != 0 {
		t.Error("flush keeps the queue")
	}
	if _, ok := a.FrontTimestamp(); ok {
		t.Error("an empty queue has a front timestamp")
	}
	a.SetLatencyHint(time.Millisecond, true)
	if a.QueuePlaybackThreshold() != 1764 || a.QueueCapacity() != 8820 {
		t.Errorf("hint below the minimum: threshold %d capacity %d", a.QueuePlaybackThreshold(), a.QueueCapacity())
	}
	a.SetLatencyHint(time.Second, true)
	a.FlushBuffers()
	if a.QueuePlaybackThreshold() != 44100 || a.QueueCapacity() != 44100 {
		t.Errorf("hint of a second: threshold %d capacity %d", a.QueuePlaybackThreshold(), a.QueueCapacity())
	}
	a.SetLatencyHint(10*time.Second, true)
	if a.QueuePlaybackThreshold() != 132300 {
		t.Errorf("hint above the maximum: threshold %d", a.QueuePlaybackThreshold())
	}
	a.SetLatencyHint(0, false)
	if a.QueuePlaybackThreshold() != 8820 {
		t.Errorf("cleared hint: threshold %d", a.QueuePlaybackThreshold())
	}
	e := NewRendererAlgorithm(DefaultAlgorithmParams)
	e.Initialize(1, 48000, 960, true)
	if e.QueueCapacity() != 24000 || e.olaWindowSize != 960 || e.candidates != 1440 {
		t.Errorf("encrypted at 48000: capacity %d window %d", e.QueueCapacity(), e.olaWindowSize)
	}

	a.SetPreservesPitch(false)
	enqueue(a, in, 0, 8192)
	if a.FillBuffer(newPlanes(2, 128), 0, 128, 1.5) != 128 {
		t.Fatal("the resampler plays nothing")
	}
	if a.BufferedFrames() != 8192-512+int(512-128*1.5) {
		t.Errorf("buffered %d with the resampler's", a.BufferedFrames())
	}
}

func TestRendererAlgorithmChannelMask(t *testing.T) {
	in := rateClip(rateClipFrames)
	a := NewRendererAlgorithm(DefaultAlgorithmParams)
	a.Initialize(2, 44100, 882, false)
	a.SetChannelMask([]bool{true, false})
	enqueue(a, in, 0, rateClipFrames)
	out := newPlanes(2, 8000)
	a.FillBuffer(out, 0, 8000, 1.5)
	full := playSchedule(in[:1], 44100, []rateStep{{0, 1.5, true}})
	for i := range 8000 {
		if out[0][i] != full[0][i] || out[1][i] != 0 {
			t.Fatalf("frame %d: %g %g, want %g 0", i, out[0][i], out[1][i], full[0][i])
		}
	}
}

func TestRendererAlgorithmAllocs(t *testing.T) {
	in := rateClip(rateClipFrames)
	for _, c := range []struct {
		rate float64
		keep bool
	}{{1, true}, {1.5, true}, {0.7, true}, {1.5, false}} {
		a := NewRendererAlgorithm(DefaultAlgorithmParams)
		a.Initialize(2, 44100, 882, false)
		a.SetPreservesPitch(c.keep)
		buf := newPlanes(2, 128)
		planes := [][]float32{in[0][:1024], in[1][:1024]}
		for range 64 {
			a.EnqueueBuffer(planes, 1024, 0)
			for a.BufferedFrames() > 8192 {
				a.FillBuffer(buf, 0, 128, c.rate)
			}
		}
		n := testing.AllocsPerRun(50, func() {
			a.EnqueueBuffer(planes, 1024, 0)
			for a.BufferedFrames() > 8192 {
				a.FillBuffer(buf, 0, 128, c.rate)
			}
		})
		if n != 0 {
			t.Errorf("rate %v keep pitch %v: %v allocations a buffer", c.rate, c.keep, n)
		}
	}
}

// TestPeriodicHanning holds the windows to glibc 2.39's cosf, as Chrome
// calls it, for the sample rates' window sizes.
func TestPeriodicHanning(t *testing.T) {
	h := sha256.New()
	var b [4]byte
	for _, rate := range []int{8000, 11025, 16000, 22050, 24000, 32000, 44100, 48000, 88200, 96000, 176400, 192000, 384000} {
		w := timeToFrames(olaWindowDuration, rate)
		w += w & 1
		for _, n := range []int{w, 2 * w} {
			win := make([]float32, n)
			periodicHanning(win)
			for _, v := range win {
				binary.LittleEndian.PutUint32(b[:], math.Float32bits(v))
				h.Write(b[:])
			}
		}
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != "895e84a7d0ed3b731059dec6febc6f3a2dd16fe2f8256fead4efadf58afa13b8" {
		t.Errorf("windows hash %s", got)
	}
}

// TestFMALanes holds fmaLanes to an exact a*b+c rounded once, on random
// values and on ones whose float64 sum lands on a float32 tie.
func TestFMALanes(t *testing.T) {
	exact := func(a, b, c float32) float32 {
		x := new(big.Float).SetPrec(200).SetFloat64(float64(a))
		x.Mul(x, new(big.Float).SetFloat64(float64(b)))
		x.Add(x, new(big.Float).SetFloat64(float64(c)))
		f, _ := x.Float32()
		return f
	}
	r := rand.New(rand.NewPCG(1, 2))
	ties := 0
	for i := range 200000 {
		var x, y, acc [8]float32
		for j := range 8 {
			x[j] = float32(r.NormFloat64())
			y[j] = float32(r.NormFloat64())
			acc[j] = float32(r.NormFloat64())
			if i%2 == 1 {
				// a*b exactly a float32 tie, 3m having 25 bits, and c so
				// small that the float64 sum rounds onto the tie.
				m := uint32(0x800000+r.IntN(0x2aaaaa)) | 1
				x[j] = float32(m) * 0x1p-23
				y[j] = 1.5
				acc[j] = float32(math.Copysign(0x1p-60, r.NormFloat64()))
				if math.Float64bits(float64(x[j])*float64(y[j])+float64(acc[j]))&0x1fffffff == 0x10000000 {
					ties++
				}
			}
		}
		want := acc
		for j := range 8 {
			want[j] = exact(x[j], y[j], want[j])
		}
		fmaLanes(&acc, x[:], y[:])
		if acc != want {
			t.Fatalf("%v*%v: %v, want %v", x, y, acc, want)
		}
	}
	if ties == 0 {
		t.Error("no ties tried")
	}
}

// BenchmarkRendererAlgorithm plays a second of stereo audio a run.
func BenchmarkRendererAlgorithm(b *testing.B) {
	in := rateClip(rateClipFrames)
	for _, c := range []struct {
		name string
		rate float64
		keep bool
	}{{"wsola1.5", 1.5, true}, {"wsola0.75", 0.75, true}, {"resample1.5", 1.5, false}} {
		b.Run(c.name, func(b *testing.B) {
			a := NewRendererAlgorithm(DefaultAlgorithmParams)
			a.Initialize(2, 44100, 882, false)
			a.SetPreservesPitch(c.keep)
			buf := newPlanes(2, 128)
			planes := [][]float32{in[0][:1024], in[1][:1024]}
			for b.Loop() {
				for range 344 {
					for a.BufferedFrames() < 8192 {
						a.EnqueueBuffer(planes, 1024, 0)
					}
					a.FillBuffer(buf, 0, 128, c.rate)
				}
			}
		})
	}
}
