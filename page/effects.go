package page

import (
	"slices"
	"strconv"
	"strings"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// Keyframe is a keyframe of a script's keyframe effect: its offset, from
// 0 to 1, the easing to the next, and its properties' values, each a CSS
// property name and value.
type Keyframe struct {
	Offset float64
	Easing string
	Props  [][2]string
}

// EffectAt is a script's keyframe effect on an element: which, the
// iteration progress it is at, and whether its animation runs.
type EffectAt struct {
	ID       uint32
	Progress float64
	Running  bool
}

// effects are the keyframe effects of a page's scripts: their keyframes
// by id, the effects on each element, and the sheet the keyframes are
// read into, as @keyframes rules, when they change.
type effects struct {
	keyframes map[uint32][]Keyframe
	on        map[dom.Ref][]EffectAt
	sheet     css.Sheet
	arena     pagemem.Arena
	index     map[uint32]int
	stale     bool
	env       style.Effects
}

// SetKeyframes gives a script's keyframe effect id its keyframes; nil
// drops them.
func (p *Page) SetKeyframes(id uint32, kfs []Keyframe) {
	e := &p.effects
	if kfs == nil {
		if _, ok := e.keyframes[id]; !ok {
			return
		}
		delete(e.keyframes, id)
	} else {
		if e.keyframes == nil {
			e.keyframes = map[uint32][]Keyframe{}
		}
		e.keyframes[id] = kfs
	}
	e.stale = true
	for r, es := range e.on {
		if slices.ContainsFunc(es, func(ef EffectAt) bool { return ef.ID == id }) {
			p.styleChanged(r)
		}
	}
}

// SetEffects sets the keyframe effects of scripts on element n, in
// composite order, restyling it.
func (n Node) SetEffects(es []EffectAt) {
	if !n.node() {
		return
	}
	p := n.p
	e := &p.effects
	r := n.ref()
	if slices.Equal(e.on[r], es) {
		return
	}
	if len(es) == 0 {
		delete(e.on, r)
	} else {
		if e.on == nil {
			e.on = map[dom.Ref][]EffectAt{}
		}
		e.on[r] = slices.Clone(es)
	}
	p.styleChanged(r)
}

// effectsEnv is the effects for the style of the next render, the sheet
// of their keyframes read again if they changed; nil if there are none.
func (p *Page) effectsEnv() *style.Effects {
	e := &p.effects
	if len(e.on) == 0 {
		return nil
	}
	if e.stale || e.env.Sheet == nil {
		e.stale = false
		if e.env.Sheet == nil {
			e.arena.Init(p.mem)
		} else {
			e.arena.Reset()
		}
		e.sheet = css.Sheet{}
		e.sheet.Init(&e.arena, p.opt.media(), style.Props)
		ids := make([]uint32, 0, len(e.keyframes))
		for id := range e.keyframes {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		var b strings.Builder
		for _, id := range ids {
			writeKeyframes(&b, id, e.keyframes[id], &p.scratch)
		}
		e.sheet.Add([]byte(b.String()), "")
		e.sheet.Finish()
		e.index = map[uint32]int{}
		ks := e.sheet.Keyframes.Slice()
		for i := range ks {
			name := string(e.sheet.Mem.Slice(ks[i].Name, ks[i].NameLen))
			if v, err := strconv.ParseUint(strings.TrimPrefix(name, "e"), 10, 32); err == nil {
				e.index[uint32(v)] = i
			}
		}
		e.env.Sheet = &e.sheet
	}
	if e.env.On == nil {
		e.env.On = map[dom.Ref][]style.Effect{}
	}
	clear(e.env.On)
	for r, es := range e.on {
		out := make([]style.Effect, 0, len(es))
		for _, ef := range es {
			if i, ok := e.index[ef.ID]; ok {
				out = append(out, style.Effect{Keyframes: i, Progress: ef.Progress, Running: ef.Running})
			}
		}
		e.env.On[r] = out
	}
	return &e.env
}

// writeKeyframes writes keyframes kfs of effect id as an @keyframes rule
// named e and the id, leaving out the values that are not one value of a
// declaration, which could end it.
func writeKeyframes(b *strings.Builder, id uint32, kfs []Keyframe, scratch *pagemem.Arena) {
	b.WriteString("@keyframes e")
	b.WriteString(strconv.FormatUint(uint64(id), 10))
	b.WriteString("{")
	for _, k := range kfs {
		b.WriteString(strconv.FormatFloat(k.Offset*100, 'g', -1, 64))
		b.WriteString("%{")
		for _, pv := range k.Props {
			if !propName(pv[0]) || !oneValue(pv[1], scratch) {
				continue
			}
			b.WriteString(pv[0])
			b.WriteString(":")
			b.WriteString(pv[1])
			b.WriteString(";")
		}
		if k.Easing != "" && oneValue(k.Easing, scratch) {
			b.WriteString("animation-timing-function:")
			b.WriteString(k.Easing)
			b.WriteString(";")
		}
		b.WriteString("}")
	}
	b.WriteString("}")
}

// propName reports whether s is a property name: letters, digits and
// hyphens.
func propName(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// oneValue reports whether v is a declaration's value alone: no braces,
// semicolons or bad tokens, its brackets balanced.
func oneValue(v string, scratch *pagemem.Arena) bool {
	m := scratch.Mark()
	defer scratch.Release(m)
	src := scratch.Bytes([]byte(v))
	toks := pagemem.NewVec[css.Token](scratch, 8)
	css.Tokenize(scratch, src, uint32(len(v)), &toks)
	depth := 0
	for _, t := range toks.Slice() {
		switch t.Kind {
		case css.LBrace, css.RBrace, css.Semicolon, css.BadString, css.BadURL, css.CDO, css.CDC:
			return false
		case css.Function, css.LParen, css.LBracket:
			depth++
		case css.RParen, css.RBracket:
			if depth--; depth < 0 {
				return false
			}
		}
	}
	return depth == 0
}
