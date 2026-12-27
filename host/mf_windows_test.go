//go:build windows

package host

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/samyfodil/avrid/h264"
	"github.com/samyfodil/avrid/media"
)

func init() { mfSoftware = true }

var mftFriendlyName = mfGUID(0x314ffbae, 0x5b41, 0x4c95, [8]byte{0x9c, 0x19, 0x4e, 0x7d, 0x58, 0x6f, 0xac, 0xe3})

// TestMediaFoundationDecoders logs the decoder MFTs of each codec and
// whether there is a D3D11 device for them.
func TestMediaFoundationDecoders(t *testing.T) {
	if VideoAccelerator() == nil {
		t.Skip("no Media Foundation decoder")
	}
	th, err := newMFThread()
	if err != nil {
		t.Fatal(err)
	}
	defer th.stop()
	th.run(func() {
		for i, c := range []media.Codec{media.H264, media.HEVC, media.VP9, media.AV1} {
			sub := mfSubtypes[c]
			var names []string
			for _, a := range mfDecoders(&sub) {
				var p *uint16
				var n uint32
				if !failed(mfCall(a, 13, uintptr(unsafe.Pointer(&mftFriendlyName)), uintptr(unsafe.Pointer(&p)), uintptr(unsafe.Pointer(&n)))) {
					names = append(names, windows.UTF16PtrToString(p))
					coTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
				}
				mfRelease(a)
			}
			t.Logf("%s decoders: %q", []string{"H.264", "HEVC", "VP9", "AV1"}[i], names)
		}
		t.Logf("D3D11 video device: %v", mfD3DManager() != 0)
	})
	dec, err := VideoAccelerator().Decoder(&media.Track{Kind: media.Video, Codec: media.H264})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("H.264 decoder on D3D11: %v", dec.(*mfDecoder).d3d)
	dec.Close()
}

// avcSamples is the access units of an Annex B stream as MP4 samples with
// 4-byte lengths, and an avcC record with the stream's parameter sets,
// which the samples then lack; false where a parameter set changes.
func avcSamples(aus [][]byte) ([][]byte, []byte, bool) {
	var sps, pps [][]byte
	seen := map[[2]int][]byte{}
	var samples [][]byte
	for _, au := range aus {
		var s []byte
		for nal := range mfNALs(au) {
			id := [2]int{int(nal[0] & 31), -1}
			switch id[0] {
			case 7:
				info, ok := h264.ParseSPS(nal)
				if !ok {
					return nil, nil, false
				}
				id[1] = info.ID
			case 8:
				v, ok := mfExpGolomb(nal, 1)
				if !ok {
					return nil, nil, false
				}
				id[1] = v[0]
			}
			if id[1] >= 0 {
				if old, ok := seen[id]; ok {
					if !bytes.Equal(old, nal) {
						return nil, nil, false
					}
					continue
				}
				seen[id] = nal
				if id[0] == 7 {
					sps = append(sps, nal)
				} else {
					pps = append(pps, nal)
				}
				continue
			}
			s = binary.BigEndian.AppendUint32(s, uint32(len(nal)))
			s = append(s, nal...)
		}
		samples = append(samples, s)
	}
	if len(sps) == 0 || len(sps[0]) < 4 {
		return nil, nil, false
	}
	avcC := []byte{1, sps[0][1], sps[0][2], sps[0][3], 0xff, 0xe0 | byte(len(sps))}
	for _, p := range sps {
		avcC = append(binary.BigEndian.AppendUint16(avcC, uint16(len(p))), p...)
	}
	avcC = append(avcC, byte(len(pps)))
	for _, p := range pps {
		avcC = append(binary.BigEndian.AppendUint16(avcC, uint16(len(p))), p...)
	}
	return samples, avcC, true
}

// TestMediaFoundationAVC decodes the H.264 clips as MP4 samples with an
// avcC, half way then again from the start after a Reset, and checks the
// pictures after the Reset are the software decoder's.
func TestMediaFoundationAVC(t *testing.T) {
	acc := VideoAccelerator()
	if acc == nil {
		t.Skip("no Media Foundation decoder")
	}
	clips, _ := filepath.Glob("../h264/testdata/*.264")
	var same, refused, differ []string
	for _, clip := range clips {
		b, err := os.ReadFile(clip)
		if err != nil {
			t.Fatal(err)
		}
		name := strings.TrimSuffix(filepath.Base(clip), ".264")
		aus := accessUnits(b)
		want, err := softFrames(aus)
		if err != nil {
			continue
		}
		samples, avcC, ok := avcSamples(aus)
		if !ok {
			continue
		}
		dec, err := acc.Decoder(&media.Track{Kind: media.Video, Codec: media.H264, Private: avcC})
		if err != nil {
			refused = append(refused, name)
			continue
		}
		var got []h264Pic
		take := func() {
			for i := range dec.Pictures() {
				p := dec.Picture(i)
				got = append(got, picOf(p.Y, p.U, p.V, p.YStride, p.CStride, p.W, p.H, p.Tag, p.V == nil))
			}
		}
		for i, s := range samples[:len(samples)/2] {
			err = dec.Decode(s, i, 0)
			if err != nil {
				break
			}
		}
		if err == nil {
			dec.Reset()
			for i, s := range samples {
				if err = dec.Decode(s, i, 0); err != nil {
					break
				}
				take()
			}
		}
		if err == nil {
			if err = dec.Flush(); err == nil {
				take()
			}
		}
		dec.Close()
		switch {
		case err != nil:
			refused = append(refused, name+" ("+err.Error()+")")
		case len(got) != len(want):
			differ = append(differ, name+": picture count")
		default:
			for i := range got {
				g, w := &got[i], &want[i]
				if g.w != w.w || g.h != w.h || g.tag != w.tag || !bytes.Equal(g.y, w.y) || !bytes.Equal(g.u, w.u) || !bytes.Equal(g.v, w.v) {
					differ = append(differ, name)
					break
				}
			}
			if len(differ) == 0 || differ[len(differ)-1] != name {
				same = append(same, name)
			}
		}
	}
	t.Logf("same as software: %d %v", len(same), same)
	t.Logf("refused: %d %v", len(refused), refused)
	if len(differ) > 0 {
		t.Errorf("differ from software: %v", differ)
	}
}
