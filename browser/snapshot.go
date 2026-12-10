package browser

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	browserv1 "github.com/samyfodil/avrid/gen/avrid/browser/v1"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
)

// ErrStaleRef is the error of a call on a ref whose element is gone: its
// page went to another document, or the element left it. A new snapshot
// gives the refs there are now.
var ErrStaleRef = errors.New("browser: stale ref; take a new snapshot")

// refs are a page's refs: the element each names, and each element's
// ref, of the document of rt. They are only used on the page's goroutine.
type refs struct {
	rt     *js.Runtime
	node   map[string]page.Node
	ref    map[page.Node]string
	issued int
}

// refOf is element n's ref, a new one if it has none.
func (r *refs) refOf(n page.Node) string {
	if s, ok := r.ref[n]; ok {
		return s
	}
	r.issued++
	s := "e" + strconv.Itoa(r.issued)
	r.ref[n], r.node[s] = s, n
	return s
}

// forDocument clears the refs if rt's document is not the one they are
// of, and drops those of elements no longer in it or its frames.
func (r *refs) forDocument(rt *js.Runtime) {
	if r.rt != rt {
		r.rt, r.node, r.ref = rt, map[string]page.Node{}, map[page.Node]string{}
		return
	}
	for s, n := range r.node {
		if !present(rt, n) {
			delete(r.node, s)
			delete(r.ref, n)
		}
	}
}

// present reports whether node n, found before, is still in the document
// of top or of one of its frames.
func present(top *js.Runtime, n page.Node) bool {
	_, ok := scriptedBy(top, n)
	return ok && n.IsConnected()
}

// resolve is the element ref names in t's page.
func (p *Page) resolve(t *Tab, ref string) (page.Node, error) {
	r := &p.refs
	n, ok := r.node[ref]
	switch {
	case r.rt != t.rt && r.rt != nil:
		return page.Node{}, fmt.Errorf("%w: %s is of a document the page has left", ErrStaleRef, ref)
	case !ok:
		return page.Node{}, fmt.Errorf("browser: no element has ref %q", ref)
	case !present(t.rt, n):
		return page.Node{}, fmt.Errorf("%w: %s has left the document", ErrStaleRef, ref)
	}
	return n, nil
}

// Snapshot is the page's accessibility tree as text, an indented line for
// each node that matters to whoever acts on the page: its role, name and
// states and the ref that names it to Click and the rest, its text after
// a colon, and a link's URL on a line under it. Elements with no role of
// their own, such as most div and span elements, stand aside for what
// they hold unless they can be focused, are named or show the pointer
// that clicking takes. The format follows Playwright MCP's.
func (p *Page) Snapshot(ctx context.Context) (string, error) {
	if ch := p.c.child; ch != nil {
		res, err := act(ctx, ch, p, ch.client.Snapshot, &browserv1.SnapshotRequest{PageId: p.id})
		return res.GetText(), err
	}
	ctx, cancel := bounded(ctx, p.c.opt.ActionTimeout)
	defer cancel()
	var s string
	err := p.do(ctx, func(t *Tab) (func() (bool, error), error) {
		p.refs.forDocument(t.rt)
		root := t.rt.Page().AXTree()
		var b strings.Builder
		for _, n := range shape(root.Children, false, framed(t.rt)) {
			p.write(&b, n, 0)
		}
		s = b.String()
		return nil, nil
	})
	return s, err
}

// Text is the text of the page's document, or of the element ref names
// if ref is not empty, as innerText gives it.
func (p *Page) Text(ctx context.Context, ref string) (string, error) {
	return p.text(ctx, target{ref: ref})
}

func (p *Page) text(ctx context.Context, tg target) (string, error) {
	if ch := p.c.child; ch != nil {
		res, err := act(ctx, ch, p, ch.client.Text, &browserv1.TextRequest{PageId: p.id, Target: tg.wire()})
		return res.GetText(), err
	}
	var s string
	err := p.act(ctx, "text", tg, 0, nil, func(t *Tab, n page.Node, _, _ float64) (waiting, error) {
		if tg.none() {
			n = t.rt.Page().Body()
		} else if n.Type() == page.DocumentNode {
			n = bodyOf(n)
		}
		if !n.IsZero() {
			s = n.InnerText()
		}
		return "", nil
	})
	return s, err
}

// A snap is a node of the snapshot: an element and what it holds, or a
// run of text, or a break between two runs that sets them apart.
type snap struct {
	x    *page.AXNode
	text string
	brk  bool
	kids []*snap
}

// transparent are the roles of the elements that stand aside for what
// they hold, unless they can be focused, are named or show the pointer.
var transparent = map[string]bool{"generic": true, "emphasis": true, "strong": true, "subscript": true,
	"superscript": true, "code": true, "time": true, "mark": true, "deletion": true, "insertion": true}

