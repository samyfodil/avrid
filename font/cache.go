package font

import (
	"crypto/sha256"
	"errors"
	"math"
	"sync"

	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
)

// SubpixelSteps is how many horizontal pen positions within a pixel each glyph
// is rasterized for.
const SubpixelSteps = 4

// Glyph is a cached coverage mask. The mask is W×H bytes in the cache's
// memory; (Left, Top) is its top-left corner relative to the pen on the
// baseline, in whole pixels.
type Glyph struct {
	Mask      pagemem.Ref
	W, H      int16
	Left, Top int16
	LCD       bool // see LCD
	// Color is set for a color glyph, whose mask is W×H premultiplied
	// RGBA pixels drawn as they are, rather than coverage.
	Color bool
}

// Key packs a glyph request: face, glyph, size in 64ths of a pixel, cut
// as the hinter cuts it, and subpixel step. Bit 63 is always clear.
func Key(face int, g uint16, size float32, sub int) uint64 {
	return uint64(uint8(face))<<40 | uint64(g)<<24 | uint64(uint32(size*64)&(1<<22-1))<<2 | uint64(sub&3)
}

// keySize is the size in pixels packed in key k.
func keySize(k uint64) float32 { return float32(k>>2&(1<<22-1)) / 64 }

// MaxBlur is the largest blur radius a glyph is cached with, px.
const MaxBlur = 63.75

// Blurred is the key of glyph k blurred for a CSS shadow of blur radius
// quarters/4 px, at most MaxBlur: with standard deviation quarters/8.
func Blurred(k uint64, quarters int) uint64 {
	return k | uint64(min(max(quarters, 0), 4*MaxBlur))<<48
}

// Silhouette is the key of glyph k's coverage, a color glyph's alpha, in
// which Chrome draws text shadows.
func Silhouette(k uint64) uint64 { return k | 1<<61 }

// Cache rasterizes glyphs once per (face, glyph, size, subpixel step) and keeps
// the masks in a linear memory shared by every page. Safe for concurrent use.
type Cache struct {
	mu sync.Mutex
	// faces[:n] are the faces, written before their index is handed out
	// and never changed after.
	faces   [MaxFaces]*Font
	n       int
	added   map[addedKey]uint8 // the faces Add parsed, by their file's digest and face
	inst    map[string]uint8   // the faces Instance made, by face and location
	kept    int                // the bytes they keep
	mem     *pagemem.Memory
	arena   *pagemem.Arena // glyph masks
	fonts   pagemem.Arena  // the font files of the faces, kept as long as the cache
	scratch *pagemem.Arena // one glyph's outline and coverage, reset per glyph
	blurrer scan.MaskBlur
	images  *pagemem.Arena // one color glyph's image and its mip levels, reset per glyph
	m       map[uint64]Glyph
	// emoji is the system's emoji font's face, -1 if it has none, once
	// emojiOnce has run (see Emoji).
	emoji     int
	emojiOnce sync.Once
	xm        map[xformKey]Glyph
	sm        map[strokeKey]Glyph
	r         Raster
	hinter    Hinter
	filler    scan.Filler
	path      scan.Path
	path2     scan.Path
	stroker   scan.Stroker
	dasher    scan.Dasher
	stroked   scan.Path
	dashed    scan.Path
	// cm are the COLR glyphs ByKeyColor drew in a text color or palette
	// other than the defaults, and uses what each COLR glyph paints with.
	cm     map[colrKey]Glyph
	uses   map[uint32]uint8
	colrCv colrCanvas
	colrB  colrBounds
	pals   [][][4]uint8 // the palettes Palette resolved, by handle-1
	palIDs map[string]uint32
	palBuf [][4]uint8
	// builtin, set by NewBuiltinCache, holds the built-in faces.
	builtin *builtins
	cjk     [2]int           // see SetCJK
	sibling map[[2]int]uint8 // the faces CollectionFace added
}

// colrKey is a COLR glyph's key with the text color and palette handle
// it is drawn in.
type colrKey struct {
	k   uint64
	fg  uint32
	pal uint32
}

