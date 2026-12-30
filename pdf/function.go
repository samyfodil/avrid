package pdf

import (
	"math"
	"slices"
	"strconv"
	"sync"
)

// A function maps inputs to outputs (§7.10): sampled (0), exponential
// interpolation (2), stitching (3) or a PostScript calculator (4); 'n'
// is one that gives 1 for black.
type function struct {
	kind   byte
	domain []float64
	rng    []float64
	// Type 0.
	size    []int
	bps     int
	encode  []float64
	decode  []float64
	samples []byte
	// Type 2.
	c0, c1 []float64
	n      float64
	// Type 3.
	fns    []*function
	bounds []float64
	// Type 4.
	ops []psOp
	// array is a list of functions of one output each, for an array of
	// them.
	array []*function
}

type psOp struct {
	op   string
	v    float64
	then []psOp
	els  []psOp
}

func (d *Document) nums(o Object) []float64 {
	a, _ := d.resolve(o).(Array)
	out := make([]float64, 0, len(a))
	for _, x := range a {
		v, _ := num(d.resolve(x))
		out = append(out, v)
	}
	return out
}

// function is the function o is, or nil.
func (d *Document) function(o Object, depth int) *function {
	if depth > 8 {
		return nil
	}
	o = d.resolve(o)
	if a, ok := o.(Array); ok {
		f := &function{kind: 'a'}
		for _, x := range a {
			g := d.function(x, depth+1)
			if g == nil {
				return nil
			}
			f.array = append(f.array, g)
		}
		return f
	}
	var dict Dict
	switch v := o.(type) {
	case Dict:
		dict = v
	case *Stream:
		if f, ok := d.fns[v]; ok {
			return f
		}
		if d.fns == nil {
			d.fns = map[*Stream]*function{}
		}
		data, _ := d.decode(v)
		f := d.loadFunction(v.Dict, data, depth)
		d.fns[v] = f
		return f
	default:
		return nil
	}
	return d.loadFunction(dict, nil, depth)
}

// loadFunction is the function of dictionary dict, with the data of its
// stream if it has one.
func (d *Document) loadFunction(dict Dict, data []byte, depth int) *function {
	t, _ := num(d.resolve(dict["FunctionType"]))
	f := &function{domain: d.nums(dict["Domain"]), rng: d.nums(dict["Range"])}
	if len(f.domain) < 2 {
		f.domain = []float64{0, 1}
	}
	switch int(t) {
	case 0:
		f.kind = 0
		for _, v := range d.nums(dict["Size"]) {
			if v < 1 || v > 1<<16 {
				return nil
			}
			f.size = append(f.size, int(v))
		}
		bps, _ := num(d.resolve(dict["BitsPerSample"]))
		f.bps = int(bps)
		switch f.bps {
		case 1, 2, 4, 8, 12, 16, 24, 32:
		default:
			return nil
		}
		m := len(f.domain) / 2
		if len(f.size) < m || len(f.rng) < 2 {
			return nil
		}
		f.encode = d.nums(dict["Encode"])
		if len(f.encode) < 2*m {
			f.encode = nil
			for i := range m {
				f.encode = append(f.encode, 0, float64(f.size[i]-1))
			}
		}
		f.decode = d.nums(dict["Decode"])
		if len(f.decode) < len(f.rng) {
			f.decode = f.rng
		}
		total := len(f.rng) / 2 * f.bps
		for i := range m {
			total *= f.size[i]
			if total > 1<<28 {
				return nil
			}
		}
		if len(data)*8 < total {
			return nil
		}
		f.samples = data
	case 2:
		f.kind = 2
		f.c0, f.c1 = d.nums(dict["C0"]), d.nums(dict["C1"])
		if len(f.c0) == 0 {
			f.c0 = []float64{0}
		}
		if len(f.c1) == 0 {
			f.c1 = []float64{1}
		}
		f.n, _ = num(d.resolve(dict["N"]))
	case 3:
		f.kind = 3
		fa, _ := d.resolve(dict["Functions"]).(Array)
		for _, x := range fa {
			g := d.function(x, depth+1)
			if g == nil {
				return nil
			}
			f.fns = append(f.fns, g)
		}
		f.bounds = d.nums(dict["Bounds"])
		f.encode = d.nums(dict["Encode"])
		if len(f.fns) == 0 || len(f.bounds) != len(f.fns)-1 || len(f.encode) < 2*len(f.fns) {
			return nil
		}
	case 4:
		f.kind = 4
		l := lexer{b: data}
		if t := l.next(); t.kind != '{' {
			return nil
		}
		ops, ok := psParse(&l, 0)
		if !ok {
			return nil
		}
		f.ops = ops
	default:
		return nil
	}
	return f
}

