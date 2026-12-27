package av1

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// grainShown is a frame dav1d outputs, with the film grain it applies.
type grainShown struct {
	fg       FilmGrain
	w, h     int
	existing bool
}

// TestGrainDav1d applies film grain to the frames FFmpeg's libdav1d
// outputs without grain and compares them with what it outputs with
// grain.
func TestGrainDav1d(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	var clips []string
	for _, pat := range []string{"testdata/*grain*.ivf", "testdata/grain/*.ivf"} {
		m, _ := filepath.Glob(pat)
		clips = append(clips, m...)
	}
	if len(clips) == 0 {
		t.Fatal("no clips")
	}
	for _, clip := range clips {
		name := strings.TrimSuffix(filepath.Base(clip), ".ivf")
		b, err := os.ReadFile(clip)
		if err != nil {
			t.Fatal(err)
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			runGrainClip(t, clip, b)
		})
		if forced, ok := forceClip(b); ok {
			t.Run(name+"_clip", func(t *testing.T) {
				t.Parallel()
				path := filepath.Join(t.TempDir(), "clip.ivf")
				if err := os.WriteFile(path, forced, 0o644); err != nil {
					t.Fatal(err)
				}
				runGrainClip(t, path, forced)
			})
		}
	}
}

func runGrainClip(t *testing.T, path string, b []byte) {
	var p Parser
	var shown []grainShown
	for _, tu := range ivfFrames(b) {
		err := p.Parse(tu, func(f *Frame) error {
			if f.ShowExisting || f.Header.ShowFrame {
				shown = append(shown, grainShown{f.Header.FilmGrain, f.Header.UpscaledWidth, f.Header.FrameHeight, f.ShowExisting})
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	c := p.Seq.Color
	nog := dav1dRaw(t, path, &c, false)
	grain := dav1dRaw(t, path, &c, true)
	if c.BitDepth == 8 {
		checkGrain(t, shown, &c, nog, grain)
	} else {
		checkGrain(t, shown, &c, grainLE16(nog), grainLE16(grain))
	}
}

// forceClip gives a copy of the IVF stream b with clip_to_restricted_range
// set in every frame header that codes film grain parameters, the last
// bit of the header, and whether there was one to set.
func forceClip(b []byte) ([]byte, bool) {
	out := bytes.Clone(b)
	var p Parser
	var flags []int
	p.onHeader = func(h *FrameHeader, bits int) {
		fg := &h.FilmGrain
		if h.ShowExistingFrame || !fg.ApplyGrain || !fg.UpdateGrain || fg.ClipToRestrictedRange {
			bits = 0
		}
		flags = append(flags, bits-1)
	}
	set := false
	for _, tu := range ivfFrames(out) {
		flags = flags[:0]
		if p.Parse(tu, func(*Frame) error { return nil }) != nil {
			return nil, false
		}
		k := 0
		for o := 0; o < len(tu); {
			typ := tu[o] >> 3 & 15
			if tu[o]>>1&1 == 0 {
				return nil, false
			}
			o += 1 + int(tu[o]>>2&1)
			size, shift := 0, 0
			for {
				c := tu[o]
				o++
				size |= int(c&0x7f) << shift
				shift += 7
				if c < 0x80 {
					break
				}
			}
			if typ == obuFrameHeader || typ == obuFrame {
				if bit := flags[k]; bit >= 0 {
					tu[o+bit/8] |= 0x80 >> (bit % 8)
					set = true
				}
				k++
			}
			o += size
		}
	}
	return out, set
}

func checkGrain[T pixel](t *testing.T, shown []grainShown, c *ColorConfig, nog, grain []T) {
	if len(nog) != len(grain) {
		t.Fatalf("%d samples without grain, %d with", len(nog), len(grain))
	}
	s := new(grainScratch)
	var features []string
	note := func(f string) {
		for _, g := range features {
			if g == f {
				return
			}
		}
		features = append(features, f)
	}
	if c.Matrix == mcIdentity {
		note("identity")
	}
	off, changed := 0, 0
	for i, sh := range shown {
		w, h := sh.w, sh.h
		cw, ch := (w+c.SubX)>>c.SubX, (h+c.SubY)>>c.SubY
		size := [3]int{w * h, cw * ch, cw * ch}
		if c.Mono {
			size[1], size[2] = 0, 0
		}
		n := size[0] + size[1] + size[2]
		if off+n > len(nog) {
			t.Fatalf("frame %d: dav1d output %d frames", i, i)
		}
		in, want := nog[off:off+n], grain[off:off+n]
		off += n
		fg := &sh.fg
		if !grainActive(fg) {
			if fg.ApplyGrain {
				note("inactive")
			}
			if !equalSamples(in, want) {
				t.Fatalf("frame %d: no grain but dav1d changed it", i)
			}
			continue
		}
		if sh.existing {
			note("show_existing")
		}
		noteGrain(fg, note)
		for j := range in {
			if in[j] != want[j] {
				changed++
			}
		}
		got := applyPadded(s, fg, in, size, w, h, c)
		if msg := diffGrain(got, want, size, [3]int{w, cw, cw}); msg != "" {
			t.Fatalf("frame %d (seed %d, existing %v): %s", i, fg.Seed, sh.existing, msg)
		}
		got = slices.Clone(in)
		var planes [3][]T
		for pl, o := 0, 0; pl < 3; pl++ {
			planes[pl] = got[o : o+size[pl]]
			o += size[pl]
		}
		stride := [3]int{w, cw, cw}
		applyGrain(s, fg, planes, stride, planes, stride, w, h, c.SubX, c.SubY, c.Mono, c.BitDepth, c.Matrix)
		if msg := diffGrain(got, want, size, [3]int{w, cw, cw}); msg != "" {
			t.Fatalf("frame %d in place: %s", i, msg)
		}
	}
	if off != len(nog) {
		t.Fatalf("dav1d output more than the %d frames shown", len(shown))
	}
	t.Logf("%d-bit %dx%d sub %d,%d mono %v, %d frames, %d of %d samples grained: %s", c.BitDepth,
		shown[0].w, shown[0].h, c.SubX, c.SubY, c.Mono, len(shown), changed, len(nog), strings.Join(features, " "))
}

// applyPadded applies grain to the frame in, its planes of the given
// sizes one after the other, through planes with strides wider than
// their width and different between source and destination. It fails
// on a sample written outside the planes, or read from outside them.
func applyPadded[T pixel](s *grainScratch, fg *FilmGrain, in []T, size [3]int, w, h int, c *ColorConfig) []T {
	pw := [3]int{w, (w + c.SubX) >> c.SubX, (w + c.SubX) >> c.SubX}
	var dst, src [3][]T
	var ds, ss [3]int
	planes := 3
	if c.Mono {
		planes = 1
	}
	for pl, o := 0, 0; pl < planes; pl++ {
		rows := size[pl] / pw[pl]
		ss[pl], ds[pl] = pw[pl]+5, pw[pl]+11
		src[pl], dst[pl] = make([]T, rows*ss[pl]), make([]T, rows*ds[pl])
		for i := range src[pl] {
			src[pl][i] = ^T(0)
		}
		for i := range dst[pl] {
			dst[pl][i] = 0x5a
		}
		for y := range rows {
			copy(src[pl][y*ss[pl]:], in[o+y*pw[pl]:o+(y+1)*pw[pl]])
		}
		o += size[pl]
	}
	applyGrain(s, fg, dst, ds, src, ss, w, h, c.SubX, c.SubY, c.Mono, c.BitDepth, c.Matrix)
	out := make([]T, 0, len(in))
	for pl := range planes {
		for y := range size[pl] / pw[pl] {
			row := dst[pl][y*ds[pl] : (y+1)*ds[pl]]
			out = append(out, row[:pw[pl]]...)
			for _, v := range row[pw[pl]:] {
				if v != 0x5a {
					panic("grain written outside the plane")
				}
			}
		}
	}
	return out
}

func noteGrain(fg *FilmGrain, note func(string)) {
	note(fmt.Sprintf("lag%d", fg.ArCoeffLag))
	note(fmt.Sprintf("gss%d", fg.GrainScaleShift))
	note(fmt.Sprintf("shift%d", fg.ScalingShift))
	if fg.Overlap {
		note("overlap")
	}
	if fg.ClipToRestrictedRange {
		note("clip")
	}
	if fg.ChromaScalingFromLuma {
		note("cfl")
	}
	if !fg.UpdateGrain {
		note("reused")
	}
	if fg.NumYPoints == 0 {
		note("noY")
	}
	if !fg.ChromaScalingFromLuma && fg.NumCbPoints+fg.NumCrPoints == 0 {
		note("noUV")
	}
}

func equalSamples[T pixel](a, b []T) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func diffGrain[T pixel](got, want []T, size, w [3]int) string {
	o := 0
	for pl := range 3 {
		bad, first := 0, ""
		for i := range size[pl] {
			if got[o+i] != want[o+i] {
				if bad == 0 {
					first = fmt.Sprintf("plane %d (%d,%d) got %d want %d", pl, i%w[pl], i/w[pl], got[o+i], want[o+i])
				}
				bad++
			}
		}
		if bad > 0 {
			return fmt.Sprintf("%s; %d of %d samples differ", first, bad, size[pl])
		}
		o += size[pl]
	}
	return ""
}

// dav1dRaw decodes clip with FFmpeg's libdav1d, with or without film
// grain, to raw samples in the stream's format.
func dav1dRaw(t *testing.T, clip string, c *ColorConfig, grain bool) []byte {
	pf := "yuv444p"
	switch {
	case c.Matrix == mcIdentity && c.SubX == 0 && c.SubY == 0:
		pf = "gbrp"
	case c.Mono:
		pf = "gray"
	case c.SubX == 1 && c.SubY == 1:
		pf = "yuv420p"
	case c.SubX == 1:
		pf = "yuv422p"
	}
	if c.BitDepth > 8 {
		pf += fmt.Sprintf("%dle", c.BitDepth)
	}
	fg := "0"
	if grain {
		fg = "1"
	}
	cmd := exec.Command("ffmpeg", "-hide_banner", "-v", "error", "-c:v", "libdav1d", "-filmgrain", fg,
		"-i", clip, "-fps_mode", "passthrough", "-f", "rawvideo", "-pix_fmt", pf, "-")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, stderr.String())
	}
	return out
}

func grainLE16(b []byte) []uint16 {
	s := make([]uint16, len(b)/2)
	for i := range s {
		s[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return s
}

// TestGrainScalingSpec checks that the scaling tables above 8 bits give
// the values of the specification's scale_lut, which interpolates the
// 8-bit table.
func TestGrainScalingSpec(t *testing.T) {
	rng := uint32(1)
	next := func(n int) int {
		rng = rng*1103515245 + 12345
		return int(rng>>16) % n
	}
	for iter := range 200 {
		n := 1 + next(14)
		var xs, ys [14]uint8
		x := next(40)
		for i := range n {
			xs[i], ys[i] = uint8(x), uint8(next(256))
			x += 1 + next(30)
			if x > 255 {
				n = i + 1
				break
			}
		}
		var lut8 [4096]uint8
		genScaling(&lut8, xs[:n], ys[:n], 8)
		for _, bd := range []int{10, 12} {
			var lut [4096]uint8
			genScaling(&lut, xs[:n], ys[:n], bd)
			sh := bd - 8
			for i := range 1 << bd {
				x := i >> sh
				want := int(lut8[x])
				if x < 255 {
					want += grainRound2((int(lut8[x+1])-want)*(i-x<<sh), sh)
				}
				if int(lut[i]) != want {
					t.Fatalf("iter %d, %d-bit: lut[%d] = %d, scale_lut gives %d", iter, bd, i, lut[i], want)
				}
			}
		}
	}
}

func benchmarkGrain[T pixel](b *testing.B, bitDepth int) {
	w, h := 1920, 1080
	fg := &FilmGrain{ApplyGrain: true, Seed: 1234, NumYPoints: 2, PointYValue: [14]uint8{0, 255},
		PointYScaling: [14]uint8{40, 60}, NumCbPoints: 1, PointCbValue: [10]uint8{128}, PointCbScaling: [10]uint8{30},
		NumCrPoints: 1, PointCrValue: [10]uint8{128}, PointCrScaling: [10]uint8{30}, ScalingShift: 11,
		ArCoeffLag: 3, ArCoeffShift: 7, CbMult: 128, CbLumaMult: 192, CbOffset: 256, CrMult: 128,
		CrLumaMult: 192, CrOffset: 256, Overlap: true}
	for i := range fg.ArCoeffsY {
		fg.ArCoeffsY[i] = int8(i*7%23 - 11)
		fg.ArCoeffsCb[i] = int8(i*5%19 - 9)
		fg.ArCoeffsCr[i] = int8(i*3%17 - 8)
	}
	var src, dst [3][]T
	stride := [3]int{w, w / 2, w / 2}
	for pl := range 3 {
		n := w * h
		if pl > 0 {
			n /= 4
		}
		src[pl], dst[pl] = make([]T, n), make([]T, n)
		for i := range src[pl] {
			src[pl][i] = T(i * 31 % (1 << bitDepth))
		}
	}
	s := new(grainScratch)
	b.SetBytes(int64(w * h * 3 / 2))
	for b.Loop() {
		applyGrain(s, fg, dst, stride, src, stride, w, h, 1, 1, false, bitDepth, 1)
	}
}

func BenchmarkGrain8(b *testing.B)  { benchmarkGrain[uint8](b, 8) }
func BenchmarkGrain10(b *testing.B) { benchmarkGrain[uint16](b, 10) }
