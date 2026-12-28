package audio

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math"
	"os"
	"testing"
)

// samplesHash is the first 16 bytes of the SHA-256 of b's channels, one
// after the other, as little-endian float32.
func samplesHash(b *Buffer) string {
	h := sha256.New()
	var w [4]byte
	for _, ch := range b.Data {
		for _, v := range ch {
			binary.LittleEndian.PutUint32(w[:], math.Float32bits(v))
			h.Write(w[:])
		}
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// aacChrome is what Chrome 143's decodeAudioData gives an AAC file at the
// file's rate: the length 0 for one it rejects.
type aacChrome struct {
	name     string
	flips    []int // bits of the file flipped, at byte*8+bit
	rate     float32
	channels int
	length   int
	hash     string
}

// TestDecodeAACChrome decodes AAC files, and files with bits flipped in
// their frames, and checks the samples against Chrome's, bit for bit.
// ltp_tools.aac is ltp_mono.aac with long-term prediction and pulses of
// random lags, gains and amplitudes written into its frames, which
// FFmpeg's encoder does not use. Chrome stops at the first frame that
// fails to decode, and rejects hev2_imp.m4a, whose implicit PS makes
// stereo of a stream that opened mono.
func TestDecodeAACChrome(t *testing.T) {
	for _, c := range []aacChrome{
		{"lc_st_22.aac", nil, 22050, 2, 17408, "f4d7d3f07eda73e4a0e6bec33ea07b8b"},
		{"lc_30.aac", nil, 32000, 3, 14336, "cfed30dbfa0251e396cda6b4ab01bacd"},
		{"ltp_mono.aac", nil, 48000, 1, 25600, "e166fa7c9b459cfb7ef4e53dba1248b7"},
		{"ltp_tools.aac", nil, 48000, 1, 25600, "b14538303f689f8dfa7d2ca61c0c5f04"},
		{"lc_cut.aac", nil, 22050, 2, 8192, "4f980e3dbe83623ddc83f8caf76f5ed9"},
		{"lc_junk.aac", nil, 22050, 2, 17408, "f4d7d3f07eda73e4a0e6bec33ea07b8b"},
		{"lc_id3.aac", nil, 22050, 2, 17408, "f4d7d3f07eda73e4a0e6bec33ea07b8b"},
		{"lc_crc.aac", nil, 22050, 2, 17408, "f4d7d3f07eda73e4a0e6bec33ea07b8b"},
		{"apple_lc_44.m4a", nil, 44100, 2, 26560, "4d8d0d41f885350e20dfa5c6d13f408a"},
		{"eld_mono_44.m4a", nil, 44100, 1, 26880, "a8fa893dc50f32957d20ab6ee20e9d44"},
		{"eld_st_48.m4a", nil, 48000, 2, 28928, "8ff6884d34529cbcf5851b9931085a4c"},
		{"lc_51.m4a", nil, 48000, 6, 19200, "11ece6fd0353ccebb64b0d926307021d"},
		{"lc_71.m4a", nil, 48000, 8, 14399, "0c2da5e1b9a369487a6ad410a2d7b279"},
		{"lc_hex.m4a", nil, 44100, 6, 13230, "8a6db6a0a776d36846441f130ccde4f9"},
		{"lc_mono_44.m4a", nil, 44100, 1, 22050, "e53169f81c0bc031bd2e89d5c379e13c"},
		{"lc_mono_8.m4a", nil, 8000, 1, 7200, "6bc5093b35f1655bbf34d33341bc878c"},
		{"lc_pns_st.m4a", nil, 44100, 2, 26460, "d9b90ea38fb63d3eb3af8d92d7ea77d1"},
		{"lc_st_48.m4a", nil, 48000, 2, 28800, "6a9b1a496a629f6c618011c74b917854"},
		{"lc_st_96.m4a", nil, 96000, 2, 28799, "61dd6be92232e7e9ad25cc372812b9b1"},
		{"ld_st_48.m4a", nil, 48000, 2, 29184, "bede9725628cb91f46cd4c40a0279d4f"},
		{"ltp_st.m4a", nil, 44100, 2, 26460, "80c8cacbd2812cc5ca425f6950cf0411"},
		{"main_st.m4a", nil, 44100, 2, 26460, "74e01577f62620267e60b4ab5f923ecd"},
		{"mpeg2_st.m4a", nil, 44100, 2, 22050, "e776f6da4a85064600281390d258d28e"},
		{"he_imp.m4a", nil, 44100, 2, 32768, "d1d331412f6b938db9e6c7e82d053d78"},
		{"he_mono_32.m4a", nil, 32000, 2, 22464, "4a338d3ba72d85de6c14c641946ef82f"},
		{"he_st_44.aac", nil, 44100, 2, 32768, "d1d331412f6b938db9e6c7e82d053d78"},
		{"he_st_44.m4a", nil, 44100, 2, 30656, "1319be548542fd47413d45aecc893012"},
		{"hev2_44.aac", nil, 44100, 2, 32768, "62a5c4726e671012e9f9443131e823d2"},
		{"hev2_44.m4a", nil, 44100, 2, 30656, "6f6913222ee5c7f830b2131ea99bbe57"},
		{"hev2_44.aac", []int{16447}, 44100, 2, 32768, "23625fa22ee8b4b85bca1f9c90d818cf"},
		{"hev2_44.aac", []int{4279, 11819, 16498}, 44100, 2, 32768, "847c5c719b9cad9417e84cbf49ecf1fd"},
		{"hev2_44.aac", []int{13355, 33311, 1296, 10598, 3833, 20875, 17949, 29693, 17633, 33641}, 44100, 2, 2048, "dadf3adc42be258093bd60d729805cc0"},
		{"hev2_imp.m4a", nil, 44100, 0, 0, ""},
		{"lc_st_22.aac", []int{48701}, 22050, 2, 17408, "f4d7d3f07eda73e4a0e6bec33ea07b8b"},
		{"lc_st_22.aac", []int{9169, 22885, 32802}, 22050, 2, 17408, "f463f9a5fe58e5e09647dbe91cd4c5e8"},
		{"lc_st_22.aac", []int{22118, 6487, 8946, 44198, 21387, 15619, 48734, 37312, 5572, 14376}, 22050, 2, 1024, "41cf206d5619d8de128fe354df0d2f72"},
		{"ltp_mono.aac", []int{19029}, 48000, 1, 25600, "db970e0b83242fbe57bb542235484107"},
		{"ltp_mono.aac", []int{25537, 20382, 14532}, 48000, 1, 12288, "20e8ee0d4e2e1fbbc3cc468e452a481d"},
		{"ltp_mono.aac", []int{27843, 17160, 7088, 28338, 24811, 28059, 27464, 25898, 6559, 15395}, 48000, 1, 13312, "445eb016c9eeed930f4bc50c9efd5196"},
		{"lc_30.aac", []int{26989}, 32000, 3, 14336, "767abd0c541338035b692963dc9b5ad8"},
		{"lc_30.aac", []int{20039, 17003, 24502}, 32000, 3, 5120, "e720d02ac1ab4525b851ee269bc531c5"},
		{"lc_30.aac", []int{40913, 5292, 23229, 11579, 17112, 14607, 3297, 38446, 4966, 21264}, 32000, 3, 7168, "e1c5ca085a7aec1da930c401bffbea8f"},
	} {
		b, err := os.ReadFile("../aac/testdata/" + c.name)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range c.flips {
			b[f/8] ^= 1 << (f % 8)
		}
		name := c.name
		if c.flips != nil {
			name += " (flipped)"
		}
		buf, ok := Decode(b, c.rate)
		switch {
		case !ok:
			if c.length != 0 {
				t.Errorf("%s: rejected", name)
			}
		case c.length == 0:
			t.Errorf("%s: decoded, Chrome rejects it", name)
		case len(buf.Data) != c.channels || buf.length() != c.length:
			t.Errorf("%s: %d channels of %d samples, want %d of %d", name, len(buf.Data), buf.length(), c.channels, c.length)
		case samplesHash(buf) != c.hash:
			t.Errorf("%s: samples differ from Chrome's", name)
		}
	}
}
