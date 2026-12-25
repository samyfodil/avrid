// Package cssom keeps CSS declaration blocks as Chrome's CSSOM does: a
// shorthand's declaration becomes the declarations of its longhands, and
// a block's text and a shorthand's value are made back from them where
// they allow it.
package cssom

import (
	"slices"
	"strings"
)

// A Decl is a declaration of a declaration block: of a longhand, or of a
// property this package expands no shorthand into.
type Decl struct {
	Name, Value string
	Important   bool
	// Sub is the shorthand whose value gave the longhand, Value then
	// being that value, when it has var() in it or names a system font:
	// the longhand's own value is known only once that is substituted.
	Sub string
}

// Valid reports whether property name takes value v.
type Valid func(name, v string) bool

// A shorthand is a shorthand property this package expands and makes
// back from its longhands.
type shorthand struct {
	name  string
	longs []string // in Chrome's order
	// parse is the declarations of the shorthand's value, given as its
	// components, in the order Chrome's parser adds them, nil if it is
	// not valid. Left nil, the shorthand is never expanded.
	parse func(ps []string, ok Valid) []Decl
	// text is the shorthand's value for its longhands' values, by name,
	// "" if it has none.
	text func(get func(string) string) string
	// initial is whether it can be written while some longhands are
	// initial, as the shorthands that leave them initial when omitted.
	initial bool
}

var (
	shorthands = map[string]*shorthand{}
	// of is the shorthands each longhand is in, the most longhands first.
	of = map[string][]*shorthand{}
)

func register(shs ...*shorthand) {
	for _, sh := range shs {
		shorthands[sh.name] = sh
		for _, l := range sh.longs {
			of[l] = append(of[l], sh)
		}
	}
	for _, list := range of {
		slices.SortStableFunc(list, func(a, b *shorthand) int { return len(b.longs) - len(a.longs) })
	}
}

// Longhands is the longhands of shorthand name, nil if this package keeps
// it as declared.
func Longhands(name string) []string {
	if sh := shorthands[name]; sh != nil && sh.parse != nil {
		return sh.longs
	}
	return nil
}

// Expand is the declarations that declaration name: v gives a block, in
// the order Chrome adds them, and false if valid refuses it or it is not
// a value of name. Custom properties are taken as they are.
func Expand(name, v string, important bool, valid Valid) ([]Decl, bool) {
	v = strings.TrimSpace(v)
	if strings.HasPrefix(name, "--") {
		return []Decl{{Name: name, Value: v, Important: important}}, true
	}
	if v == "" || !valid(name, v) {
		return nil, false
	}
	if a, ok := aliases[name]; ok {
		name = a
	}
	sh := shorthands[name]
	if sh == nil || sh.parse == nil {
		if wide(v) {
			v = strings.ToLower(v)
		} else if !pending(v) {
			v = canon(name, v, valid)
			if is(name, "background-position-x", "background-position-y", "-webkit-mask-position-x", "-webkit-mask-position-y") {
				v = axisPercents(v)
			}
		}
		return []Decl{{Name: name, Value: join(split(v)), Important: important}}, true
	}
	all := func(v, sub string) []Decl {
		out := make([]Decl, len(sh.longs))
		for i, l := range sh.longs {
			out[i] = Decl{Name: l, Value: v, Important: important, Sub: sub}
		}
		return out
	}
	if wide(v) {
		return all(strings.ToLower(v), ""), true
	}
	if pending(v) || name == "font" && systemFont(v) {
		return all(join(split(v)), name), true
	}
	ds := sh.parse(split(v), valid)
	if ds == nil {
		return nil, false
	}
	for i := range ds {
		ds[i].Important = important
		if !initial(ds[i].Value) {
			ds[i].Value = canon(ds[i].Name, ds[i].Value, valid)
		}
	}
	return ds, true
}

// aliases are the property names Chrome parses as another's, under whose
// name the declaration goes (CSSPropertyID's alias_for in
// css_properties.json5).
var aliases = map[string]string{"word-wrap": "overflow-wrap", "-epub-word-break": "word-break"}

// wide reports whether v is a CSS-wide keyword.
func wide(v string) bool { return is(v, "inherit", "initial", "unset", "revert", "revert-layer") }

// initial reports whether v is the keyword initial, which also stands for
// a longhand its shorthand left out.
func initial(v string) bool { return strings.EqualFold(v, "initial") }

