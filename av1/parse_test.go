package av1

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ivfFrames splits an IVF file into its frames.
func ivfFrames(b []byte) [][]byte {
	if len(b) < 32 || string(b[:4]) != "DKIF" {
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

// TestHeaders parses the frame headers of streams from libaom, SVT-AV1
// and rav1e and compares them with what FFmpeg's trace_headers read of
// them (the .hdr files): their main values and their length in bits.
func TestHeaders(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.hdr")
	if len(files) == 0 {
		t.Fatal("no streams")
	}
	for _, hdr := range files {
		name := strings.TrimSuffix(hdr, ".hdr")
		t.Run(filepath.Base(name), func(t *testing.T) {
			want, err := os.ReadFile(hdr)
			if err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(name + ".ivf")
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			var p Parser
			p.onHeader = func(h *FrameHeader, bits int) {
				if h.ShowExistingFrame {
					got = append(got, fmt.Sprintf("existing=1 idx=%d bits=%d", h.FrameToShowMapIdx, bits))
					return
				}
				seed := -1
				if h.FilmGrain.ApplyGrain {
					seed = h.FilmGrain.Seed
				}
				got = append(got, fmt.Sprintf("existing=0 type=%d show=%d order=%d refresh=%d q=%d seed=%d bits=%d",
					h.FrameType, bit(h.ShowFrame), h.OrderHint, h.RefreshFrameFlags, h.Quant.BaseQIdx, seed, bits))
			}
			for i, f := range ivfFrames(b) {
				if err := p.Parse(f, func(*Frame) error { return nil }); err != nil {
					t.Fatalf("frame %d: %v", i, err)
				}
			}
			w := strings.Split(strings.TrimSpace(string(want)), "\n")
			if len(got) != len(w) {
				t.Errorf("%d headers, want %d", len(got), len(w))
			}
			for i := range min(len(got), len(w)) {
				if got[i] != w[i] {
					t.Errorf("header %d:\n got %s\nwant %s", i, got[i], w[i])
				}
			}
		})
	}
}

func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}
