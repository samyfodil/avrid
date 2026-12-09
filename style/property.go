package style

import (
	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/pagemem"
)

// regProp is a custom property an @property rule registers: its syntax
// string, whether it inherits, and its initial value as a variable.
type regProp struct {
	hash     uint32
	name     pagemem.Ref
	nameLen  uint32
	syntax   css.Value
	inherits bool
	init     varEntry
}

// register takes the valid @property rules of sh, the last of each name
// winning.
func (c *computer) register(sh *css.Sheet) {
	c.regs = pagemem.NewVec[regProp](c.scratch, sh.Properties.Len())
	for _, pr := range sh.Properties.Slice() {
		syn := c.syntaxText(sh, pr.Syntax)
		init := sh.Tokens(pr.Initial)
		universal := isUniversal(syn)
		if !universal && (pr.Initial.N == 0 || !c.syntaxMatch(syn, init)) {
			continue
		}
		if pr.Initial.N > 0 && !independent(sh.Mem, init) {
			continue
		}
		rp := regProp{hash: pr.Hash, name: pr.Name, nameLen: pr.NameLen, syntax: pr.Syntax, inherits: pr.Inherits,
			init: varEntry{hash: pr.Hash, name: pr.Name, nameLen: pr.NameLen, toks: pr.Initial.Toks, n: pr.Initial.N}}
		if pr.Initial.N == 0 {
			rp.init.invalid = 1
		}
		if old := c.registered(c.mem.Slice(pr.Name, pr.NameLen), pr.Hash); old != nil {
			*old = rp
			continue
		}
		c.regs.Push(rp)
	}
}

func (c *computer) syntaxText(sh *css.Sheet, v css.Value) []byte {
	t := sh.Tokens(v)
	if len(t) != 1 || t[0].Kind != css.String {
		return nil
	}
	return css.Text(sh.Mem, &t[0])
}

// independent reports whether an initial value is computationally
// independent: no var() or env(), and no lengths relative to a font or
// a viewport.
func independent(mem *pagemem.Memory, t []css.Token) bool {
	for i := range t {
		switch t[i].Kind {
		case css.Function:
			if f := css.Text(mem, &t[i]); equalFold(f, "var") || equalFold(f, "env") || equalFold(f, "attr") {
				return false
			}
		case css.Dimension:
			ok := false
			u := css.Text(mem, &t[i])
			for _, k := range [...]string{"px", "cm", "mm", "q", "in", "pt", "pc", "deg", "rad", "grad", "turn",
				"s", "ms", "hz", "khz", "dpi", "dpcm", "dppx", "x"} {
				if equalFold(u, k) {
					ok = true
					break
				}
			}
			if !ok {
				return false
			}
		}
	}
	return true
}

// registered is the registration of custom property name, or nil.
func (c *computer) registered(name []byte, h uint32) *regProp {
	rs := c.regs.Slice()
	for i := range rs {
		if rs[i].hash == h && rs[i].nameLen == uint32(len(name)) && string(c.mem.Slice(rs[i].name, rs[i].nameLen)) == string(name) {
			return &rs[i]
		}
	}
	return nil
}

// unsetValue is what a registered property computes to when unset: the
// inherited value if it inherits and has one, else its initial value.
func (c *computer) unsetValue(rp *regProp) varEntry {
	if rp.inherits {
		if pe := c.lookupScope(c.mem.Slice(rp.name, rp.nameLen), rp.hash); pe != nil && pe.invalid == 0 {
			return *pe
		}
	}
	return rp.init
}

func isUniversal(syn []byte) bool {
	syn = trimSpace(syn)
	return len(syn) == 1 && syn[0] == '*'
}

// syntaxMatch reports whether value toks matches syntax string syn: data
// types and identifiers joined by |, each with an optional + or #
// multiplier, or *.
func (c *computer) syntaxMatch(syn []byte, toks []css.Token) bool {
	syn = trimSpace(syn)
	if len(syn) == 0 {
		return false
	}
	if isUniversal(syn) {
		return true
	}
	for len(syn) > 0 {
		alt := syn
		rest := []byte(nil)
		for i, b := range syn {
			if b == '|' {
				alt, rest = syn[:i], syn[i+1:]
				break
			}
		}
		alt = trimSpace(alt)
		ok, valid := c.matchComponent(alt, toks)
		if !valid {
			return false
		}
		if ok {
			return true
		}
		if rest == nil {
			break
		}
		syn = rest
	}
	return false
}

