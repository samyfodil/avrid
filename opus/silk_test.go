package opus

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// oggPackets splits an Ogg stream into its packets.
func oggPackets(b []byte) ([][]byte, error) {
	var pkts [][]byte
	var cur []byte
	for len(b) > 0 {
		if len(b) < 27 || string(b[:4]) != "OggS" {
			return nil, errors.New("bad ogg page")
		}
		nseg := int(b[26])
		if len(b) < 27+nseg {
			return nil, errors.New("short ogg page")
		}
		segs := b[27 : 27+nseg]
		data := b[27+nseg:]
		for _, s := range segs {
			if len(data) < int(s) {
				return nil, errors.New("short ogg segment")
			}
			cur = append(cur, data[:s]...)
			data = data[s:]
			if s < 255 {
				pkts = append(pkts, cur)
				cur = nil
			}
		}
		b = data
	}
	return pkts, nil
}

// silkTestDecoder does what opus_decode_frame does for SILK-only
// packets, with no CELT.
type silkTestDecoder struct {
	t         testing.TB
	dec       silkDecoder
	ctl       silkControl
	channels  int
	prevMode  int
	frameSize int
	stereo    int
	bandwidth int
	fs        int
	pcm       []int16
	buf       [2 * 960]int16
	rd        rangeDecoder
}

func newSILKTestDecoder(t testing.TB, channels, fs int) *silkTestDecoder {
	d := &silkTestDecoder{t: t, channels: channels, fs: fs, frameSize: fs / 50}
	d.dec.init()
	d.ctl.channelsAPI = channels
	d.ctl.apiRate = fs
	return d
}

// packet is opus_decode_native for one SILK-only packet.
func (d *silkTestDecoder) packet(p []byte) error {
	var pp parsedPacket
	if err := parsePacket(p, false, &pp); err != nil {
		return err
	}
	if packetMode(pp.toc) != modeSILK {
		return fmt.Errorf("not a SILK packet: toc %#x", pp.toc)
	}
	d.frameSize = samplesPerFrame(pp.toc, d.fs)
	d.bandwidth = packetBandwidth(pp.toc)
	d.stereo = packetChannels(pp.toc)
	off := pp.payload
	for i := 0; i < pp.count; i++ {
		if err := d.frame(p[off:off+pp.size[i]], d.frameSize, false); err != nil {
			return err
		}
		off += pp.size[i]
	}
	return nil
}

// fecPacket is opus_decode_native with decode_fec set: it fills the
// frameSize samples lost before packet p, from p's LBRR data.
func (d *silkTestDecoder) fecPacket(p []byte, frameSize int) error {
	var pp parsedPacket
	if err := parsePacket(p, false, &pp); err != nil {
		return err
	}
	pfs := samplesPerFrame(pp.toc, d.fs)
	if frameSize < pfs {
		return d.conceal(frameSize)
	}
	if err := d.conceal(frameSize - pfs); err != nil {
		return err
	}
	d.frameSize = pfs
	d.bandwidth = packetBandwidth(pp.toc)
	d.stereo = packetChannels(pp.toc)
	return d.frame(p[pp.payload:pp.payload+pp.size[0]], pfs, true)
}

// conceal is opus_decode_native with no data.
func (d *silkTestDecoder) conceal(frameSize int) error {
	for done := 0; done < frameSize; {
		n := len(d.pcm)
		if err := d.frame(nil, frameSize-done, false); err != nil {
			return err
		}
		done += (len(d.pcm) - n) / d.channels
	}
	return nil
}

// frame is opus_decode_frame for a SILK frame, or a lost one.
func (d *silkTestDecoder) frame(data []byte, frameSize int, fec bool) error {
	lostFrame := len(data) <= 1
	audiosize := d.frameSize
	if lostFrame {
		frameSize = min(frameSize, d.frameSize)
		audiosize = frameSize
		if d.prevMode == 0 {
			d.pcm = append(d.pcm, make([]int16, audiosize*d.channels)...)
			return nil
		}
		f20 := d.fs / 50
		if audiosize > f20 {
			for audiosize > 0 {
				n := min(audiosize, f20)
				if err := d.frame(nil, n, false); err != nil {
					return err
				}
				audiosize -= n
			}
			return nil
		}
		if audiosize < f20 && audiosize > f20/2 {
			audiosize = f20 / 2
		}
	} else {
		d.rd.init(data)
	}
	frameSize = audiosize
	d.ctl.payloadMs = max(10, 1000*audiosize/d.fs)
	lost := silkPacketLost
	if !lostFrame {
		lost = silkDecodeNormal
		if fec {
			lost = silkDecodeLBRR
		}
		d.ctl.channelsInternal = d.stereo
		switch d.bandwidth {
		case bandNarrow:
			d.ctl.internalRate = 8000
		case bandMedium:
			d.ctl.internalRate = 12000
		default:
			d.ctl.internalRate = 16000
		}
	}
	decoded := 0
	for decoded < frameSize {
		n, ret := d.dec.decode(&d.ctl, lost, decoded == 0, &d.rd, d.buf[:])
		if ret != 0 {
			if lost == silkDecodeNormal {
				return fmt.Errorf("silk_Decode: %d", ret)
			}
			n = frameSize
			d.pcm = append(d.pcm, make([]int16, n*d.channels)...)
		} else {
			d.pcm = append(d.pcm, d.buf[:n*d.channels]...)
		}
		decoded += n
	}
	if !lostFrame && !fec && d.rd.tell()+17 <= 8*len(data) {
		d.t.Errorf("a SILK frame of %d bytes has CELT redundancy, which this test ignores", len(data))
	}
	d.prevMode = modeSILK
	return nil
}

