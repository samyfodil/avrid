package page

import (
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

// TestCaretShaperOwnMemory checks the shaper that finds carets in text
// keeps its buffers where renders do not free them: measuring text again
// after the page's scratch memory went back and was handed out leaves
// what holds it now as it was.
func TestCaretShaperOwnMemory(t *testing.T) {
	p := openLive(t, `<!doctype html><p id=a>The quick brown fox jumps over the lazy dog`)
	text := p.ElementByID("a").FirstChild()
	want := text.TextRects(4, 9)
	if len(want) == 0 {
		t.Fatal("no rects for the text")
	}
	p.scratch.Reset()
	var other pagemem.Arena
	other.Init(p.mem)
	var held []pagemem.Ref
	for range 64 {
		r := other.AllocUninit(pagemem.PageSize-64, 8)
		b := p.mem.Slice(r, pagemem.PageSize-64)
		for i := range b {
			b[i] = 0xa5
		}
		held = append(held, r)
	}
	got := text.TextRects(4, 9)
	if len(got) != len(want) || got[0] != want[0] {
		t.Errorf("rects measured again: %v, want %v", got, want)
	}
	for _, r := range held {
		for i, c := range p.mem.Slice(r, pagemem.PageSize-64) {
			if c != 0xa5 {
				t.Fatalf("measuring text wrote %#x at %d of memory the page had freed and handed out again", c, int(r)+i)
			}
		}
	}
}
