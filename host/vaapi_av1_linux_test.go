//go:build linux && (amd64 || arm64)

package host

import (
	"encoding/binary"
	"fmt"
	"os"
	"testing"

	"github.com/samyfodil/avrid/av1"
)

// ivfUnits splits an IVF file into its temporal units.
func ivfUnits(b []byte) [][]byte {
	if len(b) < 32 {
		return nil
	}
	var out [][]byte
	b = b[binary.LittleEndian.Uint16(b[6:]):]
	for len(b) >= 12 {
		n := int(binary.LittleEndian.Uint32(b))
		if n > len(b)-12 {
			break
		}
		out = append(out, b[12:12+n])
		b = b[12+n:]
	}
	return out
}

// TestVAAV1Params fills the VA-API parameters of the av1 package's
// streams and checks them against those FFmpeg's vaapi_av1 gives the
// driver for the same frames (in a LIBVA_TRACE), where Chrome's
// FillAV1PictureParameter fills them alike: on intra frames
// force_integer_mv is libgav1's, 1, where FFmpeg passes the coded bit.
// (The trace prints the film grain fields in decimal.)
func TestVAAV1Params(t *testing.T) {
	want := map[string][]string{
		"aom_lag": {
			"seq=32AC pic=40D4 mode=105 lf=0,0,0,0,8 q=4 cdef=0,1,0,2 tiles=1x1/0 primary=7 order=0 grain=0/0/0,0,0/0,0,0",
			"seq=32AC pic=DC4D mode=100 lf=4,4,4,4,8 q=62 cdef=0,1,2,46 tiles=1x1/0 primary=7 order=1 grain=0/0/0,0,0/0,0,0",
			"seq=32AC pic=DC4D mode=100 lf=4,4,4,4,8 q=62 cdef=0,1,2,46 tiles=1x1/0 primary=0 order=2 grain=0/0/0,0,0/0,0,0",
			"seq=32AC pic=DC4D mode=100 lf=4,4,8,4,8 q=91 cdef=1,0,2,0 tiles=1x1/0 primary=0 order=3 grain=0/0/0,0,0/0,0,0",
		},
		"svt_grain": {
			"seq=B298 pic=4094 mode=101 lf=5,5,2,2,0 q=97 cdef=1,1,62,60 tiles=1x1/0 primary=7 order=0 grain=43D/7391/7,5,5/128,256,-1",
		},
		"aom_tiles": {
			"seq=32AE pic=D4 mode=105 lf=10,10,9,15,8 q=153 cdef=2,1,46,2 tiles=4x2/7 primary=7 order=0 grain=0/0/0,0,0/0,0,0",
			"seq=32AE pic=984D mode=100 lf=6,6,9,15,8 q=199 cdef=3,1,46,0 tiles=4x2/7 primary=7 order=1 grain=0/0/0,0,0/0,0,0",
			"seq=32AE pic=984D mode=100 lf=14,14,9,15,8 q=196 cdef=3,0,46,0 tiles=4x2/7 primary=7 order=2 grain=0/0/0,0,0/0,0,0",
			"seq=32AE pic=984D mode=100 lf=10,10,17,15,8 q=199 cdef=3,0,46,0 tiles=4x2/7 primary=0 order=3 grain=0/0/0,0,0/0,0,0",
		},
		"svt_10bit": {
			"seq=3298 pic=41D4 mode=101 lf=0,0,0,0,0 q=99 cdef=0,0,0,0 tiles=1x1/0 primary=7 order=0 grain=0/0/0,0,0/0,0,0",
		},
	}
	for name, w := range want {
		b, err := os.ReadFile("../av1/testdata/" + name + ".ivf")
		if err != nil {
			t.Fatal(err)
		}
		d := &vaAV1{}
		var got []string
		for _, tu := range ivfUnits(b) {
			d.data = tu
			err := d.p.Parse(tu, func(f *av1.Frame) error {
				if f.ShowExisting {
					return nil
				}
				pic := &vaAV1Pic{recon: uint32(len(got)), display: uint32(len(got))}
				if err := d.fill(f, pic); err != nil {
					return err
				}
				p := &d.pp
				g := &p.grain
				got = append(got, fmt.Sprintf("seq=%X pic=%X mode=%X lf=%d,%d,%d,%d,%d q=%d cdef=%d,%d,%d,%d tiles=%dx%d/%d primary=%d order=%d grain=%X/%d/%d,%d,%d/%d,%d,%d",
					p.seqFields, p.picFields, p.modeControlFields, p.filterLevel[0], p.filterLevel[1], p.filterLevelU, p.filterLevelV, p.loopFilterFields,
					p.baseQIndex, p.cdefDampingMinus3, p.cdefBits, p.cdefYStrengths[0], p.cdefUVStrengths[1],
					p.tileCols, p.tileRows, p.contextUpdateTileID, p.primaryRefFrame, p.orderHint,
					g.fields, g.grainSeed, g.numYPoints, g.numCbPoints, g.numCrPoints, g.cbMult, g.crOffset, g.arCoeffsY[0]))
				for i := range d.slots {
					if f.Header.RefreshFrameFlags>>i&1 != 0 {
						d.slots[i] = pic
					}
				}
				return nil
			})
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if len(got) >= len(w) {
				break
			}
		}
		for i := range w {
			if i >= len(got) || got[i] != w[i] {
				t.Errorf("%s: frame %d:\n got %v\nwant %s", name, i, got[i:min(i+1, len(got))], w[i])
			}
		}
	}
}
