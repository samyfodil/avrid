package page

import (
	"errors"
	"math"

	"github.com/samyfodil/avrid/decimal"
	"github.com/samyfodil/avrid/dom"
)

// The errors of valueAsNumber, valueAsDate, stepUp and stepDown, as
// Chrome words them.
var (
	ErrNoNumber     = errors.New("InvalidStateError: This input element does not support Number values.")
	ErrNoDate       = errors.New("InvalidStateError: This input element does not support Date values.")
	ErrNotSteppable = errors.New("InvalidStateError: This form element is not steppable.")
	ErrNoStep       = errors.New("InvalidStateError: This form element does not have an allowed value step.")
)

// inputKind is the type of n if it is an input.
func (n Node) inputKind() (dom.InputType, bool) {
	if !n.node() || !n.p.doc.IsHTML(n.ref(), dom.TagInput) {
		return 0, false
	}
	return n.p.doc.TypeOf(n.ref()), true
}

// ValueAsNumber is input n's value as a number, as valueAsNumber has it:
// milliseconds since 1970 for a date, week or local date and time, since
// midnight for a time, months since January 1970 for a month; NaN for none
// or a type without numbers.
func (n Node) ValueAsNumber() float64 {
	t, ok := n.inputKind()
	if !ok || !dom.Steppable(t) {
		return math.NaN()
	}
	x := n.p.doc.NumberOf(t, n.p.doc.Value(n.ref()))
	if !x.IsFinite() {
		return math.NaN()
	}
	return x.Float64()
}

// SetValueAsNumber sets input n's value to the one number v names, none
// for NaN.
func (n Node) SetValueAsNumber(v float64) error {
	t, ok := n.inputKind()
	if !ok || !dom.Steppable(t) {
		return ErrNoNumber
	}
	x := decimal.NaN
	switch {
	case math.IsNaN(v):
	case t == dom.InputTime:
		x, _ = dom.DateNumber(t, v)
	default:
		x = decimal.Float(math.Floor(v))
		if t == dom.InputNumber || t == dom.InputRange {
			x = decimal.Float(v)
		}
	}
	n.setNumber(t, x)
	return nil
}

// ValueAsDate is the milliseconds since 1970 of input n's value as
// valueAsDate has it, false for none: a date's, a month's first day, a
// week's Monday, a time's on January 1, 1970. Inputs of other types have
// none.
func (n Node) ValueAsDate() (float64, bool) {
	t, ok := n.inputKind()
	if !ok {
		return 0, false
	}
	ms, ok := dom.DateOf(t, n.p.doc.Value(n.ref()))
	return float64(ms), ok
}

// SetValueAsDate sets input n's value to the one of the day or time ms
// since 1970 falls on, none for NaN.
func (n Node) SetValueAsDate(ms float64) error {
	t, ok := n.inputKind()
	if !ok || !dom.HasDate(t) {
		return ErrNoDate
	}
	x, _ := dom.DateNumber(t, ms)
	n.setNumber(t, x)
	return nil
}

func (n Node) setNumber(t dom.InputType, x decimal.Decimal) {
	if !dom.InRange(t, x) {
		n.SetValue("")
		return
	}
	var buf [64]byte
	n.SetValue(string(n.p.doc.SerializeNumber(buf[:0], n.ref(), x)))
}

// StepUp steps input n's value up by count steps, or down for a negative
// count, as stepUp and stepDown do: from zero if it has none, and on to
// its step, within its range.
func (n Node) StepUp(count float64) error {
	t, ok := n.inputKind()
	if !ok || !dom.Steppable(t) {
		return ErrNotSteppable
	}
	d := n.p.doc
	r, _ := d.StepRangeOf(n.ref(), true)
	if !r.HasStep {
		return ErrNoStep
	}
	cur := d.NumberOf(t, d.Value(n.ref()))
	if !cur.IsFinite() {
		cur = decimal.Int(0)
	}
	if v, ok := r.StepBy(cur, count); ok {
		n.setNumber(t, v)
	}
	return nil
}
