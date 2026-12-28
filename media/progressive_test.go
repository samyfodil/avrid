package media

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

// blocks is a file of which the first n bytes are there.
type blocks struct{ n int64 }

func (s *blocks) Have(off int64) int64 { return max(s.n-off, 0) }

// TestProgressiveMatchesOpen checks that a file demuxed as it arrives, 32
// KiB at a time, gives the frames and duration a whole one does.
func TestProgressiveMatchesOpen(t *testing.T) {
	files, _ := filepath.Glob("../js/testdata/media/*/*.*")
	for _, name := range files {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		want, err := Open(b)
		if err != nil {
			continue
		}
		t.Run(filepath.Base(filepath.Dir(name))+"/"+filepath.Base(name), func(t *testing.T) {
			p := NewProgressive(b, int64(len(b)))
			src := &blocks{}
			var got []Frame
			gen := 0
			for src.n = 0; ; src.n = min(src.n+32<<10, int64(len(b))) {
				ready := p.Ready
				pos, starved := p.Demux(src, NoTime)
				if !ready && p.Ready && !starved && pos >= 0 {
					// It stopped at the metadata.
					pos, starved = p.Demux(src, NoTime)
				}
				if p.Err != nil {
					t.Fatal(p.Err)
				}
				if p.Gen != gen {
					t.Fatalf("restarted without a seek")
				}
				if pos < 0 {
					break
				}
				if !starved {
					t.Fatalf("stopped at %d with no limit", pos)
				}
				if src.n == int64(len(b)) {
					t.Fatalf("starved at %d of %d", pos, len(b))
				}
			}
			got = p.Frames
			if !p.Ready || !p.Done {
				t.Fatalf("ready %v done %v", p.Ready, p.Done)
			}
			if p.Duration != want.Duration || len(p.Tracks) != len(want.Tracks) {
				t.Errorf("duration %d tracks %d, want %d %d", p.Duration, len(p.Tracks), want.Duration, len(want.Tracks))
			}
			count := func(fs []Frame, ti int) (n int, sum []byte, times []string) {
				for _, f := range fs {
					if f.Track == ti {
						n++
						sum = append(sum, f.Data[:min(len(f.Data), 4)]...)
						times = append(times, fmt.Sprint(f.PTS, f.DTS, f.Dur, f.Key, f.Trim, f.Skip, f.Pad))
					}
				}
				return
			}
			for ti := range want.Tracks {
				n, s, ts := count(got, ti)
				wn, ws, wts := count(want.Frames, ti)
				if n != wn || !bytes.Equal(s, ws) {
					t.Errorf("track %d: %d frames, want %d", ti, n, wn)
				} else if i := slices.Compare(ts, wts); i != 0 {
					for j := range ts {
						if ts[j] != wts[j] {
							t.Errorf("track %d frame %d: %s, want %s", ti, j, ts[j], wts[j])
							break
						}
					}
				}
			}
		})
	}
}

// TestProgressiveAllocs checks that demuxing on as the bytes come
// allocates no more than the frame list's growth: nothing per frame.
func TestProgressiveAllocs(t *testing.T) {
	for _, name := range []string{"../browser/testdata/mediaload/clip.webm", "../browser/testdata/mediaload/clip.mp4"} {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		p := NewProgressive(b, int64(len(b)))
		src := &blocks{n: 32 << 10}
		for !p.Ready {
			if _, starved := p.Demux(src, NoTime); starved {
				src.n += 32 << 10
			}
		}
		from, steps := len(p.Frames), 0
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for ; ; src.n += 4 << 10 {
			pos, _ := p.Demux(src, NoTime)
			steps++
			if pos < 0 {
				break
			}
		}
		runtime.ReadMemStats(&after)
		allocs, frames := after.Mallocs-before.Mallocs, len(p.Frames)-from
		if frames < 100 || allocs > uint64(frames)/16 {
			t.Errorf("%s: %d allocations for %d frames in %d steps", filepath.Base(name), allocs, frames, steps)
		}
		t.Logf("%s: %d allocations for %d frames in %d steps", filepath.Base(name), allocs, frames, steps)
	}
}