type chromeExpectation struct {
	channels, frames int
	hashes           [][]string
}

func readChromeExpectations(t *testing.T) map[string]chromeExpectation {
	f, err := os.Open(filepath.Join("testdata", "chrome.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	m := map[string]chromeExpectation{}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 3 {
			continue
		}
		var e chromeExpectation
		var err1, err2 error
		e.channels, err1 = strconv.Atoi(fields[1])
		e.frames, err2 = strconv.Atoi(fields[2])
		if err1 != nil || err2 != nil || len(fields) != 3+e.channels {
			t.Fatalf("bad chrome.txt line for %s", fields[0])
		}
		for _, h := range fields[3:] {
			e.hashes = append(e.hashes, strings.Split(h, ","))
		}
		m[fields[0]] = e
	}
	return m
}

// decodeClip decodes an Ogg Opus SILK clip, returning its interleaved
// samples with the pre-skip dropped.
func decodeClip(t testing.TB, name string) ([]int16, int) {
	pcm, channels, preskip := decodeClipAt(t, name, 48000)
	return pcm[min(len(pcm), preskip*channels):], channels
}

// decodeClipAt decodes an Ogg Opus SILK clip at rate fs, returning its
// interleaved samples, channel count and pre-skip.
func decodeClipAt(t testing.TB, name string, fs int) ([]int16, int, int) {
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	pkts, err := oggPackets(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(pkts) < 2 || len(pkts[0]) < 19 || string(pkts[0][:8]) != "OpusHead" {
		t.Fatal("no OpusHead")
	}
	channels := int(pkts[0][9])
	preskip := int(binary.LittleEndian.Uint16(pkts[0][10:]))
	d := newSILKTestDecoder(t, channels, fs)
	for i, p := range pkts[2:] {
		if err := d.packet(p); err != nil {
			t.Fatalf("%s: packet %d: %v", name, i, err)
		}
	}
	return d.pcm, channels, preskip
}

func TestSILKMatchesChrome(t *testing.T) {
	exp := readChromeExpectations(t)
	if len(exp) == 0 {
		t.Fatal("no expectations")
	}
	for name, e := range exp {
		if !strings.HasPrefix(name, "silk_") {
			continue
		}
		t.Run(name, func(t *testing.T) {
			pcm, channels := decodeClip(t, name)
			if channels != e.channels {
				t.Fatalf("%d channels, want %d", channels, e.channels)
			}
			if len(pcm) < e.frames*channels {
				t.Fatalf("%d samples, want %d", len(pcm)/channels, e.frames)
			}
			for c := 0; c < channels; c++ {
				for b, want := range e.hashes[c] {
					h := fnv.New32a()
					for i := b * 960; i < min(e.frames, (b+1)*960); i++ {
						v := uint16(pcm[i*channels+c])
						h.Write([]byte{byte(v), byte(v >> 8)})
					}
					if got := fmt.Sprintf("%08x", h.Sum32()); got != want {
						t.Fatalf("channel %d: block %d (samples %d-%d) differs: %s, want %s", c, b, b*960, (b+1)*960, got, want)
					}
				}
			}
		})
	}
}

// checkLibopus decodes the clips a libopus expectation file names at the
// rates it gives, with decode run on each clip's packets, and compares the
// interleaved output, pre-skip kept, with libopus 1.4's.
func checkLibopus(t *testing.T, file string, decode func(d *silkTestDecoder, pkts [][]byte) error) {
	b, err := os.ReadFile(filepath.Join("testdata", file))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) != 4 || strings.HasPrefix(line, "#") {
			continue
		}
		fs, err1 := strconv.Atoi(f[1])
		samples, err2 := strconv.Atoi(f[2])
		if err1 != nil || err2 != nil {
			t.Fatalf("bad line %q", line)
		}
		n++
		c, err := os.ReadFile(filepath.Join("testdata", f[0]))
		if err != nil {
			t.Fatal(err)
		}
		pkts, err := oggPackets(c)
		if err != nil || len(pkts) < 2 || len(pkts[0]) < 19 {
			t.Fatalf("%s: bad clip", f[0])
		}
		d := newSILKTestDecoder(t, int(pkts[0][9]), fs)
		if err := decode(d, pkts[2:]); err != nil {
			t.Fatalf("%s at %d Hz: %v", f[0], fs, err)
		}
		h := fnv.New32a()
		for _, v := range d.pcm {
			h.Write([]byte{byte(v), byte(uint16(v) >> 8)})
		}
		if got := fmt.Sprintf("%08x", h.Sum32()); len(d.pcm) != samples || got != f[3] {
			t.Errorf("%s at %d Hz: %d samples hashing to %s, want %d and %s", f[0], fs, len(d.pcm), got, samples, f[3])
		}
	}
	if n == 0 {
		t.Fatal("no expectations")
	}
}

