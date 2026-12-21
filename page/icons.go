package page

import (
	"net/url"
	"strconv"
	"strings"

	"github.com/samyfodil/avrid/dom"
)

// An Icon is a favicon a document names: its URL, and the sizes its link's
// sizes attribute gives, 0×0 for "any".
type Icon struct {
	URL   string
	Sizes [][2]int
}

// Icons are the favicons the document names, in the order Chrome tries
// them, as Blink's Document::IconURLs has them: the icon links among the
// head's children whose media matches, the last first and then the others
// from the end; with none, /favicon.ico of the document's origin, for one
// over HTTP.
func (p *Page) Icons() []Icon {
	d := p.doc
	var icons []Icon
	if head := p.Head(); head.node() {
		for r := d.FirstChild(head.ref()); r != 0; r = d.Next(r) {
			if !d.IsHTML(r, dom.TagLink) || !iconLink(d, r) {
				continue
			}
			href, _ := d.Attr(r, "href")
			base := p.heldURL(r, heldLoad, p.baseOf(r))
			if len(href) == 0 || base == nil {
				continue
			}
			u, err := base.Parse(strings.TrimSpace(string(href)))
			if err != nil || u.Scheme == "" {
				continue
			}
			md := p.opt.media()
			ok := mediaAttrMatches(d, r, &md, &p.scratch)
			p.scratch.Reset()
			if !ok {
				continue
			}
			sizes, _ := d.Attr(r, "sizes")
			icons = append(icons, Icon{URL: u.String(), Sizes: iconSizes(string(sizes))})
		}
	}
	if len(icons) > 0 {
		for i, j := 0, len(icons)-1; i < j; i, j = i+1, j-1 {
			icons[i], icons[j] = icons[j], icons[i]
		}
		return icons
	}
	u, err := url.Parse(p.URL())
	if err != nil || u.Scheme != "http" && u.Scheme != "https" {
		return nil
	}
	return []Icon{{URL: (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/favicon.ico"}).String()}}
}

// iconLink reports whether link element n's rel makes it a favicon: its
// last keyword of those naming icons is icon, as Blink's LinkRelAttribute
// reads it, which splits rel at spaces and newlines only.
func iconLink(d *dom.Document, n dom.Ref) bool {
	rel, _ := d.Attr(n, "rel")
	icon := false
	for _, w := range strings.FieldsFunc(string(rel), func(c rune) bool { return c == ' ' || c == '\n' }) {
		switch strings.ToLower(w) {
		case "icon":
			icon = true
		case "apple-touch-icon", "apple-touch-icon-precomposed":
			icon = false
		}
	}
	return icon
}

// iconSizes parses a link's sizes attribute as Blink's
// WebIconSizesParser does: "any" is 0×0, and a word not of the form
// WxH, each a number not starting with 0, is left out.
func iconSizes(s string) [][2]int {
	var out [][2]int
	digits := func(i int) int {
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		return i
	}
	space := func(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r' }
	wordEnd := func(i int) int {
		for i < len(s) && !space(s[i]) {
			i++
		}
		return i
	}
	nonZero := func(i int) bool { return i < len(s) && s[i] >= '1' && s[i] <= '9' }
	num := func(a, b int) int {
		n, err := strconv.Atoi(s[a:b])
		if err != nil {
			return 0
		}
		return n
	}
	for i := 0; i < len(s); i++ {
		if space(s[i]) {
			continue
		}
		if i+3 <= len(s) && strings.EqualFold(s[i:i+3], "any") && (i+3 == len(s) || space(s[i+3])) {
			out = append(out, [2]int{})
			i += 3
			continue
		}
		if !nonZero(i) {
			i = wordEnd(i)
			continue
		}
		ws := i
		i = digits(i)
		if i >= len(s) || s[i] != 'x' && s[i] != 'X' {
			i = wordEnd(i)
			continue
		}
		we := i
		i++
		if !nonZero(i) {
			i = wordEnd(i)
			continue
		}
		hs := i
		i = digits(i)
		if i < len(s) && !space(s[i]) {
			i = wordEnd(i)
			continue
		}
		out = append(out, [2]int{num(ws, we), num(hs, i)})
	}
	return out
}
