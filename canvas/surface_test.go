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

// TestComposite puts a layer back as drawing its pixels with DrawImage
// at the same place does: through a clip, at an alpha, and with a blend.
func TestComposite(t *testing.T) {
	m, err := pagemem.New(64 << 20)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	const w, h = 7, 5
	layer := make([]byte, 4*w*h)
	for i := 0; i < len(layer); i += 4 {
		a := byte(40 * (i / 4 % 7))
		layer[i], layer[i+1], layer[i+2], layer[i+3] = a/2, a/3, a, a
	}
	for _, op := range []Op{OpSourceOver, OpMultiply, OpHue} {
		var got, want []byte
		for k := range 2 {
			s := NewSurface(m, 16, 12)
			c := NewContext(s, nil)
			c.SetFill(Paint{Color: 0xff3366cc})
			c.FillRect(0, 0, 16, 12)
			var p Path
			p.Rect(0, 0, 9, 12)
			c.Clip(&p, 0)
			c.SetOp(op)
			c.SetAlpha(0.6)
			if k == 0 {
				c.Composite(layer, w, h, 4*w, 3, 4)
				got = append([]byte(nil), s.Pix()...)
			} else {
				c.SetSmoothing(false)
				c.DrawImage(layer, w, h, 4*w, 0, 0, w, h, 3, 4, w, h)
				want = append([]byte(nil), s.Pix()...)
			}
			s.Close()
		}
		for i := range got {
			if d := int(got[i]) - int(want[i]); d < -1 || d > 1 {
				t.Fatalf("op %v: byte %d is %d, DrawImage gives %d", op, i, got[i], want[i])
			}
		}
	}
}

// TestNestedClips clips twice with paths that are not rectangles: where
// both cover a pixel it is painted, where one does it is not, and two
// clips side by side, sharing rows but no column, paint nothing.
func TestNestedClips(t *testing.T) {
	m, err := pagemem.New(64 << 20)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	tri := func(x0, y0, x1, y1 float64) *Path {
		var p Path
		p.MoveTo(x0, y0)
		p.LineTo(x1, y0)
		p.LineTo(x0, y1)
		p.Close()
		return &p
	}
	at := func(s *Surface, x, y int) byte { return s.Pix()[y*s.Stride()+4*x] }
	s := NewSurface(m, 40, 30)
	defer s.Close()
	c := NewContext(s, nil)
	c.SetFill(Paint{Color: 0xff000000})
	c.FillRect(0, 0, 40, 30)
	c.Clip(tri(0, 0, 30, 30), 0)
	c.Clip(tri(10, 0, 40, 30), 0)
	c.SetFill(Paint{Color: 0xffffffff})
	c.FillRect(0, 0, 40, 30)
	for _, p := range []struct {
		x, y int
		want byte
	}{{12, 2, 255}, {3, 3, 0}, {32, 3, 0}, {20, 20, 0}} {
		if got := at(s, p.x, p.y); got != p.want {
			t.Errorf("pixel (%d, %d) is %d, want %d", p.x, p.y, got, p.want)
		}
	}
	s2 := NewSurface(m, 40, 30)
	defer s2.Close()
	c = NewContext(s2, nil)
	c.Clip(tri(0, 0, 10, 30), 0)
	c.Clip(tri(20, 0, 30, 30), 0)
	c.SetFill(Paint{Color: 0xffffffff})
	c.FillRect(0, 0, 40, 30)
	for i, v := range s2.Pix() {
		if v != 0 {
			t.Fatalf("byte %d is %d through clips that do not meet", i, v)
		}
	}
}
