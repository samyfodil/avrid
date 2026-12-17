package page

import (
	"strconv"
	"strings"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
)

// An AXNode is a node of the page's accessibility tree, as Chrome builds
// it for assistive technology and CDP's Accessibility domain gives it: an
// element with its role, from its role attribute or HTML-AAM's mapping,
// its name, as Accessible Name and Description Computation 1.2 computes
// it, and its states; or a run of text, of role "text".
type AXNode struct {
	Node Node
	Role string
	Name string
	// Value is a text field's value, and a text node's text as laid out.
	Value string
	// Level is a heading's level, or how deep a list item's lists nest.
	Level int
	// Checked, Pressed, Expanded and Selected are "true", "false" or, for
	// the first two, "mixed", and empty for an element without the state.
	Checked, Pressed, Expanded, Selected string
	Disabled, Focused                    bool
	Children                             []*AXNode
}

// AX is element n's node of the accessibility tree, without its children,
// and false for a node the tree leaves out, as Chrome does: one that is
// not rendered, with display: none or inside a closed details element;
// hidden by visibility, aria-hidden or inert; or not an element.
func (n Node) AX() (AXNode, bool) {
	if m, in := n.viewed(); in {
		var x AXNode
		var ok bool
		m.p.in(func() { x, ok = m.AX() })
		x.Node = n.p.node(x.Node.ref())
		return x, ok
	}
	if !n.node() || n.Type() != ElementNode || n.axHiddenAbove() {
		return AXNode{}, false
	}
	a := newAX(n.p)
	if a.hidden(n) {
		return AXNode{}, false
	}
	x := a.node(n)
	if presentational(x.Role) {
		return AXNode{}, false
	}
	return x, true
}

// AXRole is element n's role in the accessibility tree, as AX has it,
// whether or not the tree leaves n out.
func (n Node) AXRole() string {
	if m, in := n.viewed(); in {
		var role string
		m.p.in(func() { role = m.AXRole() })
		return role
	}
	if !n.node() || n.Type() != ElementNode {
		return ""
	}
	return newAX(n.p).role(n)
}

// AXEvenHidden is element n's node of the accessibility tree as AX has
// it, without its children, whether or not the tree leaves n out, and
// whether it is hidden: not rendered, hidden by visibility, aria-hidden
// or inert, or in a closed details element.
func (n Node) AXEvenHidden() (x AXNode, hidden bool) {
	if m, in := n.viewed(); in {
		m.p.in(func() { x, hidden = m.AXEvenHidden() })
		x.Node = n.p.node(x.Node.ref())
		return x, hidden
	}
	if !n.node() || n.Type() != ElementNode {
		return AXNode{}, true
	}
	a := newAX(n.p)
	return a.node(n), n.axHiddenAbove() || a.hidden(n)
}

// AXTree is the page's accessibility tree, from its document's root.
func (p *Page) AXTree() *AXNode {
	a := newAX(p)
	root := &AXNode{Node: p.Document(), Role: "document", Name: p.DocumentTitle()}
	a.children(p.Document(), root)
	return root
}

type ax struct {
	p       *Page
	focused Node
	// text is the text of each text node as laid out, of the blocks laid
	// out so far; labelling is the control whose label is being named,
	// which its label's name leaves out.
	text      map[Node]string
	labelling Node
}

func newAX(p *Page) *ax { return &ax{p: p, focused: p.Focused(), text: map[Node]string{}} }

// axHiddenAbove reports whether an element above n hides it and every
// other node inside it.
func (n Node) axHiddenAbove() bool {
	a := newAX(n.p)
	for e := axParent(n); !e.IsZero(); e = axParent(e) {
		if e.Type() == ElementNode && (a.prunes(e) || a.closedDetails(e, n)) {
			return true
		}
	}
	return false
}

// isHTML reports whether n is an HTML element.
func (n Node) isHTML() bool {
	return n.node() && n.p.doc.IsElement(n.ref()) && n.p.doc.NS(n.ref()) == dom.NSHTML
}

