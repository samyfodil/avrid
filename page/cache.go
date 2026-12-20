package page

import (
	"errors"
	"strings"
	"unsafe"

	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/internal/mono"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
)

// resCache is what a live page fetched, by URL, so that rendering it again
// fetches and decodes nothing twice: a hash table in page memory, which
// keeps the Go heap the page takes the same however much it loads.
type resCache struct {
	a       *pagemem.Arena
	entries pagemem.Vec[resEntry]
	n       int
	// pending is set when the last load was answered ErrPending.
	pending bool
	// waiting has bit 1<<k set when a load of Kind k was answered
	// ErrPending since Refresh last took it.
	waiting uint16
	// timed is the resources fetched since TakeTimed last took them.
	timed []Timed
	// sources are the URLs the images decoded were fetched from.
	sources map[pagemem.Ref]fetchedImage
	// anims are the animated images decoded, and vers numbers the
	// versions of their records.
	anims []animImage
	vers  uint32
}

// fetchedImage is the URL an image was fetched from, its size in bytes,
// and when its fetch ended.
type fetchedImage struct {
	url string
	n   uint32
	end int64
}

// resEntry is a URL's bytes, or that fetching it failed, and its image
// once decoded: a layout.Image record, or 0 if it is not one.
type resEntry struct {
	hash                     uint64
	data                     pagemem.Ref
	n                        uint32
	image                    pagemem.Ref
	fetched, failed, decoded bool
	// opaque is set for a response from another origin fetched without
	// CORS, noStore for one with Cache-Control no-store.
	opaque, noStore bool
	// face is the font cache face the bytes are, plus one; 0 if not added.
	face uint16
	// end is when the fetch ended, in ns since the Unix epoch.
	end int64
}

func (c *resCache) init(a *pagemem.Arena) {
	c.a = a
	c.entries = pagemem.MakeVec[resEntry](a, 64)
}

// at is u's entry, added empty if it has none.
func (c *resCache) at(u string, mode Kind) *resEntry { return c.atGen(u, mode, 0) }

// atGen is at for load gen of u, as a style sheet link has it.
func (c *resCache) atGen(u string, mode Kind, gen uint32) *resEntry {
	if 2*(c.n+1) > c.entries.Len() {
		c.grow()
	}
	h := entryHash(u, mode, gen)
	es := c.entries.Slice()
	mask := uint64(len(es) - 1)
	for i := h & mask; ; i = (i + 1) & mask {
		e := &es[i]
		if e.hash == h {
			return e
		}
		if e.hash == 0 {
			c.n++
			e.hash = h
			return e
		}
	}
}

func entryHash(u string, mode Kind, gen uint32) uint64 {
	return (fnv(unsafe.Slice(unsafe.StringData(u), len(u))) + uint64(mode)*0x9e3779b97f4a7c15 + uint64(gen)*0xc2b2ae3d27d4eb4f) | 1
}

// fetchedOf is fetched of c, which may be nil.
func (c *resCache) fetchedOf(u string, mode Kind, gen uint32) (done, noStore bool) {
	if c == nil {
		return false, false
	}
	return c.fetched(u, mode, gen)
}

// fetched reports whether load gen of u, of mode, ended, and whether
// its response had Cache-Control no-store.
func (c *resCache) fetched(u string, mode Kind, gen uint32) (done, noStore bool) {
	es := c.entries.Slice()
	if len(es) == 0 {
		return false, false
	}
	h := entryHash(u, mode, gen)
	mask := uint64(len(es) - 1)
	for i := h & mask; ; i = (i + 1) & mask {
		switch es[i].hash {
		case h:
			return es[i].fetched, es[i].noStore
		case 0:
			return false, false
		}
	}
}

func (c *resCache) grow() {
	old := c.entries.Slice()
	c.entries = pagemem.MakeVec[resEntry](c.a, 2*len(old))
	es := c.entries.Slice()
	mask := uint64(len(es) - 1)
	for _, e := range old {
		if e.hash == 0 {
			continue
		}
		i := e.hash & mask
		for es[i].hash != 0 {
			i = (i + 1) & mask
		}
		es[i] = e
	}
}

// errFailed is a fetch that failed before.
var errFailed = errors.New("page: fetching failed")

