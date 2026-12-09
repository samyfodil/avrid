package style

import (
	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/pagemem"
)

// ParseColor parses s as a CSS color, as a canvas's fillStyle and
// strokeStyle take one, into 0xAABBGGRR, unpremultiplied; current
// reports currentcolor. a holds the tokens and is the caller's to reset.
func ParseColor(a *pagemem.Arena, s string) (c uint32, current, ok bool) {
	c, _, current, ok = parseColor(a, s)
	return c, current, ok
}

// ParseColorExact is ParseColor with the color's channels, straight
// RGBA from 0 to 1, as Blink keeps them unrounded and a canvas gradient
// interpolates them.
func ParseColorExact(a *pagemem.Arena, s string) (c [4]float32, current, ok bool) {
	b, ex, current, ok := parseColor(a, s)
	if !ok {
		return c, false, false
	}
	if !ex.set {
		return [4]float32{float32(b&0xff) / 255, float32(b>>8&0xff) / 255, float32(b>>16&0xff) / 255, float32(b>>24) / 255}, current, true
	}
	for k := range 4 {
		c[k] = float32(ex.v[k] / 255)
	}
	return c, current, true
}

func parseColor(a *pagemem.Arena, s string) (c uint32, ex exactColor, current, ok bool) {
	if len(s) == 0 || len(s) > 1<<12 {
		return 0, ex, false, false
	}
	toks := pagemem.NewVec[css.Token](a, 8)
	css.Tokenize(a, a.Bytes([]byte(s)), uint32(len(s)), &toks)
	r := reader{mem: a.Memory(), t: toks.Slice()}
	r.skip()
	var l lengths
	c, current, ok = l.color(&r)
	if !ok || !r.done() {
		return 0, ex, false, false
	}
	return c, l.exact, current, true
}

// InstalledFamily is the built-in family Chrome on Linux draws family
// name in, a generic family if ident, or false if it has none.
func InstalledFamily(name []byte, ident bool) (gen uint8, ok bool) {
	return genOf(name, ident)
}

// CanvasFont parses src as a canvas's font, a CSS font shorthand, into the
// font of style s: relative sizes against parent's font, or 10px
// sans-serif's if nil, families among env's. family is where the family
// list starts in src.
func CanvasFont(a *pagemem.Arena, src string, parent *Style, env *Env) (s Style, family int, ok bool) {
	if len(src) == 0 || len(src) > 1<<12 {
		return s, 0, false
	}
	ps := Root()
	if parent != nil {
		ps = *parent
	} else {
		ps.Size = 10
		ps.Gen = GenSans
	}
	s = inherit(&ps)
	x := initialExt
	toks := pagemem.NewVec[css.Token](a, 8)
	base := a.Bytes([]byte(src))
	css.Tokenize(a, base, uint32(len(src)), &toks)
	t := toks.Slice()
	for len(t) > 0 && (t[len(t)-1].Kind == css.EOF || t[len(t)-1].Kind == css.Whitespace) {
		t = t[:len(t)-1]
	}
	for len(t) > 0 && t[0].Kind == css.Whitespace {
		t = t[1:]
	}
	for _, k := range t {
		if k.Kind == css.Function {
			return s, 0, false
		}
	}
	ap := applier{s: &s, ps: &ps, ua: &ps, x: &x, rem: 16, vw: 8, vh: 6, arena: nil}
	if env != nil {
		ap.families, ap.builtin, ap.vw, ap.vh = env.Families, &env.Builtin, env.Width, env.Height
	}
	r := reader{mem: a.Memory(), t: t}
	if !ap.font(&r) || !r.done() {
		return s, 0, false
	}
	family = len(src)
	if ap.famAt < len(t) {
		if off := t[ap.famAt].Ref - base; off < pagemem.Ref(len(src)) {
			family = int(off)
			if t[ap.famAt].Kind == css.String && family > 0 && (src[family-1] == '"' || src[family-1] == '\'') {
				family--
			}
		}
	}
	return s, family, true
}
