package page

import "github.com/samyfodil/avrid/style"

// A CSSAnim is a CSS animation or transition of the page's elements, of
// element Owner.
type CSSAnim struct {
	style.CSSAnim
	Owner Node
}

// CSSAnims are the CSS animations the elements' animation-name lists name
// and the transitions running, at timeline time now in seconds, styling a
// changed document first if fresh.
func (p *Page) CSSAnims(now float64, fresh bool) []CSSAnim {
	if fresh {
		p.styleNow()
	}
	as := p.styler.CSSAnims(now)
	out := make([]CSSAnim, len(as))
	for i, a := range as {
		out[i] = CSSAnim{CSSAnim: a, Owner: p.node(a.Node)}
	}
	return out
}

// SetCSSAnim sets the clock of CSS animation or transition id as a script
// set it, as style.Computer.SetCSSAnim does, restyling its element.
func (p *Page) SetCSSAnim(id uint64, start, hold float64, held, cancelled bool) {
	if n := p.styler.SetCSSAnim(id, start, hold, held, cancelled); n != 0 {
		p.styleChanged(n)
	}
}