// Disabled reports whether element n is a form control that is disabled,
// by its own disabled attribute or a fieldset's.
func (n Node) Disabled() bool {
	return n.node() && n.p.doc.IsElement(n.ref()) && css.Disabled(n.p.doc, n.ref())
}

// axParent is n's parent in the flat tree: its slot, its shadow root's
// host or its parent.
func axParent(n Node) Node {
	if s := n.AssignedSlot(); !s.IsZero() {
		return s
	}
	pr := n.Parent()
	if !pr.IsZero() && pr.Type() == FragmentNode {
		return pr.Host()
	}
	return pr
}

// axChildren are n's children in the flat tree: its shadow root's, a
// slot's assigned nodes or else its own, and an element's own otherwise.
func axChildren(n Node) []Node {
	if sr, ok := n.ShadowRoot(); ok {
		return sr.ChildNodes()
	}
	if n.LocalName() == "slot" && n.Parent().Type() != DocumentNode {
		if root := n.Root(); root.Type() == FragmentNode {
			var out []Node
			for _, c := range root.Host().ChildNodes() {
				if c.AssignedSlot() == n {
					out = append(out, c)
				}
			}
			if len(out) > 0 {
				return out
			}
		}
	}
	return n.ChildNodes()
}

// prunes reports whether element e leaves itself and everything inside it
// out of the tree: it is not rendered, aria-hidden or inert.
func (a *ax) prunes(e Node) bool {
	if e.ComputedStyle("display") == "none" {
		return true
	}
	if v, _ := e.ariaAttr("aria-hidden"); strings.EqualFold(strings.TrimSpace(v), "true") {
		return true
	}
	return e.inert()
}

// closedDetails reports whether details element d is closed, hiding n,
// what it holds but its summary.
func (a *ax) closedDetails(d, n Node) bool {
	if d.LocalName() != "details" || d.HasAttr("open") || !d.isHTML() {
		return false
	}
	return n != detailsSummary(d) && !detailsSummary(d).Contains(n)
}

// detailsSummary is details element d's summary, its first summary child.
func detailsSummary(d Node) Node {
	for _, c := range d.Children() {
		if c.LocalName() == "summary" && c.isHTML() {
			return c
		}
	}
	return Node{}
}

// hidden reports whether element e is hidden itself: by an element that
// prunes it, or by visibility.
func (a *ax) hidden(e Node) bool {
	if a.prunes(e) {
		return true
	}
	v := e.ComputedStyle("visibility")
	return v == "hidden" || v == "collapse"
}

// children adds the nodes of the tree in n to to, in tree order.
func (a *ax) children(n Node, to *AXNode) {
	var details Node
	if n.Type() == ElementNode && n.LocalName() == "details" && !n.HasAttr("open") && n.isHTML() {
		details = detailsSummary(n)
	}
	for _, c := range axChildren(n) {
		switch c.Type() {
		case TextNode:
			if t := a.rendered(c); strings.TrimSpace(t) != "" && !a.hiddenText(n) {
				to.Children = append(to.Children, &AXNode{Node: c, Role: "text", Value: t})
			}
		case ElementNode:
			if n.LocalName() == "details" && n.Type() == ElementNode && c != details && !n.HasAttr("open") {
				continue
			}
			if a.prunes(c) {
				continue
			}
			if a.hidden(c) {
				// What it holds may be visible again.
				a.children(c, to)
				continue
			}
			x := a.node(c)
			if presentational(x.Role) {
				a.children(c, to)
				continue
			}
			a.children(c, &x)
			to.Children = append(to.Children, &x)
		}
	}
}

// hiddenText reports whether the text in element e is hidden.
func (a *ax) hiddenText(e Node) bool {
	if e.Type() != ElementNode {
		return false
	}
	v := e.ComputedStyle("visibility")
	return v == "hidden" || v == "collapse"
}

