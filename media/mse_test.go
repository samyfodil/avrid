package media

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mseFile(t *testing.T, name string) []byte {
	b, err := os.ReadFile(filepath.Join("..", "js", "testdata", "media", "mse", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func rangesString(rs []float64) string {
	var s []string
	for i := 0; i+1 < len(rs); i += 2 {
		s = append(s, fmt.Sprintf("%.3f-%.3f", rs[i], rs[i+1]))
	}
	if len(s) == 0 {
		return "-"
	}
	return strings.Join(s, ",")
}

// webmClusters is where a WebM file's top-level clusters start.
func webmClusters(b []byte) []int {
	_, s0, n0 := ebmlHeader(b)
	i := n0 + int(s0)
	_, _, n1 := ebmlHeader(b[i:])
	i += n1
	var at []int
	for i < len(b) {
		id, sz, n := ebmlHeader(b[i:])
		if n <= 0 {
			break
		}
		if id == idCluster {
			at = append(at, i)
		}
		i += n + int(sz)
	}
	return at
}

// TestMSEBuffered checks what source buffers buffer of the files of the
// MSE test page against Chrome's ranges and durations.
func TestMSEBuffered(t *testing.T) {
	check := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s: got %s, want %s", what, got, want)
		}
	}
	t.Run("webm", func(t *testing.T) {
		d := NewDemuxer()
		sb := d.Add(`video/webm; codecs="vp8"`)
		r := sb.Append(mseFile(t, "v.webm"))
		if !r.OK || !r.Active || !r.Initialized {
			t.Fatalf("append %+v %q", r, d.Error())
		}
		check("buffered", rangesString(sb.Buffered()), "0.000-1.000")
		check("duration", fmt.Sprint(d.Duration()), "1")
		w, h, _, video := d.Media()
		check("size", fmt.Sprint(w, h, video), "32 24 true")
	})
	t.Run("clusters", func(t *testing.T) {
		b := mseFile(t, "v2.webm")
		at := webmClusters(b)
		if len(at) != 4 {
			t.Fatalf("clusters %v", at)
		}
		d := NewDemuxer()
		sb := d.Add(`video/webm; codecs="vp8"`)
		sb.Append(b[:at[0]])
		check("init", rangesString(sb.Buffered())+fmt.Sprint(" ", d.Duration()), "- 2")
		sb.Append(b[at[0]:at[1]])
		check("one", rangesString(sb.Buffered()), "0.000-0.600")
		sb.Append(b[at[1]:at[3]])
		check("more", rangesString(sb.Buffered()), "0.000-1.800")
		sb.Append(b[at[3]:])
		check("all", rangesString(sb.Buffered()), "0.000-2.000")
		d.MarkEndOfStream()
		check("eos", fmt.Sprint(d.Duration()), "2")
	})
	t.Run("two", func(t *testing.T) {
		d := NewDemuxer()
		vb := d.Add(`video/webm; codecs="vp8"`)
		ab := d.Add(`audio/webm; codecs="opus"`)
		r := vb.Append(mseFile(t, "v.webm"))
		if r.Initialized {
			t.Error("initialized with one of two")
		}
		r = ab.Append(mseFile(t, "a.webm"))
		if !r.Initialized {
			t.Error("not initialized")
		}
		check("audio", rangesString(ab.Buffered()), "0.000-1.021")
		check("duration", fmt.Sprint(d.Duration()), "1.021")
	})
	t.Run("offsets", func(t *testing.T) {
		b := mseFile(t, "v.webm")
		at := webmClusters(b)
		d := NewDemuxer()
		sb := d.Add(`video/webm; codecs="vp8"`)
		sb.SetOffset(5)
		sb.Append(b)
		check("offset", rangesString(sb.Buffered())+fmt.Sprint(" ", d.Duration()), "5.000-6.000 6")
		sb.Remove(5, 5.5)
		check("removed", rangesString(sb.Buffered()), "5.500-6.000")
		sb.SetOffset(0)
		sb.SetWindow(0, 0.5)
		sb.Append(b[at[0]:])
		check("window", rangesString(sb.Buffered()), "0.000-0.500,5.500-6.000")
		sb.Abort()
		sb.SetWindow(0, inf)
		sb.SetSequence(true)
		sb.SetOffset(10)
		sb.Append(b[at[0]:])
		check("seq1", rangesString(sb.Buffered())+fmt.Sprintf(" %.3f", sb.Offset()), "0.000-0.500,5.500-6.000,10.000-11.000 10.000")
		sb.Append(b[at[0]:])
		check("seq2", rangesString(sb.Buffered())+fmt.Sprintf(" %.3f %v", sb.Offset(), d.Duration()), "0.000-0.500,5.500-6.000,10.000-12.000 11.000 12")
	})
	t.Run("mp4", func(t *testing.T) {
		d := NewDemuxer()
		sb := d.Add(`video/mp4; codecs="avc1.64000a, mp4a.40.2"`)
		r := sb.Append(mseFile(t, "frag.mp4"))
		if !r.OK || !r.Initialized {
			t.Fatalf("append %+v %q", r, d.Error())
		}
		check("buffered", rangesString(sb.Buffered())+fmt.Sprint(" ", d.Duration()), "0.000-1.167 +Inf")
		w, h, _, _ := d.Media()
		check("size", fmt.Sprint(w, "x", h), "48x32")
		d.MarkEndOfStream()
		check("eos", rangesString(sb.Buffered())+fmt.Sprint(" ", d.Duration()), "0.000-1.267 1.266666")
	})
	for _, c := range []struct{ file, typ, end string }{{"cbr.mp3", "audio/mpeg", "1.149387"}, {"a.aac", "audio/aac", "1.137777"}} {
		t.Run(c.typ, func(t *testing.T) {
			d := NewDemuxer()
			sb := d.Add(c.typ)
			if !sb.GenerateTimestamps() || !sb.Sequence() {
				t.Error("not generating timestamps")
			}
			r := sb.Append(mseFile(t, c.file))
			if !r.OK || !r.Initialized {
				t.Fatalf("append %+v %q", r, d.Error())
			}
			check("duration", fmt.Sprint(d.Duration()), "+Inf")
			d.MarkEndOfStream()
			check("eos", fmt.Sprint(d.Duration()), c.end)
		})
	}
	t.Run("garbage", func(t *testing.T) {
		d := NewDemuxer()
		sb := d.Add(`video/webm; codecs="vp8"`)
		if sb.Append([]byte{1, 2, 3, 4, 5, 6, 7, 8}).OK {
			t.Fatal("garbage parsed")
		}
		check("error", d.Error(), "PipelineStatus::CHUNK_DEMUXER_ERROR_APPEND_FAILED: RunSegmentParserLoop: stream parsing failed. append_window_start=0 append_window_end=inf")
	})
}

var inf = 1 / zero

var zero float64

// FuzzMSE appends what the fuzzer makes, in two parts, to a source buffer
// of each byte stream format, then removes some and reads the ranges,
// which must not panic.
func FuzzMSE(f *testing.F) {
	for _, name := range []string{"v.webm", "a.webm", "frag.mp4", "cbr.mp3", "a.aac"} {
		b, err := os.ReadFile(filepath.Join("..", "js", "testdata", "media", "mse", name))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b, uint16(len(b)/2), uint8(0))
	}
	types := []string{`video/webm; codecs="vp8"`, `audio/webm; codecs="opus"`, `video/mp4; codecs="avc1.64000a, mp4a.40.2"`, "audio/mpeg", "audio/aac", "video/mp4"}
	f.Fuzz(func(t *testing.T, b []byte, cut uint16, mode uint8) {
		d := NewDemuxer()
		sb := d.Add(types[int(mode)%len(types)])
		if mode&8 != 0 {
			sb.SetSequence(true)
			sb.SetOffset(float64(mode) / 7)
		}
		if mode&16 != 0 {
			sb.SetWindow(0.1, 0.7)
		}
		c := min(int(cut), len(b))
		sb.Append(b[:c])
		sb.Append(b[c:])
		sb.Buffered()
		sb.Remove(0.2, 0.5)
		sb.Evict(0.6, 1<<20)
		d.MarkEndOfStream()
		Ranges([]*SourceBuffer{sb}, true)
		sb.Highest()
	})
}
