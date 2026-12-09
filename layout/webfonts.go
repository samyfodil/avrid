package layout

import (
	"math"
	"sync"
	"unsafe"

	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/style"
)

// WebFonts are a page's web font families, by their index in style.Env's
// Families, and the faces each draws text in for each font asked of it.
// Safe for concurrent use.
type WebFonts struct {
	fc       *font.Cache
	families []WebFamily
	opsz     []bool // the family has a face with an optical size axis
	mu       sync.Mutex
	m        map[webRequest][]WebFace
	// loaded is set once Load loads a face.
	loaded bool
}

// WebFamily is the @font-face rules of a family that loaded, in the order
// they are declared.
type WebFamily []WebRule

// WebRule is an @font-face rule: the weights, style and widths, percent,
// its descriptors give, and its face. SAuto is set where its width
// descriptor is auto: it is matched as normal width and drawn at any
// width its font has. WAuto is set where its weight descriptor is auto:
// its weights are normal until its font is loaded, then those its font
// has, as Blink's are. Load, where set, loads its face, Face then unset:
// as Blink's CSSFontFace, a face is fetched once text that needs it is
// laid out in its family, Faces giving it as Pending until then.
type WebRule struct {
	Lo, Hi   uint16
	Italic   bool
	SLo, SHi float32
	SAuto    bool
	WAuto    bool
	WebFace
	Load   func() (uint8, bool)
	failed bool
}

type webRequest struct {
	family  int
	weight  uint16
	italic  bool
	stretch float32
	size    float32
	vs      string // the variation settings' bytes
}

// NewWebFonts are families, whose faces are in fc.
func NewWebFonts(fc *font.Cache, families []WebFamily) *WebFonts {
	w := &WebFonts{fc: fc, families: families, opsz: make([]bool, len(families)), m: map[webRequest][]WebFace{}}
	for i, fam := range families {
		for j := range fam {
			if r := &fam[j]; r.Load == nil {
				w.setOpsz(i, r.Face)
				r.FontWeights(fc)
			}
		}
	}
	return w
}

// FontWeights sets the weights of r, whose font is loaded, to those of
// its font's wght axis, if its weight descriptor is auto and it has one.
func (r *WebRule) FontWeights(fc *font.Cache) {
	if !r.WAuto {
		return
	}
	for _, x := range fc.Face(int(r.Face)).Axes() {
		if x.Tag == "wght" {
			r.Lo, r.Hi = uint16(max(x.Min, 1)), uint16(min(x.Max, 1000))
		}
	}
}

func (w *WebFonts) setOpsz(family int, face uint8) {
	for _, a := range w.fc.Face(int(face)).Axes() {
		w.opsz[family] = w.opsz[family] || a.Tag == "opsz"
	}
}

// Load loads the font of f, a Pending face Faces gave, if it is not
// loaded; Faces gives its face from then on, or leaves it out if it
// failed to load.
func (w *WebFonts) Load(f WebFace) {
	w.mu.Lock()
	defer w.mu.Unlock()
	r := &w.families[f.family][f.rule]
	if r.Load == nil {
		return
	}
	face, ok := r.Load()
	r.Load, r.Face, r.failed = nil, face, !ok
	if ok {
		w.setOpsz(int(f.family), face)
		r.FontWeights(w.fc)
		w.loaded = true
	}
	clear(w.m)
}

// Loaded reports whether Load loaded a face.
func (w *WebFonts) Loaded() bool {
	if w == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.loaded
}

// Len is the number of families.
func (w *WebFonts) Len() int {
	if w == nil {
		return 0
	}
	return len(w.families)
}