// matchComponent matches toks against one syntax component; valid is
// false if the component is malformed.
func (c *computer) matchComponent(comp []byte, toks []css.Token) (ok, valid bool) {
	if len(comp) == 0 {
		return false, false
	}
	mult := byte(0)
	if last := comp[len(comp)-1]; last == '+' || last == '#' {
		mult, comp = last, comp[:len(comp)-1]
	}
	name, typ := comp, false
	if len(comp) >= 2 && comp[0] == '<' && comp[len(comp)-1] == '>' {
		name, typ = comp[1:len(comp)-1], true
		if string(name) == "transform-list" {
			if mult != 0 {
				return false, false
			}
			name, mult = []byte("transform-function"), '+'
		}
		if !knownType(name) {
			return false, false
		}
	} else if len(comp) == 0 || !identBytes(comp) {
		return false, false
	}
	r := reader{mem: c.mem, t: toks}
	for n := 0; ; n++ {
		if n > 0 {
			if mult == 0 {
				break
			}
			if mult == '#' {
				t := r.peek()
				if t == nil {
					break
				}
				if t.Kind != css.Comma {
					return false, true
				}
				r.i++
			}
		}
		if r.done() {
			return false, true
		}
		if typ {
			if !c.matchPropType(&r, name) {
				return false, true
			}
		} else if w, ok := r.ident(); !ok || string(w) != string(name) {
			return false, true
		}
		if r.done() {
			return true, true
		}
	}
	return r.done(), true
}

var propTypes = [...]string{"length", "number", "percentage", "length-percentage", "color", "image", "url",
	"integer", "angle", "time", "resolution", "transform-function", "custom-ident", "string"}

func knownType(name []byte) bool {
	for _, t := range propTypes {
		if string(name) == t {
			return true
		}
	}
	return false
}

func identBytes(b []byte) bool {
	for _, c := range b {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c >= 0x80) {
			return false
		}
	}
	return true
}

// matchPropType consumes one value of data type name.
func (c *computer) matchPropType(r *reader, name []byte) bool {
	l := lengths{em: 16, rem: 16, vw: 8, vh: 6, cqw: 8, cqh: 6}
	t := r.peek()
	if t == nil {
		return false
	}
	switch string(name) {
	case "length", "length-percentage":
		_, pct, ok := l.length(r)
		return ok && (!pct || string(name) == "length-percentage")
	case "percentage":
		if t.Kind == css.Percentage {
			r.i++
			return true
		}
		return false
	case "number":
		_, ok := l.number(r)
		return ok
	case "integer":
		if t.Kind == css.Number && t.Flag&css.FlagInteger != 0 {
			r.i++
			return true
		}
		return false
	case "color":
		_, _, ok := l.color(r)
		return ok
	case "angle", "time", "resolution":
		if t.Kind != css.Dimension {
			return false
		}
		if dimensionType(r.text(t)) != string(name) {
			return false
		}
		r.i++
		return true
	case "string":
		if t.Kind == css.String {
			r.i++
			return true
		}
		return false
	case "url", "image":
		if t.Kind == css.URL {
			r.i++
			return true
		}
		if t.Kind != css.Function {
			return false
		}
		f := r.text(t)
		if string(name) == "url" && !equalFold(f, "url") {
			return false
		}
		r.i = matching(r.t, r.i) + 1
		return true
	case "transform-function":
		if t.Kind != css.Function {
			return false
		}
		r.i = matching(r.t, r.i) + 1
		return true
	case "custom-ident":
		w, ok := r.ident()
		return ok && !equalFold(w, "inherit") && !equalFold(w, "initial") && !equalFold(w, "unset") &&
			!equalFold(w, "revert") && !equalFold(w, "revert-layer") && !equalFold(w, "default")
	}
	return false
}