// ErrPending is what Options.Resources answers for a resource it is still
// fetching: the page draws nothing for it and asks for it again when it
// renders after Refresh.
var ErrPending = errors.New("page: resource pending")

// Kind is what a resource is fetched for, as a request's destination
// says, and how: with CORS, and by which referrer policy.
type Kind uint16

const (
	KindOther    Kind = iota // what a script fetches, or a link prefetches; no-cors unless KindCORS
	KindDocument             // a frame's document
	KindImage
	KindStyle
	KindFont
	KindScript
	KindModule     // a module script, which is fetched with CORS
	KindJSONModule // a JSON module, fetched with CORS
	KindCSSModule  // a CSS module script, fetched with CORS
	KindTrack      // a text track; no-cors unless KindCORS
)

// KindCORS and KindCredentials mark the kind of a resource an element's
// crossorigin attribute has it fetch with CORS: anonymous, sending
// credentials to its own origin only, or use-credentials, to any.
const (
	KindCORS        Kind = 1 << 6
	KindCredentials Kind = 1 << 7
)

// Base is k without KindCORS, KindCredentials and a referrer policy.
func (k Kind) Base() Kind { return k & (KindCORS - 1) }

// Mode is the KindCORS and KindCredentials of an image, style sheet,
// classic script or other resource k, which a load of the same URL with
// others does not share, as Blink's Resource::CanReuse has it.
func (k Kind) Mode() Kind {
	switch k.Base() {
	case KindImage, KindStyle, KindScript, KindOther, KindTrack:
		return k & (KindCORS | KindCredentials)
	}
	return 0
}

// CrossOrigin is what an element's crossorigin attribute, of value v if
// it has one, adds to the kind of what it fetches.
func CrossOrigin(v string, has bool) Kind {
	switch {
	case !has:
		return 0
	case strings.EqualFold(v, "use-credentials"):
		return KindCORS | KindCredentials
	}
	return KindCORS
}

// load is the package's load through the cache: u's bytes, kept in page
// memory.
func (c *resCache) load(opt *Options, scratch *pagemem.Arena, u string, kind Kind, by Initiator, ref string) ([]byte, error) {
	mode := kind.Mode()
	if e := c.atGen(u, mode, by.gen); e.fetched {
		if e.failed {
			return nil, errFailed
		}
		return c.a.Memory().Slice(e.data, e.n), nil
	}
	b, err := fetchURL(opt, scratch, u, kind, ref)
	if errors.Is(err, ErrPending) {
		c.pending = true
		c.waiting |= 1 << kind.Base()
		return nil, err
	}
	t := c.time(opt, u, kind, by)
	end := t.End
	if end.IsZero() {
		end = mono.Now()
	}
	e := c.atGen(u, mode, by.gen)
	e.fetched, e.end, e.opaque, e.noStore = true, end.UnixNano(), t.Opaque, t.NoStore
	if err != nil {
		e.failed = true
		return nil, err
	}
	e.data, e.n = c.a.AllocUninit(uint32(len(b)), 1), uint32(len(b))
	out := c.a.Memory().Slice(e.data, e.n)
	copy(out, b)
	return out, nil
}

// font is the face of fc u's font, which b holds, added once.
func (c *resCache) font(u string, b []byte, fc *font.Cache) (uint8, error) {
	e := c.at(u, 0)
	if e.face == 0 {
		face, err := fc.Add(b)
		if err != nil {
			return 0, err
		}
		e.face = uint16(face) + 1
	}
	return uint8(e.face - 1), nil
}

// image is u's image, which b, fetched with CORS as mode says, holds,
// decoded once.
func (c *resCache) image(opt *Options, scratch *pagemem.Arena, u string, mode Kind, b []byte) pagemem.Ref {
	e := c.at(u, mode)
	if !e.decoded {
		e.decoded = true
		e.image = decode(c.a, scratch, opt, b)
		if e.image != 0 {
			(*layout.Image)(c.a.Memory().Ptr(e.image)).Kept = true
			if c.sources == nil {
				c.sources = map[pagemem.Ref]fetchedImage{}
			}
			c.sources[e.image] = fetchedImage{strings.Clone(u), e.n, e.end}
			c.addAnimation(e.image, e.data, b)
		}
	}
	return e.image
}
