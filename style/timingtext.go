package style

import (
	"math"
	"strconv"
	"strings"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/pagemem"
)

// The parts AnimText gives of animations and transitions: each
// longhand's computed value, then the shorthand's.
const (
	AnimName = iota
	AnimDuration
	AnimEase
	AnimDelay
	AnimIter
	AnimDirection
	AnimFill
	AnimPlay
	AnimShorthand
)

const (
	TransProperty = iota
	TransDuration
	TransEase
	TransDelay
	TransBehavior
	TransShorthand
)

// AnimInitial and TransInitial are the computed values of an element
// that declares no animation or no transition.
var (
	AnimInitial  = [...]string{"none", "0s", "ease", "0s", "1", "normal", "none", "running", "none 0s ease 0s 1 normal none running"}
	TransInitial = [...]string{"all", "0s", "ease", "0s", "normal", "all"}
)

// animText is the computed values of animation declarations decls, as
// Chrome serializes them: each longhand's list as it was declared, then
// the shorthand with every part of each animation, zero bytes between
// them.
func animText(decls []animDecl) []byte {
	var lists [AnimShorthand][]string
	for k := range lists {
		lists[k] = []string{AnimInitial[k]}
	}
	for _, d := range decls {
		if d.prop == pAnimation {
			items := commaItems(d.toks)
			for k := range lists {
				lists[k] = make([]string, len(items))
			}
			for i, item := range items {
				parts := animItem(item)
				for k := range lists {
					lists[k][i] = parts[k]
				}
			}
			continue
		}
		k := int(d.prop - pAnimationName)
		if d.prop < pAnimationName || k >= len(lists) {
			continue
		}
		var list []string
		for _, item := range commaItems(d.toks) {
			list = append(list, animValue(k, item))
		}
		lists[k] = list
	}
	shorthand := make([]string, len(lists[AnimName]))
	for i := range shorthand {
		var parts []string
		for _, k := range [...]int{AnimDuration, AnimEase, AnimDelay, AnimIter, AnimDirection, AnimFill, AnimPlay, AnimName} {
			parts = append(parts, lists[k][i%len(lists[k])])
		}
		shorthand[i] = strings.Join(parts, " ")
	}
	return joinParts(lists[:], shorthand)
}

// animItem is the parts of one animation of the animation shorthand,
// each component taken once and a keyword whose component is set the
// name.
func animItem(r reader) [AnimShorthand]string {
	parts := [AnimShorthand]string{}
	copy(parts[:], AnimInitial[:AnimShorthand])
	var seen [AnimShorthand]bool
	set := func(k int, v string) bool {
		if seen[k] {
			return false
		}
		parts[k], seen[k] = v, true
		return true
	}
	for !r.done() {
		t := r.peek()
		switch t.Kind {
		case css.Dimension:
			if v, ok := timeText(r, t); ok && !set(AnimDuration, v) {
				set(AnimDelay, v)
			}
			r.i++
		case css.Number:
			set(AnimIter, num(t.Num))
			r.i++
		case css.Function:
			if v, ok := easeText(&r); ok {
				set(AnimEase, v)
			}
		case css.String:
			set(AnimName, strconv.Quote(string(r.text(t))))
			r.i++
		case css.Ident:
			w := r.text(t)
			lw := strings.ToLower(string(w))
			v, ease := easeKeyword(w)
			_, dir := directionKeyword(w)
			_, fill := fillKeyword(w)
			switch {
			case ease && set(AnimEase, v):
			case equalFold(w, "infinite") && set(AnimIter, "infinite"):
			case dir && set(AnimDirection, lw):
			case fill && set(AnimFill, lw):
			case (lw == "running" || lw == "paused") && set(AnimPlay, lw):
			case lw == "none":
				set(AnimName, "none")
			default:
				set(AnimName, string(w))
			}
			r.i++
		default:
			r.i++
		}
	}
	return parts
}

// animValue is one value of animation longhand k.
func animValue(k int, r reader) string {
	t := r.peek()
	if t == nil {
		return AnimInitial[k]
	}
	switch k {
	case AnimDuration, AnimDelay:
		if v, ok := timeText(r, t); ok {
			return v
		}
	case AnimEase:
		if v, ok := easeText(&r); ok {
			return v
		}
	case AnimIter:
		if t.Kind == css.Number {
			return num(t.Num)
		}
	case AnimName:
		if t.Kind == css.String {
			return strconv.Quote(string(r.text(t)))
		}
		if w := r.text(t); !equalFold(w, "none") {
			return string(w)
		}
	}
	if t.Kind == css.Ident {
		return strings.ToLower(string(r.text(t)))
	}
	return AnimInitial[k]
}