// DefaultFG is the text color a COLR glyph is drawn in by ByKey: opaque
// black, RGBA with r in the low byte.
const DefaultFG = 0xff000000

// ByKeyColor is ByKey for a glyph drawn in text color fg (RGBA, r in the
// low byte) and palette handle pal: a COLR glyph that paints with them
// is drawn in them, as Skia draws one in its paint's color and its
// typeface's palette.
func (c *Cache) ByKeyColor(k uint64, fg, pal uint32) Glyph {
	c.mu.Lock()
	defer c.mu.Unlock()
	f, g := c.face(int(uint8(k>>40))), uint16(k>>24)
	if f == nil || f.colr == nil || k>>48&0xff != 0 || k>>61&1 != 0 {
		return c.get(k)
	}
	if c.uses == nil {
		c.uses = map[uint32]uint8{}
	}
	uk := uint32(uint8(k>>40))<<16 | uint32(g)
	u, ok := c.uses[uk]
	if !ok {
		u = f.colrUses(g)
		c.uses[uk] = u
	}
	if u&usesFG == 0 {
		fg = DefaultFG
	}
	if u&usesPalette == 0 {
		pal = 0
	}
	if fg == DefaultFG && pal == 0 {
		return c.get(k)
	}
	ck := colrKey{k, fg, pal}
	if gl, ok := c.cm[ck]; ok {
		return gl
	}
	if c.cm == nil {
		c.cm = map[colrKey]Glyph{}
	}
	gl, _ := c.colorGlyph(f, g, keySize(k), float32(k&3)/SubpixelSteps, rgba(fg), c.palette(f, pal))
	c.cm[ck] = gl
	return gl
}

func rgba(c uint32) [4]uint8 {
	return [4]uint8{uint8(c), uint8(c >> 8), uint8(c >> 16), uint8(c >> 24)}
}

// MaxFaces is how many faces a Cache holds, built-in and added, and
// MaxAdded how many bytes of font data the added ones may keep.
const (
	MaxFaces = 256
	MaxAdded = 256 << 20
)

func NewCache(faces []*Font, maxBytes int) (*Cache, error) {
	if len(faces) > MaxFaces {
		return nil, errors.New("font: too many faces")
	}
	mem, err := pagemem.New(maxBytes)
	if err != nil {
		return nil, err
	}
	c := &Cache{mem: mem, arena: pagemem.NewArena(mem), scratch: pagemem.NewArena(mem), images: pagemem.NewArena(mem), m: map[uint64]Glyph{},
		added: map[addedKey]uint8{}}
	c.fonts.Init(mem)
	for i, f := range faces {
		if c.faces[i], err = c.keep(f); err != nil {
			return nil, err
		}
	}
	c.n = len(faces)
	return c, nil
}

// NewBuiltinCache is NewCache for the built-in faces, as Builtin indexes
// them, each decompressed the first time it is asked for: most pages
// draw in few of them.
func NewBuiltinCache(maxBytes int) (*Cache, error) {
	c, err := NewCache(nil, maxBytes)
	if err != nil {
		return nil, err
	}
	mem, err := pagemem.New(builtinBytes)
	if err != nil {
		c.mem.Close()
		return nil, err
	}
	c.builtin = &builtins{mem: mem, arena: pagemem.NewArena(mem)}
	c.n = len(c.builtin.once)
	return c, nil
}

// keep is f parsed again from a copy of its font file in the cache's memory, where the file lives as
// long as the cache, outside the Go heap: the Go collector would pace itself by megabytes of fonts
// as by memory that turns to garbage, keeping its heap at a multiple of them.
func (c *Cache) keep(f *Font) (*Font, error) {
	n := uint32(len(f.data))
	b := c.mem.Slice(c.fonts.AllocUninit(n, 8), n)
	copy(b, f.data)
	k, err := ParseFace(b, f.face)
	if err != nil {
		return nil, err
	}
	k.hintNormal = f.hintNormal
	return k, nil
}

