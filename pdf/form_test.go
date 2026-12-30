package pdf

import (
	"bytes"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

func openForms(t testing.TB, file string) *Document {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	d, err := Open(b, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func formField(t testing.TB, ff *FormFiller, name string) *Field {
	t.Helper()
	for k := range ff.Form.Fields {
		if ff.Form.Fields[k].Name == name {
			return &ff.Form.Fields[k]
		}
	}
	t.Fatalf("no field %q", name)
	return nil
}

// fieldNames is the names of widgets ws, a radio button's by its on
// state.
func fieldNames(f *Form, ws []int) string {
	var out []string
	for _, w := range ws {
		n := f.Fields[f.Widgets[w].Field].Name
		if f.Fields[f.Widgets[w].Field].Kind == FieldRadio {
			n = string(f.Widgets[w].On)
		}
		out = append(out, n)
	}
	return strings.Join(out, " ")
}

// TestForm reads forms.pdf's fields, and their tab order without Tabs
// and with Tabs R, as Chrome 143's viewer goes through them with Tab
// (pdf-notes/v2/B/facts.md, forms3*.out).
func TestForm(t *testing.T) {
	d := openForms(t, "testdata/forms.pdf")
	f := d.Form()
	if f == nil {
		t.Fatal("no form")
	}
	kinds := map[string]FieldKind{"name": FieldText, "notes": FieldText, "agree": FieldCheckBox, "color": FieldRadio, "combo": FieldCombo,
		"ecombo": FieldCombo, "list": FieldList, "btn": FieldPushButton, "p2b": FieldText}
	for _, fl := range f.Fields {
		if k, ok := kinds[fl.Name]; ok && k != fl.Kind {
			t.Errorf("%s: kind %d, want %d", fl.Name, fl.Kind, k)
		}
	}
	if len(f.Fields) != 14 || len(f.Widgets) != 16 {
		t.Errorf("%d fields, %d widgets, want 14 and 16", len(f.Fields), len(f.Widgets))
	}
	if got, want := fieldNames(f, f.Order[0]), "list zip name auto notes pin ro agree R G B combo ecombo btn"; got != want {
		t.Errorf("tab order %q, want %q", got, want)
	}
	if got, want := fieldNames(f, f.Order[1]), "p2a p2b"; got != want {
		t.Errorf("page 2's tab order %q, want %q", got, want)
	}
	r := openForms(t, "testdata/forms-tabsR.pdf").Form()
	if got, want := fieldNames(r, r.Order[0]), "name auto notes zip pin ro agree B R G ecombo combo list btn"; got != want {
		t.Errorf("tab order by rows %q, want %q", got, want)
	}
	ff := d.FormFiller(fonts(t))
	if got := d.Value(formField(t, ff, "auto")); got != "Auto" {
		t.Errorf("auto's value %q", got)
	}
	if got := d.Selected(formField(t, ff, "list")); len(got) != 1 || got[0] != 1 {
		t.Errorf("list's selection %v", got)
	}
}

// fill fills in forms.pdf as pdf-notes/v2/B/forms1.mjs did in Chrome 143
// before it saved g-saved-EDITED.pdf (testdata/chrome-forms-saved.pdf).
func fill(t testing.TB, d *Document) {
	ff := d.FormFiller(fonts(t))
	ff.SetText(formField(t, ff, "name"), "Hello World")
	ff.SetText(formField(t, ff, "auto"), "Auto grows")
	ff.SetText(formField(t, ff, "notes"), "line one is long enough to wrap around the box\r\nsecond")
	ff.SetText(formField(t, ff, "zip"), "1234567")
	ff.SetText(formField(t, ff, "pin"), "12345678")
	agree := formField(t, ff, "agree")
	ff.SetChecked(agree, agree.Widgets[0], true)
	color := formField(t, ff, "color")
	ff.SetChecked(color, color.Widgets[1], true)
	ff.SetSelected(formField(t, ff, "combo"), []int{2})
	ff.SetText(formField(t, ff, "ecombo"), "Zed")
	ff.SetSelected(formField(t, ff, "list"), []int{4})
}

// TestFormAppearances fills in forms.pdf and compares the appearances the
// edited fields get, and their values, with those Chrome 143 saved.
func TestFormAppearances(t *testing.T) {
	d := openForms(t, "testdata/forms.pdf")
	fill(t, d)
	chrome := openForms(t, "testdata/chrome-forms-saved.pdf")
	cf, mf := chrome.FormFiller(fonts(t)), d.FormFiller(fonts(t))
	num := regexp.MustCompile(`-?[0-9]*\.[0-9]+`)
	for _, name := range []string{"name", "auto", "notes", "zip", "pin", "combo", "ecombo", "list"} {
		cfd, mfd := formField(t, cf, name), formField(t, mf, name)
		if got, want := d.Value(mfd), chrome.Value(cfd); got != want {
			t.Errorf("%s: value %q, want %q", name, got, want)
		}
		ap := func(doc *Document, f *Field) string {
			a, _ := doc.resolve(f.Ref).(Dict)
			s, _ := doc.resolve(doc.resolve(a["AP"]).(Dict)["N"]).(*Stream)
			if s == nil {
				return ""
			}
			b, err := doc.decode(s)
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
		got, want := ap(d, mfd), ap(chrome, cfd)
		// Numbers are compared to a hundredth: Chrome's are floats
		// added up in an order of their own.
		round := func(s string) string {
			return num.ReplaceAllStringFunc(s, func(v string) string {
				f, err := strconv.ParseFloat(v, 64)
				if err != nil {
					return v
				}
				return strconv.FormatFloat(f, 'f', 2, 64)
			})
		}
		if want == "" || round(got) != round(want) {
			t.Errorf("%s: appearance\n%s\nwant\n%s", name, got, want)
		}
	}
	for _, c := range []struct{ name, want string }{{"agree", "Yes"}, {"color", "G"}} {
		if got := d.Value(formField(t, mf, c.name)); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// TestFormSave writes forms.pdf filled in, as Chrome 143 saves it with
// "With your changes" (testdata/chrome-forms-saved.pdf): the whole file
// again, CR LF, keys in order, the replaced appearances gone, a classic
// cross-reference table and a new identifier; and reads it back. Chrome's
// file has eight more objects, numbers 47 to 54 there, an empty font
// nothing uses that PDFium makes as it saves.
func TestFormSave(t *testing.T) {
	d := openForms(t, "testdata/forms.pdf")
	fill(t, d)
	var b bytes.Buffer
	if err := d.Write(&b); err != nil {
		t.Fatal(err)
	}
	out := b.Bytes()
	if !bytes.HasPrefix(out, []byte("%PDF-1.7\r\n%\xa1\xb3\xc5\xd7\r\n1 0 obj\r\n<</AcroForm 3 0 R /Pages 2 0 R /Type/Catalog>>\r\nendobj\r\n")) {
		t.Errorf("starts %q", out[:min(len(out), 120)])
	}
	if bytes.Contains(out, []byte("/Prev")) || bytes.Contains(out, []byte("\r\n8 0 obj")) || !bytes.Contains(out, []byte("\r\n2 0 obj\r\n<</Count 2/Kids[ 6 0 R  7 0 R ]/Type/Pages>>\r\nendobj")) {
		t.Errorf("not written whole as Chrome writes it")
	}
	if !regexp.MustCompile(`trailer\r\n<</Root 1 0 R /Size 55/ID\[<[0-9A-F]{32}><[0-9A-F]{32}>\]>>\r\nstartxref\r\n[0-9]+\r\n%%EOF\r\n$`).Match(out) {
		t.Errorf("trailer %q", out[max(0, len(out)-160):])
	}
	if !bytes.Contains(out, []byte("xref\r\n0 8\r\n0000000000 65535 f\r\n0000000017 00000 n\r\n")) {
		t.Errorf("cross references not Chrome's")
	}
	r, err := Open(out, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	rf := r.FormFiller(fonts(t))
	for name, want := range map[string]string{"name": "Hello World", "zip": "12345", "pin": "123456", "agree": "Yes", "color": "G", "combo": "Cherry", "list": "Blue",
		"notes": "line one is long enough to wrap around the box\r\nsecond"} {
		if got := r.Value(formField(t, rf, name)); got != want {
			t.Errorf("%s read back %q, want %q", name, got, want)
		}
	}
}

// BenchmarkFillSave fills in forms.pdf and saves it.
func BenchmarkFillSave(b *testing.B) {
	file, err := os.ReadFile("testdata/forms.pdf")
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		d, err := Open(file, Limits{})
		if err != nil {
			b.Fatal(err)
		}
		fill(b, d)
		if err := d.Write(io.Discard); err != nil {
			b.Fatal(err)
		}
	}
}

// TestWriteEncrypted writes an encrypted file and reads it back: it stays
// encrypted, and its pages' text is the same.
func TestWriteEncrypted(t *testing.T) {
	mem, err := pagemem.New(64 << 20)
	if err != nil {
		t.Fatal(err)
	}
	defer mem.Close()
	for _, file := range []string{"testdata/encrypted.pdf", "testdata/objstm.pdf"} {
		d := openForms(t, file)
		var b bytes.Buffer
		if err := d.Write(&b); err != nil {
			t.Fatal(err)
		}
		r, err := Open(b.Bytes(), Limits{})
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if _, enc := d.trailer["Encrypt"]; enc != bytes.Contains(b.Bytes(), []byte("/Encrypt ")) {
			t.Errorf("%s: encryption not kept", file)
		}
		for i := range d.NumPages() {
			want, err := d.Text(i, fonts(t), mem)
			if err != nil {
				t.Fatal(err)
			}
			got, err := r.Text(i, fonts(t), mem)
			if err != nil {
				t.Fatal(err)
			}
			if got.String() != want.String() || want.String() == "" {
				t.Errorf("%s page %d: %q, want %q", file, i, got.String(), want.String())
			}
		}
	}
}