// Faces are the faces family draws text of weight, style italic and
// width stretch, percent, at size px in, with font-variation-settings
// set, in the order they are tried. As Blink's CSSSegmentedFontFace,
// they are those of the rules whose descriptors CSS Fonts' font matching
// picks, the last declared first. A variable face is put at the weight
// and width asked for, within its rule's, and at the optical size of
// size, then at the values set gives its axes, as FontCustomPlatformData
// does, and is made bold or slanted where its rule is not and the font
// asked for is.
func (w *WebFonts) Faces(family int, weight uint16, italic bool, stretch float32, set []style.FontVariation, size float32) []WebFace {
	stretch = selectionValue(stretch)
	q := webRequest{family: family, weight: weight, italic: italic, stretch: stretch}
	if w.opsz[family] {
		q.size = size
	}
	if len(set) > 0 {
		q.vs = string(unsafe.Slice((*byte)(unsafe.Pointer(&set[0])), len(set)*int(unsafe.Sizeof(set[0]))))
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if f, ok := w.m[q]; ok {
		return f
	}
	fam := w.families[family]
	b := match(fam, weight, italic, stretch)
	var faces []WebFace
	for i := len(fam) - 1; i >= 0; i-- {
		r := fam[i]
		if r.Lo != b.Lo || r.Hi != b.Hi || r.Italic != b.Italic || r.SLo != b.SLo || r.SHi != b.SHi || r.failed {
			continue
		}
		f := r.WebFace
		f.family, f.rule, f.Pending = uint8(family), uint16(i), r.Load != nil
		if !f.Pending {
			wdth := stretch
			if !r.SAuto {
				wdth = min(max(wdth, r.SLo), r.SHi)
			}
			vs := make([]font.Variation, 0, 3+len(set))
			vs = append(vs, font.Variation{Tag: "wght", Value: float32(min(max(weight, r.Lo), r.Hi))},
				font.Variation{Tag: "wdth", Value: wdth}, font.Variation{Tag: "opsz", Value: size})
			for _, v := range set {
				vs = append(vs, font.Variation{Tag: string([]byte{byte(v.Tag >> 24), byte(v.Tag >> 16), byte(v.Tag >> 8), byte(v.Tag)}), Value: v.Value})
			}
			if k, err := w.fc.Instance(f.Face, vs); err == nil {
				f.Face = k
			}
		}
		f.Syn |= font.SynthWeb
		if weight >= 600 && r.Hi < 600 {
			f.Syn |= font.SynthBold
		}
		if italic && !r.Italic {
			f.Syn |= font.SynthItalic
		}
		faces = append(faces, f)
	}
	w.m[q] = faces
	return faces
}

// Primary is family's first face that draws a space, at its default
// location, for text of normal weight and style, if one is loaded.
func (w *WebFonts) Primary(family int) (uint8, bool) {
	fam := w.families[family]
	b := match(fam, 400, false, 100)
	var faces []WebFace
	for i := len(fam) - 1; i >= 0; i-- {
		if r := fam[i]; r.Lo == b.Lo && r.Hi == b.Hi && r.Italic == b.Italic && r.Load == nil && !r.failed {
			faces = append(faces, r.WebFace)
		}
	}
	if len(faces) == 0 {
		return 0, false
	}
	return PrimaryFace(faces).Face, true
}

// Segment is the indices of the rules of fam whose descriptors CSS Fonts'
// font matching picks for text of weight, style italic and width stretch,
// percent, as Blink's CSSSegmentedFontFace groups them, in the order they
// are declared.
func Segment(fam WebFamily, weight uint16, italic bool, stretch float32) []int {
	if len(fam) == 0 {
		return nil
	}
	b := match(fam, weight, italic, selectionValue(stretch))
	var out []int
	for i, r := range fam {
		if r.Lo == b.Lo && r.Hi == b.Hi && r.Italic == b.Italic && r.SLo == b.SLo && r.SHi == b.SHi {
			out = append(out, i)
		}
	}
	return out
}

// match is the rule of fam CSS Fonts' font matching algorithm picks for
// text of weight, style italic and width stretch, the last declared of
// those it ranks alike: those whose widths are nearest stretch, as
// Blink's FontSelectionAlgorithm ranks them first, of those, those of the
// style asked for if there are any, and of them, those whose weights
// include weight, else those nearest it in the direction the algorithm
// searches first.
func match(fam WebFamily, weight uint16, italic bool, stretch float32) WebRule {
	sTier, sDist := 3, float32(0)
	for _, r := range fam {
		if t, d := stretchDistance(r, stretch); t < sTier || t == sTier && d < sDist {
			sTier, sDist = t, d
		}
	}
	wide := func(r WebRule) bool {
		t, d := stretchDistance(r, stretch)
		return t == sTier && d == sDist
	}
	styled := false
	for _, r := range fam {
		styled = styled || wide(r) && r.Italic == italic
	}
	best, bestTier, bestDist := -1, 0, 0
	for i, r := range fam {
		if !wide(r) || styled && r.Italic != italic {
			continue
		}
		tier, dist := weightDistance(r.Lo, r.Hi, int(weight))
		if best < 0 || tier < bestTier || tier == bestTier && dist <= bestDist {
			best, bestTier, bestDist = i, tier, dist
		}
	}
	return fam[best]
}

// weightDistance ranks the weights lo to hi for a font of weight w, as
// CSS Fonts 4 §5.2 orders them: lower tiers first, then nearer.
// stretchDistance ranks rule r's widths for width s as Blink's
// FontSelectionAlgorithm::StretchDistance does: those that include it,
// then those on the side away from normal width it is, nearest first,
// then those on the other side, nearest first. A rule whose width
// descriptor is auto is normal width.
func stretchDistance(r WebRule, s float32) (tier int, dist float32) {
	lo, hi := r.SLo, r.SHi
	if r.SAuto {
		lo, hi = 100, 100
	}
	switch {
	case lo <= s && s <= hi:
		return 0, 0
	case s > 100:
		if lo > s {
			return 1, lo - s
		}
		return 2, s - hi
	default:
		if hi < s {
			return 1, s - hi
		}
		return 2, lo - s
	}
}

// selectionValue is width v, percent, as Blink's FontSelectionValue holds
// it: in quarters, truncated, within an int16's.
func selectionValue(v float32) float32 {
	return float32(int16(max(-32768, min(32767, math.Trunc(float64(v)*4))))) / 4
}

func weightDistance(lo, hi uint16, w int) (tier, dist int) {
	l, h := int(lo), int(hi)
	switch {
	case l <= w && w <= h:
		return 0, 0
	case w >= 400 && w <= 500:
		if l > w && l <= 500 {
			return 1, l - w
		}
		if h < w {
			return 2, w - h
		}
		return 3, l - w
	case w < 400:
		if h < w {
			return 1, w - h
		}
		return 2, l - w
	default:
		if l > w {
			return 1, l - w
		}
		return 2, w - h
	}
}