// addedKey names a face Add parsed by the SHA-256 digest of its file and its index in it, so that a
// file added again is known without the cache keeping the file.
type addedKey struct {
	sum  [sha256.Size]byte
	face int
}

// ErrFull is Add's error once the cache holds MaxFaces faces or MaxAdded
// bytes of added ones.
var ErrFull = errors.New("font: no room for another face")

// Add parses font file b, a web font, and returns its face. A file added
// before gets the face it got then: faces are kept for the life of the
// cache.
func (c *Cache) Add(b []byte) (uint8, error) { return c.AddFace(b, 0) }

// AddFace is Add for face i of font collection b.
func (c *Cache) AddFace(b []byte, i int) (uint8, error) {
	h := addedKey{sha256.Sum256(b), i}
	c.mu.Lock()
	defer c.mu.Unlock()
	if k, ok := c.added[h]; ok {
		return k, nil
	}
	if c.n == MaxFaces || c.kept+len(b) > MaxAdded {
		return 0, ErrFull
	}
	f, err := ParseFace(b, i)
	if err != nil {
		return 0, err
	}
	if c.kept+f.size > MaxAdded {
		return 0, ErrFull
	}
	if f, err = c.keep(f); err != nil {
		return 0, err
	}
	f.hintNormal = true
	c.kept += f.size
	k := uint8(c.n)
	c.faces[k] = f
	c.n++
	c.added[h] = k
	return k, nil
}

// addMapped adds face i of the system font file b, which mapFile mapped
// for the life of the process: the cache neither copies it into its
// memory nor counts it in MaxAdded.
func (c *Cache) addMapped(b []byte, i int) (uint8, error) {
	f, err := parseFace(b, i, maxMapped, false)
	if err != nil {
		return 0, err
	}
	f.hintNormal = true
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.n == MaxFaces {
		return 0, ErrFull
	}
	k := uint8(c.n)
	c.faces[k] = f
	c.n++
	return k, nil
}

