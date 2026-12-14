package font

// This file varies glyf faces as Skrifa 0.44 and read-fonts 0.41 vary
// them for Chrome: fvar and avar's normalization of a location,
// gvar's tuple deltas, interpolated as Skrifa's IUP does, and HVAR's
// advance deltas.

// Axis is a variable font's axis: its tag and the least, default and
// greatest values it takes, in its own units.
type Axis struct {
	Tag               string
	Min, Default, Max float32
}

// Variation is a value for the axis tagged Tag, in that axis's units.
type Variation struct {
	Tag   string
	Value float32
}

type varAxis struct {
	tag           string
	min, def, max fixed
}

// varFont is a variable font's variation tables, shared by its instances.
type varFont struct {
	axes []varAxis
	avar [][]byte // each axis's segment map, pairs of 2.14 from and to coordinates
	gvar gvarTable
	hvar []byte
}

func parseVar(t map[string][]byte) *varFont {
	fv := t["fvar"]
	if len(fv) < 16 {
		return nil
	}
	off, n, size := int(be.Uint16(fv[4:])), int(be.Uint16(fv[8:])), int(be.Uint16(fv[10:]))
	if n == 0 || size < 20 || off+n*size > len(fv) {
		return nil
	}
	v := &varFont{axes: make([]varAxis, n)}
	for i := range v.axes {
		a := fv[off+i*size:]
		v.axes[i] = varAxis{string(a[:4]), fixed(int32(be.Uint32(a[4:]))), fixed(int32(be.Uint32(a[8:]))), fixed(int32(be.Uint32(a[12:])))}
	}
	if av := t["avar"]; len(av) >= 8 && be.Uint16(av) <= 2 {
		p := 8
		for range min(int(be.Uint16(av[6:])), n) {
			if p+2 > len(av) {
				break
			}
			end := p + 2 + 4*int(be.Uint16(av[p:]))
			if end > len(av) {
				break
			}
			v.avar = append(v.avar, av[p+2:end])
			p = end
		}
	}
	v.gvar = parseGvar(t["gvar"])
	if h := t["HVAR"]; len(h) >= 20 {
		v.hvar = h
	}
	return v
}

// Axes is f's variation axes, none if it is not variable.
func (f *Font) Axes() []Axis {
	if f.vary == nil {
		return nil
	}
	axes := make([]Axis, len(f.vary.axes))
	for i, a := range f.vary.axes {
		axes[i] = Axis{a.tag, a.min.f32(), a.def.f32(), a.max.f32()}
	}
	return axes
}

// Vary returns f at the location vs puts it, as Skrifa's
// AxisCollection.location: a setting for an axis f lacks is ignored, the
// last setting for an axis counts, and an axis without one is at its
// default. A font that is not variable, or vs's location is its default,
// is returned as it is, as Skrifa draws the default location.
func (f *Font) Vary(vs []Variation) *Font {
	if f.vary == nil {
		return f
	}
	axes := f.vary.axes
	c := make([]fixed, len(axes))
	for _, s := range vs {
		for i, a := range axes {
			if a.tag == s.Tag {
				c[i] = a.normalize(fxFloat(float64(s.Value)))
			}
		}
	}
	coords := make([]int16, len(axes))
	def := true
	for i := range c {
		if i < len(f.vary.avar) {
			c[i] = avarMap(f.vary.avar[i], c[i])
		}
		coords[i] = int16((c[i] + 2) >> 2)
		def = def && coords[i] == 0
	}
	if def {
		return f
	}
	g := *f
	g.coords = coords
	g.planCache = new(planCache)
	g.gsub.vary(coords)
	g.gpos.vary(coords)
	if f.tt != nil {
		g.tt = f.tt.fresh()
	}
	if f.autohint != nil {
		g.autohint = f.autohint.fresh()
	}
	return &g
}

// normalize matches read-fonts' VariationAxisRecord.normalize.
func (a varAxis) normalize(v fixed) fixed {
	hi := max(a.max, a.min)
	v = min(max(v, a.min), hi)
	switch {
	case v < a.def:
		v = -subSat(a.def, v).div(subSat(a.def, a.min))
	case v > a.def:
		v = subSat(v, a.def).div(subSat(hi, a.def))
	default:
		v = 0
	}
	return min(max(v, -fxOne), fxOne)
}