func psParse(l *lexer, depth int) ([]psOp, bool) {
	if depth > 32 {
		return nil, false
	}
	var ops []psOp
	for {
		t := l.next()
		switch t.kind {
		case 0:
			return nil, false
		case '}':
			return ops, true
		case '{':
			then, ok := psParse(l, depth+1)
			if !ok {
				return nil, false
			}
			ops = append(ops, psOp{op: "{", then: then})
		case 'w':
			w := string(t.text)
			if v, err := strconv.ParseFloat(w, 64); err == nil {
				ops = append(ops, psOp{op: "#", v: v})
				continue
			}
			switch w {
			case "if":
				if len(ops) == 0 || ops[len(ops)-1].op != "{" {
					return nil, false
				}
				ops[len(ops)-1] = psOp{op: "if", then: ops[len(ops)-1].then}
			case "ifelse":
				if len(ops) < 2 || ops[len(ops)-1].op != "{" || ops[len(ops)-2].op != "{" {
					return nil, false
				}
				ops = append(ops[:len(ops)-2], psOp{op: "ifelse", then: ops[len(ops)-2].then, els: ops[len(ops)-1].then})
			case "true":
				ops = append(ops, psOp{op: "#", v: 1})
			case "false":
				ops = append(ops, psOp{op: "#", v: 0})
			default:
				ops = append(ops, psOp{op: w})
			}
		}
	}
}

