package media

import (
	"bytes"
	"os"
	"testing"
)

// TestWebM checks the demuxed files against what Chrome reports of them:
// the segment's duration, even where audio frames end after it.
func TestWebM(t *testing.T) {
	for _, c := range []struct {
		name     string
		duration Time
		frames   int
		kinds    []Kind
		codecs   []Codec
	}{
		{"v.webm", 1000000, 10, []Kind{Video}, []Codec{VP8}},
		{"av.webm", 1008000, 61, []Kind{Video, Audio}, []Codec{VP8, Opus}},
	} {
		b, err := os.ReadFile("testdata/" + c.name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := Open(b)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if f.Duration != c.duration || len(f.Frames) != c.frames || len(f.Tracks) != len(c.kinds) {
			t.Errorf("%s: duration %d, %d frames, %d tracks", c.name, f.Duration, len(f.Frames), len(f.Tracks))
			continue
		}
		for i, tr := range f.Tracks {
			if tr.Kind != c.kinds[i] || tr.Codec != c.codecs[i] {
				t.Errorf("%s: track %d is %v %v", c.name, i, tr.Kind, tr.Codec)
			}
		}
		if v := f.Tracks[0]; v.Width != 32 || v.Height != 24 {
			t.Errorf("%s: %dx%d", c.name, v.Width, v.Height)
		}
	}
}

// FuzzWebM reads arbitrary files with the WebM demuxer, past the recover
// of Open, which would hide what it panics on.
// TestWAV checks WAV files' durations against Chrome's.
func TestWAV(t *testing.T) {
	for name, want := range map[string]Time{"a16.wav": 370023, "a8.wav": 1250000, "af.wav": 500000} {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := Open(b)
		if err != nil || f.Duration != want || f.Tracks[0].Kind != Audio {
			t.Errorf("%s: %v %v, want %d", name, f, err, want)
		}
	}
}

func FuzzWAV(f *testing.F) {
	b, err := os.ReadFile("testdata/a8.wav")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(b[:200])
	f.Fuzz(func(t *testing.T, b []byte) {
		openWAV(b)
	})
}

func FuzzMP4(f *testing.F) {
	for _, name := range []string{"av.mp4", "frag.mp4"} {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		openMP4(b)
	})
}

// FuzzAudio reads arbitrary files with the MP3, ADTS, FLAC and Ogg
// demuxers.
func FuzzAudio(f *testing.F) {
	for _, name := range []string{"noxing.mp3", "a.aac", "a.opus", "v.ogv", "a.flac"} {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		openMP3(b)
		openADTS(b)
		openFLAC(b)
		openOgg(b)
	})
}

func FuzzWebM(f *testing.F) {
	for _, name := range []string{"v.webm", "av.webm"} {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		openWebM(b)
	})
}

// TestMP4AudioEdits checks the frames edit lists leave MP4 audio tracks
// with against the packets FFmpeg's mov demuxer gives (ffprobe
// -show_packets): their timestamps, those to decode and drop, and the
// skip on the first. edits2.m4a takes frames 0-2 and 3-4 of six with two
// edits, the second decoding 0-2 again to drop them; heapple.mp4, of
// HE-AAC, skips 2112 samples it counts in ticks at the core rate.
func TestMP4AudioEdits(t *testing.T) {
	for _, c := range []struct {
		name    string
		pts     []int64 // in the track's ticks
		discard string
		skip    uint32
	}{
		{"edits2.m4a", []int64{-1024, 0, 1024, -1072, -48, 976, 2000, 3024}, "D--DDD--", 1024},
		{"heapple.mp4", []int64{-2112, -1088, -64, 960, 1984, 3008, 4032}, "DD-----", 2112},
	} {
		b, err := os.ReadFile("../audio/testdata/" + c.name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := Open(b)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if len(f.Frames) != len(c.pts) {
			t.Errorf("%s: %d frames", c.name, len(f.Frames))
			continue
		}
		scale := int64(f.Tracks[0].Rate) // its timescale too
		for i, fr := range f.Frames {
			if fr.PTS != rescale(c.pts[i], scale) || fr.Discard != (c.discard[i] == 'D') || fr.Trim != (i == 0) || i == 0 && fr.Skip != c.skip {
				t.Errorf("%s: frame %d at %d, discard %v, trim %v %d", c.name, i, fr.PTS, fr.Discard, fr.Trim, fr.Skip)
			}
		}
	}
}

// TestADTSBetweenFrames checks that an ID3v2 tag or junk between ADTS
// frames costs no frame, as Chrome decodes all 17 of each file.
func TestADTSBetweenFrames(t *testing.T) {
	read := func(name string) *File {
		b, err := os.ReadFile("../aac/testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := Open(b)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return f
	}
	want := read("lc_st_22.aac")
	for _, name := range []string{"lc_id3.aac", "lc_junk.aac"} {
		f := read(name)
		if len(f.Frames) != len(want.Frames) || len(f.Frames) != 17 {
			t.Errorf("%s: %d frames, want %d", name, len(f.Frames), len(want.Frames))
			continue
		}
		for i := range f.Frames {
			if !bytes.Equal(f.Frames[i].Data, want.Frames[i].Data) {
				t.Errorf("%s: frame %d differs", name, i)
			}
		}
	}
}