// Instance is face k at the variation location vs, as Font.Vary puts it:
// k itself at k's default location, else a face added the first time the
// location is asked for and kept, as Add's are, for the life of the cache.
func (c *Cache) Instance(k uint8, vs []Variation) (uint8, error) {
	f := c.face(int(k))
	v := f.Vary(vs)
	if v == f {
		return k, nil
	}
	key := make([]byte, 1, 1+2*len(v.coords))
	key[0] = k
	for _, x := range v.coords {
		key = append(key, byte(x), byte(x>>8))
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if i, ok := c.inst[string(key)]; ok {
		return i, nil
	}
	if c.n == MaxFaces {
		return 0, ErrFull
	}
	if c.inst == nil {
		c.inst = map[string]uint8{}
	}
	i := uint8(c.n)
	c.faces[i] = v
	c.n++
	c.inst[string(key)] = i
	return i, nil
}

func (c *Cache) Memory() *pagemem.Memory { return c.mem }
func (c *Cache) Face(i int) *Font        { return c.face(i) }

// face is face i, decompressed first if it is a built-in face not yet
// asked for.
func (c *Cache) face(i int) *Font {
	if b := c.builtin; b != nil && i < len(b.once) {
		b.once[i].Do(func() { c.faces[i] = b.load(i) })
	}
	return c.faces[i]
}

// Glyph returns the mask for glyph g of face at size px, positioned for a pen
// whose fractional x is sub/SubpixelSteps.
func (c *Cache) Glyph(face int, g uint16, size float32, sub int) Glyph {
	return c.ByKey(Key(face, g, size, sub))
}

// ByKey is Glyph for a request packed by Key, or by Blurred.
func (c *Cache) ByKey(k uint64) Glyph {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.get(k)
}

func (c *Cache) get(k uint64) Glyph {
	if gl, ok := c.m[k]; ok {
		return gl
	}
	var gl Glyph
	f, g := c.face(int(uint8(k>>40))), uint16(k>>24)
	if k>>61&1 != 0 {
		gl = c.alpha(c.get(k &^ (1 << 61)))
	} else if q := uint8(k >> 48); q != 0 {
		gl = c.alpha(c.get(k &^ (0xff << 48)))
		if keySize(k) > MaxLCDSize {
			gl = c.lcdGray(gl)
		} else {
			gl = c.lcdAlpha(gl)
		}
		gl = c.blur(gl, float64(q)/8)
	} else if bm, ok := c.colorGlyph(f, g, keySize(k), float32(k&3)/SubpixelSteps, rgba(DefaultFG), c.palette(f, 0)); ok {
		gl = bm
	} else if k>>58&1 != 0 {
		gl = c.renderLCD(f, g, keySize(k), float32(k&3)/SubpixelSteps, synthOf(k))
	} else {
		gl = c.render(f, g, keySize(k), float32(k&3)/SubpixelSteps, synthOf(k))
	}
	c.m[k] = gl
	return gl
}

// blur is g's mask blurred as Skia's mask filter blurs a glyph for a
// shadow: by SkMaskBlurFilter with standard deviation sigma, grown by its
// border on every side.
func (c *Cache) blur(g Glyph, sigma float64) Glyph {
	pad := scan.BlurBorder(sigma)
	if g.W == 0 || pad < 0 {
		return g
	}
	w, h := int(g.W)+2*pad, int(g.H)+2*pad
	if w > maxGlyphSide || h > maxGlyphSide || w*h > maxGlyphArea {
		return Glyph{}
	}
	ref := c.arena.Alloc(uint32(w*h), 16)
	c.blurrer.Blur(sigma, c.mem.Slice(g.Mask, uint32(int(g.W)*int(g.H))), int(g.W), int(g.H), c.mem.Slice(ref, uint32(w*h)))
	return Glyph{Mask: ref, W: int16(w), H: int16(h), Left: g.Left - int16(pad), Top: g.Top - int16(pad)}
}

// PathBounds is glyph g of face at size px as Skia bounds a glyph too big
// for its glyph cache: the control box of its unhinted outline at 64px,
// in 26.6 as FreeType scales it, rounded out to whole pixels and scaled to
// px; y grows down.
func (c *Cache) PathBounds(face int, g uint16, px float32) (l, t, r, b float32, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f := c.face(int(uint8(face)))
	if f == nil || f.UnitsPerEm <= 0 {
		return 0, 0, 0, 0, false
	}
	c.scratch.Reset()
	o := NewOutliner(c.scratch)
	f.Outline(g, &o)
	segs := o.Segs.Slice()
	if len(segs) == 0 {
		return 0, 0, 0, 0, false
	}
	upem := int64(f.UnitsPerEm)
	scale := (canonicalSize*64<<16 + upem/2) / upem
	at := func(v float32) int64 { return ftMulFix(int64(math.Round(float64(v))), scale) }
	x0, y0 := int64(math.MaxInt64), int64(math.MaxInt64)
	x1, y1 := int64(math.MinInt64), int64(math.MinInt64)
	for i := range segs {
		sg := &segs[i]
		pts := [4]Point{sg.P0, sg.P1, sg.P0, sg.P0}
		if sg.Quad || sg.Cubic {
			pts[2] = sg.C
		}
		if sg.Cubic {
			pts[3] = sg.C2
		}
		for _, p := range pts {
			x, y := at(p.X), at(p.Y)
			x0, x1 = min(x0, x), max(x1, x)
			y0, y1 = min(y0, y), max(y1, y)
		}
	}
	k := px / canonicalSize
	floor := func(v int64) float32 { return float32(v >> 6) }
	ceil := func(v int64) float32 { return float32((v + 63) >> 6) }
	return mul(floor(x0), k), mul(-ceil(y1), k), mul(ceil(x1), k), mul(-floor(y0), k), true
}

// canonicalSize is the size Skia measures glyphs it draws as paths at.
const canonicalSize = 64

// ftMulFix matches FreeType's FT_MulFix: a times 16.16 b, rounded.
func ftMulFix(a, b int64) int64 {
	neg := (a < 0) != (b < 0)
	a, b = max(a, -a), max(b, -b)
	c := (a*b + 0x8000) >> 16
	if neg {
		return -c
	}
	return c
}

// Limits on one glyph's raster: its mask in pixels, and the sum of its
// segments' bounding box sides in pixels, which bounds the rasterizer's work.
const (
	maxGlyphSide  = 4096
	maxGlyphArea  = 4 << 20
	maxRasterWork = 1 << 24
)

func (c *Cache) render(f *Font, g uint16, size, dx float32, syn int) Glyph {
	c.scratch.Reset()
	o := NewOutliner(c.scratch)
	if syn&SynthItalic != 0 {
		o.Skew = synthSkew
	}
	if syn&SynthBold != 0 {
		o.Bold, o.Even = boldStrength(f, size, syn), syn&SynthWeb != 0
	}
	f.Outline(g, &o)
	segs := o.Segs.Slice()
	if len(segs) == 0 {
		return Glyph{}
	}
	s := size / f.UnitsPerEm
	tr := func(p Point) Point { return Point{mul(p.X, s) + dx, -p.Y * s} }
	minX, minY := float32(math.Inf(1)), float32(math.Inf(1))
	maxX, maxY := float32(math.Inf(-1)), float32(math.Inf(-1))
	var work float32
	for i := range segs {
		sg := &segs[i]
		sg.P0, sg.C, sg.C2, sg.P1 = tr(sg.P0), tr(sg.C), tr(sg.C2), tr(sg.P1)
		ctl, ctl2 := sg.P0, sg.P0
		if sg.Quad || sg.Cubic {
			ctl = sg.C
		}
		if sg.Cubic {
			ctl2 = sg.C2
		}
		work += max(sg.P0.X, ctl.X, ctl2.X, sg.P1.X) - min(sg.P0.X, ctl.X, ctl2.X, sg.P1.X) +
			max(sg.P0.Y, ctl.Y, ctl2.Y, sg.P1.Y) - min(sg.P0.Y, ctl.Y, ctl2.Y, sg.P1.Y)
		for _, p := range [4]Point{sg.P0, ctl, ctl2, sg.P1} {
			minX, maxX = min(minX, p.X), max(maxX, p.X)
			minY, maxY = min(minY, p.Y), max(maxY, p.Y)
		}
	}
	// Also rejects NaN, which fails every comparison.
	if !(minX >= math.MinInt16 && minY >= math.MinInt16 && maxX <= math.MaxInt16-2 && maxY <= math.MaxInt16 && work <= maxRasterWork) {
		return Glyph{}
	}
	ox, oy := int(math.Floor(float64(minX))), int(math.Floor(float64(minY)))
	w := int(math.Ceil(float64(maxX))) - ox + 2
	h := int(math.Ceil(float64(maxY))) - oy
	if w <= 2 || h <= 0 || w > maxGlyphSide || h > maxGlyphSide || w*h > maxGlyphArea {
		return Glyph{}
	}
	acc := pagemem.MakeVec[float32](c.scratch, w*h)
	c.r.Reset(acc.Slice(), w, h)
	off := Point{float32(ox), float32(oy)}
	sub := func(p Point) Point { return Point{p.X - off.X, p.Y - off.Y} }
	for _, sg := range segs {
		switch {
		case sg.Quad:
			c.r.Quad(sub(sg.P0), sub(sg.C), sub(sg.P1))
		case sg.Cubic:
			c.r.Cubic(sub(sg.P0), sub(sg.C), sub(sg.C2), sub(sg.P1))
		default:
			c.r.Line(sub(sg.P0), sub(sg.P1))
		}
	}
	ref := c.arena.Alloc(uint32(w*h), 16)
	c.r.Mask(c.mem.Slice(ref, uint32(w*h)))
	return Glyph{Mask: ref, W: int16(w), H: int16(h), Left: int16(ox), Top: int16(oy)}
}
