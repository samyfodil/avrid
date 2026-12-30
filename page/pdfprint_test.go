package page

import (
	"context"
	"image"
	"testing"

	"github.com/samyfodil/avrid/canvas"
	"github.com/samyfodil/avrid/pdf"
)

// TestPDFPrintJob prints forms.pdf with a field filled in and a stroke
// drawn: the job has its pages, their sizes and the view's turn, and
// draws page 1 at 300 dpi as the viewer draws it at that zoom (but for
// the form fields' tint, which printing leaves out), the value and the
// stroke in it, turned when asked, from another goroutine.
func TestPDFPrintJob(t *testing.T) {
	p, v := formView(t, "../pdf/testdata/forms.pdf")
	click(v, 250, 520)
	keys(v, "P", "r", "i", "n", "t")
	v.InkMode(true)
	x0, y0 := at(v, 0, 60, 120)
	v.InkDown(x0, y0)
	x1, y1 := at(v, 0, 340, 120)
	v.InkMove(x1, y1)
	v.InkUp()
	v.InkMode(false)
	v.Rotate(1)
	job := v.PrintJob("forms.pdf")
	if job.Title() != "forms.pdf" || job.PageCount() != 2 || job.Rotation() != 1 {
		t.Fatalf("job %q, %d pages, turned %d", job.Title(), job.PageCount(), job.Rotation())
	}
	if w, h := job.PageSize(0); w != 400 || h != 560 {
		t.Errorf("page 1 is %v×%v", w, h)
	}
	if r := job.Ranges(); len(r) != 1 || r[0] != [2]int{0, 1} {
		t.Errorf("ranges %v", r)
	}
	if v.FormFocus() != "none" {
		t.Error("the field being edited was not committed")
	}
	v.Rotate(-1)

	render := func(dpi float64, rot int) *image.RGBA {
		t.Helper()
		type result struct {
			img *image.RGBA
			err error
		}
		ch := make(chan result)
		go func() {
			img, err := job.RenderPage(context.Background(), 0, dpi, rot)
			ch <- result{img, err}
		}()
		r := <-ch
		if r.err != nil {
			t.Fatal(r.err)
		}
		return r.img
	}
	img := render(300, 0)
	if b := img.Bounds(); b.Dx() != 1667 || b.Dy() != 2333 {
		t.Fatalf("page 1 at 300 dpi is %v", b)
	}
	dot := func(x, y float64) image.Point { return image.Pt(int(x*300/72), int((560-y)*300/72)) }
	dark := func(c [4]uint8) bool { return c[0] < 90 && c[1] < 90 && c[2] < 90 }
	px := func(q image.Point) [4]uint8 {
		o := img.PixOffset(q.X, q.Y)
		return [4]uint8(img.Pix[o : o+4])
	}
	if c := px(dot(200, 120)); !dark(c) {
		t.Errorf("stroke not printed: %v", c)
	}
	n := 0
	for x := 120.0; x < 300; x += 0.5 {
		for y := 512.0; y < 528; y += 0.5 {
			if dark(px(dot(x, y))) {
				n++
			}
		}
	}
	if n < 50 {
		t.Errorf("the name field's value not printed: %d dark dots", n)
	}

	// The viewer at 300 dpi draws the page the same, but for the tint.
	// A zoom of 1 is 96 pixels an inch.
	v.SetZoom(300.0/96, 0, 0)
	v.Resize(1700, 2400, 1)
	s := canvas.NewSurface(p.mem, 1700, 2400)
	defer s.Close()
	paintSettled(t, v, s)
	pg, _, _ := v.pageBox(0)
	var widgets []image.Rectangle
	for _, w := range v.form.ff.Form.Widgets {
		if w.Page == 0 {
			a, b := dot(w.Rect[0], w.Rect[3]), dot(w.Rect[2], w.Rect[1])
			widgets = append(widgets, image.Rect(a.X-3, a.Y-3, b.X+3, b.Y+3))
		}
	}
	off, all := 0, 0
	for y := 0; y < min(pg.h, img.Bounds().Dy()); y += 2 {
	next:
		for x := 0; x < min(pg.w, img.Bounds().Dx()); x += 2 {
			for _, r := range widgets {
				if image.Pt(x, y).In(r) {
					continue next
				}
			}
			// The two are sized a pixel apart, the viewer's rounded down.
			all++
			b := px(image.Pt(x, y))
			near := false
			for dy := -1; dy <= 1 && !near; dy++ {
				for dx := -1; dx <= 1 && !near; dx++ {
					vx, vy := pg.x+x+dx, pg.y+y+dy
					if vx < 0 || vy < 0 || vx >= s.W || vy >= s.H {
						continue
					}
					o := vy*s.Stride() + 4*vx
					a := s.Pix()[o : o+3]
					near = true
					for k := range 3 {
						if d := int(a[k]) - int(b[k]); d > 40 || d < -40 {
							near = false
						}
					}
				}
			}
			if !near {
				off++
			}
		}
	}
	if off*200 > all {
		t.Errorf("%d of %d pixels differ from the viewer's", off, all)
	}

	// Turned a quarter clockwise.
	flat, turned := render(72, 0), render(72, 1)
	if b := turned.Bounds(); b.Dx() != 560 || b.Dy() != 400 {
		t.Fatalf("turned page is %v", b)
	}
	off = 0
	for y := 0; y < 560; y += 3 {
		for x := 0; x < 400; x += 3 {
			a, b := flat.RGBAAt(x, y), turned.RGBAAt(559-y, x)
			if d := int(a.R) - int(b.R); d > 60 || d < -60 {
				off++
			}
		}
	}
	if off > 200 {
		t.Errorf("turned page: %d pixels off", off)
	}
}

// TestPrintRanges reads the pages a document asks to be printed from its
// viewer preferences, as Chrome's print preview starts with them.
func TestPrintRanges(t *testing.T) {
	_, v := formView(t, "../pdf/testdata/forms.pdf")
	d := v.doc
	cat := d.Object(d.Root()).(pdf.Dict).Clone()
	for _, c := range []struct {
		pr   pdf.Array
		want [][2]int
	}{
		{nil, [][2]int{{0, 1}}},
		{pdf.Array{int64(2), int64(2)}, [][2]int{{1, 1}}},
		{pdf.Array{int64(1), int64(1), int64(2), int64(2)}, [][2]int{{0, 0}, {1, 1}}},
		{pdf.Array{int64(1), int64(3)}, [][2]int{{0, 1}}},
		{pdf.Array{int64(1)}, [][2]int{{0, 1}}},
	} {
		cat["ViewerPreferences"] = pdf.Dict{"PrintPageRange": c.pr}
		d.SetObject(d.Root(), cat)
		got := printRanges(d, 2)
		if len(got) != len(c.want) {
			t.Errorf("%v: %v, want %v", c.pr, got, c.want)
			continue
		}
		for k := range got {
			if got[k] != c.want[k] {
				t.Errorf("%v: %v, want %v", c.pr, got, c.want)
			}
		}
	}
}
