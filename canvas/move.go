package canvas

import (
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
)

// Move has the context draw into s, a surface of its size in other page
// memory, with what it drew, its state and those it saved, their clip
// masks copied into s, drawing text with t and def and the fonts refont
// gives for theirs, as a canvas element that moves to a document of
// another page keeps its context. The old surface is left to its memory.
func (c *Context) Move(s *Surface, t *layout.TextShaper, def Font, refont func(Font) Font) {
	old := c.s
	s.Opaque = old.Opaque
	s.CopyFrom(old)
	s.Changed, s.Draws = true, old.Draws
	c.s = s
	moved := map[pagemem.Ref]pagemem.Ref{}
	fix := func(st *state) {
		if st.clip != 0 {
			to, ok := moved[st.clip]
			if !ok && s.W == old.W && s.H == old.H && s.W > 0 {
				to = s.a.Alloc(uint32(s.W*s.H), 16)
				copy(s.mask(to), old.mask(st.clip))
				moved[st.clip] = to
			}
			st.clip = to
			if to == 0 {
				st.clipped, st.clipRect, st.clipBox = true, true, irect{}
			}
		}
		if st.font.set {
			st.font = refont(st.font)
		}
	}
	for i := range c.stack {
		fix(&c.stack[i])
		c.stack[i].mark = s.a.Mark()
	}
	fix(&c.st)
	c.shaper, c.defFont = t, def
	if !c.st.font.set {
		c.st.font = def
	}
}
