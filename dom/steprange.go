package dom

import (
	"math"

	"github.com/samyfodil/avrid/decimal"
)

// A StepRange is the minimum, maximum, step and step base of an input of a
// type with them, as Blink's StepRange has them: numbers of a number or
// range, milliseconds since 1970 of a date, week or local date and time,
// milliseconds since midnight of a time, and months since January 1970 of
// a month.
type StepRange struct {
	Min, Max, Step, Base   decimal.Decimal
	HasMin, HasMax         bool
	HasStep, Reversed      bool
	limits, real, reversal bool
}

type stepKind struct {
	step, base, scale int64
	min, max          float64
	// integer is 1 for a step that must be a whole number before it is
	// scaled, 2 after; 0 for any.
	integer  uint8
	reversal bool
}

const (
	minDate  = -62135596800000.0
	maxDate  = 8640000000000000.0
	msPerDay = 86400000
)

var stepKinds = map[InputType]stepKind{
	InputNumber:        {step: 1, scale: 1, min: -math.MaxFloat64, max: math.MaxFloat64},
	InputDate:          {step: 1, scale: msPerDay, min: minDate, max: maxDate, integer: 1},
	InputMonth:         {step: 1, scale: 1, min: (1 - 1970) * 12, max: (275760-1970)*12 + 8, integer: 1},
	InputWeek:          {step: 1, base: -259200000, scale: 604800000, min: minDate, max: 8639999568000000, integer: 1},
	InputTime:          {step: 60, scale: 1000, min: 0, max: msPerDay - 1, integer: 2, reversal: true},
	InputDatetimeLocal: {step: 60, scale: 1000, min: minDate, max: maxDate, integer: 2},
}

// Steppable reports whether inputs of type t have a step range.
func Steppable(t InputType) bool {
	_, ok := stepKinds[t]
	return ok || t == InputRange
}

// StepRangeOf is input n's step range, the step "any" making none if
// rejectAny, else the default step; ok is false if n's type has none.
func (d *Document) StepRangeOf(n Ref, rejectAny bool) (r StepRange, ok bool) {
	t := d.TypeOf(n)
	k, ok := stepKinds[t]
	if t == InputRange {
		k, ok = stepKind{step: 1, scale: 1, min: 0, max: 100}, true
	}
	if !ok {
		return r, false
	}
	attr := func(name string) decimal.Decimal {
		v, _ := d.Attr(n, name)
		return d.NumberOf(t, v)
	}
	r.Base = attr("min")
	if !r.Base.IsFinite() {
		if r.Base = attr("value"); !r.Base.IsFinite() {
			r.Base = decimal.Int(k.base)
		}
	}
	if r.Min = attr("min"); r.Min.IsFinite() {
		r.HasMin = true
	} else {
		r.Min = decimal.Float(k.min)
	}
	if r.Max = attr("max"); r.Max.IsFinite() {
		r.HasMax = true
	} else {
		r.Max = decimal.Float(k.max)
	}
	if t == InputRange {
		if r.Max.Less(r.Min) {
			r.Max = r.Min
		}
		r.HasMin, r.HasMax = true, true
	}
	r.Step, r.HasStep = d.parseStep(n, k, rejectAny)
	r.real = k.integer == 0
	r.reversal = k.reversal
	r.Reversed = (r.HasMin || r.HasMax) && k.reversal && r.Max.Less(r.Min)
	r.limits = r.HasMin || r.HasMax
	return r, true
}

func (d *Document) parseStep(n Ref, k stepKind, rejectAny bool) (decimal.Decimal, bool) {
	scale := decimal.Int(k.scale)
	dflt := decimal.Int(k.step).Mul(scale)
	v, ok := d.Attr(n, "step")
	if !ok || len(v) == 0 {
		return dflt, true
	}
	if asciiFold(v, "any") {
		if rejectAny {
			return decimal.Int(1), false
		}
		return dflt, true
	}
	s := parseNumber(v)
	if !s.IsFinite() || !s.Greater(decimal.Int(0)) {
		return dflt, true
	}
	one := decimal.Int(1)
	switch k.integer {
	case 0:
		s = s.Mul(scale)
	case 1:
		s = decimal.Max(s.Round(), one).Mul(scale)
	default:
		s = decimal.Max(s.Mul(scale).Round(), one)
	}
	return s, true
}