// node is element e's node, without its children.
func (a *ax) node(e Node) AXNode {
	x := AXNode{Node: e, Role: a.role(e)}
	x.Name = a.name(e, nameRoot, map[Node]bool{})
	a.states(e, &x)
	return x
}

// ariaRoles are the roles of WAI-ARIA 1.2 and the ones Chrome takes from
// 1.3 that an element's role attribute may give it; abstract roles are
// not among them.
var ariaRoles = map[string]bool{}

func init() {
	for _, r := range strings.Fields(`alert alertdialog application article banner blockquote button caption
cell checkbox code columnheader combobox comment complementary contentinfo definition deletion dialog
directory document emphasis feed figure form generic grid gridcell group heading img image insertion link
list listbox listitem log main mark marquee math menu menubar menuitem menuitemcheckbox menuitemradio
meter navigation none note option paragraph presentation progressbar radio radiogroup region row
rowgroup rowheader scrollbar search searchbox sectionfooter sectionheader separator slider spinbutton
status strong subscript suggestion superscript switch tab table tablist tabpanel term textbox time
timer toolbar tooltip tree treegrid treeitem`) {
		ariaRoles[r] = true
	}
}

// role is element e's role: the first token of its role attribute that is
// a role, else the one HTML-AAM maps it to.
func (a *ax) role(e Node) string {
	if v, ok := e.ariaAttr("role"); ok {
		for _, r := range strings.Fields(strings.ToLower(v)) {
			if ariaRoles[r] {
				if r == "image" {
					r = "img"
				}
				return r
			}
		}
	}
	return a.implicitRole(e)
}

// implicitRole is the role HTML-AAM maps element e to, as Chrome does.
func (a *ax) implicitRole(e Node) string {
	if !e.isHTML() {
		// Chrome's AXNodeObject gives MathML's math element kMathMLMath,
		// ARIA's math.
		if e.p.doc.NS(e.ref()) == dom.NSMathML && e.LocalName() == "math" {
			return "math"
		}
		return "generic"
	}
	switch e.LocalName() {
	case "a", "area":
		if e.HasAttr("href") {
			return "link"
		}
	case "article":
		return "article"
	case "aside":
		if a.inSection(e, false) && !a.named(e) {
			return "generic"
		}
		return "complementary"
	case "blockquote":
		return "blockquote"
	case "iframe":
		// Chrome's AXNodeObject gives an iframe kIframe, named by its
		// title or aria-label.
		return "iframe"
	case "button":
		return "button"
	case "caption":
		return "caption"
	case "code":
		return "code"
	case "datalist":
		return "listbox"
	case "dd":
		return "definition"
	case "del", "s":
		return "deletion"
	case "details", "fieldset", "optgroup":
		return "group"
	case "dfn", "dt":
		return "term"
	case "dialog":
		return "dialog"
	case "em":
		return "emphasis"
	case "figure":
		return "figure"
	case "footer":
		if a.inSection(e, true) {
			return "sectionfooter"
		}
		return "contentinfo"
	case "form":
		if a.named(e) {
			return "form"
		}
	case "h1", "h2", "h3", "h4", "h5", "h6":
		return "heading"
	case "header":
		if a.inSection(e, true) {
			return "sectionheader"
		}
		return "banner"
	case "hr":
		return "separator"
	case "img":
		if v, ok := e.Attr("alt"); ok && v == "" && !e.HasAttr("title") && !e.HasAttr("aria-label") && !e.HasAttr("aria-labelledby") {
			return "none"
		}
		return "img"
	case "input":
		return a.inputRole(e)
	case "ins":
		return "insertion"
	case "li":
		return "listitem"
	case "main":
		return "main"
	case "menu", "ol", "ul":
		return "list"
	case "meter":
		return "meter"
	case "nav":
		return "navigation"
	case "option":
		return "option"
	case "output":
		return "status"
	case "p":
		return "paragraph"
	case "progress":
		return "progressbar"
	case "search":
		return "search"
	case "section":
		if a.named(e) {
			return "region"
		}
	case "select":
		if e.HasAttr("multiple") {
			return "listbox"
		}
		if v, ok := e.Attr("size"); ok {
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 1 {
				return "listbox"
			}
		}
		return "combobox"
	case "strong":
		return "strong"
	case "sub":
		return "subscript"
	case "summary":
		if d := e.Parent(); !d.IsZero() && d.LocalName() == "details" && detailsSummary(d) == e {
			return "button"
		}
	case "sup":
		return "superscript"
	case "table":
		return "table"
	case "tbody", "thead", "tfoot":
		return "rowgroup"
	case "td":
		if grid(e) {
			return "gridcell"
		}
		return "cell"
	case "textarea":
		return "textbox"
	case "th":
		return a.headerRole(e)
	case "time":
		return "time"
	case "tr":
		return "row"
	}
	return "generic"
}