// transText is the computed values of transition declarations decls, as
// Chrome serializes them: each longhand's list as it was declared, then
// the shorthand, which leaves out the parts that are their initial
// values.
func transText(decls []animDecl) []byte {
	var lists [TransShorthand][]string
	for k := range lists {
		lists[k] = []string{TransInitial[k]}
	}
	for _, d := range decls {
		if d.prop == pTransition {
			items := commaItems(d.toks)
			for k := range lists {
				lists[k] = make([]string, len(items))
			}
			for i, item := range items {
				parts := transItemText(item)
				for k := range lists {
					lists[k][i] = parts[k]
				}
			}
			continue
		}
		k := int(d.prop - pTransitionProperty)
		if d.prop < pTransitionProperty || k >= len(lists) {
			continue
		}
		var list []string
		for _, item := range commaItems(d.toks) {
			list = append(list, transValue(k, item))
		}
		lists[k] = list
	}
	shorthand := make([]string, len(lists[TransProperty]))
	for i := range shorthand {
		at := func(k int) string { return lists[k][i%len(lists[k])] }
		var parts []string
		if p := at(TransProperty); p != "all" {
			parts = append(parts, p)
		}
		delay := at(TransDelay) != "0s"
		if delay || at(TransDuration) != "0s" {
			parts = append(parts, at(TransDuration))
		}
		if e := at(TransEase); e != "ease" {
			parts = append(parts, e)
		}
		if delay {
			parts = append(parts, at(TransDelay))
		}
		if b := at(TransBehavior); b != "normal" {
			parts = append(parts, b)
		}
		if len(parts) == 0 {
			parts = append(parts, "all")
		}
		shorthand[i] = strings.Join(parts, " ")
	}
	return joinParts(lists[:], shorthand)
}

// transItemText is the parts of one transition of the transition
// shorthand.
func transItemText(r reader) [TransShorthand]string {
	parts := [TransShorthand]string{}
	copy(parts[:], TransInitial[:TransShorthand])
	times := 0
	for !r.done() {
		t := r.peek()
		switch t.Kind {
		case css.Dimension:
			if v, ok := timeText(r, t); ok {
				if times == 0 {
					parts[TransDuration] = v
				} else {
					parts[TransDelay] = v
				}
				times++
			}
			r.i++
		case css.Function:
			if v, ok := easeText(&r); ok {
				parts[TransEase] = v
			}
		case css.Ident:
			w := r.text(t)
			if v, ok := easeKeyword(w); ok {
				parts[TransEase] = v
			} else if equalFold(w, "allow-discrete") || equalFold(w, "normal") {
				parts[TransBehavior] = strings.ToLower(string(w))
			} else {
				parts[TransProperty] = transPropText(w)
			}
			r.i++
		default:
			r.i++
		}
	}
	return parts
}

// transValue is one value of transition longhand k.
func transValue(k int, r reader) string {
	t := r.peek()
	if t == nil {
		return TransInitial[k]
	}
	switch k {
	case TransDuration, TransDelay:
		if v, ok := timeText(r, t); ok {
			return v
		}
	case TransEase:
		if v, ok := easeText(&r); ok {
			return v
		}
	case TransProperty:
		if t.Kind == css.Ident {
			return transPropText(r.text(t))
		}
	case TransBehavior:
		if t.Kind == css.Ident {
			return strings.ToLower(string(r.text(t)))
		}
	}
	return TransInitial[k]
}

// transPropText is a transition-property name: lowercased if it names a
// property or is a keyword, as written if not.
func transPropText(w []byte) string {
	if _, ok := lookupProp(w); ok || equalFold(w, "all") || equalFold(w, "none") {
		return strings.ToLower(string(w))
	}
	return string(w)
}

// commaItems splits toks at their top-level commas.
func commaItems(v tokens) []reader {
	var items []reader
	for from := 0; from <= len(v.t); {
		to := nextComma(v.t, from)
		items = append(items, reader{mem: v.mem, t: v.t[from:to]})
		from = to + 1
	}
	return items
}

// joinParts is the text of lists, each comma-separated, and shorthand,
// zero bytes between them.
func joinParts(lists [][]string, shorthand []string) []byte {
	var b strings.Builder
	for _, l := range lists {
		b.WriteString(strings.Join(l, ", "))
		b.WriteByte(0)
	}
	b.WriteString(strings.Join(shorthand, ", "))
	return []byte(b.String())
}

