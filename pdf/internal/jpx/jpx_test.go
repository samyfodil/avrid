package jpx

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Each file was made by opj_compress (OpenJPEG 2.5.0) with the options its
// name says (pdf-notes' gen.py), and each hash is of opj_decompress's
// decode of it: the samples must match OpenJPEG's, the decoder PDFium
// draws JPX images with, bit for bit.
var refDecodes = []struct{ file, sum string }{
	{"gray53.j2k", "6dcef9005ec2d79cd08b9af18c7fbef981bcd3d14b251ef964314a266db6263e"},
	{"jp2gray.jp2", "6dcef9005ec2d79cd08b9af18c7fbef981bcd3d14b251ef964314a266db6263e"},
	{"rgb53_LRCP.j2k", "2acdd957e122a32f652c8f5f742ec580c3ce1d2291fe00985c2d215ca8971b3c"},
	{"rgb53_RLCP.j2k", "2acdd957e122a32f652c8f5f742ec580c3ce1d2291fe00985c2d215ca8971b3c"},
	{"rgb53_RPCL.j2k", "2acdd957e122a32f652c8f5f742ec580c3ce1d2291fe00985c2d215ca8971b3c"},
	{"rgb53_PCRL.j2k", "2acdd957e122a32f652c8f5f742ec580c3ce1d2291fe00985c2d215ca8971b3c"},
	{"rgb53_CPRL.j2k", "2acdd957e122a32f652c8f5f742ec580c3ce1d2291fe00985c2d215ca8971b3c"},
	{"tiles_off.j2k", "93c97f2fd65df883de1b7cec5d6f7f54969550a041f1e50571dc8395d75ed318"},
	{"tileparts.j2k", "f9adbcfb5b7fae2d550bb80b872ccb7d46630b97b35c7498e7d2e385b631fbf3"},
	{"mode63.j2k", "d8f12e6f0c9e8ac82410bcf00820909b696e4fb04e5da0dc43a60e7690d189e0"},
	{"mode1.j2k", "d8f12e6f0c9e8ac82410bcf00820909b696e4fb04e5da0dc43a60e7690d189e0"},
	{"mode4.j2k", "d8f12e6f0c9e8ac82410bcf00820909b696e4fb04e5da0dc43a60e7690d189e0"},
	{"mode8.j2k", "d8f12e6f0c9e8ac82410bcf00820909b696e4fb04e5da0dc43a60e7690d189e0"},
	{"mode32.j2k", "d8f12e6f0c9e8ac82410bcf00820909b696e4fb04e5da0dc43a60e7690d189e0"},
	{"mode2.j2k", "d8f12e6f0c9e8ac82410bcf00820909b696e4fb04e5da0dc43a60e7690d189e0"},
	{"sub420.j2k", "46b0a0a3fcd9416c58b82edd39dbcfd50c954d564b163ff89e6bbcf2bbc8feb1"},
	{"sub_odd.j2k", "ac953dc58e51c348d81daa21674dfa58188d30f41304996986f27e6f20eb5e54"},
	{"deep16.j2k", "5dd029dc43ac83ffa5fd4a6e041c634b210087e6de1bc00133b21eabaee9571d"},
	{"signed12.j2k", "c9e5e51710cb078d6f41eea979eb4262781a96e201952b9a8370c6a8a6ea8e71"},
	{"roi.j2k", "7dbd43e771fa1b846a788f9f1d183b509246d3453d7fbdeabdf470bad6d06d87"},
	{"roi97.j2k", "3b6e52b88108dd5638012237e999dd1cfcd7cdac19e194b92b7f9157b735bb33"},
	{"poc.j2k", "7dbd43e771fa1b846a788f9f1d183b509246d3453d7fbdeabdf470bad6d06d87"},
	{"rgb97.j2k", "0a1bf96db787bf5eac633e502714b12dde2e955e32729e52155e05308799c656"},
	{"levels0.j2k", "e482bcd4c5f205199eb5015a6cbd1333d48a14affdbdc861eb899d9c987d1fae"},
	{"thin.j2k", "8e2d8b6f39db26af51bac29676803c51ca177f625587d85d8685e0c8f4c47b8d"},
	{"thin2.j2k", "6fbdbd63fade1dda7c7d91eed0631b6540a344e32a4d78c33d00748e430f4f76"},
	{"tiny1x1.j2k", "4ceb70c6340d20ed2aee88d777facdda1788889a3d5739984cec499a89a1c302"},
	{"odd_off.j2k", "6c33495fb40b346a6aa96f264f364dc1f7a67c7363b089c9e74bbd7e07a180cd"},
	{"gray97_layers.j2k", "a88886b2173e6bc6050ffd1d8a9c1d363e2c7cb1b905418a3b2e202ec55f8679"},
	{"mode63_97.j2k", "b6b056e5845af748b31afa7b866a5f04460f193149ef98a77456bc72748a983a"},
	{"tiles97.j2k", "646aeafced5130ead6adb6cb25e29aeddda284d2bad54ed344d6be0d5ea5eb56"},
	{"bits2.j2k", "6003f29cfcaa3d554a74936cc796c76f8881109fb2c01192e81462c0198894f4"},
}

