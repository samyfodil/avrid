package vorbis

import "math"

type floor struct {
	typ uint8

	// Floor 1.
	partitions int
	partClass  [32]uint8
	classDims  [16]uint8
	classSubs  [16]uint8
	classBook  [16]uint8
	subBooks   [16][8]int16
	mult       int
	list       []point

	// Floor 0.
	order, rate, barkSize int
	ampBits, ampOffset    int
	books                 []uint8
	barkMap               [2][]int32
	lsp                   []float32
}

// point is a vorbis_floor1_entry: an X coordinate, the index of the point
// that is sort-th by X, and the points next to it on either side.
type point struct{ x, sort, low, high uint16 }

type residue struct {
	typ        uint16
	begin, end uint32
	partSize   uint32
	classes    int
	classBook  uint8
	books      [64][8]int16
	maxPass    int
	partitions int
	// classifs is made on first use: a few bytes of setup can ask for
	// megabytes.
	classifs []uint8
}

type mapping struct {
	submaps          int
	steps            int
	magnitude, angle []uint8
	mux              []uint8
	floor, residue   [16]uint8
}

type mode struct {
	long    bool
	mapping uint8
}

// parseID reads the identification header after its type byte, as
// vorbis_parse_id_hdr does, and sets up what depends on it.
func (d *Decoder) parseID(r *reader) bool {
	if !vorbisMagic(r) {
		return false
	}
	r.long(32)
	d.ch = int(r.bits(8))
	if d.ch == 0 {
		return false
	}
	d.srate = r.long(32)
	if d.srate == 0 {
		return false
	}
	r.long(32)
	r.long(32)
	r.long(32)
	bl0, bl1 := int(r.bits(4)), int(r.bits(4))
	if bl0 > 13 || bl0 < 6 || bl1 > 13 || bl1 < 6 || bl1 < bl0 {
		return false
	}
	if !r.bit() {
		return false
	}
	d.bs = [2]int{1 << bl0, 1 << bl1}
	d.win = [2][]float32{window(bl0), window(bl1)}
	d.res = make([]float32, d.bs[1]/2*d.ch)
	d.saved = make([]float32, d.bs[1]/4*d.ch)
	d.prev = -1
	d.mdct = [2]*imdct{newIMDCT(d.bs[0] / 2), newIMDCT(d.bs[1] / 2)}
	d.planes = make([][]float32, d.ch)
	for i := range d.planes {
		d.planes[i] = make([]float32, d.bs[1]/2)
	}
	d.chans = make([][]float32, d.ch)
	order := identity[:d.ch]
	if d.ch <= 8 {
		order = channelOrder[d.ch-1][:d.ch]
	}
	for i, c := range order {
		d.chans[c] = d.planes[i]
	}
	d.view = make([][]float32, d.ch)
	return true
}

func vorbisMagic(r *reader) bool {
	for _, c := range []byte("vorbis") {
		if r.bits(8) != uint32(c) {
			return false
		}
	}
	return true
}

// parseSetup reads the setup header after its type byte, as
// vorbis_parse_setup_hdr does.
func (d *Decoder) parseSetup(r *reader) bool {
	if !vorbisMagic(r) {
		return false
	}
	lens := make([]uint8, maxEntries)
	mults := make([]uint16, maxEntries)
	d.books = make([]book, r.bits(8)+1)
	for i := range d.books {
		if !parseBook(r, &d.books[i], lens, mults) {
			return false
		}
	}
	for range r.bits(6) + 1 {
		if r.bits(16) != 0 {
			return false
		}
	}
	return d.parseFloors(r) && d.parseResidues(r) && d.parseMappings(r) && d.parseModes(r) && r.bit()
}

func (d *Decoder) parseFloors(r *reader) bool {
	d.floors = make([]floor, r.bits(6)+1)
	nb := uint32(len(d.books))
	for i := range d.floors {
		f := &d.floors[i]
		f.typ = uint8(r.bits(16))
		switch f.typ {
		case 1:
			f.partitions = int(r.bits(5))
			maxClass := -1
			for j := range f.partitions {
				f.partClass[j] = uint8(r.bits(4))
				maxClass = max(maxClass, int(f.partClass[j]))
			}
			for j := 0; j <= maxClass; j++ {
				f.classDims[j] = uint8(r.bits(3) + 1)
				f.classSubs[j] = uint8(r.bits(2))
				if f.classSubs[j] != 0 {
					f.classBook[j] = uint8(r.bits(8))
					if uint32(f.classBook[j]) >= nb {
						return false
					}
				}
				for k := range 1 << f.classSubs[j] {
					b := int16(r.bits(8)) - 1
					if b != -1 && uint32(b) >= nb {
						return false
					}
					f.subBooks[j][k] = b
				}
			}
			f.mult = int(r.bits(2)) + 1
			n := 2
			for j := range f.partitions {
				n += int(f.classDims[f.partClass[j]])
			}
			f.list = make([]point, n)
			rangeBits := int(r.bits(4))
			if rangeBits == 0 && f.partitions != 0 {
				return false
			}
			if 1<<rangeBits > d.bs[1]/2 {
				return false
			}
			f.list[1].x = uint16(1 << rangeBits)
			k := 2
			for j := range f.partitions {
				for range f.classDims[f.partClass[j]] {
					f.list[k].x = uint16(r.bits(rangeBits))
					k++
				}
			}
			if !sortPoints(f.list) {
				return false
			}
		case 0:
			f.order = int(r.bits(8))
			f.rate = int(r.bits(16))
			f.barkSize = int(r.bits(16))
			if f.order == 0 || f.rate == 0 || f.barkSize == 0 {
				return false
			}
			f.ampBits = int(r.bits(6))
			f.ampOffset = int(r.bits(8))
			f.books = make([]uint8, r.bits(4)+1)
			maxDim := 0
			for j := range f.books {
				b := r.bits(8)
				if b >= nb {
					return false
				}
				f.books[j] = uint8(b)
				maxDim = max(maxDim, d.books[b].dims)
			}
			for bf := range 2 {
				f.barkMap[bf] = barkMap(f, d.bs[bf]/2)
			}
			f.lsp = make([]float32, f.order+1+maxDim)
		default:
			return false
		}
	}
	return true
}

