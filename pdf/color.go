package pdf

import "math"

// A colorSpace turns a color's components into RGB (§8.6).
type colorSpace struct {
	kind  byte // 'g' gray, 'r' RGB, 'k' CMYK, 'l' Lab, 'i' indexed, 's' separation or DeviceN, 'p' pattern
	n     int  // components
	base  *colorSpace
	hival int
	table []byte
	fn    *function
	wp    [3]float64 // Lab or CalRGB white point
	rng   [4]float64 // Lab a*, b* ranges
	// CalRGB's Gamma and Matrix, nil when absent, and the matrix from
	// XYZ to linear sRGB for its white point.
	gamma, calMatrix []float64
	toLinear         mat3
}

var (
	csGray = &colorSpace{kind: 'g', n: 1}
	csRGB  = &colorSpace{kind: 'r', n: 3}
	csCMYK = &colorSpace{kind: 'k', n: 4}
)

// colorSpace is the color space o names, in resources res.
func (d *Document) colorSpace(o Object, res Dict, depth int) *colorSpace {
	if depth > 8 {
		return csGray
	}
	o = d.resolve(o)
	if n, ok := o.(Name); ok {
		cs, _ := d.resolve(res["ColorSpace"]).(Dict)
		// A device space named in content is replaced by the resources'
		// default for it (§8.6.5.6), looked up without resources as
		// CPDF_DocPageData::GetColorSpaceInternal does.
		var def Name
		switch n {
		case "DeviceGray", "G":
			def = "DefaultGray"
		case "DeviceRGB", "RGB":
			def = "DefaultRGB"
		case "DeviceCMYK", "CMYK":
			def = "DefaultCMYK"
		case "CalGray":
			return csGray
		case "CalRGB":
			return csRGB
		case "Pattern":
			return &colorSpace{kind: 'p', n: 1}
		}
		if v, ok := cs[def]; ok && def != "" {
			return d.colorSpace(v, nil, depth+1)
		}
		switch def {
		case "DefaultGray":
			return csGray
		case "DefaultRGB":
			return csRGB
		case "DefaultCMYK":
			return csCMYK
		}
		// A name of the page's ColorSpace resources.
		if v, ok := cs[n]; ok {
			return d.colorSpace(v, res, depth+1)
		}
		return csGray
	}
	a, ok := o.(Array)
	if !ok || len(a) == 0 {
		return csGray
	}
	name, _ := d.resolve(a[0]).(Name)
	switch name {
	case "DeviceGray", "CalGray", "G":
		return csGray
	case "DeviceRGB", "RGB":
		return csRGB
	case "CalRGB":
		// CPDF_CalRGB::v_Load: a space without a proper white point does
		// not load.
		var p Dict
		if len(a) > 1 {
			p, _ = d.resolve(a[1]).(Dict)
		}
		wp := d.nums(p["WhitePoint"])
		if len(wp) != 3 || !(wp[0] > 0 && wp[1] == 1 && wp[2] > 0) {
			return csRGB
		}
		cs := &colorSpace{kind: 'c', n: 3, wp: [3]float64{wp[0], wp[1], wp[2]}}
		fill := func(k Name, n int) []float64 {
			arr, ok := d.resolve(p[k]).(Array)
			if !ok {
				return nil
			}
			v := make([]float64, n)
			for i := range min(n, len(arr)) {
				v[i], _ = num(d.resolve(arr[i]))
			}
			return v
		}
		cs.gamma, cs.calMatrix = fill("Gamma", 3), fill("Matrix", 9)
		cs.toLinear = linearFromXYZ(cs.wp)
		return cs
	case "DeviceCMYK", "CMYK":
		return csCMYK
	case "ICCBased":
		// The profile is not applied: its alternate, or the device space
		// of its number of components, stands in (§8.6.5.5).
		if len(a) > 1 {
			if s, ok := d.resolve(a[1]).(*Stream); ok {
				if alt, ok := s.Dict["Alternate"]; ok {
					return d.colorSpace(alt, res, depth+1)
				}
				switch n, _ := num(d.resolve(s.Dict["N"])); n {
				case 1:
					return csGray
				case 4:
					return csCMYK
				}
			}
		}
		return csRGB
	case "Lab":
		cs := &colorSpace{kind: 'l', n: 3, wp: [3]float64{0.9505, 1, 1.089}, rng: [4]float64{-100, 100, -100, 100}}
		if len(a) > 1 {
			if p, ok := d.resolve(a[1]).(Dict); ok {
				if w, ok := d.resolve(p["WhitePoint"]).(Array); ok && len(w) == 3 {
					for i := range 3 {
						cs.wp[i], _ = num(d.resolve(w[i]))
					}
				}
				if r, ok := d.resolve(p["Range"]).(Array); ok && len(r) == 4 {
					for i := range 4 {
						cs.rng[i], _ = num(d.resolve(r[i]))
					}
				}
			}
		}
		return cs
	case "Indexed", "I":
		if len(a) < 4 {
			return csGray
		}
		cs := &colorSpace{kind: 'i', n: 1, base: d.colorSpace(a[1], res, depth+1)}
		h, _ := num(d.resolve(a[2]))
		cs.hival = max(0, min(255, int(h)))
		switch t := d.resolve(a[3]).(type) {
		case String:
			cs.table = t
		case *Stream:
			cs.table, _ = d.decode(t)
		}
		return cs
	case "Separation", "DeviceN":
		if len(a) < 4 {
			return csGray
		}
		n := 1
		if name == "DeviceN" {
			names, _ := d.resolve(a[1]).(Array)
			n = max(1, min(32, len(names)))
		}
		cs := &colorSpace{kind: 's', n: n, base: d.colorSpace(a[2], res, depth+1), fn: d.function(a[3], 0)}
		// A separation named None draws nothing; All is every colorant,
		// drawn as black, as Acrobat and PDFium show it.
		if s, _ := d.resolve(a[1]).(Name); s == "All" && name == "Separation" {
			cs.base, cs.fn = csGray, &function{kind: 'n'}
		}
		return cs
	case "Pattern":
		cs := &colorSpace{kind: 'p', n: 1}
		if len(a) > 1 {
			cs.base = d.colorSpace(a[1], res, depth+1)
		}
		return cs
	}
	return csGray
}

