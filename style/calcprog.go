package style

import (
	"math"
	"slices"
	"unsafe"

	"github.com/samyfodil/avrid/pagemem"
)

// A Calc program computes a length from the percentage base, for the math
// functions of percentages and lengths that aren't linear in it: min(),
// max(), clamp(), round(), mod(), rem() and hypot(). It is postfix code
// over a stack of lengths.
const (
	opPush  = iota + 1 // then px and percent, as float32 bits: push px + percent% of the base
	opAdd              // pop b, a; push a + b
	opSub              // pop b, a; push a - b
	opScale            // then k, as float32 bits: multiply the top by k
	opMin              // pop n (the op's high bits) values, push the least
	opMax              // pop n values, push the greatest
	opClamp            // pop hi, v, lo; push max(lo, min(v, hi))
	opStep             // pop b, a; push a stepped by b, by the op's high bits' strategy
	opHypot            // pop n values, push the length of the vector of them
)

const (
	maxProg  = 64 // words
	maxStack = 16
)

// compile is the program applying op to vs, if l allows programs.
func (l *lengths) compile(op uint32, vs ...cval) (cval, bool) {
	if !l.prog {
		return cval{}, false
	}
	var p []uint32
	for _, v := range vs {
		if v.typ != typLength {
			return cval{}, false
		}
		if v.prog != nil {
			p = append(p, v.prog...)
		} else {
			p = append(p, opPush, math.Float32bits(clampF(v.px)), math.Float32bits(clampF(v.pct)))
		}
		if len(p) > maxProg {
			return cval{}, false
		}
	}
	return cval{typ: typLength, hasPct: true, prog: append(p, op)}, true
}

// progDepth is the most values program p holds on its stack.
func progDepth(p []uint32) int {
	depth, most := 0, 0
	for i := 0; i < len(p); i++ {
		switch op := p[i]; op & 0xff {
		case opPush:
			depth++
			i += 2
		case opAdd, opSub:
			depth--
		case opScale:
			i++
		case opMin, opMax, opHypot:
			depth -= int(op>>8) - 1
		case opClamp:
			depth -= 2
		case opStep:
			depth--
		}
		most = max(most, depth)
	}
	return most
}

// RunCalc runs Calc program p with percentages of base.
func RunCalc(p []uint32, base float32) float32 {
	var st [maxStack]float32
	n := 0
	f := math.Float32frombits
	for i := 0; i < len(p); i++ {
		switch op := p[i]; op & 0xff {
		case opPush:
			st[n] = f(p[i+1]) + f(p[i+2])*base/100
			n++
			i += 2
		case opAdd:
			n--
			st[n-1] += st[n]
		case opSub:
			n--
			st[n-1] -= st[n]
		case opScale:
			st[n-1] *= f(p[i+1])
			i++
		case opMin, opMax:
			k := int(op >> 8)
			v := st[n-k]
			for _, w := range st[n-k+1 : n] {
				if op&0xff == opMin {
					v = min(v, w)
				} else {
					v = max(v, w)
				}
			}
			n -= k - 1
			st[n-1] = v
		case opClamp:
			n -= 2
			st[n-1] = max(st[n-1], min(st[n], st[n+1]))
		case opStep:
			n--
			st[n-1] = float32(steppedValue(int(op>>8), float64(st[n-1]), float64(st[n]), f32))
		case opHypot:
			k := int(op >> 8)
			v := 0.0
			for _, w := range st[n-k : n] {
				v = f32(math.Hypot(v, float64(w)))
			}
			n -= k - 1
			st[n-1] = float32(v)
		}
	}
	if st[0] != st[0] {
		return 0
	}
	return st[0]
}

// CalcProg is the program stored at ref.
func CalcProg(m *pagemem.Memory, ref pagemem.Ref) []uint32 {
	return unsafe.Slice((*uint32)(m.Ptr(ref+4)), m.U32(ref))
}

// internProg stores p in a's arena, once for each distinct program.
func (a *applier) internProg(p []uint32) pagemem.Ref {
	m := a.arena.Memory()
	for _, r := range a.progs.Slice() {
		if slices.Equal(CalcProg(m, r), p) {
			return r
		}
	}
	r := a.arena.Alloc(4+4*uint32(len(p)), 4)
	m.SetU32(r, uint32(len(p)))
	copy(CalcProg(m, r), p)
	a.progs.Push(r)
	return r
}