// sortPoints finds each point's neighbours and the order of the points by
// X, as ff_vorbis_ready_floor1_list does; it fails on a repeated X.
func sortPoints(l []point) bool {
	l[0].sort, l[1].sort = 0, 1
	for i := 2; i < len(l); i++ {
		l[i].low, l[i].high, l[i].sort = 0, 1, uint16(i)
		for j := 2; j < i; j++ {
			x := l[j].x
			if x < l[i].x {
				if x > l[l[i].low].x {
					l[i].low = uint16(j)
				}
			} else if x < l[l[i].high].x {
				l[i].high = uint16(j)
			}
		}
	}
	for i := 0; i < len(l)-1; i++ {
		for j := i + 1; j < len(l); j++ {
			if l[i].x == l[j].x {
				return false
			}
			if l[l[i].sort].x > l[l[j].sort].x {
				l[i].sort, l[j].sort = l[j].sort, l[i].sort
			}
		}
	}
	return true
}

// barkMap is create_map's map of a floor 0 for a block of n samples,
// with its sentinel.
func barkMap(f *floor, n int) []int32 {
	m := make([]int32, n+1)
	scale := float64(f.barkSize) / bark(float32(f.rate)/2)
	for i := range n {
		v := int32(math.Floor(float64(bark(float32(f.rate*i)/(2*float32(n))) * scale)))
		if int32(f.barkSize-1) < v {
			v = int32(f.barkSize - 1)
		}
		m[i] = v
	}
	m[n] = -1
	return m
}

// bark is vorbisdec.c's BARK: float constants and products, double
// arctangents and sums.
func bark(x float32) float64 {
	const c1, c2 = float32(13.1), float32(2.24)
	return float64(float64(c1)*math.Atan(float64(0.00074*x))) + float64(float64(c2)*math.Atan(float64(1.85e-8*x*x))) + float64(1e-4*x)
}

func (d *Decoder) parseResidues(r *reader) bool {
	d.residues = make([]residue, r.bits(6)+1)
	nb := uint32(len(d.books))
	for i := range d.residues {
		s := &d.residues[i]
		s.typ = uint16(r.bits(16))
		s.begin = r.bits(24)
		s.end = r.bits(24)
		s.partSize = r.bits(24) + 1
		if s.begin > s.end || (s.end-s.begin)/s.partSize > 65535 {
			return false
		}
		s.classes = int(r.bits(6)) + 1
		s.classBook = uint8(r.bits(8))
		if uint32(s.classBook) >= nb {
			return false
		}
		s.partitions = int((s.end - s.begin) / s.partSize)
		s.classifs = nil
		var cascade [64]uint8
		for j := range s.classes {
			lo := r.bits(3)
			var hi uint32
			if r.bit() {
				hi = r.bits(5)
			}
			cascade[j] = uint8(hi<<3 + lo)
		}
		s.maxPass = 0
		for j := range s.classes {
			for k := range 8 {
				if cascade[j]&(1<<k) == 0 {
					s.books[j][k] = -1
					continue
				}
				b := r.bits(8)
				if b >= nb {
					return false
				}
				s.books[j][k] = int16(b)
				s.maxPass = max(s.maxPass, k)
			}
		}
	}
	return true
}

func (d *Decoder) parseMappings(r *reader) bool {
	d.mappings = make([]mapping, r.bits(6)+1)
	chBits := ilog(uint32(d.ch - 1))
	for i := range d.mappings {
		m := &d.mappings[i]
		if r.bits(16) != 0 {
			return false
		}
		m.submaps = 1
		if r.bit() {
			m.submaps = int(r.bits(4)) + 1
		}
		if r.bit() {
			m.steps = int(r.bits(8)) + 1
			if d.ch < 2 {
				return false
			}
			m.magnitude = make([]uint8, m.steps)
			m.angle = make([]uint8, m.steps)
			for j := range m.steps {
				mg := r.bits(chBits)
				if mg >= uint32(d.ch) {
					return false
				}
				a := r.bits(chBits)
				if a >= uint32(d.ch) {
					return false
				}
				m.magnitude[j], m.angle[j] = uint8(mg), uint8(a)
			}
		}
		if r.bits(2) != 0 {
			return false
		}
		if m.submaps > 1 {
			m.mux = make([]uint8, d.ch)
			for j := range m.mux {
				m.mux[j] = uint8(r.bits(4))
			}
		}
		for j := range m.submaps {
			r.skip(8)
			f := r.bits(8)
			if f >= uint32(len(d.floors)) {
				return false
			}
			s := r.bits(8)
			if s >= uint32(len(d.residues)) {
				return false
			}
			m.floor[j], m.residue[j] = uint8(f), uint8(s)
		}
	}
	return true
}

func (d *Decoder) parseModes(r *reader) bool {
	d.modes = make([]mode, r.bits(6)+1)
	for i := range d.modes {
		m := &d.modes[i]
		m.long = r.bit()
		r.bits(16)
		r.bits(16)
		mp := r.bits(8)
		if mp >= uint32(len(d.mappings)) {
			return false
		}
		m.mapping = uint8(mp)
	}
	return true
}