func subSat(a, b fixed) fixed {
	d := int64(a) - int64(b)
	return fixed(min(max(d, -1<<31), 1<<31-1))
}

// avarMap matches read-fonts' SegmentMaps.apply, which follows HarfBuzz.
func avarMap(m []byte, c fixed) fixed {
	n := len(m) / 4
	from := func(i int) fixed { return fixed(int16(be.Uint16(m[4*i:]))) << 2 }
	to := func(i int) fixed { return fixed(int16(be.Uint16(m[4*i+2:]))) << 2 }
	switch n {
	case 0:
		return c
	case 1:
		return c - from(0) + to(0)
	}
	start, end := 0, n
	if from(0) == -fxOne && to(0) == -fxOne && from(1) == -fxOne {
		start++
	}
	if from(n-1) == fxOne && to(n-1) == fxOne && from(n-2) == fxOne {
		end--
	}
	i := start
	for i < end && c != from(i) {
		i++
	}
	if i < end {
		j := i
		for j+1 < end && c == from(j+1) {
			j++
		}
		switch {
		case i == j:
			return to(i)
		case i+2 == j:
			return to(i + 1)
		case c < 0:
			return to(j)
		case c > 0:
			return to(i)
		}
		if ti, tj := to(i), to(j); ti.abs() < tj.abs() {
			return ti
		} else {
			return tj
		}
	}
	k := start
	for k < end && c >= from(k) {
		k++
	}
	switch k {
	case 0:
		return c - from(0) + to(0)
	case end:
		return c - from(end-1) + to(end-1)
	}
	return to(k-1) + (to(k)-to(k-1)).mulDiv(c-from(k-1), from(k)-from(k-1))
}

// gvarTable is a gvar table's header fields.
type gvarTable struct {
	axes    int
	shared  []byte // the shared tuples, axes 2.14 coordinates each
	nshared int
	array   []byte // the glyph variation data array
	offsets []byte
	long    bool
	glyphs  int
}

func parseGvar(b []byte) gvarTable {
	if len(b) < 20 {
		return gvarTable{}
	}
	t := gvarTable{axes: int(be.Uint16(b[4:])), nshared: int(be.Uint16(b[6:])), glyphs: int(be.Uint16(b[12:])), long: be.Uint16(b[14:])&1 != 0}
	so, ao := int(be.Uint32(b[8:])), int(be.Uint32(b[16:]))
	size := 2
	if t.long {
		size = 4
	}
	if 20+(t.glyphs+1)*size > len(b) || ao > len(b) || so+t.nshared*t.axes*2 > len(b) || so < 0 || ao < 0 {
		return gvarTable{}
	}
	t.offsets, t.array, t.shared = b[20:20+(t.glyphs+1)*size], b[ao:], b[so:so+t.nshared*t.axes*2]
	return t
}

// data is glyph g's variation data, nil if it has none.
func (t *gvarTable) data(g int) []byte {
	if g >= t.glyphs {
		return nil
	}
	var lo, hi int
	if t.long {
		lo, hi = int(be.Uint32(t.offsets[4*g:])), int(be.Uint32(t.offsets[4*g+4:]))
	} else {
		lo, hi = 2*int(be.Uint16(t.offsets[2*g:])), 2*int(be.Uint16(t.offsets[2*g+2:]))
	}
	if lo >= hi || hi > len(t.array) {
		return nil
	}
	return t.array[lo:hi]
}

// fxPoint is a point or delta in 16.16 font units.
type fxPoint struct{ x, y fixed }

// varTuple is an active tuple of a glyph's variation data: its scalar at
// the font's location, its point numbers (all points if all) and its
// packed deltas.
type varTuple struct {
	scalar fixed
	all    bool
	points []byte // packed point numbers, past their count
	count  int
	deltas []byte
}