// TestSILKRates checks output rates other than 48 kHz, which Chrome does
// not use.
func TestSILKRates(t *testing.T) {
	checkLibopus(t, "libopus_rates.txt", func(d *silkTestDecoder, pkts [][]byte) error {
		for _, p := range pkts {
			if err := d.packet(p); err != nil {
				return err
			}
		}
		return nil
	})
}

// TestSILKFEC recovers every third packet, from the second, from the
// LBRR data of the next, as opus_decode with decode_fec does.
func TestSILKFEC(t *testing.T) {
	checkLibopus(t, "libopus_fec.txt", func(d *silkTestDecoder, pkts [][]byte) error {
		for i, p := range pkts {
			if i%3 != 1 || i+1 == len(pkts) {
				if err := d.packet(p); err != nil {
					return err
				}
				continue
			}
			var pp parsedPacket
			if err := parsePacket(p, false, &pp); err != nil {
				return err
			}
			if err := d.fecPacket(pkts[i+1], pp.count*samplesPerFrame(pp.toc, d.fs)); err != nil {
				return err
			}
		}
		return nil
	})
}

func TestSILKDecodeAllocs(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "silk_wb20s.opus"))
	if err != nil {
		t.Fatal(err)
	}
	pkts, err := oggPackets(b)
	if err != nil {
		t.Fatal(err)
	}
	pkts = pkts[2:]
	var dec silkDecoder
	dec.init()
	ctl := silkControl{channelsAPI: 2, channelsInternal: 2, apiRate: 48000, internalRate: 16000, payloadMs: 20}
	var out [2 * 960]int16
	var rd rangeDecoder
	i := 0
	allocs := testing.AllocsPerRun(200, func() {
		p := pkts[i%len(pkts)]
		i++
		var pp parsedPacket
		if parsePacket(p, false, &pp) != nil {
			return
		}
		lost := silkDecodeNormal
		if i%7 == 0 {
			lost = silkPacketLost
		}
		rd.init(p[pp.payload : pp.payload+pp.size[0]])
		dec.decode(&ctl, lost, true, &rd, out[:])
	})
	if allocs != 0 {
		t.Fatalf("%v allocations per decode", allocs)
	}
}

// FuzzSILK feeds arbitrary bytes as SILK frames, in configurations and
// with losses the input chooses, to one decoder.
func FuzzSILK(f *testing.F) {
	for _, name := range []string{"silk_wb20s.opus", "silk_nb60.opus", "silk_mb20.opus", "silk_wb10.opus"} {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			f.Fatal(err)
		}
		pkts, err := oggPackets(b)
		if err != nil {
			f.Fatal(err)
		}
		var seed []byte
		for _, p := range pkts[2:6] {
			cfg := byte(0x20) // decode, 20 ms, WB, mono
			switch name {
			case "silk_wb20s.opus":
				cfg |= 0x40
			case "silk_nb60.opus":
				cfg = 0x30
			case "silk_mb20.opus":
				cfg = 0x21
			case "silk_wb10.opus":
				cfg = 0x12
			}
			seed = append(seed, cfg, byte(min(len(p)-1, 255)))
			seed = append(seed, p[1:min(len(p), 256)]...)
		}
		f.Add(byte(1), seed)
		f.Add(byte(0x12), seed)
	}
	f.Fuzz(func(t *testing.T, setup byte, in []byte) {
		var dec silkDecoder
		dec.init()
		rates := [5]int{8000, 12000, 16000, 24000, 48000}
		ctl := silkControl{channelsAPI: 1 + int(setup&1), apiRate: rates[int(setup>>1&7)%5]}
		var out [2 * 960]int16
		var rd rangeDecoder
		for len(in) >= 2 {
			cfg, n := in[0], int(in[1])
			in = in[2:]
			n = min(n, len(in))
			data := in[:n]
			in = in[n:]
			// cfg: bits 0-1 bandwidth, 2-3 lost flag, 4-5 duration, 6 stereo, 7 reset.
			if cfg&0x80 != 0 {
				dec.reset()
			}
			ctl.internalRate = [4]int{8000, 12000, 16000, 16000}[cfg&3]
			lost := int(cfg >> 2 & 3)
			if lost == 3 {
				lost = silkPacketLost
			}
			ms := [4]int{10, 20, 40, 60}[cfg>>4&3]
			ctl.payloadMs = ms
			ctl.channelsInternal = 1 + int(cfg>>6&1)
			rd.init(data)
			want := ms * ctl.apiRate / 1000
			for done := 0; done < want; {
				got, ret := dec.decode(&ctl, lost, done == 0, &rd, out[:])
				if ret != 0 || got <= 0 {
					break
				}
				if got > 20*ctl.apiRate/1000 {
					t.Fatalf("decode gave %d samples", got)
				}
				done += got
			}
		}
	})
}
