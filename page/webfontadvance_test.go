package page

import "testing"

// TestWebFontRoundedAdvance checks that a web font's glyphs advance by
// whole pixels, as Chrome rounds them: ten 10.5px Ahem glyphs end at
// 110px, not 105px, and only three fit a line of 120px.
func TestWebFontRoundedAdvance(t *testing.T) {
	const src = `<!doctype html><style>@font-face{font-family:A;src:url(fonts/Ahem.ttf)}body{margin:0;background:#fff}</style>
<div style="font:10.5px/20px A;color:#000"><span>XXXXXXXXXX</span><span style="display:inline-block;width:20px;height:20px;background:#00f;vertical-align:top"></span></div>
<div style="font:10.5px/20px A;color:#000;width:120px">XX XX XX XX</div>`
	p, err := Load([]byte(src), Options{Width: 400, MinHeight: 80, Resources: goldenResources("../testdata/render")})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := p.Image()
	for _, c := range []struct {
		x, y int
		want uint32
	}{
		{107, 10, 0xff000000}, {110, 10, 0xff0000ff}, {129, 10, 0xff0000ff}, {130, 10, 0xffffffff},
		{5, 50, 0xff000000}, {5, 70, 0xffffffff},
	} {
		i := img.PixOffset(c.x, c.y)
		px := img.Pix[i : i+4]
		got := uint32(px[3])<<24 | uint32(px[0])<<16 | uint32(px[1])<<8 | uint32(px[2])
		if got != c.want {
			t.Errorf("(%d, %d) = %08x, want %08x", c.x, c.y, got, c.want)
		}
	}
}

// TestWebFontArrives checks that a live page whose web font was pending
// lays its text out in the font once it arrives and the page is
// refreshed, and in a font a sheet added after names.
func TestWebFontArrives(t *testing.T) {
	const src = `<!doctype html><style>@font-face{font-family:A;src:url(fonts/Ahem.ttf)}body{margin:0}</style>
<span id=a style="font:10px A">XXXXXXXXXX</span><br><span id=b style="font:10px B">XXXXXXXXXX</span>`
	pending := true
	files := goldenResources("../testdata/render")
	p, err := Open([]byte(src), Options{Width: 400, Resources: func(u string, k Kind) ([]byte, error) {
		if pending {
			return nil, ErrPending
		}
		return files(u, k)
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	width := func(id string) float64 {
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		_, _, _, w, _ := p.ElementByID(id).Offset()
		return w
	}
	if w := width("a"); w == 100 {
		t.Fatalf("text 100px wide before its font arrived")
	}
	pending = false
	p.Refresh()
	if w := width("a"); w != 100 {
		t.Errorf("text %vpx wide once its font arrived, want 100", w)
	}
	st, err := p.CreateElement("style")
	if err != nil {
		t.Fatal(err)
	}
	st.SetText(`@font-face{font-family:B;src:url(fonts/Ahem.ttf)}`)
	p.Head().AppendChild(st)
	if w := width("b"); w != 100 {
		t.Errorf("text %vpx wide in a font a sheet added after, want 100", w)
	}
}
