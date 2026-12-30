package page

import (
	"os"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/canvas"
	"github.com/samyfodil/avrid/pdf"
)

// formView is forms.pdf in a view the size of Chrome 143's plugin at
// 800×600 with the sidebar open.
func formView(t *testing.T, file string) (*Page, *PDFView) {
	p, v := pdfViewOf(t, file)
	v.Resize(499, 544, 1)
	return p, v
}

// at is the view point, in CSS pixels, of point x, y of page i's user
// space.
func at(v *PDFView, i int, x, y float64) (float64, float64) {
	px, py := v.userToPage(i, x, y)
	vx, vy := v.toView(i, px, py)
	return vx / v.dpr, vy / v.dpr
}

func click(v *PDFView, x, y float64) bool {
	vx, vy := at(v, 0, x, y)
	if v.FormDown(vx, vy, 1, false) {
		v.FormUp()
		return true
	}
	v.Select(vx, vy, 1, false)
	return false
}

func keys(v *PDFView, ks ...string) {
	for _, k := range ks {
		if !v.FormKey(k, false, false) {
			v.FormType(k)
		}
	}
}

// TestPDFFormFill fills forms.pdf in as pdf-notes/v2/B/forms2.mjs did in
// Chrome 143, checking the viewer's form focus and edits as Chrome's are
// after each step (forms2.out), and saves it: the fields' values are
// those of the file Chrome saved.
func TestPDFFormFill(t *testing.T) {
	_, v := formView(t, "../pdf/testdata/forms.pdf")
	state := func(step, focus string, edits bool) {
		t.Helper()
		if got := v.FormFocus(); got != focus || v.HasEdits() != edits {
			t.Errorf("%s: focus %s, edits %v; want %s, %v", step, got, v.HasEdits(), focus, edits)
		}
	}
	state("load", "none", false)
	click(v, 250, 520)
	state("name clicked", "text", false)
	keys(v, strings.Split("Hello World", "")...)
	state("name typed", "text", false)
	click(v, 300, 80)
	state("blank clicked", "none", true)
	click(v, 370, 490)
	keys(v, "End", " ", "g", "r", "o", "w", "s")
	click(v, 250, 445)
	keys(v, strings.Split("line one is long enough to wrap around the box", "")...)
	keys(v, "Enter", "s", "e", "c", "o", "n", "d")
	click(v, 160, 400)
	keys(v, strings.Split("1234567", "")...)
	click(v, 180, 370)
	keys(v, strings.Split("12345678", "")...)
	click(v, 250, 340)
	keys(v, "x")
	state("ro typed", "text", true)
	click(v, 128, 308)
	state("agree clicked", "non-text", true)
	click(v, 188, 278)
	click(v, 188, 278)
	keys(v, " ")
	click(v, 190, 249)
	state("combo clicked", "text", true)
	keys(v, "ArrowDown", "Enter")
	click(v, 325, 249)
	keys(v, "Z", "e", "d")
	click(v, 190, 195)
	state("list clicked", "non-text", true)
	keys(v, "ArrowDown")
	click(v, 170, 142)
	state("button clicked", "non-text", true)
	click(v, 300, 80)
	state("blurred", "none", true)

	b, err := v.SaveEdited()
	if err != nil {
		t.Fatal(err)
	}
	got, err := pdf.Open(b, pdf.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	cb, err := os.ReadFile("../pdf/testdata/chrome-forms-saved.pdf")
	if err != nil {
		t.Fatal(err)
	}
	want, err := pdf.Open(cb, pdf.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	gf, wf := got.Form(), want.Form()
	for k := range wf.Fields {
		g, w := got.Value(&gf.Fields[k]), want.Value(&wf.Fields[k])
		if g != w || gf.Fields[k].Name != wf.Fields[k].Name {
			t.Errorf("%s: %q, want %s %q", gf.Fields[k].Name, g, wf.Fields[k].Name, w)
		}
	}
}

// TestPDFFormTab goes through forms.pdf's widgets with Tab, as Chrome 143
// does (pdf-notes/v2/B/forms3.out): the Annots' order from the field
// clicked, a stop for page 2 before its fields, then out of the plugin;
// Shift+Tab back.
func TestPDFFormTab(t *testing.T) {
	_, v := formView(t, "../pdf/testdata/forms.pdf")
	click(v, 250, 520)
	var got []string
	for range 16 {
		if !v.FormKey("Tab", false, false) {
			got = append(got, "out")
			break
		}
		got = append(got, v.FormFocused())
	}
	want := "auto notes pin ro agree color/R color/G color/B combo ecombo btn page 2 p2a p2b out"
	if g := strings.Join(got, " "); g != want {
		t.Errorf("Tab: %s\nwant %s", g, want)
	}
	v.FormEnter(-1)
	if g := v.FormFocused(); g != "p2a" {
		t.Errorf("Shift+Tab back in: %s, want p2a", g)
	}
	// From the plugin taking the focus: its stop, then the first widget.
	_, v = formView(t, "../pdf/testdata/forms.pdf")
	v.FormEnter(1)
	if g := v.FormFocused(); g != "page 1" {
		t.Errorf("entered: %q", g)
	}
	v.FormKey("Tab", false, false)
	if g := v.FormFocused(); g != "list" {
		t.Errorf("first Tab: %q, want list", g)
	}
}

// TestPDFFormEdit edits text fields as Chrome 143's form filler does: a
// MaxLen field drops what does not fit, a comb field likewise, a read-only
// field takes no text, Ctrl+A then typing replaces it all, Shift+Left
// selects, and a single-line field's Enter sets the value.
func TestPDFFormEdit(t *testing.T) {
	_, v := formView(t, "../pdf/testdata/forms.pdf")
	value := func(name string) string {
		for k := range v.form.ff.Form.Fields {
			if f := &v.form.ff.Form.Fields[k]; f.Name == name {
				return v.doc.Value(f)
			}
		}
		return "?"
	}
	click(v, 160, 400)
	keys(v, strings.Split("1234567", "")...)
	click(v, 180, 370)
	keys(v, strings.Split("12345678", "")...)
	click(v, 250, 340)
	keys(v, "x")
	click(v, 250, 520)
	keys(v, "a", "b", "c")
	v.FormKey("a", false, true)
	keys(v, "X", "Y", "Z")
	v.FormKey("ArrowLeft", true, false)
	v.FormKey("ArrowLeft", true, false)
	if s, _ := v.FormSelected(false); s != "YZ" {
		t.Errorf("selected %q, want YZ", s)
	}
	keys(v, "Enter")
	if got := value("name"); got != "XYZ" {
		t.Errorf("Enter set %q", got)
	}
	click(v, 300, 80)
	for name, want := range map[string]string{"zip": "12345", "pin": "123456", "ro": "Read only value", "name": "XYZ"} {
		if got := value(name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

// TestPDFFormTint draws the focused field without the tint the others
// have, as Chrome 143's viewer does (g-02-name-click.png: white inside
// the name field, rgb(241,244,255) inside the auto field).
func TestPDFFormTint(t *testing.T) {
	p, v := formView(t, "../pdf/testdata/forms.pdf")
	s := canvas.NewSurface(p.mem, 499, 544)
	defer s.Close()
	paintSettled(t, v, s)
	px := func(x, y float64) [3]byte {
		vx, vy := at(v, 0, x, y)
		o := int(vy)*s.Stride() + 4*int(vx)
		b := s.Pix()
		return [3]byte{b[o], b[o+1], b[o+2]}
	}
	// The tint is 241,244,255 in Chrome, a unit off in red here.
	tinted := func(c [3]byte) bool { return c[0] >= 240 && c[0] <= 242 && c[1] == 244 && c[2] == 255 }
	if got := px(360, 515); !tinted(got) {
		t.Errorf("name before: %v", got)
	}
	click(v, 250, 520)
	paintSettled(t, v, s)
	if got := px(360, 515); got != [3]byte{255, 255, 255} {
		t.Errorf("name focused: %v, want white", got)
	}
	if got := px(360, 485); !tinted(got) {
		t.Errorf("auto: %v, want the tint", got)
	}
	click(v, 300, 80)
	paintSettled(t, v, s)
	if got := px(360, 515); !tinted(got) {
		t.Errorf("name after: %v, want the tint", got)
	}
}