// named reports whether element e has a name of its own, from its
// aria-labelledby, aria-label or title, which makes a section a region,
// and a form, or an aside in a section, a landmark.
func (a *ax) named(e Node) bool {
	if v, ok := e.Attr("aria-labelledby"); ok {
		for _, id := range strings.Fields(v) {
			if r := byIDIn(e, id); !r.IsZero() && strings.TrimSpace(a.name(r, nameReferred, map[Node]bool{})) != "" {
				return true
			}
		}
	}
	for _, at := range []string{"aria-label", "title"} {
		if v, ok := e.Attr(at); ok && strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}

// inSection reports whether element e is inside sectioning content, or
// main if withMain, where a header or footer, or an aside, is the
// section's rather than the page's, as HTML-AAM scopes them.
func (a *ax) inSection(e Node, withMain bool) bool {
	for p := axParent(e); !p.IsZero() && p.Type() == ElementNode; p = axParent(p) {
		switch p.LocalName() {
		case "article", "aside", "nav", "section":
			return true
		case "main":
			if withMain {
				return true
			}
		}
		if r, ok := p.ariaAttr("role"); ok {
			switch strings.TrimSpace(r) {
			case "article", "complementary", "navigation", "region":
				return true
			case "main":
				if withMain {
					return true
				}
			}
		}
	}
	return false
}

// inputRole is the role of input element e, by its type.
func (a *ax) inputRole(e Node) string {
	t, _ := e.Attr("type")
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "button", "image", "reset", "submit", "file":
		return "button"
	case "checkbox":
		return "checkbox"
	case "radio":
		return "radio"
	case "range":
		return "slider"
	case "number":
		return "spinbutton"
	case "search":
		if e.HasAttr("list") {
			return "combobox"
		}
		return "searchbox"
	case "hidden":
		return "none"
	}
	if e.HasAttr("list") {
		return "combobox"
	}
	return "textbox"
}

// grid reports whether table cell e is in a table whose role is grid or
// treegrid, whose cells are a grid's, as Chrome has them.
func grid(e Node) bool {
	for t := e.Parent(); !t.IsZero() && t.Type() == ElementNode; t = t.Parent() {
		if t.LocalName() == "table" {
			r, _ := t.ariaAttr("role")
			for _, f := range strings.Fields(strings.ToLower(r)) {
				if ariaRoles[f] {
					return f == "grid" || f == "treegrid"
				}
			}
			return false
		}
	}
	return false
}

// inGrid reports whether row e is a grid's or a treegrid's, rather than
// a table's, whose rows Chrome names from what they hold.
func (a *ax) inGrid(e Node) bool {
	for t := e.Parent(); !t.IsZero() && t.Type() == ElementNode; t = t.Parent() {
		switch a.role(t) {
		case "grid", "treegrid":
			return true
		case "table":
			return false
		}
	}
	return false
}

