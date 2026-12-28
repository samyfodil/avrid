package aac

import (
	"os"
	"testing"

	"github.com/samyfodil/avrid/media"
)

// clip is a test file's AAC track: its configuration and packets.
type clip struct {
	asc            []byte
	rate, channels int
	packets        [][]byte
}

func readClip(t testing.TB, name string) clip {
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	f, err := media.Open(b)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	tr := f.Tracks[0]
	c := clip{asc: tr.Private}
	if len(c.asc) > 0 {
		if c.rate, c.channels, err = StreamConfig(c.asc); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	for _, fr := range f.Frames {
		if fr.Track == 0 {
			c.packets = append(c.packets, fr.Data)
		}
	}
	return c
}

// TestDecodeAllocs checks that decoding allocates nothing once the
// decoder has its buffers.
func TestDecodeAllocs(t *testing.T) {
	for _, name := range []string{"lc_st_48.m4a", "lc_71.m4a", "main_st.m4a", "ltp_st.m4a", "ld_st_48.m4a", "eld_st_48.m4a", "lc_st_22.aac", "he_st_44.m4a", "he_mono_32.m4a", "he_imp.m4a", "hev2_44.m4a", "hev2_imp.m4a"} {
		c := readClip(t, name)
		d, err := New(c.asc, c.rate, c.channels)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, p := range c.packets {
			d.Decode(p)
		}
		i := 0
		allocs := testing.AllocsPerRun(20, func() {
			d.Decode(c.packets[i%len(c.packets)])
			i++
		})
		if allocs != 0 {
			t.Errorf("%s: %v allocations per packet", name, allocs)
		}
	}
}

var fuzzClips = []string{"lc_st_48.m4a", "lc_51.m4a", "lc_hex.m4a", "main_st.m4a", "ltp_st.m4a", "ld_st_48.m4a", "eld_mono_44.m4a", "he_st_44.m4a", "hev2_44.m4a", "lc_30.aac", "he_st_44.aac"}

// FuzzDecode feeds a broken packet amid a clip's packets, and a broken
// AudioSpecificConfig, and checks that nothing panics.
func FuzzDecode(f *testing.F) {
	recoverPanics = false
	defer func() { recoverPanics = true }()
	var clips []clip
	for _, name := range fuzzClips {
		c := readClip(f, name)
		clips = append(clips, c)
		f.Add(uint8(len(clips)-1), c.packets[3], c.asc)
	}
	f.Fuzz(func(t *testing.T, which uint8, pkt, asc []byte) {
		c := clips[int(which)%len(clips)]
		if d, err := New(asc, c.rate, c.channels); err == nil {
			d.Decode(c.packets[0])
			d.Decode(pkt)
		}
		d, err := New(c.asc, c.rate, c.channels)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range c.packets[:3] {
			d.Decode(p)
		}
		d.Decode(pkt)
		d.Decode(c.packets[3])
		d.Decode(pkt[:len(pkt)/2])
		d.Decode(c.packets[4])
	})
}

// BenchmarkDecode decodes clips packet by packet; the metric is seconds
// of audio decoded per second.
func BenchmarkDecode(b *testing.B) {
	for _, name := range []string{"lc_st_48.m4a", "lc_51.m4a", "main_st.m4a", "ltp_st.m4a", "eld_st_48.m4a", "he_st_44.m4a", "hev2_44.m4a"} {
		b.Run(name, func(b *testing.B) {
			c := readClip(b, name)
			d, err := New(c.asc, c.rate, c.channels)
			if err != nil {
				b.Fatal(err)
			}
			samples := 0
			for i := 0; i < b.N; i++ {
				out, _ := d.Decode(c.packets[i%len(c.packets)])
				if len(out) > 0 {
					samples += len(out[0])
				}
			}
			b.ReportMetric(float64(samples)/float64(d.Rate())/b.Elapsed().Seconds(), "x-realtime")
		})
	}
}