// tuples calls fn with each of glyph g's tuples that is active at f's
// location, in order, as read-fonts' active_tuples_at. It reports false if
// fn does.
func (f *Font) tuples(g uint16, fn func(*varTuple) bool) bool {
	t := &f.vary.gvar
	d := t.data(int(g))
	if len(d) < 4 {
		return true
	}
	off := int(be.Uint16(d[2:]))
	if off > len(d) {
		return true
	}
	return scanTuples(d, d[off:], t.axes, t.shared, t.nshared, f.coords, fn)
}

// scanTuples calls fn with each tuple of tuple variation data whose
// header, from its tuple count, is h and whose serialized data is ser,
// that is active at coords.
func scanTuples(h, ser []byte, axes int, shared []byte, nshared int, coords []int16, fn func(*varTuple) bool) bool {
	n := int(be.Uint16(h))
	var sharedPts []byte
	var sharedCount int
	if n&0x8000 != 0 {
		var l int
		sharedPts, sharedCount, l = packedPoints(ser)
		ser = ser[min(l, len(ser)):]
	}
	h, pos := h[4:], 0
	for range n & 0x0FFF {
		if len(h) < 4 {
			return true
		}
		size, ix := int(be.Uint16(h)), be.Uint16(h[2:])
		h = h[4:]
		var peak, start, end []byte
		if ix&0x8000 != 0 {
			if len(h) < 2*axes {
				return true
			}
			peak, h = h[:2*axes], h[2*axes:]
		} else if int(ix&0x0FFF) < nshared {
			i := int(ix&0x0FFF) * 2 * axes
			peak = shared[i : i+2*axes]
		}
		if ix&0x4000 != 0 {
			if len(h) < 4*axes {
				return true
			}
			start, end, h = h[:2*axes], h[2*axes:4*axes], h[4*axes:]
		}
		lo := pos
		pos += size
		sc, ok := tupleScalar(peak, start, end, coords)
		if !ok {
			continue
		}
		if pos > len(ser) {
			return true
		}
		v := varTuple{scalar: sc, deltas: ser[lo:pos]}
		if ix&0x2000 != 0 {
			var l int
			v.points, v.count, l = packedPoints(v.deltas)
			v.deltas = v.deltas[min(l, len(v.deltas)):]
		} else {
			v.points, v.count = sharedPts, sharedCount
		}
		v.all = v.count == 0
		if !fn(&v) {
			return false
		}
	}
	return true
}

// tupleScalar matches read-fonts' compute_scalar for a tuple peaking at peak,
// or with the intermediate region start to end, at coords.
func tupleScalar(peak, start, end []byte, coords []int16) (fixed, bool) {
	if peak == nil {
		return 0, false
	}
	sc := fxOne
	for i := range len(peak) / 2 {
		p := fixed(int16(be.Uint16(peak[2*i:])))
		if p == 0 {
			continue
		}
		var c fixed
		if i < len(coords) {
			c = fixed(coords[i])
		}
		if c == 0 {
			return 0, false
		}
		if p == c {
			continue
		}
		if start != nil {
			s, e := fixed(int16(be.Uint16(start[2*i:]))), fixed(int16(be.Uint16(end[2*i:])))
			if c <= s || c >= e {
				return 0, false
			}
			if c < p {
				sc = sc.mulDiv((c-s)<<2, (p-s)<<2)
			} else {
				sc = sc.mulDiv((e-c)<<2, (e-p)<<2)
			}
			continue
		}
		if c < min(p, 0) || c > max(p, 0) {
			return 0, false
		}
		sc = sc.mulDiv(c<<2, p<<2)
	}
	return sc, sc != 0
}

// packedPoints reads packed point numbers: the runs after the count, the
// count (0 for all points) and their length in bytes, as read-fonts'
// PackedPointNumbers.
func packedPoints(d []byte) (runs []byte, count, n int) {
	if len(d) == 0 {
		return nil, 0, 1
	}
	count, n = int(d[0]), 1
	if count&0x80 != 0 {
		if len(d) < 2 {
			return nil, 0, 2
		}
		count, n = int(be.Uint16(d)&0x7FFF), 2
	}
	if count == 0 {
		return nil, 0, n
	}
	runs = d[n:]
	for seen, p := 0, n; seen < count; {
		if p >= len(d) {
			break
		}
		c := d[p]
		k := int(c&0x7F) + 1
		w := 1
		if c&0x80 != 0 {
			w = 2
		}
		p += 1 + k*w
		n = p
		seen += k
	}
	return runs, count, n
}

