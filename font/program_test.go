package font

import (
	"strings"
	"testing"
)

// TestProgramNames checks the standard glyph name tables: 258 Macintosh
// names, and 391 CFF standard strings that agree with the standard
// encoding's string ids where they overlap.
func TestProgramNames(t *testing.T) {
	if n := len(strings.Fields(macNamesData)); n != 258 {
		t.Errorf("%d Macintosh glyph names, want 258", n)
	}
	if n := len(strings.Fields(cffStandardData)); n != numCFFStandard {
		t.Errorf("%d CFF standard strings, want %d", n, numCFFStandard)
	}
	for code, name := range map[int]string{0x20: "space", 0x41: "A", 0x7e: "asciitilde", 0xa1: "exclamdown", 0xae: "fi",
		0xe1: "AE", 0xfb: "germandbls", 0xd0: "emdash"} {
		if got := cffStandardString(int(cffStandardEncoding[code])); got != name {
			t.Errorf("standard code %#x is %q, want %q", code, got, name)
		}
	}
	if s := cffStandardString(228); s != "zcaron" {
		t.Errorf("string 228 is %q, want zcaron", s)
	}
	if s := cffStandardString(379); s != "001.000" {
		t.Errorf("string 379 is %q, want 001.000", s)
	}
}

// TestProgramLenient parses a TrueType font without its cmap, hhea and
// hmtx tables, as a PDF may embed one, and finds glyphs by name and in a
// given cmap subtable of the complete font.
func TestProgramLenient(t *testing.T) {
	b := goFont(t, "Regular")
	full, err := ParseProgram(b)
	if err != nil {
		t.Fatal(err)
	}
	g, ok := full.CmapGlyph(3, 1, 'A')
	if !ok || g == 0 || g != full.Index('A') {
		t.Errorf("(3, 1) 'A' is %d, %v; Index gives %d", g, ok, full.Index('A'))
	}
	if _, ok := full.CmapGlyph(7, 7, 'A'); ok {
		t.Error("a (7, 7) subtable is found")
	}
	if n := full.GlyphNamed("A"); n != full.Index('A') {
		t.Errorf("the glyph named A is %d, want %d", n, full.Index('A'))
	}
	c := append([]byte(nil), b...)
	n := int(be.Uint16(c[4:]))
	for i := range n {
		rec := 12 + 16*i
		switch string(c[rec : rec+4]) {
		case "cmap", "hhea", "hmtx":
			c[rec] = 'x'
		}
	}
	if _, err := Parse(c); err == nil {
		t.Error("Parse takes a font without cmap, hhea and hmtx")
	}
	f, err := ParseProgram(c)
	if err != nil {
		t.Fatal(err)
	}
	if f.Index('A') != 0 || f.Advance(1) != 0 {
		t.Error("a font without cmap or hmtx maps characters or has advances")
	}
	if f.GlyphNamed("A") != full.Index('A') {
		t.Error("the lenient font names its glyphs differently")
	}
}
