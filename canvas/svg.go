package canvas

import (
	"math"
	"strconv"
)

// AddSVG adds the SVG path data d, as Path2D's constructor does: up to
// the first error in it.
func (p *Path) AddSVG(d string) {
	s := svgScan{d: d}
	var cx, cy, sx, sy, lcx, lcy float64
	var last byte
	for {
		s.space()
		if s.i >= len(s.d) {
			return
		}
		cmd := s.d[s.i]
		if isSVGCommand(cmd) {
			s.i++
		} else if last != 0 && last != 'z' && last != 'Z' && (cmd == '-' || cmd == '+' || cmd == '.' || cmd >= '0' && cmd <= '9') {
			cmd = last
			if cmd == 'M' {
				cmd = 'L'
			} else if cmd == 'm' {
				cmd = 'l'
			}
		} else {
			return
		}
		if last == 0 && cmd != 'M' && cmd != 'm' {
			return
		}
		rel := cmd >= 'a'
		ox, oy := 0.0, 0.0
		if rel {
			ox, oy = cx, cy
		}
		n := svgArgs[cmd|0x20]
		var a [7]float64
		for k := 0; k < n; k++ {
			var ok bool
			if (cmd|0x20) == 'a' && (k == 3 || k == 4) {
				a[k], ok = s.flag()
			} else {
				a[k], ok = s.number()
			}
			if !ok {
				return
			}
		}
		prevCubic := last|0x20 == 'c' || last|0x20 == 's'
		prevQuad := last|0x20 == 'q' || last|0x20 == 't'
		switch cmd | 0x20 {
		case 'm':
			cx, cy = a[0]+ox, a[1]+oy
			sx, sy = cx, cy
			p.MoveTo(cx, cy)
		case 'l':
			cx, cy = a[0]+ox, a[1]+oy
			p.LineTo(cx, cy)
		case 'h':
			cx = a[0] + ox
			p.LineTo(cx, cy)
		case 'v':
			cy = a[0] + oy
			p.LineTo(cx, cy)
		case 'c':
			lcx, lcy = a[2]+ox, a[3]+oy
			cx, cy = a[4]+ox, a[5]+oy
			p.CubicTo(a[0]+ox, a[1]+oy, lcx, lcy, cx, cy)
		case 's':
			x1, y1 := cx, cy
			if prevCubic {
				x1, y1 = 2*cx-lcx, 2*cy-lcy
			}
			lcx, lcy = a[0]+ox, a[1]+oy
			cx, cy = a[2]+ox, a[3]+oy
			p.CubicTo(x1, y1, lcx, lcy, cx, cy)
		case 'q':
			lcx, lcy = a[0]+ox, a[1]+oy
			cx, cy = a[2]+ox, a[3]+oy
			p.QuadTo(lcx, lcy, cx, cy)
		case 't':
			if prevQuad {
				lcx, lcy = 2*cx-lcx, 2*cy-lcy
			} else {
				lcx, lcy = cx, cy
			}
			cx, cy = a[0]+ox, a[1]+oy
			p.QuadTo(lcx, lcy, cx, cy)
		case 'a':
			x, y := a[5]+ox, a[6]+oy
			p.svgArc(cx, cy, a[0], a[1], a[2], a[3] != 0, a[4] != 0, x, y)
			cx, cy = x, y
		case 'z':
			p.Close()
			cx, cy = sx, sy
		}
		last = cmd
	}
}

var svgArgs = [128]int{'m': 2, 'l': 2, 'h': 1, 'v': 1, 'c': 6, 's': 4, 'q': 4, 't': 2, 'a': 7, 'z': 0}

func isSVGCommand(c byte) bool {
	switch c | 0x20 {
	case 'm', 'l', 'h', 'v', 'c', 's', 'q', 't', 'a', 'z':
		return true
	}
	return false
}