// pointNumbers decodes count packed point numbers from runs into dst.
func pointNumbers(runs []byte, count int, dst []int) []int {
	dst = dst[:0]
	last, p := 0, 0
	for len(dst) < count {
		if p >= len(runs) {
			break
		}
		c := runs[p]
		p++
		k, w := int(c&0x7F)+1, 1
		if c&0x80 != 0 {
			w = 2
		}
		for range k {
			if len(dst) == count || p+w > len(runs) {
				return dst
			}
			if w == 2 {
				last += int(be.Uint16(runs[p:]))
			} else {
				last += int(runs[p])
			}
			if last > 0xFFFF {
				return dst
			}
			p += w
			dst = append(dst, last)
		}
	}
	return dst
}

// unpackDeltas reads n packed deltas from d into dst[:n], reporting the
// bytes after them. ok is false where d ends early or, if strict, a run
// goes past n, where read-fonts fails.
func unpackDeltas(d []byte, n int, dst []int32, strict bool) (rest []byte, ok bool) {
	for i := 0; i < n; {
		if len(d) == 0 {
			return nil, false
		}
		c := d[0]
		d = d[1:]
		k := int(c&0x3F) + 1
		if strict && i+k > n {
			return nil, false
		}
		w := 1
		switch c & 0xC0 {
		case 0x80:
			w = 0
		case 0x40:
			w = 2
		case 0xC0:
			w = 4
		}
		if len(d) < k*w {
			return nil, false
		}
		for j := range k {
			var v int32
			switch w {
			case 1:
				v = int32(int8(d[j]))
			case 2:
				v = int32(int16(be.Uint16(d[2*j:])))
			case 4:
				v = int32(be.Uint32(d[4*j:]))
			}
			if i+j < n {
				dst[i+j] = v
			} else if w == 0 {
				return nil, false
			}
		}
		d = d[k*w:]
		i += k
	}
	return d, true
}

// varScratch is the working memory of a glyph's deltas, reused across
// glyphs.
type varScratch struct {
	iup    []fxPoint
	has    []bool
	nums   []int
	dx, dy []int32
}

func (s *varScratch) grow(n int) {
	if cap(s.iup) < n {
		s.iup, s.has = make([]fxPoint, n), make([]bool, n)
		s.dx, s.dy, s.nums = make([]int32, n), make([]int32, n), make([]int, 0, n)
	}
	s.iup, s.has, s.dx, s.dy = s.iup[:n], s.has[:n], s.dx[:n], s.dy[:n]
}

// scaled is delta d of tuple v scaled as Skrifa scales it:
// Fixed::from_i32(d) * scalar.
func (v *varTuple) scaled(d int32) fixed { return fxInt(d).mul(v.scalar) }

// simpleDeltas sets d to the deltas of the points of simple glyph g, pts
// in font units with its phantom points last and ends its contours' last
// points, at f's location, as Skrifa's simple_glyph. It reports false
// where Skrifa fails, which leaves the glyph without deltas.
func (f *Font) simpleDeltas(g uint16, pts []ahPoint, ends []uint16, d []fxPoint, s *varScratch) bool {
	n := len(pts)
	clear(d)
	s.grow(n)
	return f.tuples(g, func(v *varTuple) bool {
		if v.all {
			rest, ok := unpackDeltas(v.deltas, n, s.dx, true)
			if !ok {
				return false
			}
			if _, ok := unpackDeltas(rest, n, s.dy, true); !ok {
				return false
			}
			for i := range d {
				d[i].x += v.scaled(s.dx[i])
				d[i].y += v.scaled(s.dy[i])
			}
			return true
		}
		for i, p := range pts {
			s.iup[i] = fxPoint{fxInt(p.x), fxInt(p.y)}
			s.has[i] = false
		}
		s.nums = pointNumbers(v.points, v.count, s.nums)
		k := len(s.nums)
		if cap(s.dx) < k {
			s.dx, s.dy = make([]int32, k), make([]int32, k)
		}
		rest, ok := unpackDeltas(v.deltas, k, s.dx[:k], false)
		if !ok {
			return false
		}
		if _, ok := unpackDeltas(rest, k, s.dy[:k], false); !ok {
			return false
		}
		for j, ix := range s.nums {
			if ix < n {
				s.iup[ix].x += v.scaled(s.dx[j])
				s.iup[ix].y += v.scaled(s.dy[j])
				s.has[ix] = true
			}
		}
		if !iupDeltas(pts, s.has, ends, s.iup) {
			return false
		}
		for i, p := range pts {
			d[i].x += s.iup[i].x - fxInt(p.x)
			d[i].y += s.iup[i].y - fxInt(p.y)
		}
		return true
	})
}