// timeText is time token t in seconds, as Chrome gives computed times.
func timeText(r reader, t *css.Token) (string, bool) {
	if t.Kind != css.Dimension {
		return "", false
	}
	sec, ok := seconds(r.text(t), t.Num)
	if !ok {
		return "", false
	}
	return num(sec) + "s", true
}

// easeKeyword is an easing keyword's computed value: steps for the step
// keywords.
func easeKeyword(w []byte) (string, bool) {
	if _, ok := easingKeyword(w); !ok {
		return "", false
	}
	switch {
	case equalFold(w, "step-start"):
		return "steps(1, start)", true
	case equalFold(w, "step-end"):
		return "steps(1)", true
	}
	return strings.ToLower(string(w)), true
}

// easeText reads an easing at r, a keyword or a function, and gives its
// computed value: the function with its numbers as Chrome writes them,
// steps without an end position, and linear with each stop's input.
func easeText(r *reader) (string, bool) {
	t := r.peek()
	if t == nil {
		return "", false
	}
	if t.Kind == css.Ident {
		v, ok := easeKeyword(r.text(t))
		r.i++
		return v, ok
	}
	if t.Kind != css.Function {
		return "", false
	}
	from := *r
	f := strings.ToLower(string(from.text(t)))
	args := from.t[from.i+1 : matching(from.t, from.i)]
	if f == "linear" {
		r.i = matching(from.t, from.i) + 1
		return linearText(from, args), true
	}
	if _, ok := readEasing(r); !ok {
		r.i = matching(from.t, from.i) + 1
		return "", false
	}
	var nums []string
	var kw string
	for i := range args {
		a := &args[i]
		switch a.Kind {
		case css.Number:
			nums = append(nums, num(a.Num))
		case css.Ident:
			kw = strings.ToLower(string(from.text(a)))
		}
	}
	switch f {
	case "cubic-bezier":
		return "cubic-bezier(" + strings.Join(nums, ", ") + ")", true
	case "steps":
		if kw == "" || kw == "end" || kw == "jump-end" {
			return "steps(" + nums[0] + ")", true
		}
		return "steps(" + nums[0] + ", " + kw + ")", true
	}
	return "", false
}

// linearText is linear() with stops args, each given its input: 0% and
// 100% at the ends, at least the input of the stop before it, and those
// between stops that have one spread evenly between them.
func linearText(r reader, args []css.Token) string {
	type stop struct {
		v, in float64
		set   bool
	}
	var stops []stop
	for _, item := range commaItems(tokens{mem: r.mem, t: args}) {
		var v float64
		var ins []float64
		for _, a := range item.t {
			switch a.Kind {
			case css.Number:
				v = a.Num
			case css.Percentage:
				ins = append(ins, a.Num)
			}
		}
		if len(ins) == 0 {
			stops = append(stops, stop{v: v})
		}
		for _, in := range ins {
			stops = append(stops, stop{v: v, in: in, set: true})
		}
	}
	if len(stops) == 0 {
		return "linear()"
	}
	if !stops[0].set {
		stops[0] = stop{v: stops[0].v, in: 0, set: true}
	}
	if last := &stops[len(stops)-1]; !last.set {
		last.in, last.set = 100, true
	}
	high := math.Inf(-1)
	for i := range stops {
		if stops[i].set {
			stops[i].in = math.Max(stops[i].in, high)
			high = stops[i].in
		}
	}
	for i := 0; i < len(stops); {
		if stops[i].set {
			i++
			continue
		}
		j := i
		for !stops[j].set {
			j++
		}
		a, b := stops[i-1].in, stops[j].in
		for k := i; k < j; k++ {
			stops[k].in = a + (b-a)*float64(k-i+1)/float64(j-i+1)
			stops[k].set = true
		}
		i = j
	}
	parts := make([]string, len(stops))
	for i, s := range stops {
		parts[i] = num(s.v) + " " + num(s.in) + "%"
	}
	return "linear(" + strings.Join(parts, ", ") + ")"
}

// num is v as Chrome writes a number: at most six significant digits.
func num(v float64) string {
	if v == 0 {
		return "0"
	}
	return strconv.FormatFloat(v, 'g', 6, 64)
}

// AnimText is part k of the computed animation properties of extension
// x, or of the transition properties if trans.
func AnimText(m *pagemem.Memory, x *Ext, trans bool, k int) string {
	ref, initial := x.Anims, AnimInitial[:]
	if trans {
		ref, initial = x.Trans, TransInitial[:]
	}
	if ref == 0 {
		return initial[k]
	}
	parts := strings.Split(string(Text(m, ref)), "\x00")
	if k >= len(parts) {
		return initial[k]
	}
	return parts[k]
}
