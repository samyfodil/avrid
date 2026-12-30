package page

import (
	"bytes"
	"testing"

	"github.com/samyfodil/avrid/pdf"
)

// TestPDFInk draws, undoes, redoes and erases strokes as Chrome 143's
// annotation mode does (pdf-notes/v2/B/ink.out, ink2d.out) and saves them
// into the file as it does (d-saved-ANNOTATION.pdf): the page's content
// with the strokes' after it, the form's changes kept.
func TestPDFInk(t *testing.T) {
	_, v := formView(t, "../pdf/testdata/forms.pdf")
	drag := func(pts ...[2]float64) {
		x, y := at(v, 0, pts[0][0], pts[0][1])
		if !v.InkDown(x, y) {
			t.Fatalf("down at %v not on a page", pts[0])
		}
		for _, p := range pts[1:] {
			x, y := at(v, 0, p[0], p[1])
			v.InkMove(x, y)
		}
		v.InkUp()
	}
	state := func(step string, undo, redo bool, n int) {
		t.Helper()
		if v.CanUndo() != undo || v.CanRedo() != redo || len(v.inkStrokes(0)) != n {
			t.Errorf("%s: undo %v redo %v strokes %d; want %v %v %d", step, v.CanUndo(), v.CanRedo(), len(v.inkStrokes(0)), undo, redo, n)
		}
	}
	if v.HasEdits() {
		t.Fatal("edits before the mode")
	}
	v.InkMode(true)
	if !v.HasEdits() {
		t.Error("entering the mode: no edits")
	}
	if tool, c, size := v.InkBrushState(); tool != "pen" || c != [3]uint8{} || size != 3 {
		t.Errorf("brush %s %v %v, want pen black 3", tool, c, size)
	}
	drag([2]float64{100, 300}, [2]float64{150, 320}, [2]float64{200, 300})
	state("drawn", true, false, 1)
	v.InkUndo()
	state("undone", false, true, 0)
	v.InkRedo()
	state("redone", true, false, 1)
	v.InkBrush("highlighter", [3]uint8{}, 0, false)
	drag([2]float64{100, 250}, [2]float64{300, 250})
	state("highlighted", true, false, 2)
	v.InkBrush("eraser", [3]uint8{}, 0, false)
	drag([2]float64{150, 340}, [2]float64{150, 290})
	state("erased", true, false, 1)
	v.InkUndo()
	state("erase undone", true, true, 2)
	v.InkMode(false)
	state("mode left", true, true, 2)

	click(v, 250, 520)
	keys(v, "H", "i")
	click(v, 300, 320)
	b, err := v.SaveEdited()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("GOOG")) || !bytes.Contains(b, []byte("/FXE2 ")) {
		t.Error("strokes not saved as compressed page content")
	}
	d, err := pdf.Open(b, pdf.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	pg, _ := d.Object(d.PageObject(0)).(pdf.Dict)
	c, _ := d.Object(pg["Contents"].(pdf.Ref).Num).(pdf.Array)
	if len(c) != 2 {
		t.Fatalf("Contents %v", c)
	}
	s, _ := d.Object(c[1].(pdf.Ref).Num).(*pdf.Stream)
	raw, _ := d.Decoded(s)
	if bytes.Count(raw, []byte("/GOOG:INKIsInker BMC")) != 2 {
		t.Errorf("ink content: %.200s", raw)
	}
	f := d.Form()
	for k := range f.Fields {
		if f.Fields[k].Name == "name" && d.Value(&f.Fields[k]) != "Hi" {
			t.Errorf("name: %q", d.Value(&f.Fields[k]))
		}
	}
	// The view's document is left without the strokes.
	if pg, _ := v.doc.Object(v.doc.PageObject(0)).(pdf.Dict); pg != nil {
		if _, ok := pg["Contents"].(pdf.Ref); ok {
			if _, arr := v.doc.Object(pg["Contents"].(pdf.Ref).Num).(pdf.Array); arr {
				t.Error("the view's page kept the strokes")
			}
		}
	}
}
