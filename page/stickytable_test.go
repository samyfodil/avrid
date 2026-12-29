package page

import (
	"bytes"
	"image"
	"image/png"
	"math"
	"os"
	"testing"

	"github.com/samyfodil/avrid/compose"
)

// TestStickyTable checks that table row groups, rows and cells with
// position: sticky stick in their table as Chrome 143 has them, scrolled
// in a box or with the page, across and down: their getBoundingClientRect,
// offsetLeft and offsetTop at each scroll position, and Chrome's pixels at
// one of them. The pages under testdata/sticky-table are those of issue
// 29 (groups and cells), a sticky header cell in a sticky header and a
// sticky row (nested), a caption and the table's border, padding and
// spacing (caption), collapsed borders (collapse), sticky first columns
// left to right and right to left (left, rtl), the page scrolling the
// table, with borders (page, pageborder), a row's background under a
// sticky cell (rowbg), and the background of a positioned cell among collapsed
// borders (cbg).
func TestStickyTable(t *testing.T) {
	// stuck is a box's x, y, width and height and its offsetLeft and
	// offsetTop.
	type stuck [6]float64
	type at struct {
		left, top float64
		rects     map[string]stuck
	}
	for _, c := range []struct {
		name, box string
		shot      int // the scroll position Chrome's pixels are of, or -1
		at        []at
	}{
		{"groups", "box", 2, []at{
			{0, 0, map[string]stuck{"hd": {9, 9, 767, 20, 9, 9}, "h": {9, 9, 339.1875, 20, 0, 0}, "ft": {9, 189, 767, 20, 9, 189}, "f": {9, 189, 339.1875, 20, 0, 0}}},
			{0, 37, map[string]stuck{"hd": {9, 9, 767, 20, 9, 46}, "h": {9, 9, 339.1875, 20, 0, 0}, "ft": {9, 189, 767, 20, 9, 226}, "f": {9, 189, 339.1875, 20, 0, 0}}},
			{0, 300, map[string]stuck{"hd": {9, 9, 767, 20, 9, 309}, "h": {9, 9, 339.1875, 20, 0, 0}, "ft": {9, 189, 767, 20, 9, 489}, "f": {9, 189, 339.1875, 20, 0, 0}}},
			{0, 600, map[string]stuck{"hd": {9, 9, 767, 20, 9, 609}, "h": {9, 9, 339.1875, 20, 0, 0}, "ft": {9, 189, 767, 20, 9, 789}, "f": {9, 189, 339.1875, 20, 0, 0}}},
			{0, 840, map[string]stuck{"hd": {9, 9, 767, 20, 9, 849}, "h": {9, 9, 339.1875, 20, 0, 0}, "ft": {9, 189, 767, 20, 9, 1029}, "f": {9, 189, 339.1875, 20, 0, 0}}},
		}},
		{"cells", "box", 2, []at{
			{0, 0, map[string]stuck{"h": {9, 9, 339.1875, 20, 9, 9}, "h2": {348.1875, 9, 427.8125, 20, 348, 9}, "f": {9, 189, 339.1875, 20, 9, 189}, "f2": {348.1875, 189, 427.8125, 20, 348, 189}}},
			{0, 37, map[string]stuck{"h": {9, 9, 339.1875, 20, 9, 46}, "h2": {348.1875, 9, 427.8125, 20, 348, 46}, "f": {9, 189, 339.1875, 20, 9, 226}, "f2": {348.1875, 189, 427.8125, 20, 348, 226}}},
			{0, 300, map[string]stuck{"h": {9, 9, 339.1875, 20, 9, 309}, "h2": {348.1875, 9, 427.8125, 20, 348, 309}, "f": {9, 189, 339.1875, 20, 9, 489}, "f2": {348.1875, 189, 427.8125, 20, 348, 489}}},
			{0, 600, map[string]stuck{"h": {9, 9, 339.1875, 20, 9, 609}, "h2": {348.1875, 9, 427.8125, 20, 348, 609}, "f": {9, 189, 339.1875, 20, 9, 789}, "f2": {348.1875, 189, 427.8125, 20, 348, 789}}},
			{0, 840, map[string]stuck{"h": {9, 9, 339.1875, 20, 9, 849}, "h2": {348.1875, 9, 427.8125, 20, 348, 849}, "f": {9, 189, 339.1875, 20, 9, 1029}, "f2": {348.1875, 189, 427.8125, 20, 348, 1029}}},
		}},
		{"nested", "box", 2, []at{
			{0, 0, map[string]stuck{"hd": {9, 9, 767, 20, 9, 9}, "h": {9, 15, 424.171875, 20, 0, 6}, "tr": {9, 189, 767, 20, 9, 189}, "trc": {9, 189, 424.171875, 20, 0, 0}}},
			{0, 37, map[string]stuck{"hd": {9, 9, 767, 20, 9, 46}, "h": {9, 15, 424.171875, 20, 0, 6}, "tr": {9, 189, 767, 20, 9, 226}, "trc": {9, 189, 424.171875, 20, 0, 0}}},
			{0, 300, map[string]stuck{"hd": {9, 9, 767, 20, 9, 309}, "h": {9, 15, 424.171875, 20, 0, 6}, "tr": {9, 189, 767, 20, 9, 489}, "trc": {9, 189, 424.171875, 20, 0, 0}}},
			{0, 600, map[string]stuck{"hd": {9, 9, 767, 20, 9, 609}, "h": {9, 15, 424.171875, 20, 0, 6}, "tr": {9, 29, 767, 20, 9, 629}, "trc": {9, 29, 424.171875, 20, 0, 0}}},
			{0, 640, map[string]stuck{"hd": {9, 9, 767, 20, 9, 649}, "h": {9, 15, 424.171875, 20, 0, 6}, "tr": {9, -11, 767, 20, 9, 629}, "trc": {9, -11, 424.171875, 20, 0, 0}}},
		}},
		{"caption", "box", 3, []at{
			{0, 0, map[string]stuck{"cap": {19, 19, 690.296875, 18, 19, 19}, "hd": {35, 55, 658.296875, 20, 35, 55}, "h": {35, 55, 289.34375, 20, 0, 0}}},
			{0, 30, map[string]stuck{"cap": {19, 9, 690.296875, 18, 19, 39}, "hd": {35, 25, 658.296875, 20, 35, 55}, "h": {35, 25, 289.34375, 20, 0, 0}}},
			{0, 300, map[string]stuck{"cap": {19, 9, 690.296875, 18, 19, 309}, "hd": {35, 9, 658.296875, 20, 35, 309}, "h": {35, 9, 289.34375, 20, 0, 0}}},
			{0, 900, map[string]stuck{"cap": {19, -39, 690.296875, 18, 19, 861}, "hd": {35, -41, 658.296875, 20, 35, 859}, "h": {35, -41, 289.34375, 20, 0, 0}}},
			{0, 992, map[string]stuck{"cap": {19, -131, 690.296875, 18, 19, 861}, "hd": {35, -133, 658.296875, 20, 35, 859}, "h": {35, -133, 289.34375, 20, 0, 0}}},
		}},
		{"collapse", "box", 2, []at{
			{0, 0, map[string]stuck{"h": {10, 10, 342.875, 26, 10, 10}, "f": {10, 183, 342.875, 26, 10, 183}}},
			{0, 37, map[string]stuck{"h": {10, 9, 342.875, 26, 10, 46}, "f": {10, 183, 342.875, 26, 10, 220}}},
			{0, 300, map[string]stuck{"h": {10, 9, 342.875, 26, 10, 309}, "f": {10, 183, 342.875, 26, 10, 483}}},
			{0, 894, map[string]stuck{"h": {10, 9, 342.875, 26, 10, 903}, "f": {10, 182, 342.875, 26, 10, 1076}}},
		}},
		{"left", "box", 2, []at{
			{0, 0, map[string]stuck{"c": {9, 9, 109.765625, 26, 9, 9}, "hd": {452.984375, 9, 83.109375, 26, 453, 9}, "r3": {9, 113, 109.765625, 26, 9, 113}, "r20": {9, 555, 109.765625, 26, 9, 555}}},
			{50, 40, map[string]stuck{"c": {9, 9, 109.765625, 26, 59, 49}, "hd": {402.984375, 9, 83.109375, 26, 453, 49}, "r3": {9, 73, 109.765625, 26, 59, 113}, "r20": {9, 515, 109.765625, 26, 59, 555}}},
			{200, 300, map[string]stuck{"c": {9, 9, 109.765625, 26, 209, 309}, "hd": {252.984375, 9, 83.109375, 26, 453, 309}, "r3": {9, -187, 109.765625, 26, 209, 113}, "r20": {9, 255, 109.765625, 26, 209, 555}}},
			{242, 621, map[string]stuck{"c": {9, 9, 109.765625, 26, 251, 630}, "hd": {210.984375, 9, 83.109375, 26, 453, 630}, "r3": {9, -508, 109.765625, 26, 251, 113}, "r20": {9, -66, 109.765625, 26, 251, 555}}},
		}},
		{"rtl", "box", 2, []at{
			{0, 0, map[string]stuck{"r3": {201.109375, 99, 104.890625, 26, 201, 99}, "e3": {29, 99, 83.109375, 26, 29, 99}}},
			{-50, 40, map[string]stuck{"r3": {204.109375, 59, 104.890625, 26, 154, 99}, "e3": {29, 59, 83.109375, 26, -21, 99}}},
			{-171, 300, map[string]stuck{"r3": {204.109375, -201, 104.890625, 26, 33, 99}, "e3": {29, -201, 83.109375, 26, -142, 99}}},
			{-171, 688, map[string]stuck{"r3": {204.109375, -589, 104.890625, 26, 33, 99}, "e3": {29, -589, 83.109375, 26, -142, 99}}},
		}},
		{"page", "", 3, []at{
			{0, 0, map[string]stuck{"hd": {30, 64, 725, 20, 30, 64}, "h": {30, 64, 319.734375, 20, 0, 0}, "ft": {30, 576, 725, 20, 30, 576}, "f": {30, 576, 319.734375, 20, 0, 0}}},
			{0, 100, map[string]stuck{"hd": {30, 10, 725, 20, 30, 110}, "h": {30, 10, 319.734375, 20, 0, 0}, "ft": {30, 576, 725, 20, 30, 676}, "f": {30, 576, 319.734375, 20, 0, 0}}},
			{0, 500, map[string]stuck{"hd": {30, 10, 725, 20, 30, 510}, "h": {30, 10, 319.734375, 20, 0, 0}, "ft": {30, 576, 725, 20, 30, 1076}, "f": {30, 576, 319.734375, 20, 0, 0}}},
			{0, 1500, map[string]stuck{"hd": {30, 10, 725, 20, 30, 1510}, "h": {30, 10, 319.734375, 20, 0, 0}, "ft": {30, 346, 725, 20, 30, 1846}, "f": {30, 346, 319.734375, 20, 0, 0}}},
			{0, 1996, map[string]stuck{"hd": {30, -148, 725, 20, 30, 1848}, "h": {30, -148, 319.734375, 20, 0, 0}, "ft": {30, -150, 725, 20, 30, 1846}, "f": {30, -150, 319.734375, 20, 0, 0}}},
		}},
		{"pageborder", "", 2, []at{
			{0, 0, map[string]stuck{"c": {11, 11, 133.765625, 30, 11, 11}, "hd": {735.578125, 11, 96.453125, 30, 736, 11}, "r3": {11, 143, 133.765625, 30, 11, 143}, "r40": {11, 1364, 133.765625, 30, 11, 1364}, "f": {11, 555, 133.765625, 30, 11, 555}, "f2": {735.578125, 555, 96.453125, 30, 736, 555}}},
			{0, 300, map[string]stuck{"c": {11, 0, 133.765625, 30, 11, 300}, "hd": {735.578125, 0, 96.453125, 30, 736, 300}, "r3": {11, -157, 133.765625, 30, 11, 143}, "r40": {11, 1064, 133.765625, 30, 11, 1364}, "f": {11, 555, 133.765625, 30, 11, 855}, "f2": {735.578125, 555, 96.453125, 30, 736, 855}}},
			{50, 700, map[string]stuck{"c": {0, 0, 133.765625, 30, 50, 700}, "hd": {685.578125, 0, 96.453125, 30, 736, 700}, "r3": {0, -557, 133.765625, 30, 50, 143}, "r40": {0, 664, 133.765625, 30, 50, 1364}, "f": {0, 555, 133.765625, 30, 50, 1255}, "f2": {685.578125, 555, 96.453125, 30, 736, 1255}}},
			{50, 1200, map[string]stuck{"c": {0, 0, 133.765625, 30, 50, 1200}, "hd": {685.578125, 0, 96.453125, 30, 736, 1200}, "r3": {0, -1057, 133.765625, 30, 50, 143}, "r40": {0, 164, 133.765625, 30, 50, 1364}, "f": {0, 555, 133.765625, 30, 50, 1755}, "f2": {685.578125, 555, 96.453125, 30, 736, 1755}}},
			{50, 1480, map[string]stuck{"c": {0, 0, 133.765625, 30, 50, 1480}, "hd": {685.578125, 0, 96.453125, 30, 736, 1480}, "r3": {0, -1337, 133.765625, 30, 50, 143}, "r40": {0, -116, 133.765625, 30, 50, 1364}, "f": {0, 544, 133.765625, 30, 50, 2024}, "f2": {685.578125, 544, 96.453125, 30, 736, 2024}}},
		}},
		{"rowbg", "box", -1, []at{
			{0, 0, map[string]stuck{"s": {11, 59, 496.296875, 22, 11, 59}}},
			{0, 20, map[string]stuck{"s": {11, 39, 496.296875, 22, 11, 59}}},
			{0, 100, map[string]stuck{"s": {11, 9, 496.296875, 22, 11, 109}}},
			{0, 400, map[string]stuck{"s": {11, 9, 496.296875, 22, 11, 409}}},
		}},
		{"cbg", "", 0, []at{
			{0, 0, map[string]stuck{"a": {23, 23, 58, 38, 0, 0}, "b": {81, 23, 58, 38, 81, 23}}},
		}},
	} {
		src, err := os.ReadFile("testdata/sticky-table/" + c.name + ".html")
		if err != nil {
			t.Fatal(err)
		}
		const w, h = 800, 600
		p := openScrolled(t, string(src), w, h)
		for i, a := range c.at {
			if c.box != "" {
				p.ElementByID(c.box).ScrollBoxTo(a.left, a.top)
			} else {
				p.ScrollTo(a.left, a.top)
			}
			sx, sy := p.ScrollPosition()
			for id, want := range a.rects {
				n := p.ElementByID(id)
				x, y, bw, bh, ok := n.Bounds()
				_, ox, oy, _, _ := n.Offset()
				got := stuck{x - sx, y - sy, bw, bh, math.Round(ox), math.Round(oy)}
				for k := range got {
					if !ok || math.Abs(got[k]-want[k]) > 0.01 {
						t.Errorf("%s scrolled to (%v, %v): #%s at %v, want %v", c.name, a.left, a.top, id, got, want)
						break
					}
				}
			}
			img := viewport(p)
			// The page laid out from scratch there draws what scrolling it
			// there draws, and so does a compositor drawing its layers.
			if c.box != "" {
				if want := fresh(t, string(src), w, h, c.box, a.left, a.top, 0); !bytes.Equal(img.Pix, want.Pix) {
					t.Errorf("%s scrolled to (%v, %v): differs from the page laid out there", c.name, a.left, a.top)
				}
			} else {
				ref := openScrolled(t, string(src), w, h)
				ref.ScrollTo(a.left, a.top)
				if want := viewport(ref); !bytes.Equal(img.Pix, want.Pix) {
					t.Errorf("%s scrolled to (%v, %v): differs from the page laid out there", c.name, a.left, a.top)
				}
			}
			layered := image.NewRGBA(img.Rect)
			compose.Draw(layered, p.ViewportLayers(image.Point{}, nil))
			if n, first := unlikePixels(layered, img); n > 0 {
				t.Errorf("%s scrolled to (%v, %v): its layers draw %d pixels unlike its viewport, first at %v", c.name, a.left, a.top, n, first)
			}
			if i != c.shot {
				continue
			}
			f, err := os.Open("testdata/sticky-table/" + c.name + ".png")
			if err != nil {
				t.Fatal(err)
			}
			want, err := png.Decode(f)
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
			if n, first := unlikePixels(img, want); n > 0 {
				t.Errorf("%s scrolled to (%v, %v): %d pixels unlike Chrome's, first at %v", c.name, a.left, a.top, n, first)
			}
		}
	}
}
