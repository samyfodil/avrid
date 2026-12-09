package page

import (
	"slices"
	"testing"
	"unsafe"

	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/paint"
)

// maskPage is a rotated box with uneven radii clipping what it holds.
const maskPage = `<!doctype html><style>
body{margin:8px} .m{transform:rotate(var(--a,7deg));width:90px;height:64px;margin:30px;border-radius:12px 3px 17px 6px;overflow:hidden;background:#fc6}
.m div{width:200px;height:24px;background:#36c}
</style><div class=m id=m><div></div><div style="background:#3a3"></div></div>`

// maskEnd renders maskPage moved once and returns the page and the
// CmdLayerEnd of its first layer clipped by a lowered coverage.
func maskEnd(t *testing.T) (*Page, *layout.Cmd) {
	t.Helper()
	p, err := Open([]byte(maskPage), Options{Width: goldenWidth})
	if err != nil {
		t.Fatal(err)
	}
	p.Image()
	p.ElementByID("m").SetAttr("style", "--a:7.3deg")
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	p.Image()
	cmds := p.list.Cmds.Slice()
	for i := range cmds {
		c := &cmds[i]
		if c.Kind != layout.CmdLayerEnd || c.Mask == 0 || c.Color&layout.LayerSaved != 0 {
			continue
		}
		lm := (*layout.LayerMask)(p.mem.Ptr(c.Mask))
		if lm.Cov != 0 && covLen(lm) > 0 {
			return p, c
		}
	}
	p.Close()
	t.Fatal("no layer clipped by a lowered coverage")
	return nil, nil
}

func covLen(lm *layout.LayerMask) int {
	return int(lm.CovRect[2]-lm.CovRect[0]) * int(lm.CovRect[3]-lm.CovRect[1])
}

func (p *Page) bandHashes() []uint64 {
	hs := make([]uint64, paint.Bands(p.fbH))
	paint.Hashes(p.list, p.mem, p.fbW, p.fbH, hs)
	return hs
}

// changedIn fails t unless every band of c hashes otherwise in after.
func changedIn(t *testing.T, c *layout.Cmd, before, after []uint64) {
	t.Helper()
	b0, b1 := int(max(c.Y, 0))/paint.BandRows, int(c.Y+c.H-1)/paint.BandRows
	if b1 < b0 {
		t.Fatalf("command %+v is in no band", *c)
	}
	for b := b0; b <= min(b1, len(after)-1); b++ {
		if before[b] == after[b] {
			t.Errorf("band %d of %d..%d hashes as before", b, b0, b1)
		}
	}
}

// TestLayerMaskHashFollowsBytes checks that a layer's band hashes follow
// its coverage's bytes from call to call.
func TestLayerMaskHashFollowsBytes(t *testing.T) {
	p, end := maskEnd(t)
	defer p.Close()
	lm := (*layout.LayerMask)(p.mem.Ptr(end.Mask))
	cov := p.mem.Slice(lm.Cov, uint32(covLen(lm)))
	before := p.bandHashes()
	k := len(cov) / 2
	cov[k] ^= 1
	changedIn(t, end, before, p.bandHashes())
	cov[k] ^= 1
	if again := p.bandHashes(); !slices.Equal(before, again) {
		t.Errorf("bands hash otherwise with the coverage restored")
	}
}

// TestLayerMaskHashShared checks that a layer's end is hashed from its
// own mask, not that of the layer it closes.
func TestLayerMaskHashShared(t *testing.T) {
	p, end := maskEnd(t)
	defer p.Close()
	lm := *(*layout.LayerMask)(p.mem.Ptr(end.Mask))
	n := uint32(covLen(&lm))
	before := p.bandHashes()
	rec := p.frameArena.Alloc(uint32(unsafe.Sizeof(lm)), 16)
	cov := p.frameArena.Alloc(n, 16)
	copy(p.mem.Slice(cov, n), p.mem.Slice(lm.Cov, n))
	lm.Cov = cov
	*(*layout.LayerMask)(p.mem.Ptr(rec)) = lm
	end.Mask = rec
	if again := p.bandHashes(); !slices.Equal(before, again) {
		t.Fatalf("bands hash otherwise with an equal copy of the mask")
	}
	p.mem.Slice(cov, n)[n/2] ^= 1
	changedIn(t, end, before, p.bandHashes())
}