// compositeDeltas sets d to the deltas of composite glyph g's component
// offsets, then its phantom points, as Skrifa's composite_glyph.
func (f *Font) compositeDeltas(g uint16, d []fxPoint, s *varScratch) {
	clear(d)
	n := len(d)
	s.grow(n)
	f.tuples(g, func(v *varTuple) bool {
		k := v.count
		if v.all {
			k = n
		} else if s.nums = pointNumbers(v.points, v.count, s.nums); len(s.nums) < k {
			k = len(s.nums)
		}
		if cap(s.dx) < k {
			s.dx, s.dy = make([]int32, k), make([]int32, k)
		}
		rest, ok := unpackDeltas(v.deltas, k, s.dx[:k], false)
		if ok {
			_, ok = unpackDeltas(rest, k, s.dy[:k], false)
		}
		if !ok {
			return true
		}
		for j := range k {
			ix := j
			if !v.all {
				ix = s.nums[j]
			}
			if ix < n {
				d[ix].x += v.scaled(s.dx[j])
				d[ix].y += v.scaled(s.dy[j])
			}
		}
		return true
	})
}

// phantomDeltas is the deltas of empty glyph g's phantom points, as
// read-fonts' phantom_point_deltas finds them.
func (f *Font) phantomDeltas(g uint16, s *varScratch) (d [4]fxPoint) {
	f.compositeDeltas(g, d[:], s)
	return d
}

// iupDeltas interpolates the points of pts without a delta in out, as
// Skrifa's interpolate_deltas.
func iupDeltas(pts []ahPoint, has []bool, ends []uint16, out []fxPoint) bool {
	p := 0
	for _, e := range ends {
		end := int(e)
		if end >= len(pts) {
			return false
		}
		first := p
		for p <= end && !has[p] {
			p++
		}
		if p > end {
			continue
		}
		firstDelta, cur := p, p
		p++
		for ; p <= end; p++ {
			if has[p] {
				iupInterp(pts, out, cur+1, p-1, cur, p)
				cur = p
			}
		}
		if cur == firstDelta {
			d := fxPoint{out[cur].x - fxInt(pts[cur].x), out[cur].y - fxInt(pts[cur].y)}
			if d.x != 0 || d.y != 0 {
				for i := first; i <= end; i++ {
					if i != cur {
						out[i].x += d.x
						out[i].y += d.y
					}
				}
			}
			continue
		}
		iupInterp(pts, out, cur+1, end, cur, firstDelta)
		if firstDelta > 0 {
			iupInterp(pts, out, first, firstDelta-1, cur, firstDelta)
		}
	}
	return true
}

func iupInterp(pts []ahPoint, out []fxPoint, p1, p2, r1, r2 int) {
	if p1 > p2 {
		return
	}
	for axis := range 2 {
		in := func(i int) fixed {
			if axis == 0 {
				return fxInt(pts[i].x)
			}
			return fxInt(pts[i].y)
		}
		o := func(i int) *fixed {
			if axis == 0 {
				return &out[i].x
			}
			return &out[i].y
		}
		a, b := r1, r2
		if in(a) > in(b) {
			a, b = b, a
		}
		in1, in2, out1, out2 := in(a), in(b), *o(a), *o(b)
		if in1 == in2 && out1 != out2 {
			continue
		}
		var scale fixed
		if in1 != in2 {
			scale = (out2 - out1).div(in2 - in1)
		}
		d1, d2 := out1-in1, out2-in2
		for i := p1; i <= p2; i++ {
			v := in(i)
			switch {
			case v <= in1:
				v += d1
			case v >= in2:
				v += d2
			default:
				v = out1 + (v - in1).mul(scale)
			}
			*o(i) = v
		}
	}
}

