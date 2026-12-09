package canvas

import (
	"testing"

	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
)

func TestResizeSameSizeKeepsImage(t *testing.T) {
	m, err := pagemem.New(64 << 20)
	if err != nil {
		t.Fatal(err)
	}
	var gap pagemem.Arena
	gap.Init(m)
	gap.Alloc(4<<20, 16)
	s := NewSurface(m, 320, 184)
	gap.Reset()
	img := s.Image()
	for i := range s.Pix() {
		s.Pix()[i] = 0xff
	}
	s.Resize(320, 184)
	if got := s.Image(); got != img {
		t.Fatalf("image moved from %d to %d", img, got)
	}
	im := (*layout.Image)(m.Ptr(img))
	if im.W != 320 || im.H != 184 || im.Pix == 0 {
		t.Fatalf("image record %+v", *im)
	}
	for i, v := range s.Pix() {
		if v != 0 {
			t.Fatalf("pixel byte %d is %d after resizing", i, v)
		}
	}
	s.Resize(100, 50)
	if s.W != 100 || s.H != 50 || len(s.Pix()) != 4*101*51 {
		t.Fatalf("resized to %dx%d with %d bytes", s.W, s.H, len(s.Pix()))
	}
}