// HasLimits reports whether r has a minimum or maximum of its own, or is a
// range's.
func (r *StepRange) HasLimits() bool { return r.limits }

// Default is the middle of r, a range's value when it has none.
func (r *StepRange) Default() decimal.Decimal {
	return r.Min.Add(r.Max.Sub(r.Min).Div(decimal.Int(2)))
}

func (r *StepRange) roundByStep(v, base decimal.Decimal) decimal.Decimal {
	return base.Add(v.Sub(base).Div(r.Step).Round().Mul(r.Step))
}

// Clamp is v within r and on its step from its base, as a range's value is
// sanitized and the nearest valid value is found.
func (r *StepRange) Clamp(v decimal.Decimal) decimal.Decimal {
	in := decimal.Max(r.Min, decimal.Min(v, r.Max))
	if !r.HasStep {
		return in
	}
	rounded := r.roundByStep(in, r.Base)
	c := rounded
	switch {
	case rounded.Greater(r.Max):
		c = rounded.Sub(r.Step)
	case rounded.Less(r.Min):
		c = rounded.Add(r.Step)
	}
	if c.Less(r.Min) || c.Greater(r.Max) {
		return in
	}
	return c
}

// StepMismatch reports whether v is off r's step from its base.
func (r *StepRange) StepMismatch(v decimal.Decimal) bool {
	if !r.HasStep || !v.IsFinite() {
		return false
	}
	x := v.Sub(r.Base).Abs()
	if !x.IsFinite() || x.Div(decimal.Int(1<<53)).Greater(r.Step) {
		return false
	}
	rem := x.Sub(r.Step.Mul(x.Div(r.Step).Round())).Abs()
	tol := decimal.Int(0)
	if r.real {
		tol = r.Step.Div(decimal.Int(1 << 24))
	}
	return tol.Less(rem) && rem.Less(r.Step.Sub(tol))
}

// parseNumber is HTML's number of v as Blink's ParseToDecimalForNumberType
// reads it, NaN if it is none.
func parseNumber(v []byte) decimal.Decimal {
	if len(v) == 0 || v[0] != '-' && v[0] != '.' && (v[0] < '0' || v[0] > '9') || v[len(v)-1] == '.' {
		return decimal.NaN
	}
	x := decimal.Parse(v)
	if !x.IsFinite() {
		return decimal.NaN
	}
	if m := decimal.Float(math.MaxFloat64); x.Greater(m) || x.Less(m.Neg()) {
		return decimal.NaN
	}
	if x.IsZero() {
		return decimal.Int(0)
	}
	return x
}

// NumberOf is the number value v of an input of type t names, as StepRange
// counts: NaN if v is none.
func (d *Document) NumberOf(t InputType, v []byte) decimal.Decimal {
	switch t {
	case InputNumber, InputRange:
		return parseNumber(v)
	}
	ms, ok := temporalNumber(t, v)
	if !ok {
		return decimal.NaN
	}
	return decimal.Int(ms)
}

// daysFromCivil is the number of days from 1970-01-01 to the date.
func daysFromCivil(y, m, day int) int64 {
	if m <= 2 {
		y--
	}
	era := y / 400
	if y < 0 && y%400 != 0 {
		era--
	}
	yoe := int64(y - era*400)
	mp := int64((m + 9) % 12)
	doy := (153*mp+2)/5 + int64(day) - 1
	doe := yoe*365 + yoe/4 - yoe/100 + doy
	return int64(era)*146097 + doe - 719468
}