// advanceDelta is glyph g's HVAR advance delta in font units, rounded, as
// read-fonts' advance_delta and Skrifa's GlyphMetrics take it.
func (f *Font) advanceDelta(g uint16) int32 {
	h := f.vary.hvar
	outer, inner := 0, int(g)
	if mo := int(be.Uint32(h[8:])); mo != 0 && mo+4 <= len(h) {
		var ok bool
		if outer, inner, ok = deltaSetIndex(h[mo:], int(g)); !ok {
			return 0
		}
	}
	so := int(be.Uint32(h[4:]))
	if so == 0 || so > len(h) {
		return 0
	}
	return itemDelta(h[so:], outer, inner, f.coords)
}

// deltaSetIndex matches read-fonts' DeltaSetIndexMap.get.
func deltaSetIndex(m []byte, i int) (outer, inner int, ok bool) {
	format, entry := m[0], m[1]
	var count, p int
	if format == 0 {
		count, p = int(be.Uint16(m[2:])), 4
	} else {
		if len(m) < 6 {
			return 0, 0, false
		}
		count, p = int(be.Uint32(m[2:])), 6
	}
	if count == 0 {
		return i >> 16, i & 0xFFFF, true
	}
	i = min(i, count-1)
	size := int(entry>>4&3) + 1
	at := p + i*size
	if at+size > len(m) {
		return 0, 0, false
	}
	e := 0
	for j := range size {
		e = e<<8 | int(m[at+j])
	}
	bits := uint(entry&0xF) + 1
	return e >> bits, e & (1<<bits - 1), true
}

// itemDelta matches read-fonts' ItemVariationStore.compute_delta: the delta
// of item (outer, inner) of store s at coords, rounded.
func itemDelta(s []byte, outer, inner int, coords []int16) int32 {
	if len(s) < 8 || outer == 0xFFFF && inner == 0xFFFF {
		return 0
	}
	rl, n := int(be.Uint32(s[2:])), int(be.Uint16(s[6:]))
	if outer >= n || 8+4*n > len(s) || rl+4 > len(s) {
		return 0
	}
	do := int(be.Uint32(s[8+4*outer:]))
	if do+6 > len(s) {
		return 0
	}
	d := s[do:]
	items, words, nreg := int(be.Uint16(d)), int(be.Uint16(d[2:])), int(be.Uint16(d[4:]))
	if inner >= items || 6+2*nreg > len(d) {
		return 0
	}
	long := words&0x8000 != 0
	words &= 0x7FFF
	ws, ss := 2, 1
	if long {
		ws, ss = 4, 2
	}
	row := words*ws + max(nreg-words, 0)*ss
	p := 6 + 2*nreg + inner*row
	list := s[rl:]
	axes, regions := int(be.Uint16(list)), int(be.Uint16(list[2:]))
	var acc int64
	for i := range nreg {
		w := ss
		if i < words {
			w = ws
		}
		if p+w > len(d) {
			return 0
		}
		var delta int64
		switch w {
		case 1:
			delta = int64(int8(d[p]))
		case 2:
			delta = int64(int16(be.Uint16(d[p:])))
		case 4:
			delta = int64(int32(be.Uint32(d[p:])))
		}
		p += w
		r := int(be.Uint16(d[6+2*i:]))
		if r >= regions || 4+(r+1)*axes*6 > len(list) {
			return 0
		}
		acc += delta * int64(regionScalar(list[4+r*axes*6:], axes, coords))
	}
	return int32((acc + 0x8000) >> 16)
}