// shape is nodes as the snapshot shows them: elements that stand aside
// replaced by what they hold, the runs of text next to each other joined,
// and an element that holds only text showing it on its line. Nodes in an
// element that shows the pointer show it if pointer.
func shape(nodes []*page.AXNode, pointer bool, inner func(page.Node) []*page.AXNode) []*snap {
	var out []*snap
	for _, x := range nodes {
		if x.Role == "text" {
			out = append(out, &snap{text: x.Value})
			continue
		}
		hand := x.Node.ComputedStyle("cursor") == "pointer"
		kids := shape(x.Children, hand, inner)
		if x.Role == "iframe" {
			kids = append(kids, shape(inner(x.Node), false, inner)...)
		}
		if transparent[x.Role] && x.Name == "" && !x.Node.Focusable() && (!hand || pointer) {
			if block(x.Node) {
				out = append(out, &snap{brk: true})
				out = append(out, kids...)
				out = append(out, &snap{brk: true})
			} else {
				out = append(out, kids...)
			}
			continue
		}
		s := &snap{x: x, kids: join(kids)}
		if len(s.kids) == 1 && s.kids[0].x == nil {
			s.text, s.kids = s.kids[0].text, nil
		}
		if strings.TrimSpace(s.text) == strings.TrimSpace(x.Name) {
			s.text = ""
		}
		out = append(out, s)
	}
	return out
}

// framed gives the nodes of the accessibility tree of the document a
// frame element shows, of top's page or of a frame's, for the snapshot
// to take them in under the frame, as Playwright MCP's snapshot does.
func framed(top *js.Runtime) func(page.Node) []*page.AXNode {
	return func(el page.Node) []*page.AXNode {
		rt, ok := scriptedBy(top, el)
		if !ok {
			return nil
		}
		w, ok := rt.FrameWindow(el, false)
		switch {
		case !ok:
			return nil
		case w.Runtime == rt:
			// An about:blank frame's document is in its page's tree.
			if x := el.Page().AXTreeIn(w.Document); x != nil {
				return x.Children
			}
			return nil
		}
		return w.Runtime.Page().AXTree().Children
	}
}

// bodyOf is the body element of document doc, or doc if it has none.
func bodyOf(doc page.Node) page.Node {
	if doc == doc.Page().Document() {
		if b := doc.Page().Body(); !b.IsZero() {
			return b
		}
		return doc
	}
	for e := doc.FirstChild(); !e.IsZero(); e = e.NextSibling() {
		if e.Type() != page.ElementNode {
			continue
		}
		for c := e.FirstChild(); !c.IsZero(); c = c.NextSibling() {
			if c.LocalName() == "body" && c.Namespace() == nsHTML {
				return c
			}
		}
	}
	return doc
}

// block reports whether element n is laid out as a block, which sets the
// text in it apart from the text around it.
func block(n page.Node) bool {
	switch n.ComputedStyle("display") {
	case "inline", "contents", "none", "":
		return false
	}
	return true
}

// join joins the runs of text next to each other in nodes, a space
// between two a break sets apart, and drops the breaks.
func join(nodes []*snap) []*snap {
	var out []*snap
	brk := false
	for _, n := range nodes {
		switch {
		case n.brk:
			brk = true
			continue
		case n.x == nil && len(out) > 0 && out[len(out)-1].x == nil:
			last := out[len(out)-1]
			if brk && !strings.HasSuffix(last.text, " ") && !strings.HasPrefix(n.text, " ") {
				last.text += " "
			}
			last.text += n.text
		default:
			out = append(out, &snap{x: n.x, text: n.text, kids: n.kids})
		}
		brk = false
	}
	for _, n := range out {
		if n.x == nil {
			n.text = strings.Join(strings.Fields(n.text), " ")
		}
	}
	return out
}

// write writes node n's lines at depth d.
func (p *Page) write(b *strings.Builder, n *snap, d int) {
	indent := strings.Repeat("  ", d)
	if n.x == nil {
		if n.text != "" {
			fmt.Fprintf(b, "%s- text: %s\n", indent, n.text)
		}
		return
	}
	x := n.x
	b.WriteString(indent + "- " + x.Role)
	if x.Name != "" {
		b.WriteString(" " + strconv.Quote(strings.Join(strings.Fields(x.Name), " ")))
	}
	for _, s := range []struct {
		on   bool
		text string
	}{
		{x.Checked == "true", "[checked]"},
		{x.Checked == "mixed", "[checked=mixed]"},
		{x.Disabled, "[disabled]"},
		{x.Expanded == "true", "[expanded]"},
		{x.Focused, "[focused]"},
		{x.Role == "heading" && x.Level > 0, fmt.Sprintf("[level=%d]", x.Level)},
		{x.Pressed == "true", "[pressed]"},
		{x.Pressed == "mixed", "[pressed=mixed]"},
		{x.Selected == "true", "[selected]"},
	} {
		if s.on {
			b.WriteString(" " + s.text)
		}
	}
	fmt.Fprintf(b, " [ref=%s]", p.refs.refOf(x.Node))
	text := n.text
	if x.Value != "" {
		text = x.Value
	}
	href, link := "", false
	if x.Role == "link" {
		href, link = x.Node.Attr("href")
	}
	switch {
	case text != "":
		b.WriteString(": " + strings.Join(strings.Fields(text), " ") + "\n")
	case len(n.kids) > 0 || link:
		b.WriteString(":\n")
	default:
		b.WriteString("\n")
	}
	if link {
		fmt.Fprintf(b, "%s  - /url: %s\n", indent, href)
	}
	for _, k := range n.kids {
		p.write(b, k, d+1)
	}
}
