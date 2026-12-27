//go:build ignore

// gen_itx writes itx_unrolled.go:
//
//	go run gen_itx.go
//
// It runs the inverse DCT (7.13.2.3) and ADST (7.13.2.7, 7.13.2.8)
// processes of the AV1 specification on names rather than numbers and
// writes each butterfly as a line of Go, so the unrolled transforms take
// the same steps in the same order as itxDCTSpec and itxADST8 and 16.
package main

import (
	"bytes"
	"fmt"
	"go/format"
	"log"
	"os"
	"strings"
)

var cos128Lookup = [65]int{4096, 4095, 4091, 4085, 4076, 4065, 4052, 4036, 4017, 3996, 3973, 3948, 3920, 3889, 3857, 3822, 3784, 3745, 3703, 3659, 3612, 3564, 3513, 3461, 3406, 3349, 3290, 3229, 3166, 3102, 3035, 2967, 2896, 2824, 2751, 2675, 2598, 2520, 2440, 2359, 2276, 2191, 2106, 2019, 1931, 1842, 1751, 1660, 1567, 1474, 1380, 1285, 1189, 1092, 995, 897, 799, 700, 601, 501, 401, 301, 201, 101, 0}

func cos128(a int) int {
	a &= 255
	switch {
	case a <= 64:
		return cos128Lookup[a]
	case a <= 128:
		return -cos128Lookup[128-a]
	case a <= 192:
		return -cos128Lookup[a-128]
	}
	return cos128Lookup[256-a]
}

func brev(n, x int) int {
	t := 0
	for i := range n {
		t |= (x >> i & 1) << (n - 1 - i)
	}
	return t
}

// gen holds the name each element of T has and the lines computing them.
type gen struct {
	t     []string
	lines []string
	n     int
}

func (g *gen) name() string {
	g.n++
	return fmt.Sprintf("v%d", g.n)
}

// b is the butterfly rotation B( a, b, angle, flip ) of 7.13.2.1.
func (g *gen) b(a, b, angle int, flip bool) {
	c, s := cos128(angle), cos128(angle-64)
	x, y := g.name(), g.name()
	g.lines = append(g.lines,
		fmt.Sprintf("%s := (%s*%d - %s*%d + 2048) >> 12", x, g.t[a], c, g.t[b], s),
		fmt.Sprintf("%s := (%s*%d + %s*%d + 2048) >> 12", y, g.t[a], s, g.t[b], c))
	if flip {
		x, y = y, x
	}
	g.t[a], g.t[b] = x, y
}

// h is the Hadamard rotation H( a, b, flip ) of 7.13.2.1, clamped as
// itxH clamps it.
func (g *gen) h(a, b int, flip bool) {
	if flip {
		a, b = b, a
	}
	x, y := g.name(), g.name()
	g.lines = append(g.lines,
		fmt.Sprintf("%s := min(max(%s+%s, lo), hi)", x, g.t[a], g.t[b]),
		fmt.Sprintf("%s := min(max(%s-%s, lo), hi)", y, g.t[a], g.t[b]))
	g.t[a], g.t[b] = x, y
}

func dct(n int) *gen {
	g := &gen{t: make([]string, 1<<n)}
	for i := range g.t {
		g.t[i] = fmt.Sprintf("t%d", brev(n, i))
	}
	B, H := g.b, g.h
	if n == 6 {
		for i := range 16 {
			B(32+i, 63-i, 63-4*brev(4, i), false)
		}
	}
	if n >= 5 {
		for i := range 8 {
			B(16+i, 31-i, 6+brev(3, 7-i)<<3, false)
		}
	}
	if n == 6 {
		for i := range 16 {
			H(32+i*2, 33+i*2, i&1 != 0)
		}
	}
	if n >= 4 {
		for i := range 4 {
			B(8+i, 15-i, 12+brev(2, 3-i)<<4, false)
		}
	}
	if n >= 5 {
		for i := range 8 {
			H(16+2*i, 17+2*i, i&1 != 0)
		}
	}
	if n == 6 {
		for i := range 4 {
			for j := range 2 {
				B(62-i*4-j, 33+i*4+j, 60-16*brev(2, i)+64*j, true)
			}
		}
	}
	if n >= 3 {
		for i := range 2 {
			B(4+i, 7-i, 56-32*i, false)
		}
	}
	if n >= 4 {
		for i := range 4 {
			H(8+2*i, 9+2*i, i&1 != 0)
		}
	}
	if n >= 5 {
		for i := range 2 {
			for j := range 2 {
				B(30-4*i-j, 17+4*i+j, 24+j<<6+(1-i)<<5, true)
			}
		}
	}
	if n == 6 {
		for i := range 8 {
			for j := range 2 {
				H(32+i*4+j, 35+i*4-j, i&1 != 0)
			}
		}
	}
	for i := range 2 {
		B(2*i, 2*i+1, 32+16*i, i == 0)
	}
	if n >= 3 {
		for i := range 2 {
			H(4+2*i, 5+2*i, i != 0)
		}
	}
	if n >= 4 {
		for i := range 2 {
			B(14-i, 9+i, 48+64*i, true)
		}
	}
	if n >= 5 {
		for i := range 4 {
			for j := range 2 {
				H(16+4*i+j, 19+4*i-j, i&1 != 0)
			}
		}
	}
	if n == 6 {
		for i := range 2 {
			for j := range 4 {
				B(61-i*8-j, 34+i*8+j, 56-i*32+j>>1*64, true)
			}
		}
	}
	for i := range 2 {
		H(i, 3-i, false)
	}
	if n >= 3 {
		B(6, 5, 32, true)
	}
	if n >= 4 {
		for i := range 2 {
			for j := range 2 {
				H(8+4*i+j, 11+4*i-j, i != 0)
			}
		}
	}
	if n >= 5 {
		for i := range 4 {
			B(29-i, 18+i, 48+i>>1*64, true)
		}
	}
	if n == 6 {
		for i := range 4 {
			for j := range 4 {
				H(32+8*i+j, 39+8*i-j, i&1 != 0)
			}
		}
	}
	if n >= 3 {
		for i := range 4 {
			H(i, 7-i, false)
		}
	}
	if n >= 4 {
		for i := range 2 {
			B(13-i, 10+i, 32, true)
		}
	}
	if n >= 5 {
		for i := range 2 {
			for j := range 4 {
				H(16+i*8+j, 23+i*8-j, i != 0)
			}
		}
	}
	if n == 6 {
		for i := range 8 {
			B(59-i, 36+i, 48+i>>2*64, true)
		}
	}
	if n >= 4 {
		for i := range 8 {
			H(i, 15-i, false)
		}
	}
	if n >= 5 {
		for i := range 4 {
			B(27-i, 20+i, 32, true)
		}
	}
	if n == 6 {
		for i := range 8 {
			H(32+i, 47-i, false)
			H(48+i, 63-i, true)
		}
	}
	if n >= 5 {
		for i := range 16 {
			H(i, 31-i, false)
		}
	}
	if n == 6 {
		for i := range 8 {
			B(55-i, 40+i, 32, true)
		}
		for i := range 32 {
			H(i, 63-i, false)
		}
	}
	return g
}