// regionScalar matches read-fonts' VariationRegion.compute_scalar.
func regionScalar(reg []byte, axes int, coords []int16) fixed {
	sc := fxOne
	for a := range axes {
		c := reg[6*a:]
		start, peak, end := fixed(int16(be.Uint16(c)))<<2, fixed(int16(be.Uint16(c[2:])))<<2, fixed(int16(be.Uint16(c[4:])))<<2
		if peak == 0 || start > peak || peak > end || start < 0 && end > 0 {
			continue
		}
		var v fixed
		if a < len(coords) {
			v = fixed(coords[a]) << 2
		}
		switch {
		case v < start || v > end:
			return 0
		case v == peak:
		case v < peak:
			sc = sc.mulDiv(v-start, peak-start)
		default:
			sc = sc.mulDiv(end-v, end-peak)
		}
	}
	return sc
}

// varied reports whether f is an instance of a font with glyph
// variations, whose glyphs Skrifa loads with their deltas.
func (f *Font) varied() bool { return f.coords != nil && f.vary.gvar.offsets != nil }

// advanceVariation is glyph g's advance delta at f's location in font
// units: its HVAR delta, or else the rounded difference of its phantom
// points' gvar deltas, as Skrifa's GlyphMetrics.
func (f *Font) advanceVariation(g uint16) int32 {
	if f.vary.hvar != nil {
		return f.advanceDelta(g)
	}
	if f.vary.gvar.offsets == nil {
		return 0
	}
	mg, n, ok := f.metricsGlyph(g, 0)
	if !ok {
		return 0
	}
	var s varScratch
	d := make([]fxPoint, n+4)
	f.compositeDeltas(mg, d, &s)
	return (d[n+1].x - d[n].x).toInt()
}

// metricsGlyph is the glyph whose phantom points give glyph g's metrics
// and its point count, or component count for a composite, as
// read-fonts' find_glyph_and_point_count.
func (f *Font) metricsGlyph(g uint16, depth int) (uint16, int, bool) {
	if depth > 64 {
		return 0, 0, false
	}
	d := f.glyphData(g)
	if len(d) < 10 {
		return g, 0, true
	}
	if nc := ahNumContours(d); nc >= 0 {
		if nc == 0 || 10+2*nc > len(d) {
			return g, 0, true
		}
		return g, int(be.Uint16(d[10+2*(nc-1):])) + 1, true
	}
	var c ahComponent
	n, metrics := 0, -1
	for p := 10; ; {
		if p = ahNextComponent(d, p, &c); p < 0 {
			break
		}
		n++
		if c.flags&ahUseMyMetrics != 0 {
			metrics = int(c.glyph)
		}
		if c.flags&ahMore == 0 {
			break
		}
	}
	if metrics >= 0 {
		return f.metricsGlyph(uint16(metrics), depth+1)
	}
	return g, n, true
}

// varySimple moves the points of simple glyph g, in font units, by their
// deltas rounded to whole units, as Skrifa draws an unscaled outline, and
// is the delta of its first phantom point.
func (o *Outliner) varySimple(f *Font, g uint16, pts []Point, ends []uint16) (pp1 float32) {
	if o.vary == nil {
		o.vary = new(outlineVar)
	}
	v := o.vary
	n := len(pts) + 4
	v.pts, v.d = ahGrow(v.pts, n), ahGrow(v.d, n)
	clear(v.pts)
	for i, p := range pts {
		v.pts[i] = ahPoint{int32(p.X), int32(p.Y)}
	}
	if !f.simpleDeltas(g, v.pts, ends, v.d, &v.s) {
		return 0
	}
	for i := range pts {
		pts[i].X += float32(v.d[i].x.toInt())
		pts[i].Y += float32(v.d[i].y.toInt())
	}
	return float32(v.d[len(pts)].x.toInt())
}

// varyComposite is the deltas of composite glyph g's components, then its
// phantom points; d is its component records.
func (o *Outliner) varyComposite(f *Font, g uint16, d []byte) []fxPoint {
	if o.vary == nil {
		o.vary = new(outlineVar)
	}
	n := 4
	var c ahComponent
	for p := 0; ; {
		if p = ahNextComponent(d, p, &c); p < 0 {
			break
		}
		n++
		if c.flags&ahMore == 0 {
			break
		}
	}
	ds := make([]fxPoint, n)
	f.compositeDeltas(g, ds, &o.vary.s)
	return ds
}