// headerRole is th element e's role: a column's header, or a row's, as
// its scope says or, without one, as Chrome guesses: a row's if the row
// has cells that are not headers.
func (a *ax) headerRole(e Node) string {
	switch s, _ := e.Attr("scope"); strings.ToLower(strings.TrimSpace(s)) {
	case "row", "rowgroup":
		return "rowheader"
	case "col", "colgroup":
		return "columnheader"
	}
	row := e.Parent()
	if !row.IsZero() && row.Parent().LocalName() == "thead" {
		return "columnheader"
	}
	for _, c := range row.Children() {
		if c.LocalName() == "td" {
			return "rowheader"
		}
	}
	return "columnheader"
}

// fromContent are the roles whose name, with nothing else to give it,
// comes from what the element holds, as Chrome takes it.
var fromContent = map[string]bool{"button": true, "cell": true, "checkbox": true, "columnheader": true,
	"gridcell": true, "heading": true, "link": true, "menuitem": true, "menuitemcheckbox": true,
	"menuitemradio": true, "option": true, "radio": true, "rowheader": true, "switch": true, "tab": true,
	"tooltip": true, "treeitem": true, "caption": true, "term": true}

// How a name is computed: for the node asked about, for a node inside
// it, or for one aria-labelledby refers to, or inside such a node.
type nameMode uint8

const (
	nameRoot nameMode = iota
	nameInside
	nameReferred
)

// name is element e's accessible name, by Accessible Name and Description
// Computation 1.2, its whitespace collapsed; seen are the elements whose
// names are being computed, which a reference back to one adds nothing.
func (a *ax) name(e Node, mode nameMode, seen map[Node]bool) string {
	if seen[e] {
		return ""
	}
	seen[e] = true
	defer delete(seen, e)
	// 2B: the elements aria-labelledby refers to, unless reached by one.
	if mode != nameReferred {
		if v, ok := e.Attr("aria-labelledby"); ok {
			var parts []string
			for _, id := range strings.Fields(v) {
				if r := byIDIn(e, id); !r.IsZero() {
					// What a reference names takes no reference on, so
					// it cannot come back round: it may name e itself.
					if s := a.name(r, nameReferred, map[Node]bool{}); s != "" {
						parts = append(parts, s)
					}
				}
			}
			if s := strings.Join(parts, " "); strings.TrimSpace(s) != "" {
				return collapse(s, false)
			}
		}
	}
	role := a.role(e)
	// 2C: a control inside the element named gives its value.
	if mode != nameRoot {
		if v, ok := a.controlValue(e, role); ok {
			return v
		}
	}
	// 2D: aria-label.
	if v, ok := e.ariaAttr("aria-label"); ok && strings.TrimSpace(v) != "" {
		return collapse(v, false)
	}
	// 2E: what the host language gives it.
	if s, ok := a.native(e, role, seen); ok {
		return collapse(s, false)
	}
	// 2F: what it holds.
	if mode != nameRoot || fromContent[role] || role == "row" && a.inGrid(e) {
		if s := a.content(e, mode, seen); strings.TrimSpace(s) != "" {
			return collapse(s, false)
		}
	}
	// 2I: its tooltip, or a text field's placeholder.
	if v, ok := e.Attr("title"); ok && strings.TrimSpace(v) != "" {
		return collapse(v, false)
	}
	if role == "textbox" || role == "searchbox" || role == "combobox" {
		if v, ok := e.Attr("placeholder"); ok {
			return collapse(v, false)
		}
	}
	return ""
}

// controlValue is the value a control inside an element being named
// gives its name: a text field's, a select's chosen options', or a range
// or number's.
func (a *ax) controlValue(e Node, role string) (string, bool) {
	switch role {
	case "textbox", "searchbox":
		if e.IsTextField() || e.LocalName() == "textarea" {
			return e.Value(), true
		}
	case "combobox", "listbox":
		if e.LocalName() == "select" {
			var parts []string
			for _, o := range e.Children() {
				if o.LocalName() == "option" && o.Selected() {
					parts = append(parts, o.Text())
				}
			}
			return strings.Join(parts, " "), true
		}
	case "slider", "spinbutton":
		if v, ok := e.ariaAttr("aria-valuetext"); ok {
			return v, true
		}
		if e.LocalName() == "input" {
			return e.Value(), true
		}
		if v, ok := e.ariaAttr("aria-valuenow"); ok {
			return v, true
		}
	}
	return "", false
}