// svgArc adds the SVG arc from (x0, y0) to (x, y), as the SVG spec's
// endpoint to center conversion gives it.
func (p *Path) svgArc(x0, y0, rx, ry, rotDeg float64, large, sweep bool, x, y float64) {
	if x0 == x && y0 == y {
		return
	}
	rx, ry = math.Abs(rx), math.Abs(ry)
	if rx == 0 || ry == 0 {
		p.LineTo(x, y)
		return
	}
	phi := rotDeg * math.Pi / 180
	sin, cos := math.Sincos(phi)
	dx, dy := (x0-x)/2, (y0-y)/2
	x1 := float64(cos*dx) + float64(sin*dy)
	y1 := float64(-sin*dx) + float64(cos*dy)
	if l := x1*x1/(rx*rx) + y1*y1/(ry*ry); l > 1 {
		s := math.Sqrt(l)
		rx, ry = rx*s, ry*s
	}
	num := float64(rx*rx*ry*ry) - float64(rx*rx*y1*y1) - float64(ry*ry*x1*x1)
	den := float64(rx*rx*y1*y1) + float64(ry*ry*x1*x1)
	k := 0.0
	if den != 0 && num > 0 {
		k = math.Sqrt(num / den)
	}
	if large == sweep {
		k = -k
	}
	cxp, cyp := k*rx*y1/ry, -k*ry*x1/rx
	cx := float64(cos*cxp) - float64(sin*cyp) + (x0+x)/2
	cy := float64(sin*cxp) + float64(cos*cyp) + (y0+y)/2
	angle := func(ux, uy, vx, vy float64) float64 {
		return math.Atan2(float64(ux*vy)-float64(uy*vx), float64(ux*vx)+float64(uy*vy))
	}
	t1 := angle(1, 0, (x1-cxp)/rx, (y1-cyp)/ry)
	dt := angle((x1-cxp)/rx, (y1-cyp)/ry, (-x1-cxp)/rx, (-y1-cyp)/ry)
	if !sweep && dt > 0 {
		dt -= 2 * math.Pi
	} else if sweep && dt < 0 {
		dt += 2 * math.Pi
	}
	p.Ellipse(cx, cy, rx, ry, phi, t1, t1+dt, !sweep)
}

type svgScan struct {
	d string
	i int
}

func (s *svgScan) space() {
	for s.i < len(s.d) {
		switch s.d[s.i] {
		case ' ', '\t', '\n', '\r', '\f':
			s.i++
		default:
			return
		}
	}
}

func (s *svgScan) comma() {
	s.space()
	if s.i < len(s.d) && s.d[s.i] == ',' {
		s.i++
	}
}

func (s *svgScan) number() (float64, bool) {
	s.comma()
	start := s.i
	if s.i < len(s.d) && (s.d[s.i] == '+' || s.d[s.i] == '-') {
		s.i++
	}
	digits := 0
	for s.i < len(s.d) && s.d[s.i] >= '0' && s.d[s.i] <= '9' {
		s.i++
		digits++
	}
	if s.i < len(s.d) && s.d[s.i] == '.' {
		s.i++
		for s.i < len(s.d) && s.d[s.i] >= '0' && s.d[s.i] <= '9' {
			s.i++
			digits++
		}
	}
	if digits == 0 {
		return 0, false
	}
	if s.i < len(s.d) && (s.d[s.i] == 'e' || s.d[s.i] == 'E') {
		j := s.i + 1
		if j < len(s.d) && (s.d[j] == '+' || s.d[j] == '-') {
			j++
		}
		if j < len(s.d) && s.d[j] >= '0' && s.d[j] <= '9' {
			for j < len(s.d) && s.d[j] >= '0' && s.d[j] <= '9' {
				j++
			}
			s.i = j
		}
	}
	v, err := strconv.ParseFloat(s.d[start:s.i], 64)
	return v, err == nil || !math.IsNaN(v)
}

func (s *svgScan) flag() (float64, bool) {
	s.comma()
	if s.i < len(s.d) && (s.d[s.i] == '0' || s.d[s.i] == '1') {
		s.i++
		return float64(s.d[s.i-1] - '0'), true
	}
	return 0, false
}
