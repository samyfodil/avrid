package imgdec

import (
	"errors"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

// FuzzAnimation reads the frames of images that decode and draws each in
// turn. Only running out of memory may panic.
func FuzzAnimation(f *testing.F) {
	addSeeds(f, "../page/testdata/anim/*.*")
	addSeeds(f, "../testdata/images/gif/*.gif")
	addSeeds(f, "testdata/webp/*.webp")
	f.Fuzz(func(t *testing.T, src []byte) {
		out, scratch, done := newArenas(t, 64<<20)
		defer done()
		if _, err := decode(src, out, scratch, 1<<20); err != nil {
			return
		}
		scratch.Reset()
		an, ok := animation(src, out)
		if !ok || (an.W+1)*(an.H+1) > 1<<20 {
			return
		}
		size := 4 * (an.W + 1) * (an.H + 1)
		pix, prev := make([]byte, size), make([]byte, size)
		for i := range min(an.Frames.Len(), 16) {
			func() {
				defer func() {
					if r := recover(); r != nil {
						if e, ok := r.(error); !ok || !errors.Is(e, pagemem.ErrOutOfMemory) {
							panic(r)
						}
					}
				}()
				an.draw(src, i, pix, prev, scratch)
			}()
			scratch.Reset()
		}
	})
}
