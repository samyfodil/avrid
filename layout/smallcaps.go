package layout

import (
	"math"
	"unicode"
	"unicode/utf8"

	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// synSmall marks a glyph of synthetic small caps in shaped.syn, above the
// font package's synthetic styles: it is drawn at smallCapsSize.
const synSmall = 0x80

// smallCapsSize is the size Blink draws synthetic small caps at in a font
// of size px: 0.7 of it, rounded to a whole pixel.
func smallCapsSize(px float32) float32 {
	return float32(math.Round(float64(px * 0.7)))
}

// drawSize is the font size glyph g of text in font size px is drawn at, and
// its synthetic styles.
func (g *shaped) drawSize(px float32) (float32, int) {
	if g.syn&synSmall != 0 {
		return smallCapsSize(px), int(g.syn &^ synSmall)
	}
	return px, int(g.syn)
}

// How a font draws font-variant-caps, as Blink's OpenTypeCapsSupport has
// it: with all the features asked for, with small caps features in place
// of petite caps or unicase ones it lacks, or with neither, when lowercase
// letters, the other characters or both are drawn as capitals at a
// smaller size.
const (
	capsFull = iota
	capsFallback
	capsNone
)

const (
	synthLower = 1 << iota // lowercase letters become small capitals
	synthUpper             // what is not a lowercase letter is drawn small
)

// capsFeature are the CapsFeatures bits of each font-variant-caps value.
var capsFeature = [...]uint8{style.CapsSmall: 1, style.CapsAllSmall: 1 | 2, style.CapsPetite: 4,
	style.CapsAllPetite: 4 | 8, style.CapsUnicase: 16, style.CapsTitling: 32}

type capsPlan struct {
	caps, support, synth uint8
}

// planCaps is how font f draws caps in script.
func planCaps(f *font.Font, caps uint8, script uint8) capsPlan {
	has := func(t string) bool { return f.HasFeature(script, t) }
	p := capsPlan{caps: caps}
	switch caps {
	case style.CapsSmall:
		if !has("smcp") {
			p.support, p.synth = capsNone, synthLower
		}
	case style.CapsAllSmall:
		if !has("smcp") || !has("c2sc") {
			p.support, p.synth = capsNone, synthLower|synthUpper
		}
	case style.CapsPetite:
		switch {
		case has("pcap"):
		case has("smcp"):
			p.support = capsFallback
		default:
			p.support, p.synth = capsNone, synthLower
		}
	case style.CapsAllPetite:
		switch {
		case has("pcap") && has("c2pc"):
		case has("smcp") && has("c2sc"):
			p.support = capsFallback
		default:
			p.support, p.synth = capsNone, synthLower|synthUpper
		}
	case style.CapsUnicase:
		if !has("unic") {
			p.synth = synthUpper
			p.support = capsNone
			if has("smcp") {
				p.support = capsFallback
			}
		}
	case style.CapsTitling:
		if !has("titl") {
			p.support = capsNone
		}
	}
	return p
}

// split reports whether text that changes when uppercased is shaped apart
// from the rest; titling caps are never made up.
func (p capsPlan) split() bool {
	return p.support != capsFull && p.caps != style.CapsTitling
}

// features are the CapsFeatures bits a run is shaped with, lower if its
// characters change when uppercased.
func (p capsPlan) features(lower bool) uint8 {
	switch {
	case p.support == capsFull:
		return capsFeature[p.caps]
	case p.support != capsFallback:
		return 0
	case p.caps == style.CapsAllPetite:
		return capsFeature[style.CapsAllSmall]
	case p.caps == style.CapsPetite, p.caps == style.CapsUnicase && !lower:
		return capsFeature[style.CapsSmall]
	}
	return 0
}

// synthetic reports whether a run is drawn small.
func (p capsPlan) synthetic(lower bool) bool {
	if p.support != capsNone || p.caps == style.CapsTitling {
		return false
	}
	if lower {
		return p.synth&synthLower != 0
	}
	return p.synth&synthUpper != 0
}

// caseMap is how a run's characters are mapped before shaping: 1 to
// uppercase, -1 to lowercase, 0 kept.
func (p capsPlan) caseMap(lower bool) int {
	switch {
	case p.support == capsFull:
	case !lower && p.support == capsFallback && p.synth&synthUpper != 0:
		return -1
	case lower && p.support != capsFallback && p.synth&synthLower != 0:
		return 1
	}
	return 0
}

// caseRun is the end of the run of text[i:end] whose characters all
// change when uppercased, or none does, and which it is; combining marks
// go with the character before them.
func caseRun(text []byte, i, end int) (int, bool) {
	lower, set := false, false
	for i < end {
		r, n := utf8.DecodeRune(text[i:end])
		if font.CombiningClass(r) == 0 {
			_, special := findSpecial(upperSpecial[:], r)
			l := special || unicode.ToUpper(r) != r
			if set && l != lower {
				return i, lower
			}
			lower, set = l, true
		}
		i += n
	}
	return end, lower
}

// caseMapped is text[i:j] with each character case mapped as m says (see
// capsPlan.caseMap), and capsAt set to where each of its bytes came from.
func (e *engine) caseMapped(text []byte, i, j, m int) []byte {
	if e.capsText.Cap() == 0 {
		e.capsText = pagemem.NewVec[byte](e.scratch, 64)
		e.capsAt = pagemem.NewVec[int32](e.scratch, 64)
	}
	e.capsText.Truncate(0)
	e.capsAt.Truncate(0)
	var buf [16]byte
	for k := i; k < j; {
		r, n := utf8.DecodeRune(text[k:j])
		b := buf[:0]
		if s, ok := findSpecial(upperSpecial[:], r); ok && m > 0 {
			b = append(b, s...)
		} else if s, ok := findSpecial(lowerSpecial[:], r); ok && m < 0 {
			b = append(b, s...)
		} else if m > 0 {
			b = utf8.AppendRune(b, unicode.ToUpper(r))
		} else {
			b = utf8.AppendRune(b, unicode.ToLower(r))
		}
		e.capsText.AppendSlice(b)
		for range b {
			e.capsAt.Push(int32(k))
		}
		k += n
	}
	return e.capsText.Slice()
}

// shapeCaps shapes text[start:end] in font level of fonts as
// font-variant-caps draws it in that font.
func (e *engine) shapeCaps(text []byte, start, end, level int, fonts *[maxFonts]altFont, o font.ShapeOptions, s *style.Style) {
	a := &fonts[level]
	script := font.ScriptOf(text[start:end])
	if script == 0 {
		script = o.Script
	}
	p := planCaps(a.f, s.Caps, script)
	if !p.split() {
		o.Caps = p.features(false)
		e.placeLevel(text, start, end, level, fonts, o, s, e.shaper.Shape(a.f, text, start, end, o), 0)
		return
	}
	for i := start; i < end; {
		j, lower := caseRun(text, i, end)
		ro := o
		ro.Caps = p.features(lower)
		m, small := p.caseMap(lower), p.synthetic(lower)
		if m == 0 && !small {
			e.placeLevel(text, i, j, level, fonts, o, s, e.shaper.Shape(a.f, text, i, j, ro), 0)
			i = j
			continue
		}
		var syn uint8
		if small {
			ro.Scale, syn = textScale(smallCapsSize(s.Size), a.f), synSmall
		}
		var gs []font.Shaped
		if m == 0 {
			gs = e.shaper.Shape(a.f, text, i, j, ro)
		} else {
			mapped := e.caseMapped(text, i, j, m)
			gs = e.shaper.Shape(a.f, mapped, 0, len(mapped), ro)
			for k := range gs {
				gs[k].Cluster = *e.capsAt.At(int(gs[k].Cluster))
			}
		}
		e.placeLevel(text, i, j, level, fonts, o, s, gs, syn)
		i = j
	}
}