func clampTo(v, lo, hi float64) float64 {
	if v < lo || math.IsNaN(v) {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// eval applies f to in.
func (f *function) eval(in []float64) []float64 {
	sc := fnScratches.Get().(*fnScratch)
	defer fnScratches.Put(sc)
	return f.evalTo(nil, in, sc)
}

// fnScratch is working space functions are evaluated in, kept across
// calls by a caller that evaluates many.
type fnScratch struct {
	x, st, in, out []float64
}

// fnScratches keeps working space for evaluations whose callers keep
// none, such as a Separation space's colors.
var fnScratches = sync.Pool{New: func() any { return new(fnScratch) }}

// evalTo appends f's outputs for in to dst, working in sc.
func (f *function) evalTo(dst, in []float64, sc *fnScratch) []float64 {
	if f.kind == 'n' {
		return append(dst, 1-clamp01(in[0]))
	}
	if f.kind == 'a' {
		for _, g := range f.array {
			dst = g.evalTo(dst, in, sc)
		}
		return dst
	}
	x := sc.x[:0]
	for i := range len(f.domain) / 2 {
		if i < len(in) {
			x = append(x, clampTo(in[i], f.domain[2*i], f.domain[2*i+1]))
		} else {
			x = append(x, f.domain[2*i])
		}
	}
	sc.x = x
	start := len(dst)
	switch f.kind {
	case 0:
		dst = f.sampled(dst, x)
	case 2:
		p := math.Pow(x[0], f.n)
		for i := range f.c0 {
			c1 := 0.0
			if i < len(f.c1) {
				c1 = f.c1[i]
			}
			dst = append(dst, f.c0[i]+p*(c1-f.c0[i]))
		}
	case 3:
		k := 0
		for k < len(f.bounds) && x[0] >= f.bounds[k] {
			k++
		}
		lo, hi := f.domain[0], f.domain[1]
		if k > 0 {
			lo = f.bounds[k-1]
		}
		if k < len(f.bounds) {
			hi = f.bounds[k]
		}
		e0, e1 := f.encode[2*k], f.encode[2*k+1]
		t := e0
		if hi > lo {
			t = e0 + (x[0]-lo)*(e1-e0)/(hi-lo)
		}
		sc.in = append(sc.in[:0], t)
		dst = f.fns[k].evalTo(dst, sc.in, sc)
	case 4:
		st := append(sc.st[:0], x...)
		st, _ = psRun(f.ops, st, 0)
		sc.st = st
		if n := len(f.rng) / 2; len(st) > n && n > 0 {
			st = st[len(st)-n:]
		}
		dst = append(dst, st...)
	}
	out := dst[start:]
	for i := range out {
		if 2*i+1 < len(f.rng) {
			out[i] = clampTo(out[i], f.rng[2*i], f.rng[2*i+1])
		}
	}
	return dst
}

func (f *function) sampled(dst, x []float64) []float64 {
	m := len(x)
	nout := len(f.rng) / 2
	// CPDF_SampledFunc::v_Call: the sample below each input's encoded
	// place, plus for each input on its own the step to the next sample
	// along it, in float32.
	interp := func(v, x0, x1, y0, y1 float32) float32 {
		if d := x1 - x0; d != 0 {
			return y0 + (v-x0)*(y1-y0)/d
		}
		return y0
	}
	var encBuf [8]float32
	var idxBuf, blockBuf [8]int
	enc, idx, block := encBuf[:0], idxBuf[:0], blockBuf[:0]
	pos, stride := 0, 1
	for i := range m {
		e := interp(float32(x[i]), float32(f.domain[2*i]), float32(f.domain[2*i+1]), float32(f.encode[2*i]), float32(f.encode[2*i+1]))
		k := int(e)
		if k < 0 || k > f.size[i]-1 {
			// A negative place converts to a huge uint32, clamped high.
			k = f.size[i] - 1
		}
		enc, idx, block = append(enc, e), append(idx, k), append(block, stride)
		pos += k * stride
		stride *= f.size[i]
	}
	at := func(p, j int) float32 {
		bit := (p*nout + j) * f.bps
		v := 0
		for b := 0; b < f.bps; b++ {
			q := bit + b
			if q/8 >= len(f.samples) {
				return 0
			}
			v = v<<1 | int(f.samples[q/8]>>(7-q%8)&1)
		}
		return float32(v)
	}
	smax := float32(math.Pow(2, float64(f.bps)) - 1)
	for j := range nout {
		sample := at(pos, j)
		v := sample
		for i := range m {
			if idx[i] == f.size[i]-1 {
				if idx[i] == 0 {
					v = enc[i] * sample
				}
			} else {
				v += (enc[i] - float32(idx[i])) * (at(pos+block[i], j) - sample)
			}
		}
		dst = append(dst, float64(interp(v, 0, smax, float32(f.decode[2*j]), float32(f.decode[2*j+1]))))
	}
	return dst
}

// psRun runs PostScript calculator ops on stack st (§7.10.5).
func psRun(ops []psOp, st []float64, depth int) ([]float64, bool) {
	if depth > 32 {
		return st, false
	}
	pop := func() float64 {
		if len(st) == 0 {
			return 0
		}
		v := st[len(st)-1]
		st = st[:len(st)-1]
		return v
	}
	b2f := func(b bool) float64 {
		if b {
			return 1
		}
		return 0
	}
	for _, o := range ops {
		if len(st) > 1000 {
			return st, false
		}
		switch o.op {
		case "#":
			st = append(st, o.v)
		case "if":
			if pop() != 0 {
				var ok bool
				if st, ok = psRun(o.then, st, depth+1); !ok {
					return st, false
				}
			}
		case "ifelse":
			body := o.els
			if pop() != 0 {
				body = o.then
			}
			var ok bool
			if st, ok = psRun(body, st, depth+1); !ok {
				return st, false
			}
		case "add":
			b, a := pop(), pop()
			st = append(st, a+b)
		case "sub":
			b, a := pop(), pop()
			st = append(st, a-b)
		case "mul":
			b, a := pop(), pop()
			st = append(st, a*b)
		case "div":
			b, a := pop(), pop()
			if b == 0 {
				st = append(st, 0)
			} else {
				st = append(st, a/b)
			}
		case "idiv":
			b, a := int64(pop()), int64(pop())
			if b == 0 {
				st = append(st, 0)
			} else {
				st = append(st, float64(a/b))
			}
		case "mod":
			b, a := int64(pop()), int64(pop())
			if b == 0 {
				st = append(st, 0)
			} else {
				st = append(st, float64(a%b))
			}
		case "neg":
			st = append(st, -pop())
		case "abs":
			st = append(st, math.Abs(pop()))
		case "ceiling":
			st = append(st, math.Ceil(pop()))
		case "floor":
			st = append(st, math.Floor(pop()))
		case "round":
			st = append(st, math.Floor(pop()+0.5))
		case "truncate":
			st = append(st, math.Trunc(pop()))
		case "sqrt":
			st = append(st, math.Sqrt(math.Max(0, pop())))
		case "sin":
			st = append(st, math.Sin(pop()*math.Pi/180))
		case "cos":
			st = append(st, math.Cos(pop()*math.Pi/180))
		case "atan":
			b, a := pop(), pop()
			v := math.Atan2(a, b) * 180 / math.Pi
			if v < 0 {
				v += 360
			}
			st = append(st, v)
		case "exp":
			b, a := pop(), pop()
			st = append(st, math.Pow(a, b))
		case "ln":
			st = append(st, math.Log(pop()))
		case "log":
			st = append(st, math.Log10(pop()))
		case "cvi":
			st = append(st, math.Trunc(pop()))
		case "cvr":
		case "dup":
			v := pop()
			st = append(st, v, v)
		case "pop":
			pop()
		case "exch":
			b, a := pop(), pop()
			st = append(st, b, a)
		case "copy":
			n := int(pop())
			if n < 0 || n > len(st) {
				return st, false
			}
			st = append(st, st[len(st)-n:]...)
		case "index":
			n := int(pop())
			if n < 0 || n >= len(st) {
				return st, false
			}
			st = append(st, st[len(st)-1-n])
		case "roll":
			j, n := int(pop()), int(pop())
			if n <= 0 || n > len(st) {
				continue
			}
			s := st[len(st)-n:]
			j = ((j % n) + n) % n
			// Rotated by j toward the top, in place: three reversals.
			slices.Reverse(s)
			slices.Reverse(s[:j])
			slices.Reverse(s[j:])
		case "eq":
			st = append(st, b2f(pop() == pop()))
		case "ne":
			st = append(st, b2f(pop() != pop()))
		case "gt":
			b, a := pop(), pop()
			st = append(st, b2f(a > b))
		case "ge":
			b, a := pop(), pop()
			st = append(st, b2f(a >= b))
		case "lt":
			b, a := pop(), pop()
			st = append(st, b2f(a < b))
		case "le":
			b, a := pop(), pop()
			st = append(st, b2f(a <= b))
		case "and":
			b, a := int64(pop()), int64(pop())
			st = append(st, float64(a&b))
		case "or":
			b, a := int64(pop()), int64(pop())
			st = append(st, float64(a|b))
		case "xor":
			b, a := int64(pop()), int64(pop())
			st = append(st, float64(a^b))
		case "not":
			v := pop()
			if v == 0 || v == 1 {
				st = append(st, 1-v)
			} else {
				st = append(st, float64(^int64(v)))
			}
		case "bitshift":
			s, a := int64(pop()), int64(pop())
			if s >= 0 {
				st = append(st, float64(a<<uint(min(s, 63))))
			} else {
				st = append(st, float64(a>>uint(min(-s, 63))))
			}
		}
	}
	return st, true
}