// civilFromDays is the date days after 1970-01-01.
func civilFromDays(z int64) (y, m, day int) {
	z += 719468
	era := z / 146097
	if z < 0 && z%146097 != 0 {
		era--
	}
	doe := z - era*146097
	yoe := (doe - doe/1460 + doe/36524 - doe/146096) / 365
	doy := doe - (365*yoe + yoe/4 - yoe/100)
	mp := (5*doy + 2) / 153
	day = int(doy - (153*mp+2)/5 + 1)
	m = int(mp + 3)
	if m > 12 {
		m -= 12
	}
	y = int(yoe + era*400)
	if m <= 2 {
		y++
	}
	return y, m, day
}

// weekStart is the day, from 1970-01-01, of the Monday of week w of ISO
// year y.
func weekStart(y, w int) int64 {
	jan4 := daysFromCivil(y, 1, 4)
	return jan4 - weekdayOf(jan4) + int64(w-1)*7
}

// weekdayOf is the day of the week of the day days after 1970-01-01, 0 for
// Monday.
func weekdayOf(days int64) int64 { return ((days+3)%7 + 7) % 7 }

// temporalNumber is the number of date, month, week, time or local date
// and time value v, ok false if v is not one or is out of HTML's limits.
func temporalNumber(t InputType, v []byte) (int64, bool) {
	switch t {
	case InputDate:
		y, m, day, rest, ok := parseDate(v)
		if !ok || len(rest) != 0 {
			return 0, false
		}
		ms := daysFromCivil(y, m, day) * msPerDay
		return ms, ms <= maxDate
	case InputMonth:
		y, m, rest, ok := parseMonth(v)
		if !ok || len(rest) != 0 {
			return 0, false
		}
		n := int64(y-1970)*12 + int64(m-1)
		return n, float64(n) <= stepKinds[InputMonth].max
	case InputWeek:
		if !validWeek(v) {
			return 0, false
		}
		k := digits(v)
		ms := weekStart(atoi(v[:k]), atoi(v[k+2:])) * msPerDay
		return ms, ms <= 8639999568000000
	case InputTime:
		h, m, s, ms, rest, ok := parseTime(v)
		if !ok || len(rest) != 0 {
			return 0, false
		}
		return int64(((h*60+m)*60+s)*1000 + ms), true
	case InputDatetimeLocal:
		y, mo, day, rest, ok := parseDate(v)
		if !ok || len(rest) < 1 || rest[0] != 'T' && rest[0] != ' ' {
			return 0, false
		}
		h, m, s, ms, end, ok := parseTime(rest[1:])
		if !ok || len(end) != 0 {
			return 0, false
		}
		n := daysFromCivil(y, mo, day)*msPerDay + int64(((h*60+m)*60+s)*1000+ms)
		return n, n <= maxDate
	}
	return 0, false
}

// SecondFormat is how many of a time's seconds an input writes.
type SecondFormat uint8

const (
	// SecondsIfAny writes seconds that are not zero, and milliseconds that
	// are not.
	SecondsIfAny SecondFormat = iota
	// Seconds writes seconds, and milliseconds that are not zero.
	Seconds
	// Milliseconds writes seconds and milliseconds.
	Milliseconds
)

// secondFormat is how input n writes times, by its step as Blink's
// SerializeWithComponents has it.
func (d *Document) secondFormat(n Ref) SecondFormat {
	r, ok := d.StepRangeOf(n, true)
	if !ok || !r.HasStep {
		return SecondsIfAny
	}
	switch {
	case r.Step.Rem(decimal.Int(60000)).IsZero():
		return SecondsIfAny
	case r.Step.Rem(decimal.Int(1000)).IsZero():
		return Seconds
	}
	return Milliseconds
}

