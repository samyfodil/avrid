package css

import (
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

func FuzzSheet(f *testing.F) {
	for _, s := range []string{
		`@import url(a.css) layer(x) supports(display: grid) screen; p { color: red !important }`,
		`@media (calc(1px*(2 + min(3, 4e400))) < width <= clamp(1em, 50vw/0, max(1px)) and (orientation: landscape), print { a:hover > b ~ c + d { color: var(--x, 1px) } }`,
		`@layer a, b.c; @layer { :is(a, b):where(.c) :not(#d)::before { content: "x" counter(n) } }`,
		`@supports selector(:has(> a)) and (not (color: nope)) { li:nth-child(-2n+3 of .x, [y|=z i]) { --a: {b}; } }`,
		`a[b="c" s]:lang("fr-*", en):dir(rtl):nth-last-of-type(odd)::after{x:y}`,
		`@scope (.a:scope, b) to (:is(:scope) > c, ~ d) { @scope { e { x: y } } :scope::before, + f { x: y } } @scope to () {} @scope (x) to {}`,
		`@namespace x url("http://www.w3.org/2000/svg"); @namespace "urn:q"; @namespace x "" ; @namespace url( ; x|a *|b |c :is(x|*, d :not(e)) :has(> f) :nth-child(2 of g) { y: z } @import "late.css"; @namespace y "late"; y|a {}`,
		`@container card (min-width: 10em) and (not (height < 5px)) or (orientation: portrait) { a { x: 1cqi } @container (width > calc(1px + 2vw)) { b { y: z } } } @container not (style(--x: 1)) {} @container none (width) {} @container (inline-size >= 0) { & c { d: e } }`,
		`& a, b&c { x: y; d & { e: f; @media (width) { g: h; & + i, &&, *& { j: k } } @supports (x: y) { l: m } @layer n { o: p } @scope (q) { r: s } } t: u }`,
		"\\0 \\\n\"unterminated\n url(  a b ) u+1?? 1e400 -.5e-3% <!-- --> @\\@",
	} {
		f.Add([]byte(s))
	}
	m, err := pagemem.New(256 << 20)
	if err != nil {
		f.Fatal(err)
	}
	a := pagemem.NewArena(m)
	f.Fuzz(func(t *testing.T, src []byte) {
		defer a.Reset()
		s := NewSheet(a, Media{Width: 800, Height: 600}, testProps)
		s.Import = func(base string, href []byte) (string, []byte, bool) {
			return string(href), src, true
		}
		s.Add(src, "")
		s.Finish()
		toks := pagemem.NewVec[Token](a, 8)
		ref := a.Bytes(src)
		Tokenize(a, ref, uint32(len(src)), &toks)
		decls := pagemem.NewVec[Decl](a, 8)
		ParseDecls(testProps, a.Memory(), toks.Ref(), uint32(toks.Len()), &decls)
		s.Media.MatchMediaText(a, ref, uint32(len(src)))
	})
}
