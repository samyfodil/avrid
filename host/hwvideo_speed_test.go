//go:build linux || darwin

package host

import (
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/video"
)

// TestHardwareSpeed plays the video AVRID_HWVIDEO_CLIP names through a
// player in software and on the hardware, and logs the frames a second
// and the CPU time each takes.
func TestHardwareSpeed(t *testing.T) {
	clip := os.Getenv("AVRID_HWVIDEO_CLIP")
	if clip == "" {
		t.Skip("AVRID_HWVIDEO_CLIP names no video")
	}
	b, err := os.ReadFile(clip)
	if err != nil {
		t.Fatal(err)
	}
	f, err := media.Open(b)
	if err != nil {
		t.Fatal(err)
	}
	video.SetAccelerator(VideoAccelerator())
	defer video.SetAccelerator(nil)
	for _, mode := range []video.HWMode{video.HWOff, video.HWOn} {
		mem, err := pagemem.New(1 << 30)
		if err != nil {
			t.Fatal(err)
		}
		p := video.NewPlayerOn(f, 0, mem, mode)
		if p == nil {
			t.Logf("mode %d: no decoder", mode)
			mem.Close()
			continue
		}
		cpu0, t0 := cpuTime(), time.Now()
		for i := range p.Frames() {
			if _, ok := p.Picture(i); !ok {
				t.Fatalf("mode %d: frame %d: %v", mode, i, p.Err())
			}
		}
		wall, cpu := time.Since(t0), cpuTime()-cpu0
		n := float64(p.Frames())
		t.Logf("mode %d: %d frames %dx%d: %.1f fps, CPU %.2f s, %.2f ms a frame", mode, p.Frames(), f.Tracks[0].Width, f.Tracks[0].Height,
			n/wall.Seconds(), cpu.Seconds(), cpu.Seconds()*1000/n)
		p.Close()
		mem.Close()
	}
}

func cpuTime() time.Duration {
	var ru syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &ru) != nil {
		return 0
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}