func adst(n int) *gen {
	n0 := 1 << n
	g := &gen{t: make([]string, n0)}
	for i := range g.t {
		if i&1 != 0 {
			g.t[i] = fmt.Sprintf("t%d", i-1)
		} else {
			g.t[i] = fmt.Sprintf("t%d", n0-i-1)
		}
	}
	B, H := g.b, g.h
	if n == 3 {
		for i := range 4 {
			B(2*i, 2*i+1, 60-16*i, true)
		}
		for i := range 4 {
			H(i, 4+i, false)
		}
		for i := range 2 {
			B(4+3*i, 5+i, 48-32*i, true)
		}
		for i := range 2 {
			for j := range 2 {
				H(4*j+i, 2+4*j+i, false)
			}
		}
		for i := range 2 {
			B(2+4*i, 3+4*i, 32, true)
		}
	} else {
		for i := range 8 {
			B(2*i, 2*i+1, 62-8*i, true)
		}
		for i := range 8 {
			H(i, 8+i, false)
		}
		for i := range 2 {
			B(8+2*i, 9+2*i, 56-32*i, true)
			B(13+2*i, 12+2*i, 8+32*i, true)
		}
		for i := range 4 {
			for j := range 2 {
				H(8*j+i, 4+8*j+i, false)
			}
		}
		for i := range 2 {
			for j := range 2 {
				B(4+8*j+3*i, 5+8*j+i, 48-32*i, true)
			}
		}
		for i := range 2 {
			for j := range 4 {
				H(4*j+i, 2+4*j+i, false)
			}
		}
		for i := range 4 {
			B(2+4*i, 3+4*i, 32, true)
		}
	}
	out := make([]string, n0)
	for i := range out {
		a := i >> 3 & 1
		b := i>>2&1 ^ i>>3&1
		c := i>>1&1 ^ i>>2&1
		d := i&1 ^ i>>1&1
		out[i] = g.t[(d<<3|c<<2|b<<1|a)>>(4-n)]
		if i&1 != 0 {
			out[i] = "-" + out[i]
		}
	}
	g.t = out
	return g
}

func emit(w *bytes.Buffer, name, doc string, g *gen) {
	n0 := len(g.t)
	fmt.Fprintf(w, "\n// %s\nfunc %s(t []int32, lo, hi int64) {\n\tt = t[:%d]\n", doc, name, n0)
	var vs, ts []string
	for i := range n0 {
		vs = append(vs, fmt.Sprintf("t%d", i))
		ts = append(ts, fmt.Sprintf("int64(t[%d])", i))
	}
	fmt.Fprintf(w, "%s := %s\n", strings.Join(vs, ", "), strings.Join(ts, ", "))
	for _, l := range g.lines {
		fmt.Fprintln(w, strings.ReplaceAll(l, "- -", "+ "))
	}
	for i, v := range g.t {
		fmt.Fprintf(w, "t[%d] = int32(%s)\n", i, v)
	}
	fmt.Fprintln(w, "}")
}

func main() {
	var w bytes.Buffer
	w.WriteString(`// Code generated by gen_itx.go; DO NOT EDIT.

package av1
`)
	for n := 2; n <= 6; n++ {
		emit(&w, fmt.Sprintf("itxDCT%d", 1<<n), fmt.Sprintf("itxDCT%d is itxDCT for %d points.", 1<<n, 1<<n), dct(n))
	}
	emit(&w, "itxADST8Fast", "itxADST8Fast is itxADST8.", adst(3))
	emit(&w, "itxADST16Fast", "itxADST16Fast is itxADST16.", adst(4))
	b, err := format.Source(w.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("itx_unrolled.go", b, 0o644); err != nil {
		log.Fatal(err)
	}
}