func sampleHash(img *Image) string {
	h := sha256.New()
	for _, c := range img.Comps {
		s := 0
		if c.Signed {
			s = 1
		}
		fmt.Fprintf(h, "%d %d %d %d\n", c.W, c.H, c.Prec, s)
		b := make([]byte, 4*len(c.Data))
		for i, v := range c.Data {
			binary.LittleEndian.PutUint32(b[4*i:], uint32(v))
		}
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func TestReference(t *testing.T) {
	for _, tc := range refDecodes {
		data, err := os.ReadFile(filepath.Join("testdata", tc.file))
		if err != nil {
			t.Fatal(err)
		}
		img, err := Decode(data, Options{})
		if err != nil {
			t.Errorf("%s: %v", tc.file, err)
			continue
		}
		if got := sampleHash(img); got != tc.sum {
			t.Errorf("%s: samples differ from OpenJPEG's", tc.file)
		}
	}
}

// Decoded at reduced resolution, against opj_decompress -r.
var reducedDecodes = []struct {
	reduce    int
	file, sum string
}{
	{1, "tiles_off.j2k", "946cb286e182f42b05382f42677f1b559b255b5da38282220cd891c113f8f0f8"},
	{1, "rgb97.j2k", "7a9fd4b6b77af9791a4adb4364aa01c17be2f65a5ee8839222e3d38b3d3f5de6"},
	{1, "sub_odd.j2k", "a8431560d8e30130faa9224c0b32adf61f6dce03d38ac741132a85597115afa6"},
	{1, "poc.j2k", "8513e2febf94f140b62031475e678d9dd565f298236ce3627f49658a3cbd16e1"},
	{1, "mode63_97.j2k", "7e4caeac92d575aea5e921a8789566b80b3d14e14e8a3ce1e14f126e75341a16"},
	{2, "tiles_off.j2k", "d09be6a63075eb45c984b4dcedb97054bc6720d2b46830c89fb3b85e58f85722"},
	{2, "rgb97.j2k", "b8e869463881d1803a4d3557e7f377cf28d93ceda8ea0ed88c5dc9a39da9d3c5"},
}

func TestReduce(t *testing.T) {
	for _, tc := range reducedDecodes {
		img, err := Decode(readTest(t, tc.file), Options{Reduce: tc.reduce})
		if err != nil {
			t.Errorf("%s: %v", tc.file, err)
			continue
		}
		if got := sampleHash(img); got != tc.sum {
			t.Errorf("%s reduced %d: samples differ from OpenJPEG's", tc.file, tc.reduce)
		}
	}
	// More than the resolutions there are fails, as in OpenJPEG.
	if _, err := Decode(readTest(t, "levels0.j2k"), Options{Reduce: 1}); err == nil {
		t.Error("levels0.j2k decoded with a resolution dropped")
	}
}

func readTest(t testing.TB, name string) []byte {
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// jp2 wraps a codestream in a JP2 file with the given header boxes.
func jp2(cs []byte, hdr ...[]byte) []byte {
	b := func(typ string, body ...[]byte) []byte {
		n := 8
		for _, x := range body {
			n += len(x)
		}
		out := binary.BigEndian.AppendUint32(nil, uint32(n))
		out = append(out, typ...)
		for _, x := range body {
			out = append(out, x...)
		}
		return out
	}
	out := append([]byte(nil), jp2Sig...)
	out = append(out, b("ftyp", []byte("jp2 \x00\x00\x00\x00jp2 "))...)
	out = append(out, b("jp2h", hdr...)...)
	return append(out, b("jp2c", cs)...)
}

func rawBox(typ string, body []byte) []byte {
	out := binary.BigEndian.AppendUint32(nil, uint32(8+len(body)))
	return append(append(out, typ...), body...)
}

func TestPalette(t *testing.T) {
	cs := readTest(t, "gray53.j2k")
	gray, err := Decode(cs, Options{})
	if err != nil {
		t.Fatal(err)
	}
	pclr := []byte{1, 0, 3, 7, 7, 0x8f}
	for i := range 256 {
		pclr = append(pclr, byte(i), byte(255-i), byte(i>>4), byte(i))
	}
	cmap := []byte{0, 0, 1, 0, 0, 0, 1, 1, 0, 0, 1, 2}
	f := jp2(cs, rawBox("colr", []byte{1, 0, 0, 0, 0, 0, 16}), rawBox("pclr", pclr), rawBox("cmap", cmap))
	img, err := Decode(f, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if img.Space != SRGB || len(img.Comps) != 3 || img.Comps[2].Prec != 16 {
		t.Fatalf("space %v, %d comps", img.Space, len(img.Comps))
	}
	for i, v := range gray.Comps[0].Data {
		want := [3]int32{v, 255 - v, (v>>4)<<8 | v}
		for c := range 3 {
			if img.Comps[c].Data[i] != want[c] {
				t.Fatalf("sample %d comp %d: %d, want %d", i, c, img.Comps[c].Data[i], want[c])
			}
		}
	}
	idx, err := Decode(f, Options{IgnorePalette: true})
	if err != nil || len(idx.Comps) != 1 || sampleHash(idx) != sampleHash(gray) {
		t.Fatalf("IgnorePalette: %v", err)
	}
}

func TestChannelDefinitions(t *testing.T) {
	cs := readTest(t, "rgb53_LRCP.j2k")
	plain, err := Decode(cs, Options{})
	if err != nil {
		t.Fatal(err)
	}
	// Channel 0 is blue, 1 green, 2 red.
	cdef := []byte{0, 3, 0, 0, 0, 0, 0, 3, 0, 1, 0, 0, 0, 2, 0, 2, 0, 0, 0, 1}
	img, err := Decode(jp2(cs, rawBox("colr", []byte{1, 0, 0, 0, 0, 0, 16}), rawBox("cdef", cdef)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	for c, from := range []int{2, 1, 0} {
		if !slices.Equal(img.Comps[c].Data, plain.Comps[from].Data) {
			t.Fatalf("comp %d is not channel %d", c, from)
		}
	}
	// An incomplete list is an error (I.5.3.6), as for OpenJPEG.
	short := append([]byte{0, 2}, cdef[2:14]...)
	if _, err := Decode(jp2(cs, rawBox("cdef", short)), Options{}); err == nil {
		t.Fatal("incomplete cdef decoded")
	}
}

func TestBad(t *testing.T) {
	data := readTest(t, "rgb53_RPCL.j2k")
	for n := 0; n < len(data); n += 7 {
		Decode(data[:n], Options{})
	}
	if _, err := Decode(data, Options{MaxSamples: 1000}); err != errLimit {
		t.Fatalf("over the sample budget: %v", err)
	}
	if _, err := Decode(data[:len(data)/2], Options{}); err == nil {
		t.Fatal("a truncated codestream decoded")
	}
}

func FuzzDecode(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.j*")
	for _, p := range files {
		data, err := os.ReadFile(p)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data, uint8(0))
		f.Add(data, uint8(1))
	}
	f.Fuzz(func(t *testing.T, data []byte, reduce uint8) {
		decode(data, Options{MaxSamples: 1 << 18, Reduce: int(reduce % 4)})
	})
}

func BenchmarkDecode(b *testing.B) {
	name := os.Getenv("JPX_BENCH")
	var data []byte
	if name != "" {
		var err error
		if data, err = os.ReadFile(name); err != nil {
			b.Fatal(err)
		}
	} else {
		data = readTest(b, "rgb97.j2k")
	}
	// The caller's memory: one arena, reset for each decode.
	pool := make([]int32, 1<<25)
	off := 0
	alloc := func(n int) []int32 {
		if off+n > len(pool) {
			b.Fatal("benchmark arena too small")
		}
		s := pool[off : off+n : off+n]
		off += n
		clear(s)
		return s
	}
	b.ReportAllocs()
	for b.Loop() {
		off = 0
		if _, err := Decode(data, Options{Alloc: alloc, MaxSamples: 1 << 26}); err != nil {
			b.Fatal(err)
		}
	}
}
