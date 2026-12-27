package video

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"image/png"
	"math/rand/v2"
	"os"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/pagemem"
)

func open(t *testing.T, name string) (*Player, []string) {
	ext := ".webm"
	if strings.HasPrefix(name, "h264") {
		ext = ".mp4"
	}
	b, err := os.ReadFile("testdata/" + name + ext)
	if err != nil {
		t.Fatal(err)
	}
	f, err := media.Open(b)
	if err != nil {
		t.Fatal(err)
	}
	sums, err := os.ReadFile("testdata/" + name + ".md5")
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, l := range strings.Split(string(sums), "\n") {
		if f := strings.Split(l, ","); len(f) == 6 && !strings.HasPrefix(l, "#") {
			want = append(want, strings.TrimSpace(f[5]))
		}
	}
	mem, err := pagemem.New(1 << 26)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mem.Close() })
	p := NewPlayer(f, 0, mem)
	if p == nil {
		t.Fatal("no player")
	}
	return p, want
}

func sum(pic Picture) string {
	h := md5.New()
	for y := range pic.H {
		h.Write(pic.Y[y*pic.YStride : y*pic.YStride+pic.W])
	}
	cw, ch := (pic.W+1)/2, (pic.H+1)/2
	for _, pl := range [][]byte{pic.U, pic.V} {
		for y := range ch {
			h.Write(pl[y*pic.CStride : y*pic.CStride+cw])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// TestPicture decodes the shown frames of a clip with key frames every
// five and a hidden alternate reference, in order, backwards and at
// random, against libvpx's decode.
func TestPicture(t *testing.T) {
	p, want := open(t, "gop")
	if p.Frames() != len(want) {
		t.Fatalf("%d frames, want %d", p.Frames(), len(want))
	}
	check := func(i int) {
		t.Helper()
		pic, ok := p.Picture(i)
		if !ok {
			t.Fatalf("frame %d: %v", i, p.Err())
		}
		if got := sum(pic); got != want[i] {
			t.Fatalf("frame %d: md5 %s, want %s", i, got, want[i])
		}
		if pic.Matrix != &kern.YUVI601 {
			t.Fatalf("frame %d: matrix %v", i, pic.Matrix)
		}
	}
	for i := range want {
		check(i)
	}
	for i := len(want) - 1; i >= 0; i-- {
		check(i)
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for range 50 {
		check(rng.IntN(len(want)))
	}
	p.Close()
	check(0)
	decoded := p.Decoded
	check(0)
	check(1)
	if d := p.Decoded - decoded; d != int(p.shown[1]-p.shown[0]) {
		t.Errorf("decoded %d frames for the frame after", d)
	}
	if !p.Ahead(4) {
		t.Fatal(p.Err())
	}
	decoded = p.Decoded
	for i := 1; i <= 4; i++ {
		check(i)
	}
	if p.Decoded != decoded {
		t.Errorf("decoded %d frames held", p.Decoded-decoded)
	}
}

// TestPictureH264 decodes the frames of an H.264 clip with B-frames in
// a pyramid and IDR pictures every five, in order, backwards and at
// random, against FFmpeg's decode, and the frames read ahead without
// decoding again.
func TestPictureH264(t *testing.T) {
	p, want := open(t, "h264gop")
	if p.Frames() != len(want) {
		t.Fatalf("%d frames, want %d", p.Frames(), len(want))
	}
	check := func(i int) {
		t.Helper()
		pic, ok := p.Picture(i)
		if !ok {
			t.Fatalf("frame %d: %v", i, p.Err())
		}
		if got := sum(pic); got != want[i] {
			t.Fatalf("frame %d: md5 %s, want %s", i, got, want[i])
		}
	}
	for i := range want {
		check(i)
	}
	for i := len(want) - 1; i >= 0; i-- {
		check(i)
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for range 50 {
		check(rng.IntN(len(want)))
	}
	p.Close()
	check(7)
	if !p.Ahead(10) {
		t.Fatal(p.Err())
	}
	decoded := p.Decoded
	for i := 7; i <= 10; i++ {
		check(i)
	}
	if p.Decoded != decoded {
		t.Errorf("decoded %d frames held", p.Decoded-decoded)
	}
}

// TestPictureVP9AV1 decodes the shown frames of a VP9 clip with key
// frames every 12 and alt-ref frames in superframes, in order, backwards
// and at random, and those of a clip with alpha, against libvpx's decode,
// and those of an AV1 clip with key frames every 8 and hidden frames
// against dav1d's.
func TestPictureVP9AV1(t *testing.T) {
	for _, name := range []string{"vp9gop", "vp9alpha", "av1gop"} {
		p, want := open(t, name)
		if p.Frames() != len(want) {
			t.Fatalf("%s: %d frames, want %d", name, p.Frames(), len(want))
		}
		check := func(i int) {
			t.Helper()
			pic, ok := p.Picture(i)
			if !ok {
				t.Fatalf("%s frame %d: %v", name, i, p.Err())
			}
			if got := sum(pic); got != want[i] {
				t.Fatalf("%s frame %d: md5 %s, want %s", name, i, got, want[i])
			}
			if (pic.A != nil) != (name == "vp9alpha") {
				t.Fatalf("%s frame %d: alpha %v", name, i, pic.A != nil)
			}
		}
		for i := range want {
			check(i)
		}
		for i := len(want) - 1; i >= 0; i-- {
			check(i)
		}
		rng := rand.New(rand.NewPCG(3, 4))
		for range 40 {
			check(rng.IntN(len(want)))
		}
	}
}

// TestOutOfMemory plays VP9 clips in page memory too small for them, from
// where nothing fits to where they play: running out fails the video as
// a decode error, never the page.
func TestOutOfMemory(t *testing.T) {
	for _, name := range []string{"vp9gop", "vp9alpha"} {
		b, err := os.ReadFile("testdata/" + name + ".webm")
		if err != nil {
			t.Fatal(err)
		}
		f, err := media.Open(b)
		if err != nil {
			t.Fatal(err)
		}
		played := false
		for size := 64 << 10; !played; size += 32 << 10 {
			mem, err := pagemem.New(size)
			if err != nil {
				t.Fatal(err)
			}
			p := NewPlayer(f, 0, mem)
			played = true
			for i := range p.Frames() {
				if _, ok := p.Picture(i); !ok {
					if !errors.Is(p.Err(), ErrDecode) && !errors.Is(p.Err(), ErrFirstDecode) {
						t.Fatalf("%s in %d bytes, frame %d: %v", name, size, i, p.Err())
					}
					played = false
					break
				}
			}
			p.Close()
			mem.Close()
		}
	}
}

// TestPlayAllocs plays VP8, H.264, VP9 and AV1 clips through twice, frame
// by frame, and checks the second time allocates nothing: frames are
// decoded into page memory the first time made.
func TestPlayAllocs(t *testing.T) {
	for _, name := range []string{"gop", "h264gop", "vp9gop", "vp9alpha", "av1gop"} {
		p, want := open(t, name)
		play := func() {
			for i := range want {
				if _, ok := p.Picture(i); !ok {
					t.Fatalf("%s frame %d: %v", name, i, p.Err())
				}
			}
		}
		play()
		if n := testing.AllocsPerRun(3, play); n != 0 {
			t.Errorf("%s: %v allocations a play", name, n)
		}
	}
}

// TestAt picks the frames for times as Chrome's renderer does: the one
// that started last when paused, the one covering most of an interval
// when playing.
func TestAt(t *testing.T) {
	p, _ := open(t, "gop")
	ms := func(v int) media.Time { return media.Time(v) * 1000 }
	for _, c := range []struct{ t, want int }{{-5, 0}, {0, 0}, {99, 0}, {100, 1}, {550, 5}, {1099, 10}, {1100, 11}, {5000, 11}} {
		if got := p.At(ms(c.t)); got != c.want {
			t.Errorf("At(%d ms) = %d, want %d", c.t, got, c.want)
		}
	}
	for _, c := range []struct{ a, b, want int }{{0, 16, 0}, {90, 107, 0}, {95, 112, 1}, {183, 216, 1}, {184, 217, 2}, {1190, 1210, 11}} {
		if got := p.Covering(ms(c.a), ms(c.b)); got != c.want {
			t.Errorf("Covering(%d, %d ms) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

// TestMatrix takes the matrix Chrome converts each color space with:
// BT.601 unless primaries, transfer and matrix are all given.
func TestMatrix(t *testing.T) {
	for _, c := range []struct {
		c    media.Color
		want *kern.YUVMatrix
	}{
		{media.Color{}, &kern.YUVI601},
		{media.Color{Primaries: 2, Transfer: 2, Matrix: 1, Range: 2}, &kern.YUVI601},
		{media.Color{Primaries: 2, Transfer: 1, Matrix: 1, Range: 1}, &kern.YUVI601},
		{media.Color{Primaries: 1, Transfer: 1, Matrix: 1, Range: 1}, &kern.YUVH709},
		{media.Color{Primaries: 1, Transfer: 1, Matrix: 1}, &kern.YUVH709},
		{media.Color{Primaries: 1, Transfer: 1, Matrix: 1, Range: 2}, &kern.YUVF709},
		{media.Color{Primaries: 6, Transfer: 6, Matrix: 6, Range: 2}, &kern.YUVJPEG},
		{media.Color{Primaries: 5, Transfer: 6, Matrix: 5, Range: 1}, &kern.YUVI601},
		{media.Color{Primaries: 9, Transfer: 1, Matrix: 9, Range: 1}, &kern.YUV2020},
		{media.Color{Primaries: 9, Transfer: 1, Matrix: 9, Range: 2}, &kern.YUVV2020},
	} {
		if got := Matrix(c.c); got != c.want {
			t.Errorf("Matrix(%+v) = %v, want %v", c.c, *got, *c.want)
		}
	}
}

// TestSmooth converts a frame as Chrome uploads it to a WebGL texture,
// against the texture Chrome 143 read back, testdata/gop-gl.png: its
// GPU's precision leaves a few pixels a level apart.
func TestSmooth(t *testing.T) {
	p, _ := open(t, "gop")
	f, err := os.Open("testdata/gop-gl.png")
	if err != nil {
		t.Fatal(err)
	}
	want, err := png.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	pic, ok := p.Picture(p.At(350000))
	if !ok {
		t.Fatal(p.Err())
	}
	out := make([]byte, 4*pic.W*pic.H)
	Smooth(pic, out, 4*pic.W)
	off := 0
	for y := range pic.H {
		for x := range pic.W {
			r, g, b, _ := want.At(x, y).RGBA()
			for k, w := range []uint32{r >> 8, g >> 8, b >> 8} {
				d := int(out[4*(y*pic.W+x)+k]) - int(w)
				if d < -1 || d > 1 {
					t.Fatalf("(%d, %d) channel %d: %d, want %d", x, y, k, out[4*(y*pic.W+x)+k], w)
				}
				if d != 0 {
					off++
				}
			}
		}
	}
	if off > pic.W*pic.H/100 {
		t.Errorf("%d channels a level off", off)
	}
	t.Logf("%d of %d channels a level off", off, 3*pic.W*pic.H)
}

// TestExtend plays a clip whose frames arrive in two parts, as a
// MediaSource's buffers grow, keeping what it decoded.
func TestExtend(t *testing.T) {
	full, want := open(t, "gop")
	all := &media.File{Tracks: []media.Track{{Kind: media.Video, Codec: media.VP8}}, Frames: full.frames}
	half := &media.File{Tracks: all.Tracks, Frames: all.Frames[:6]}
	mem, err := pagemem.New(1 << 26)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mem.Close() })
	p := NewPlayer(half, 0, mem)
	n := p.Frames()
	pic, ok := p.Picture(n - 1)
	if !ok || sum(pic) != want[n-1] {
		t.Fatalf("frame %d before extending: %v", n-1, p.Err())
	}
	if p.Extend(&media.File{Tracks: all.Tracks, Frames: all.Frames[1:]}, 0) {
		t.Error("extended by frames that do not follow")
	}
	decoded := p.Decoded
	if !p.Extend(all, 0) || p.Frames() != len(want) {
		t.Fatalf("not extended: %d frames", p.Frames())
	}
	for i := n; i < len(want); i++ {
		pic, ok := p.Picture(i)
		if !ok || sum(pic) != want[i] {
			t.Fatalf("frame %d: %v", i, p.Err())
		}
	}
	if d := p.Decoded - decoded; d != len(all.Frames)-6 {
		t.Errorf("decoded %d frames after extending, want %d", d, len(all.Frames)-6)
	}
}
