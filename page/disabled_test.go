package page

import "testing"

// TestDisabledControls checks disabled controls over black against
// Chrome's pixels: a text field's and a text area's lighten layer, fill and
// edge translucent over what is under them, radios over their lighten
// layer, and a dark disabled radio and button over their opaque one.
func TestDisabledControls(t *testing.T) {
	const src = `<!doctype html><body style="margin:0;background:#000">
<input disabled style="position:absolute;left:10px;top:10px;width:40px">
<textarea disabled style="position:absolute;left:70px;top:10px;width:30px;height:20px;resize:none"></textarea>
<input type=radio disabled checked style="position:absolute;left:10px;top:50px;margin:0">
<input type=radio disabled style="position:absolute;left:30px;top:50px;margin:0">
<div style="color-scheme:dark"><input type=radio disabled style="position:absolute;left:50px;top:50px;margin:0">
<button disabled style="position:absolute;left:70px;top:50px">B</button></div>`
	p, err := Load([]byte(src), Options{Width: 120})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := p.Image()
	for _, c := range []struct {
		x, y int
		v    byte
	}{
		{11, 10, 39}, {12, 10, 46}, {30, 10, 47}, {10, 12, 147}, {30, 11, 166}, {57, 20, 147}, {30, 30, 147},
		{71, 10, 39}, {80, 20, 166},
		{14, 51, 161}, {16, 56, 152}, {34, 51, 161}, {36, 56, 166},
		{54, 51, 71}, {56, 56, 59}, {71, 50, 41}, {72, 51, 54}, {80, 55, 54},
	} {
		if got := img.RGBAAt(c.x, c.y); got.R != c.v || got.G != c.v || got.B != c.v {
			t.Errorf("(%d, %d) is %d,%d,%d, want %d", c.x, c.y, got.R, got.G, got.B, c.v)
		}
	}
}

// TestDisabledSelectEdge checks the edge of a disabled select over white
// against Chrome's, darker where its field's fill is not under it.
func TestDisabledSelectEdge(t *testing.T) {
	const src = `<!doctype html><body style="margin:0"><select disabled style="position:absolute;left:10px;top:10px"><option>Select</select>`
	p, err := Load([]byte(src), Options{Width: 120})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := p.Image()
	for _, c := range []struct {
		x, y int
		v    byte
	}{
		{11, 10, 0xe0}, {12, 10, 0xdd}, {10, 12, 0xe0}, {10, 13, 0xdd}, {69, 12, 0xdd}, {69, 13, 0xe0},
		{12, 28, 0xdd}, {13, 28, 0xe0}, {11, 11, 0xfa},
	} {
		if got := img.RGBAAt(c.x, c.y); got.R != c.v || got.G != c.v || got.B != c.v {
			t.Errorf("(%d, %d) is %d,%d,%d, want %d", c.x, c.y, got.R, got.G, got.B, c.v)
		}
	}
}

// TestDisabledColorInput checks a disabled color input against Chrome's
// pixels: Chrome paints it as a button, its corners, face and edge over a
// lighten layer.
func TestDisabledColorInput(t *testing.T) {
	const src = `<!doctype html><body style="margin:0"><div style="position:absolute;left:10px;top:10px"><input type=color disabled></div>`
	p, err := Load([]byte(src), Options{Width: 120})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := p.Image()
	for _, c := range []struct {
		x, y int
		v    byte
	}{
		{11, 10, 224}, {11, 11, 215}, {12, 10, 211}, {30, 10, 208}, {30, 12, 238}, {12, 20, 238}, {58, 20, 238}, {59, 20, 208},
	} {
		if got := img.RGBAAt(c.x, c.y); got.R != c.v || got.G != c.v || got.B != c.v {
			t.Errorf("(%d, %d) is %d,%d,%d, want %d", c.x, c.y, got.R, got.G, got.B, c.v)
		}
	}
}