// pending reports whether v has a substitution, its longhands' values
// waiting for it.
func pending(v string) bool {
	l := strings.ToLower(v)
	return strings.Contains(l, "var(") || strings.Contains(l, "env(") || strings.Contains(l, "attr(")
}

func systemFont(v string) bool {
	return is(v, "caption", "icon", "menu", "message-box", "small-caption", "status-bar")
}

// A block is a declaration block's declarations, found by name: the last
// of a name, by a scan of a short block or a map of a long one.
type block struct {
	ds  []Decl
	pos map[string]int
}

// blockScan is how many declarations a block finds by a scan.
const blockScan = 16

func newBlock(ds []Decl) block {
	b := block{ds: ds}
	if len(ds) > blockScan {
		b.pos = make(map[string]int, len(ds))
		for i, d := range ds {
			b.pos[d.Name] = i
		}
	}
	return b
}

func (b *block) get(name string) (Decl, bool) {
	if b.pos == nil {
		for i := len(b.ds) - 1; i >= 0; i-- {
			if b.ds[i].Name == name {
				return b.ds[i], true
			}
		}
		return Decl{}, false
	}
	i, ok := b.pos[name]
	if !ok {
		return Decl{}, false
	}
	return b.ds[i], true
}

// value is shorthand sh's value in b, "" if b has not all its longhands
// or they make no value of it, as Chrome's serializer checks.
func (b *block) value(sh *shorthand) string {
	if sh.text == nil {
		return ""
	}
	ds := make([]Decl, len(sh.longs))
	for i, l := range sh.longs {
		d, ok := b.get(l)
		if !ok || d.Important != ds[0].Important && i > 0 {
			return ""
		}
		ds[i] = d
	}
	first := ds[0]
	if first.Sub != "" || wide(first.Value) {
		same := true
		for _, d := range ds[1:] {
			if d.Sub != first.Sub || !strings.EqualFold(d.Value, first.Value) {
				same = false
				break
			}
		}
		if same {
			if first.Sub != "" && first.Sub != sh.name {
				return ""
			}
			return first.Value
		}
	}
	for _, d := range ds {
		if d.Sub != "" || wide(d.Value) && !initial(d.Value) || initial(d.Value) && !sh.initial {
			return ""
		}
	}
	return sh.text(func(name string) string {
		d, _ := b.get(name)
		return d.Value
	})
}

// Value is property name's value in block ds, as getPropertyValue gives
// it: a longhand's own, a shorthand's made from its longhands, or "".
func Value(ds []Decl, name string) string {
	b := newBlock(ds)
	if d, ok := b.get(name); ok {
		if d.Sub != "" {
			return ""
		}
		return d.Value
	}
	if sh := shorthands[name]; sh != nil {
		return b.value(sh)
	}
	return ""
}

// Text is the text of block ds, as Chrome serializes it: a declaration
// for each longhand in turn, or for the first shorthand, the most
// longhands first, that it is in and whose value its longhands, none
// of them already written, make.
func Text(ds []Decl) string {
	b := newBlock(ds)
	var done map[string]bool
	var tried map[*shorthand]bool
	var out strings.Builder
	n := 0
	for _, d := range ds {
		n += len(d.Name) + len(d.Value) + len(": ; !important")
	}
	out.Grow(n)
	add := func(name, v string, important bool) {
		if out.Len() > 0 {
			out.WriteByte(' ')
		}
		out.WriteString(name)
		out.WriteString(": ")
		out.WriteString(v)
		if important {
			out.WriteString(" !important")
		}
		out.WriteByte(';')
	}
next:
	for _, d := range ds {
		if done[d.Name] {
			continue
		}
		for _, sh := range of[d.Name] {
			if tried[sh] {
				continue
			}
			if tried == nil {
				tried = map[*shorthand]bool{}
			}
			tried[sh] = true
			if slices.ContainsFunc(sh.longs, func(l string) bool { return done[l] }) {
				continue
			}
			if v := b.value(sh); v != "" {
				add(sh.name, v, d.Important)
				if done == nil {
					done = map[string]bool{}
				}
				for _, l := range sh.longs {
					done[l] = true
				}
				continue next
			}
		}
		v := d.Value
		if d.Sub != "" {
			v = ""
		}
		add(d.Name, v, d.Important)
	}
	return out.String()
}

// Shorthands is the shorthands whose values this package makes from
// their longhands.
func Shorthands() []string {
	out := make([]string, 0, len(shorthands))
	for name := range shorthands {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}