// native is the name HTML gives element e of role role: its labels', a
// button's value, an image's alt text, a table's caption, a fieldset's
// legend.
func (a *ax) native(e Node, role string, seen map[Node]bool) (string, bool) {
	if !e.isHTML() {
		return "", false
	}
	switch e.LocalName() {
	case "input":
		t, _ := e.Attr("type")
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "submit", "reset", "button":
			if v, ok := e.Attr("value"); ok {
				return v, true
			}
			switch strings.ToLower(strings.TrimSpace(t)) {
			case "submit":
				return "Submit", true
			case "reset":
				return "Reset", true
			}
			return "", false
		case "image":
			if v, ok := e.Attr("alt"); ok && strings.TrimSpace(v) != "" {
				return v, true
			}
			if v, ok := e.Attr("value"); ok && strings.TrimSpace(v) != "" {
				return v, true
			}
			return "Submit", true
		case "hidden":
			return "", false
		}
		return a.labels(e, seen)
	case "select", "textarea", "button", "meter", "output", "progress":
		return a.labels(e, seen)
	case "img", "area":
		v, ok := e.Attr("alt")
		return v, ok && v != ""
	case "table":
		for _, c := range e.Children() {
			if c.LocalName() == "caption" {
				s := a.content(c, nameInside, seen)
				return s, s != ""
			}
		}
	case "fieldset":
		for _, c := range e.Children() {
			if c.LocalName() == "legend" {
				s := a.content(c, nameInside, seen)
				return s, s != ""
			}
		}
	default:
		if e.FormAssociated() {
			return a.labels(e, seen)
		}
	}
	return "", false
}

// labels is the text of the label elements of labelable element e, those
// whose for attribute names it and the one it is in, in tree order.
func (a *ax) labels(e Node, seen map[Node]bool) (string, bool) {
	was := a.labelling
	a.labelling = e
	defer func() { a.labelling = was }()
	var parts []string
	id := e.ID()
	root := e.Root()
	var walk func(n Node)
	walk = func(n Node) {
		for _, c := range n.Children() {
			if c.LocalName() == "label" && c.isHTML() && a.labels1(c, e, id) {
				if s := a.name(c, nameInside, seen); strings.TrimSpace(s) != "" {
					parts = append(parts, s)
				}
			}
			walk(c)
		}
	}
	walk(root)
	l := strings.Join(parts, " ")
	return l, l != ""
}

// labels1 reports whether label l labels element e, whose id is id.
func (a *ax) labels1(l, e Node, id string) bool {
	if f, ok := l.Attr("for"); ok {
		return id != "" && f == id
	}
	for c := e.Parent(); !c.IsZero(); c = c.Parent() {
		if c == l {
			return a.firstLabelable(l) == e
		}
	}
	return false
}

// firstLabelable is the first labelable element in label l, which it
// labels when it names none.
func (a *ax) firstLabelable(l Node) Node {
	var found Node
	var walk func(n Node) bool
	walk = func(n Node) bool {
		for _, c := range n.Children() {
			switch c.LocalName() {
			case "button", "meter", "output", "progress", "select", "textarea":
				found = c
				return true
			case "input":
				if t, _ := c.Attr("type"); !strings.EqualFold(strings.TrimSpace(t), "hidden") {
					found = c
					return true
				}
			}
			if c.FormAssociated() {
				found = c
				return true
			}
			if walk(c) {
				return true
			}
		}
		return false
	}
	walk(l)
	return found
}