// SerializeNumber appends number x as the value input n writes for it.
func (d *Document) SerializeNumber(b []byte, n Ref, x decimal.Decimal) []byte {
	t := d.TypeOf(n)
	switch t {
	case InputNumber, InputRange:
		return x.Serialize(b)
	case InputMonth:
		k := x.Int64()
		y := 1970 + floorDiv(k, 12)
		b = appendPadded(b, int(y), 4)
		b = append(b, '-')
		return appendPadded(b, int(k-floorDiv(k, 12)*12)+1, 2)
	}
	ms := x.Int64()
	days := floorDiv(ms, msPerDay)
	tod := ms - days*msPerDay
	switch t {
	case InputDate:
		return appendDate(b, days)
	case InputWeek:
		y, w := isoWeek(days)
		b = appendPadded(b, y, 4)
		b = append(b, '-', 'W')
		return appendPadded(b, w, 2)
	case InputTime:
		return appendTime(b, ms, d.secondFormat(n))
	case InputDatetimeLocal:
		b = appendDate(b, days)
		b = append(b, 'T')
		return appendTime(b, tod, d.secondFormat(n))
	}
	return b
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

func appendPadded(b []byte, v, width int) []byte {
	var buf [12]byte
	i := len(buf)
	for v > 0 || i == len(buf) {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	for range width - (len(buf) - i) {
		b = append(b, '0')
	}
	return append(b, buf[i:]...)
}

func appendDate(b []byte, days int64) []byte {
	y, m, day := civilFromDays(days)
	b = appendPadded(b, y, 4)
	b = append(b, '-')
	b = appendPadded(b, m, 2)
	b = append(b, '-')
	return appendPadded(b, day, 2)
}

func appendTime(b []byte, ms int64, f SecondFormat) []byte {
	h, m, s, milli := int(ms/3600000), int(ms/60000%60), int(ms/1000%60), int(ms%1000)
	b = appendPadded(b, h, 2)
	b = append(b, ':')
	b = appendPadded(b, m, 2)
	if milli != 0 {
		f = Milliseconds
	} else if f == SecondsIfAny && s != 0 {
		f = Seconds
	}
	if f == SecondsIfAny {
		return b
	}
	b = append(b, ':')
	b = appendPadded(b, s, 2)
	if f == Milliseconds {
		b = append(b, '.')
		b = appendPadded(b, milli, 3)
	}
	return b
}

// isoWeek is the ISO year and week of the day days after 1970-01-01.
func isoWeek(days int64) (y, w int) {
	thursday := days - weekdayOf(days) + 3
	y, _, _ = civilFromDays(thursday)
	return y, int((thursday-daysFromCivil(y, 1, 1))/7) + 1
}

var monthNames = [...]string{"January", "February", "March", "April", "May", "June", "July", "August",
	"September", "October", "November", "December"}

// Localize is number x of input n as Chrome's en-US locale writes its
// value in a validation message: a number as HTML writes it, a date as
// MM/dd/yyyy, a month as "February 2024", a week as "Week 02, 2024", a
// time as h:mm a, a narrow no-break space before its period, with the seconds and milliseconds its value has, a local
// date and time as the date, a comma and the time.
func (d *Document) Localize(n Ref, x decimal.Decimal) string {
	var buf, out [64]byte
	s := d.SerializeNumber(buf[:0], n, x)
	b := out[:0]
	switch d.TypeOf(n) {
	case InputDate:
		b = localDate(b, s)
	case InputMonth:
		if y, m, _, ok := parseMonth(s); ok {
			b = append(b, monthNames[m-1]...)
			b = append(b, ' ')
			b = appendPadded(b, y, 4)
		}
	case InputWeek:
		if k := digits(s); len(s) == k+4 {
			b = append(b, "Week "...)
			b = append(b, s[k+2:]...)
			b = append(b, ", "...)
			b = appendPadded(b, atoi(s[:k]), 4)
		}
	case InputTime:
		b = localTime(b, s)
	case InputDatetimeLocal:
		_, _, _, rest, ok := parseDate(s)
		if !ok || len(rest) == 0 {
			break
		}
		b = localDate(b, s[:len(s)-len(rest)])
		b = append(b, ", "...)
		b = localTime(b, rest[1:])
	default:
		return string(s)
	}
	return string(b)
}

func localDate(b, s []byte) []byte {
	y, m, day, _, ok := parseDate(s)
	if !ok {
		return b
	}
	b = appendPadded(b, m, 2)
	b = append(b, '/')
	b = appendPadded(b, day, 2)
	b = append(b, '/')
	return appendPadded(b, y, 4)
}

func localTime(b, s []byte) []byte {
	h, m, sec, ms, _, ok := parseTime(s)
	if !ok {
		return b
	}
	b = appendPadded(b, (h+11)%12+1, 1)
	b = append(b, ':')
	b = appendPadded(b, m, 2)
	if len(s) > 5 {
		b = append(b, ':')
		b = appendPadded(b, sec, 2)
		if ms != 0 {
			b = append(b, '.')
			b = appendPadded(b, ms, 3)
		}
	}
	if h < 12 {
		return append(b, "\u202fAM"...)
	}
	return append(b, "\u202fPM"...)
}

// HasDate reports whether inputs of type t have a value as a date.
func HasDate(t InputType) bool {
	return t == InputDate || t == InputMonth || t == InputWeek || t == InputTime
}

// DateOf is the milliseconds since 1970 of value v of an input of type t
// that HasDate, its month's first day for a month, as valueAsDate has it.
func DateOf(t InputType, v []byte) (int64, bool) {
	if t == InputMonth {
		y, m, rest, ok := parseMonth(v)
		if !ok || len(rest) != 0 {
			return 0, false
		}
		return daysFromCivil(y, m, 1) * msPerDay, true
	}
	if !HasDate(t) {
		return 0, false
	}
	return temporalNumber(t, v)
}

// DateNumber is the number of an input of type t for the day or time
// milliseconds ms since 1970 fall on, false if its type cannot hold it.
func DateNumber(t InputType, ms float64) (decimal.Decimal, bool) {
	if math.IsNaN(ms) || math.IsInf(ms, 0) {
		return decimal.NaN, false
	}
	k := int64(math.Floor(ms))
	switch t {
	case InputMonth:
		y, m, _ := civilFromDays(floorDiv(k, msPerDay))
		return decimal.Int(int64(y-1970)*12 + int64(m-1)), true
	case InputTime:
		return decimal.Int(k - floorDiv(k, msPerDay)*msPerDay), true
	case InputDate, InputWeek:
		return decimal.Int(k), true
	}
	return decimal.NaN, false
}

// InRange reports whether number x of an input of type t names a value it
// can write: a date from year 1 to HTML's last.
func InRange(t InputType, x decimal.Decimal) bool {
	k, ok := stepKinds[t]
	if !ok {
		return x.IsFinite()
	}
	return x.IsFinite() && !x.Less(decimal.Float(k.min)) && !x.Greater(decimal.Float(k.max))
}

// StepBy is the value stepUp(count), or stepDown(-count), makes of number
// current of an input with step range r, as Blink's ApplyStep has it;
// false if it leaves the value as it is.
func (r *StepRange) StepBy(current decimal.Decimal, count float64) (decimal.Decimal, bool) {
	if r.Min.Greater(r.Max) {
		return current, false
	}
	base, step := r.Base, r.Step
	if base.Sub(step).Equal(base) || !base.Div(step).IsFinite() {
		return current, false
	}
	aligned := base.Add(r.Max.Sub(base).Div(step).Floor().Mul(step))
	if aligned.Greater(r.Max) {
		aligned = aligned.Sub(step)
	}
	if aligned.Less(r.Min) {
		return current, false
	}
	v := current
	mismatch := r.StepMismatch(current)
	if mismatch {
		switch {
		case count < 0:
			v = base.Add(v.Sub(base).Div(step).Floor().Mul(step))
			count++
		case count > 0:
			v = base.Add(v.Sub(base).Div(step).Ceil().Mul(step))
			count--
		}
	}
	v = v.Add(step.Mul(decimal.Float(count)))
	if !mismatch && v.Less(decimal.Float(1e21)) {
		v = r.roundByStep(v, base)
	}
	switch {
	case v.Greater(r.Max):
		v = aligned
	case v.Less(r.Min):
		v = base.Add(r.Min.Sub(base).Div(step).Ceil().Mul(step))
	}
	return v, true
}