// initial is the initial color of a color space (§8.6.5–8.6.6).
func (cs *colorSpace) initial() []float64 {
	switch cs.kind {
	case 'k':
		return []float64{0, 0, 0, 1}
	case 'r', 'l':
		return []float64{0, 0, 0}
	case 's':
		v := make([]float64, cs.n)
		for i := range v {
			v[i] = 1
		}
		return v
	}
	return []float64{0}
}

func clamp01(v float64) float64 {
	if !(v > 0) {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// rgb is the color of components v, each 0 to 1.
func (cs *colorSpace) rgb(v []float64) (r, g, b float64) {
	at := func(i int) float64 {
		if i < len(v) {
			return v[i]
		}
		return 0
	}
	switch cs.kind {
	case 'g':
		x := clamp01(at(0))
		return x, x, x
	case 'r':
		return clamp01(at(0)), clamp01(at(1)), clamp01(at(2))
	case 'k':
		return adobeCMYKf(clamp01(at(0)), clamp01(at(1)), clamp01(at(2)), clamp01(at(3)))
	case 'l':
		return labRGB(at(0), at(1), at(2))
	case 'c':
		return cs.calRGB([3]float64{at(0), at(1), at(2)})
	case 'i':
		return cs.indexRGB(max(0, min(cs.hival, int(at(0)))))
	case 's':
		if cs.fn == nil || cs.base == nil {
			x := 1 - clamp01(at(0))
			return x, x, x
		}
		sc := fnScratches.Get().(*fnScratch)
		sc.out = cs.fn.evalTo(sc.out[:0], v, sc)
		r, g, b = cs.base.rgb(sc.out)
		fnScratches.Put(sc)
		return r, g, b
	}
	return 0, 0, 0
}

// indexRGB is the color of an Indexed space's entry i, black past its
// table.
func (cs *colorSpace) indexRGB(i int) (r, g, b float64) {
	n := cs.base.n
	var buf [32]float64
	if (i+1)*n > len(cs.table) || n > len(buf) {
		return 0, 0, 0
	}
	comp := buf[:n]
	for k := range n {
		comp[k] = float64(cs.table[i*n+k]) / 255
	}
	if cs.base.kind == 'l' {
		comp[0] *= 100
		comp[1] = cs.base.rng[0] + comp[1]*(cs.base.rng[1]-cs.base.rng[0])
		comp[2] = cs.base.rng[2] + comp[2]*(cs.base.rng[3]-cs.base.rng[2])
	}
	return cs.base.rgb(comp)
}

// rgba packs r, g, b and alpha a, 0 to 1, as canvas colors are: red in the
// low byte.
func rgba(r, g, b, a float64) uint32 {
	q := func(v float64) uint32 { return uint32(clamp01(v)*255 + 0.5) }
	return q(r) | q(g)<<8 | q(b)<<16 | q(a)<<24
}

// transfer is the table of a TR or TR2 entry, one function or three for
// red, green and blue, sampled at 256 levels as
// CPDF_DocRenderData::CreateTransferFunc samples it; nil for a name,
// for functions it cannot load, or for the identity.
func (d *Document) transfer(o Object) *[3][256]byte {
	o = d.resolve(o)
	var fns [3]*function
	if a, ok := o.(Array); ok {
		if len(a) < 3 {
			return nil
		}
		for i := range fns {
			if fns[i] = d.function(a[i], 0); fns[i] == nil {
				return nil
			}
		}
	} else {
		switch o.(type) {
		case Dict, *Stream:
		default:
			return nil
		}
		if fns[0] = d.function(o, 0); fns[0] == nil {
			return nil
		}
		fns[1], fns[2] = fns[0], fns[0]
	}
	var t [3][256]byte
	identity := true
	for i := range fns {
		for v := range 256 {
			out := fns[i].eval([]float64{float64(float32(v) / 255)})
			o := 0.0
			if len(out) > 0 {
				o = out[0]
			}
			t[i][v] = byte(min(max(math.Round(float64(float32(o)*255)), 0), 255))
			identity = identity && int(t[i][v]) == v
		}
	}
	if identity {
		return nil
	}
	return &t
}