// deviceDelta is the variation delta of device table d at f's location in
// font units, HarfBuzz's VariationDevice delta: zero for a device table of
// another format.
func (f *Font) deviceDelta(d []byte) float32 {
	if f.coords == nil || len(d) < 6 || be.Uint16(d[4:]) != 0x8000 {
		return 0
	}
	return itemDeltaFloat(f.gdef.store, int(be.Uint16(d)), int(be.Uint16(d[2:])), f.coords)
}

// itemDeltaFloat matches HarfBuzz's ItemVariationStore::get_delta: the delta
// of item (outer, inner) of store s at coords, unrounded.
func itemDeltaFloat(s []byte, outer, inner int, coords []int16) float32 {
	if len(s) < 8 {
		return 0
	}
	rl, n := int(be.Uint32(s[2:])), int(be.Uint16(s[6:]))
	if outer >= n || 8+4*n > len(s) || rl+4 > len(s) {
		return 0
	}
	do := int(be.Uint32(s[8+4*outer:]))
	if do+6 > len(s) {
		return 0
	}
	d := s[do:]
	items, words, nreg := int(be.Uint16(d)), int(be.Uint16(d[2:])), int(be.Uint16(d[4:]))
	if inner >= items || 6+2*nreg > len(d) {
		return 0
	}
	long := words&0x8000 != 0
	words &= 0x7FFF
	ws, ss := 2, 1
	if long {
		ws, ss = 4, 2
	}
	p := 6 + 2*nreg + inner*(words*ws+max(nreg-words, 0)*ss)
	list := s[rl:]
	axes, regions := int(be.Uint16(list)), int(be.Uint16(list[2:]))
	var delta float32
	for i := range nreg {
		w := ss
		if i < words {
			w = ws
		}
		if p+w > len(d) {
			return delta
		}
		var v int32
		switch w {
		case 1:
			v = int32(int8(d[p]))
		case 2:
			v = int32(int16(be.Uint16(d[p:])))
		case 4:
			v = int32(be.Uint32(d[p:]))
		}
		p += w
		r := int(be.Uint16(d[6+2*i:]))
		if r >= regions || 4+(r+1)*axes*6 > len(list) {
			continue
		}
		if sc := regionScalarFloat(list[4+r*axes*6:], axes, coords); sc != 0 {
			delta += float32(sc * float32(v))
		}
	}
	return delta
}

// regionScalarFloat matches HarfBuzz's VarRegionList evaluate.
func regionScalarFloat(reg []byte, axes int, coords []int16) float32 {
	v := float32(1)
	for a := range axes {
		c := reg[6*a:]
		start, peak, end := int32(int16(be.Uint16(c))), int32(int16(be.Uint16(c[2:]))), int32(int16(be.Uint16(c[4:])))
		var x int32
		if a < len(coords) {
			x = int32(coords[a])
		}
		var k float32
		switch {
		case peak == 0 || x == peak:
			k = 1
		case x == 0:
			k = 0
		case start > peak || peak > end, start < 0 && end > 0:
			k = 1
		case x <= start || end <= x:
			k = 0
		case x < peak:
			k = float32(x-start) / float32(peak-start)
		default:
			k = float32(end-x) / float32(end-peak)
		}
		if k == 0 {
			return 0
		}
		v *= k
	}
	return v
}

// cvtDeltas adds to d the 16.16 deltas of the CVT entries cvar table c
// gives at coords for a font of axes axes, as read-fonts' Cvar.deltas.
func cvtDeltas(c []byte, axes int, coords []int16, d []fixed) {
	if len(c) < 8 {
		return
	}
	off := int(be.Uint16(c[6:]))
	if off > len(c) {
		return
	}
	var nums []int
	scanTuples(c[4:], c[off:], axes, nil, 0, coords, func(v *varTuple) bool {
		k := v.count
		if v.all {
			k = len(d)
		} else if nums = pointNumbers(v.points, v.count, nums); len(nums) < k {
			k = len(nums)
		}
		vals := make([]int32, k)
		if _, ok := unpackDeltas(v.deltas, k, vals, false); !ok {
			return true
		}
		for j, x := range vals {
			ix := j
			if !v.all {
				ix = nums[j]
			}
			if ix < len(d) {
				d[ix] += v.scaled(x)
			}
		}
		return true
	})
}