// content is the text of what element e holds, for its name: its text,
// and the names of the elements in it, block boxes set apart by spaces.
func (a *ax) content(e Node, mode nameMode, seen map[Node]bool) string {
	var b strings.Builder
	sub := nameInside
	if mode == nameReferred {
		sub = nameReferred
	}
	// apart is set after a block, and space after text that is all
	// whitespace, which sets apart what comes next, if anything does.
	apart, space := false, false
	add := func(s string, isBlock bool) {
		if strings.TrimSpace(s) == "" && s != "" && !isBlock {
			space = b.Len() > 0
			return
		}
		if s == "" {
			return
		}
		if (apart || isBlock || space) && b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(s)
		apart, space = isBlock, false
	}
	for _, c := range axChildren(e) {
		switch c.Type() {
		case TextNode:
			if mode == nameReferred || !a.hiddenText(e) {
				add(a.rendered(c), false)
			}
		case ElementNode:
			if c == a.labelling || mode != nameReferred && a.prunes(c) {
				continue
			}
			if c.LocalName() == "br" {
				add("\n", false)
				continue
			}
			add(a.name(c, sub, seen), block(c))
		}
	}
	return b.String()
}

// rendered is text node t's text as laid out, as Chrome names from it:
// its whitespace collapsed unless its style keeps it, a space dropped that
// follows another or starts or ends its block's line. A text node not
// laid out gives its whitespace collapsed.
func (a *ax) rendered(t Node) string {
	if s, ok := a.text[t]; ok {
		return s
	}
	c := axParent(t)
	for !c.IsZero() && c.Type() == ElementNode && inlineLevel(c) {
		c = axParent(c)
	}
	if !c.IsZero() {
		a.layText(c)
	}
	if s, ok := a.text[t]; ok {
		return s
	}
	return collapse(t.Text(), false)
}

// inlineLevel reports whether element e's box, if it has one, is inline
// and holds text of its block's lines, rather than being a block of its
// own or an atom on them.
func inlineLevel(e Node) bool {
	if atom(e) {
		return false
	}
	switch e.ComputedStyle("display") {
	case "inline", "contents", "ruby", "ruby-text":
		return true
	}
	return false
}

// atom reports whether element e sits on its line as one piece: a
// replaced element or a form control.
func atom(e Node) bool {
	switch e.LocalName() {
	case "img", "input", "select", "textarea", "button", "video", "audio", "canvas", "iframe", "embed", "object", "svg", "meter", "progress":
		return true
	}
	return false
}

// layText sets the laid-out text of each text node on the lines of block
// c, as CSS Text's white space processing has it, leaving out the breaks
// that wrapping lines adds.
func (a *ax) layText(c Node) {
	var last Node
	// space is set once the text so far ends in a space that collapses,
	// and start while nothing is on the line.
	space, start := false, true
	end := func() {
		if space && !last.IsZero() {
			a.text[last] = strings.TrimSuffix(a.text[last], " ")
		}
		space, start, last = false, true, Node{}
	}
	var walk func(n Node)
	walk = func(n Node) {
		for _, k := range axChildren(n) {
			switch k.Type() {
			case TextNode:
				ws := n.ComputedStyle("white-space-collapse")
				if ws == "preserve" || ws == "break-spaces" {
					s := k.Text()
					a.text[k] = s
					if s != "" {
						space, start, last = false, false, Node{}
					}
					continue
				}
				var b strings.Builder
				for _, r := range k.Text() {
					switch r {
					case ' ', '\t', '\n', '\r', '\f':
						if !space && !start {
							b.WriteByte(' ')
							space = true
						}
						continue
					}
					b.WriteRune(r)
					space, start = false, false
				}
				a.text[k] = b.String()
				if space {
					last = k
				}
			case ElementNode:
				switch {
				case k.ComputedStyle("display") == "none":
				case k.LocalName() == "br":
					end()
				case inlineLevel(k):
					walk(k)
				case strings.HasPrefix(k.ComputedStyle("display"), "inline") || atom(k):
					space, start, last = false, false, Node{}
				default:
					end()
				}
			}
		}
	}
	walk(c)
	end()
}

// block reports whether element e is laid out as a block, which sets its
// text apart in a name.
func block(e Node) bool {
	switch e.ComputedStyle("display") {
	case "inline", "contents", "none", "":
		return false
	}
	return true
}

// byIDIn is the element whose id is id in the tree n is in, the zero Node
// for none.
func byIDIn(n Node, id string) Node {
	var found Node
	var walk func(n Node) bool
	walk = func(n Node) bool {
		for _, c := range n.Children() {
			if c.ID() == id {
				found = c
				return true
			}
			if walk(c) {
				return true
			}
		}
		return false
	}
	walk(n.Root())
	return found
}

// collapse collapses the runs of whitespace in s, trimming them at its
// ends if trim.
func collapse(s string, trim bool) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		switch r {
		case ' ', '\t', '\n', '\r', '\f':
			space = true
			continue
		}
		if space && (b.Len() > 0 || !trim) {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	if space && !trim {
		b.WriteByte(' ')
	}
	return b.String()
}

// states sets element e's states in x.
func (a *ax) states(e Node, x *AXNode) {
	html := e.isHTML()
	switch x.Role {
	case "checkbox", "radio", "switch", "menuitemcheckbox", "menuitemradio":
		x.Checked = "false"
		if html && e.LocalName() == "input" {
			switch {
			case x.Role == "checkbox" && e.Indeterminate():
				x.Checked = "mixed"
			case e.Checked():
				x.Checked = "true"
			}
		} else if v, ok := e.ariaAttr("aria-checked"); ok {
			x.Checked = tristate(v)
		}
	case "heading":
		x.Level = 2
		if n, err := strconv.Atoi(strings.TrimPrefix(e.LocalName(), "h")); err == nil && html && len(e.LocalName()) == 2 {
			x.Level = n
		}
		if v, ok := e.ariaAttr("aria-level"); ok {
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
				x.Level = n
			}
		}
	case "listitem":
		for p := axParent(e); !p.IsZero() && p.Type() == ElementNode; p = axParent(p) {
			if a.role(p) == "list" {
				x.Level++
			}
		}
	case "option":
		x.Selected = "false"
		if html && e.LocalName() == "option" && e.Selected() {
			x.Selected = "true"
		}
	case "combobox":
		x.Expanded = "false"
	case "textbox", "searchbox":
		if e.IsTextField() || e.LocalName() == "textarea" {
			x.Value = e.Value()
		}
	}
	if x.Role == "button" && html && e.LocalName() == "summary" {
		x.Expanded = strconv.FormatBool(e.Parent().HasAttr("open"))
	}
	if v, ok := e.ariaAttr("aria-expanded"); ok {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true", "false":
			x.Expanded = strings.ToLower(strings.TrimSpace(v))
		}
	}
	if v, ok := e.ariaAttr("aria-pressed"); ok && x.Role == "button" {
		if s := tristate(v); s != "false" || strings.EqualFold(strings.TrimSpace(v), "false") {
			x.Pressed = s
		}
	}
	if v, ok := e.ariaAttr("aria-selected"); ok && x.Selected == "" {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true", "false":
			x.Selected = strings.ToLower(strings.TrimSpace(v))
		}
	}
	x.Disabled = e.AXDisabled()
	x.Focused = e == a.focused
}

// presentational reports whether role is one the tree leaves out, its
// element's children standing in its place.
func presentational(role string) bool { return role == "none" || role == "presentation" }

// tristate is aria-checked or aria-pressed value v: "true", "mixed" or
// "false".
func tristate(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true":
		return "true"
	case "mixed":
		return "mixed"
	}
	return "false"
}

// AXDisabled reports whether element e is disabled as its accessibility
// node has it: a form control that is, or one with aria-disabled, or
// inside one.
func (e Node) AXDisabled() bool {
	if e.Disabled() {
		return true
	}
	for p := e; !p.IsZero() && p.Type() == ElementNode; p = axParent(p) {
		if v, ok := p.ariaAttr("aria-disabled"); ok {
			return strings.EqualFold(strings.TrimSpace(v), "true")
		}
	}
	return false
}
