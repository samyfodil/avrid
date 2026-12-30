package js

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/cssom"
	"github.com/samyfodil/avrid/page"
	wjs "github.com/samyfodil/warp/js"
	"golang.org/x/net/publicsuffix"
)

// shadowInits is the order attachShadow takes a shadow root's init in, and
// the bits shadowInit gives it as: closed, delegatesFocus, serializable,
// clonable.
var shadowInits = [...]page.ShadowInit{page.ShadowClosed, page.ShadowDelegatesFocus, page.ShadowSerializable, page.ShadowClonable}

// host is the object of host functions the prelude builds the DOM on. Only
// the prelude's closure holds it.
func (r *Runtime) host() wjs.Value {
	vm, p := r.vm, r.page
	h, err := vm.NewObject()
	if err != nil {
		panic(err)
	}
	undef := wjs.Value{}
	val := r.val
	sval := func(s string) wjs.Value {
		v, err := vm.String(s)
		if err != nil {
			panic(err)
		}
		return v
	}
	// num is argument i, a number the prelude passes.
	num := func(c wjs.FunctionCall, i int) float64 {
		f, err := c.Argument(i).ToNumber()
		if err != nil {
			panic(err)
		}
		return f
	}
	array := func(vs ...wjs.Value) wjs.Value {
		a, err := vm.NewArray(vs...)
		if err != nil {
			panic(err)
		}
		return a
	}
	// node is the node of the handle that is argument i. A host function
	// given first a node of another window's document in the VM runs as
	// that window's.
	node := func(c wjs.FunctionCall, i int) page.Node {
		if i == 0 {
			return r.receiver(uint32(num(c, i)), false)
		}
		return p.NodeOf(uint32(num(c, i)))
	}
	str := func(c wjs.FunctionCall, i int) string { return c.Argument(i).String() }
	handle := func(n page.Node) wjs.Value { return r.handleOf(n) }
	handles := func(ns []page.Node) wjs.Value {
		vs := make([]wjs.Value, len(ns))
		for i, n := range ns {
			vs[i] = handle(n)
		}
		return array(vs...)
	}
	set := func(name string, fn func(c wjs.FunctionCall) (wjs.Value, error)) {
		f, err := vm.NewLentFunction(name, r.lend(name, fn))
		if err == nil {
			err = h.Set(name, f)
		}
		if err != nil {
			panic(err)
		}
	}
	set("dialog", func(c wjs.FunctionCall) (wjs.Value, error) {
		kind, msg := str(c, 0), str(c, 1)
		if r.opt.Dialog == nil {
			if kind == "alert" && r.opt.Console != nil {
				r.opt.Console("alert", msg)
			}
			return val(nil), nil
		}
		text, ok := r.opt.Dialog(kind, msg, str(c, 2))
		if !ok {
			return val(nil), nil
		}
		return val(text), nil
	})
	set("automated", func(c wjs.FunctionCall) (wjs.Value, error) {
		var s []byte
		if v := c.Argument(1); !v.IsUndefined() {
			s = []byte(v.String())
		}
		r.automated(int(num(c, 0)), s, nil)
		return undef, nil
	})
	set("automateFailed", func(c wjs.FunctionCall) (wjs.Value, error) {
		r.automated(int(num(c, 0)), nil, &Thrown{Message: str(c, 1), Stack: str(c, 2)})
		return undef, nil
	})
	// get adds a host function of one node that returns a value.
	get := func(name string, fn func(n page.Node) any) {
		set(name, func(c wjs.FunctionCall) (wjs.Value, error) { return val(fn(node(c, 0))), nil })
	}
	// nodes is the nodes of array a of handles.
	nodes := func(a wjs.Value) ([]page.Node, error) {
		n, err := a.Get("length")
		if err != nil {
			return nil, err
		}
		k, err := n.ToNumber()
		if err != nil {
			return nil, err
		}
		ns := make([]page.Node, int(k))
		for i := range ns {
			v, err := a.Get(strconv.Itoa(i))
			if err != nil {
				return nil, err
			}
			f, err := v.ToNumber()
			if err != nil {
				return nil, err
			}
			ns[i] = p.NodeOf(uint32(f))
		}
		return ns, nil
	}
	nodeOf := func(name string, fn func(n page.Node) page.Node) {
		set(name, func(c wjs.FunctionCall) (wjs.Value, error) { return handle(fn(node(c, 0))), nil })
	}

	r.docHandle = r.give(p.Document())
	for k, v := range map[string]uint32{"window": r.give(p.Window()), "document": r.docHandle} {
		if err := h.Set(k, v); err != nil {
			panic(err)
		}
	}
	set("now", func(wjs.FunctionCall) (wjs.Value, error) { return vm.Number(r.ms()), nil })
	set("viewport", func(wjs.FunctionCall) (wjs.Value, error) {
		w, ht := p.Viewport()
		return array(val(w), val(ht)), nil
	})
	set("url", func(wjs.FunctionCall) (wjs.Value, error) {
		if u := p.DocumentURL(); u != "" {
			return val(u), nil
		}
		return val("about:blank"), nil
	})
	set("base", func(wjs.FunctionCall) (wjs.Value, error) {
		if u := p.BaseURL(); u != "" {
			return val(u), nil
		}
		return val("about:blank"), nil
	})
	set("quirks", func(wjs.FunctionCall) (wjs.Value, error) { return val(p.Quirks()), nil })
	set("pdf", func(wjs.FunctionCall) (wjs.Value, error) { return val(p.PDF() != nil), nil })
	// pdfEmbed reports whether an element is a PDF's plugin: a PDF
	// document's embed, or an object or embed that shows a PDF.
	set("pdfEmbed", func(c wjs.FunctionCall) (wjs.Value, error) {
		n := node(c, 0)
		_, _, ok := p.ObjectPDF(n)
		return val(ok || p.PDFEmbed(n)), nil
	})
	set("referrer", func(wjs.FunctionCall) (wjs.Value, error) { return val(r.opt.Referrer), nil })
	set("open", func(wjs.FunctionCall) (wjs.Value, error) {
		if len(r.writes) == 0 && (r.loaded || r.opened != nil) {
			r.openPage()
		}
		return undef, nil
	})
	set("close", func(wjs.FunctionCall) (wjs.Value, error) {
		if len(r.writes) > 0 {
			r.closing = r.opened != nil
		} else if r.opened != nil {
			r.closePage()
		}
		return undef, nil
	})
	set("undetectable", r.undetectable)
	set("windowProperties", r.windowProperties)
	set("namedDocument", r.namedDocument)
	set("console", func(c wjs.FunctionCall) (wjs.Value, error) {
		if r.opt.Console != nil {
			r.opt.Console(str(c, 0), str(c, 1))
		}
		return undef, nil
	})
	set("write", func(c wjs.FunctionCall) (wjs.Value, error) {
		switch {
		case len(r.writes) > 0:
			r.writes[len(r.writes)-1](str(c, 0))
			return val("parsed"), nil
		case r.later:
			return val("ignored"), nil
		case r.opened == nil && !r.loaded:
			return val("none"), nil
		}
		// A write with no parser to take it opens the document, once the
		// one that loaded it is done, as in Chrome.
		if r.opened == nil {
			r.openPage()
		}
		if s := r.opened; s != nil {
			s.Write(str(c, 0))
			if r.closing && r.opened == s {
				r.closePage()
			}
			r.renameFrames()
		}
		return val("parsed"), nil
	})
	set("resolveSpecifier", func(c wjs.FunctionCall) (wjs.Value, error) {
		spec := str(c, 1)
		u, err := r.imports.resolve(spec, r.moduleBase(str(c, 0)))
		if e, ok := err.(*errResolve); ok {
			return wjs.Value{}, r.vm.ThrowTypeError("Failed to resolve module specifier %s: %s", spec, e.why)
		}
		return val(u), nil
	})
	// syntaxAt is the script URL, line and column of SyntaxError e of a
	// script that did not compile, as it is reported, or nothing.
	set("syntaxAt", func(c wjs.FunctionCall) (wjs.Value, error) {
		if s := r.syntax; s.v.StrictEquals(c.Argument(0)) && s.site.Resource != "" {
			return r.vm.ToValue([]any{s.site.Resource, s.site.Line, s.site.StartColumn + 1})
		}
		return undef, nil
	})
	set("reportError", func(c wjs.FunctionCall) (wjs.Value, error) {
		msg := str(c, 0)
		// One of a script that did not compile says where, as Chrome's
		// console does.
		if site := r.syntax.site; site.Resource != "" {
			msg += fmt.Sprintf(" (at %s:%d:%d)", site.Resource, site.Line, site.StartColumn+1)
		}
		r.report(&ScriptError{Message: msg})
		if r.isWorker && r.owner != nil && len(c.Arguments) > 1 {
			line, _ := c.Argument(3).ToNumber()
			col, _ := c.Argument(4).ToNumber()
			f := &fault{message: str(c, 1), filename: str(c, 2), lineno: int(line), colno: int(col)}
			if r.sharedOf != nil {
				r.sharedOf.failed(r, f)
			} else {
				r.owner.inbox = append(r.owner.inbox, delivery{kind: toError, to: r.self, fault: f})
			}
		}
		return undef, nil
	})

	// The tree.
	get("type", func(n page.Node) any { return int(n.Type()) })
	get("name", func(n page.Node) any { return n.NodeName() })
	get("publicId", func(n page.Node) any {
		pub, _ := n.DoctypeIDs()
		return pub
	})
	get("systemId", func(n page.Node) any {
		_, sys := n.DoctypeIDs()
		return sys
	})
	set("local", func(c wjs.FunctionCall) (wjs.Value, error) { return r.atom(node(c, 0).LocalName()), nil })
	set("ns", func(c wjs.FunctionCall) (wjs.Value, error) {
		if s := node(c, 0).Namespace(); s != "" {
			return r.atom(s), nil
		}
		return val(nil), nil
	})
	nodeOf("parent", page.Node.Parent)
	nodeOf("first", page.Node.FirstChild)
	nodeOf("last", page.Node.LastChild)
	nodeOf("next", page.Node.NextSibling)
	nodeOf("prev", page.Node.PreviousSibling)
	nodeOf("content", page.Node.Content)
	nodeOf("host", page.Node.Host)
	nodeOf("assignedSlot", page.Node.AssignedSlot)
	nodeOf("shadowRoot", func(n page.Node) page.Node {
		s, _ := n.ShadowRoot()
		return s
	})
	get("shadowClosed", func(n page.Node) any {
		_, closed := n.ShadowRoot()
		return closed
	})
	set("customIn", func(c wjs.FunctionCall) (wjs.Value, error) { return handles(node(c, 0).CustomElements()), nil })
	set("define", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).Define()
		return undef, nil
	})
	set("attachShadow", func(c wjs.FunctionCall) (wjs.Value, error) {
		var init page.ShadowInit
		for i, f := range shadowInits {
			if c.Argument(i + 1).ToBoolean() {
				init |= f
			}
		}
		s, err := node(c, 0).AttachShadow(init)
		return handle(s), err
	})
	get("shadowInit", func(n page.Node) any {
		init, bits := n.ShadowInit(), 0
		for i, f := range shadowInits {
			if init&f != 0 {
				bits |= 1 << i
			}
		}
		return bits
	})
	set("children", func(c wjs.FunctionCall) (wjs.Value, error) {
		n := node(c, 0)
		if c.Argument(1).ToBoolean() {
			return handles(n.Children()), nil
		}
		return handles(n.ChildNodes()), nil
	})
	set("contains", func(c wjs.FunctionCall) (wjs.Value, error) { return val(node(c, 0).Contains(node(c, 1))), nil })
	set("skipsContent", func(c wjs.FunctionCall) (wjs.Value, error) { return val(node(c, 0).SkipsContent()), nil })
	set("before", func(c wjs.FunctionCall) (wjs.Value, error) { return val(node(c, 0).Precedes(node(c, 1))), nil })
	set("insert", func(c wjs.FunctionCall) (wjs.Value, error) {
		parent := node(c, 0)
		child, before, err := r.inserting(parent, c)
		if err != nil {
			return undef, err
		}
		kids := []page.Node{child}
		if child.Type() == page.FragmentNode {
			kids = child.ChildNodes()
		}
		if err := parent.InsertBefore(child, before); err != nil {
			return undef, err
		}
		r.adopted(parent, kids)
		for _, k := range kids {
			r.inserted(k)
		}
		return undef, nil
	})
	set("remove", func(c wjs.FunctionCall) (wjs.Value, error) {
		child := node(c, 1)
		if err := node(c, 0).RemoveChild(child); err != nil {
			return undef, err
		}
		if child.Type() == page.ElementNode && hasFrame(child) {
			r.removedFrames()
		}
		return undef, nil
	})
	set("replace", func(c wjs.FunctionCall) (wjs.Value, error) {
		parent := node(c, 0)
		child, old, err := r.inserting(parent, c)
		if err != nil {
			return undef, err
		}
		kids := []page.Node{child}
		if child.Type() == page.FragmentNode {
			kids = child.ChildNodes()
		}
		if err := parent.ReplaceChild(child, old); err != nil {
			return undef, err
		}
		if old.Type() == page.ElementNode && hasFrame(old) {
			r.removedFrames()
		}
		r.adopted(parent, kids)
		for _, k := range kids {
			r.inserted(k)
		}
		return undef, nil
	})
	set("clone", func(c wjs.FunctionCall) (wjs.Value, error) {
		return handle(node(c, 0).Clone(c.Argument(1).ToBoolean())), nil
	})
	// importNode is a copy of node 1 of another window's document in the
	// VM in document 0's page, adoptNode moves node 1 there, and pageOf
	// is the handle of the document of the page of another window that
	// has node 0, 0 if none has.
	set("importNode", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0)
		deep := c.Argument(2).ToBoolean()
		if n := node(c, 1); !n.IsZero() {
			return handle(n.Clone(deep)), nil
		}
		_, n := r.foreign(uint32(num(c, 1)))
		return handle(p.Import(n, deep)), nil
	})
	set("adoptNode", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0)
		if n := node(c, 1); !n.IsZero() {
			n.Remove()
			return undef, nil
		}
		r.moveIn(uint32(num(c, 1)))
		return undef, nil
	})
	set("pageOf", func(c wjs.FunctionCall) (wjs.Value, error) {
		if o, _ := r.foreign(uint32(num(c, 0))); o != nil {
			return val(o.give(o.page.Document())), nil
		}
		return val(0), nil
	})
	get("text", func(n page.Node) any { return n.Text() })
	set("setText", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).SetText(str(c, 1))
		r.removedFrames()
		return undef, nil
	})
	get("innerHTML", func(n page.Node) any { return n.InnerHTML() })
	get("outerHTML", func(n page.Node) any { return n.OuterHTML() })
	get("outerMarkup", func(n page.Node) any { return n.OuterMarkup() })
	get("isValue", func(n page.Node) any {
		if v, ok := n.IsValue(); ok {
			return v
		}
		return nil
	})
	set("setIsValue", func(c wjs.FunctionCall) (wjs.Value, error) {
		v := c.Argument(1)
		node(c, 0).SetIsValue(v.String(), !v.IsNull() && !v.IsUndefined())
		return undef, nil
	})
	set("getHTML", func(c wjs.FunctionCall) (wjs.Value, error) {
		roots, err := nodes(c.Argument(2))
		if err != nil {
			return undef, err
		}
		return val(node(c, 0).GetHTML(c.Argument(1).ToBoolean(), roots)), nil
	})
	// setInnerHTML parses argument 1 into node 0, with argument 3 attaching
	// its declarative shadow roots.
	set("setInnerHTML", func(c wjs.FunctionCall) (wjs.Value, error) {
		n := node(c, 0)
		set := n.SetInnerHTML
		if c.Argument(3).ToBoolean() {
			set = n.SetHTMLUnsafe
		}
		if err := set(str(c, 1)); err != nil {
			return undef, err
		}
		if n.Content().IsZero() {
			r.imagesIn(n)
		}
		r.removedFrames()
		if c.Argument(2).ToBoolean() {
			// createContextualFragment's and document.write's scripts
			// run as they are put in the document.
			r.inserted(n)
			return undef, nil
		}
		// The fragment parser marks the scripts it makes as already
		// started: those of innerHTML never run.
		if k := n.Content(); !k.IsZero() {
			n = k
		}
		ss, err := n.QuerySelectorAll("script")
		if err != nil {
			return undef, err
		}
		for _, s := range ss {
			s.SetFlags(s.Flags() | flagRan)
		}
		if n.Content().IsZero() && r.scripted(n) {
			r.bindIn(n)
			if n.IsConnected() && hasFrame(n) {
				r.framesIn(n)
			}
		}
		return undef, nil
	})

	// Attributes.
	set("getAttr", func(c wjs.FunctionCall) (wjs.Value, error) {
		if v, ok := node(c, 0).Attr(str(c, 1)); ok {
			return sval(v), nil
		}
		return val(nil), nil
	})
	set("hasToken", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.vm.Bool(node(c, 0).HasToken(str(c, 1), str(c, 2))), nil
	})
	set("setAttr", func(c wjs.FunctionCall) (wjs.Value, error) {
		n := node(c, 0)
		name := str(c, 1)
		if err := n.SetAttr(name, str(c, 2)); err != nil {
			return undef, err
		}
		if (name == "src" || name == "srcdoc") && n.LocalName() == "iframe" && n.IsConnected() {
			r.framesDue = true
			if !r.frameNavigating(n) {
				// The document stays, as one the user chose not to leave.
				if fd := r.frameOf(n); fd != nil {
					fd.src, fd.srcdoc = r.frameURL(n), srcdocOf(n)
				}
			}
		}
		return undef, nil
	})
	set("removeAttr", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).RemoveAttr(str(c, 1))
		return undef, nil
	})
	// attrAt is [namespace, prefix, local name] of the attribute getAttr
	// reads, nulls for none, or null.
	set("attrAt", func(c wjs.FunctionCall) (wjs.Value, error) {
		a, ok := node(c, 0).AttrNamed(str(c, 1))
		if !ok {
			return val(nil), nil
		}
		return val([]any{orNull(a.NS), orNull(a.Prefix), a.Local}), nil
	})
	// attrList is [namespace, prefix, local name] of each attribute, one
	// after the other.
	set("attrList", func(c wjs.FunctionCall) (wjs.Value, error) {
		as := node(c, 0).Attrs()
		out := make([]any, 0, 3*len(as))
		for _, a := range as {
			out = append(out, orNull(a.NS), orNull(a.Prefix), a.Local)
		}
		return val(out), nil
	})
	set("getAttrNS", func(c wjs.FunctionCall) (wjs.Value, error) {
		if v, ok := node(c, 0).AttrNS(str(c, 1), str(c, 2)); ok {
			return val(v), nil
		}
		return val(nil), nil
	})
	set("setAttrNS", func(c wjs.FunctionCall) (wjs.Value, error) {
		return undef, node(c, 0).SetAttrNS(str(c, 1), str(c, 2), str(c, 3), str(c, 4))
	})
	set("removeAttrNS", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).RemoveAttrNS(str(c, 1), str(c, 2))
		return undef, nil
	})
	set("attrNames", func(c wjs.FunctionCall) (wjs.Value, error) {
		as := node(c, 0).Attrs()
		names := make([]string, len(as))
		for i, a := range as {
			names[i] = a.Name
		}
		return val(names), nil
	})

	// Finding elements.
	set("qs", func(c wjs.FunctionCall) (wjs.Value, error) {
		n, err := node(c, 0).QuerySelector(str(c, 1))
		return handle(n), err
	})
	set("matches", func(c wjs.FunctionCall) (wjs.Value, error) {
		ok, err := node(c, 0).Matches(str(c, 1))
		return val(ok), err
	})
	set("closest", func(c wjs.FunctionCall) (wjs.Value, error) {
		n, err := node(c, 0).Closest(str(c, 1))
		return handle(n), err
	})
	set("byId", func(c wjs.FunctionCall) (wjs.Value, error) { return handle(p.ElementByID(str(c, 0))), nil })
	set("documentElement", func(wjs.FunctionCall) (wjs.Value, error) { return handle(p.DocumentElement()), nil })
	set("head", func(wjs.FunctionCall) (wjs.Value, error) { return handle(p.Head()), nil })
	set("body", func(wjs.FunctionCall) (wjs.Value, error) { return handle(p.Body()), nil })
	set("elementAt", func(c wjs.FunctionCall) (wjs.Value, error) {
		x, y := num(c, 0), num(c, 1)
		if w, ht := p.ClientSize(); x >= float64(w) || y >= float64(ht) {
			return val(nil), nil
		}
		sx, sy := p.ScrollPosition()
		return handle(p.ElementAt(x+sx, y+sy)), nil
	})
	// scroll is how far the viewport is scrolled, as window.scrollX and
	// scrollY count it, laid out first if its argument is true.
	set("scroll", func(c wjs.FunctionCall) (wjs.Value, error) {
		x, y := p.WindowScroll(len(c.Arguments) > 0 && c.Arguments[0].ToBoolean())
		return array(val(x), val(y)), nil
	})
	// caretAt is where the caret goes for a point of the viewport: a node
	// and an offset in it, or null.
	set("caretAt", func(c wjs.FunctionCall) (wjs.Value, error) {
		x, y := num(c, 0), num(c, 1)
		if w, ht := p.ClientSize(); x < 0 || y < 0 || x >= float64(w) || y >= float64(ht) {
			return val(nil), nil
		}
		sx, sy := p.ScrollPosition()
		n, off, ok := p.CaretAt(x+sx, y+sy)
		if !ok {
			return val(nil), nil
		}
		return array(handle(n), val(off)), nil
	})
	// paintSelection tells the page the document's selection to paint:
	// its range's boundary points; collapsed, the caret's text or <br>,
	// offset and affinity; and the last that shows of what it has.
	// The history of edits, the steps of editing hosts' kept here by id.
	set("undoPush", func(c wjs.FunctionCall) (wjs.Value, error) {
		p.PushUndo(node(c, 0), int(num(c, 1)))
		return undef, nil
	})
	set("undoTop", func(c wjs.FunctionCall) (wjs.Value, error) { return val(p.UndoTop()), nil })
	set("undo", func(c wjs.FunctionCall) (wjs.Value, error) { return val(p.History(c.Argument(0).ToBoolean())), nil })
	set("canUndo", func(c wjs.FunctionCall) (wjs.Value, error) { return val(p.CanUndo(c.Argument(0).ToBoolean())), nil })
	// cssColor is CSS color s as 0xAARRGGBB, black for currentcolor, or
	// -1 if it is none.
	set("cssColor", func(c wjs.FunctionCall) (wjs.Value, error) {
		col, current, ok := p.CanvasColor(c.Argument(0).String())
		switch {
		case !ok:
			return val(-1), nil
		case current:
			col = 0xff000000
		}
		return val(float64(col)), nil
	})
	set("paintSelection", func(c wjs.FunctionCall) (wjs.Value, error) {
		p.PaintSelection(node(c, 0), int(num(c, 1)), node(c, 2), int(num(c, 3)), node(c, 4), int(num(c, 5)), c.Argument(6).ToBoolean(), node(c, 7))
		return val(nil), nil
	})
	// lineMove is where the caret at a node and offset goes by layout's
	// lines, as page.LineMove has it: a node, an offset, whether it is on
	// the line before a wrap there, and the caret's x before; or null.
	set("lineMove", func(c wjs.FunctionCall) (wjs.Value, error) {
		n, off, up, x, ok := p.LineMove(node(c, 0), int(num(c, 1)), c.Argument(2).ToBoolean(), int(num(c, 3)), num(c, 4))
		if !ok {
			return val(nil), nil
		}
		return array(handle(n), val(off), val(up), val(x)), nil
	})
	// textRects are the client rects of a text node's characters from
	// one UTF-16 offset to another.
	set("textRects", func(c wjs.FunctionCall) (wjs.Value, error) {
		n := node(c, 0)
		rs := n.TextRects(int(num(c, 1)), int(num(c, 2)))
		sx, sy := n.DocumentScroll()
		vs := make([]wjs.Value, 0, 4*len(rs))
		for _, r := range rs {
			vs = append(vs, val(r[0]-sx), val(r[1]-sy), val(r[2]), val(r[3]))
		}
		return array(vs...), nil
	})
	// windowAt is where the window is on the screen, window.screenX and
	// screenY.
	set("windowAt", func(wjs.FunctionCall) (wjs.Value, error) {
		w := p.Screen().Window
		return array(val(float64(w.Min.X)), val(float64(w.Min.Y))), nil
	})
	set("scrollTo", func(c wjs.FunctionCall) (wjs.Value, error) {
		p.Scrolling(behavior(c, 2), func() { p.ScrollWindowTo(num(c, 0), num(c, 1)) })
		return undef, nil
	})
	set("scrollBox", func(c wjs.FunctionCall) (wjs.Value, error) {
		n := node(c, 0)
		b, ok := n.ScrollBox()
		if !ok {
			return val(nil), nil
		}
		sx, sy := n.DocumentScroll()
		// The DOM reads the box's sizes and offsets unzoomed.
		z := n.CSSZoom()
		un := func(v int) float64 { return float64(v) / z }
		round := func(v int) float64 { return math.Round(un(v)) }
		return array(val(un(b.Left)), val(un(b.Top)), val(round(b.W)), val(round(b.H)), val(round(b.ScrollW)), val(round(b.ScrollH)),
			val(float64(b.X)-sx), val(float64(b.Y)-sy)), nil
	})
	set("cssZoom", func(c wjs.FunctionCall) (wjs.Value, error) {
		return val(node(c, 0).CSSZoom()), nil
	})
	set("scrollIntoView", func(c wjs.FunctionCall) (wjs.Value, error) {
		n := node(c, 0)
		p.Scrolling(behavior(c, 3), func() { n.ScrollIntoView(page.ScrollAlign(num(c, 1)), page.ScrollAlign(num(c, 2))) })
		return undef, nil
	})
	set("scrollBoxTo", func(c wjs.FunctionCall) (wjs.Value, error) {
		n := node(c, 0)
		z := n.CSSZoom()
		p.Scrolling(behavior(c, 3), func() { n.ScrollBoxTo(num(c, 1)*z, num(c, 2)*z) })
		return undef, nil
	})
	set("viewportSize", func(wjs.FunctionCall) (wjs.Value, error) {
		// The layout ScrollSize brings up to date decides the scroll bar
		// ClientSize leaves out.
		sw, sh := p.ScrollSize()
		w, ht := p.ClientSize()
		return array(val(w), val(ht), val(sw), val(sh)), nil
	})
	set("computed", func(c wjs.FunctionCall) (wjs.Value, error) {
		if c.Argument(2).IsUndefined() {
			return val(node(c, 0).ComputedStyle(str(c, 1))), nil
		}
		return val(node(c, 0).PseudoStyle(str(c, 2), str(c, 1))), nil
	})
	set("computedValue", func(c wjs.FunctionCall) (wjs.Value, error) {
		return val(node(c, 0).ComputedValue(str(c, 1))), nil
	})
	set("unitPx", func(c wjs.FunctionCall) (wjs.Value, error) {
		px, ok := node(c, 0).UnitPx(str(c, 1))
		if !ok {
			return wjs.Value{}, nil
		}
		return val(px), nil
	})
	set("customProperties", func(c wjs.FunctionCall) (wjs.Value, error) {
		return val(strings.Join(node(c, 0).CustomProperties(), "\x00")), nil
	})
	set("supports", func(c wjs.FunctionCall) (wjs.Value, error) {
		return val(p.Supports(str(c, 0))), nil
	})
	set("innerText", func(c wjs.FunctionCall) (wjs.Value, error) {
		return val(node(c, 0).InnerText()), nil
	})
	set("boxLevel", func(c wjs.FunctionCall) (wjs.Value, error) { return val(node(c, 0).BoxLevel()), nil })
	set("copiedText", func(c wjs.FunctionCall) (wjs.Value, error) {
		return val(p.CopiedText(node(c, 0), int(num(c, 1)), node(c, 2), int(num(c, 3)))), nil
	})
	set("fontSizeKeyword", func(c wjs.FunctionCall) (wjs.Value, error) { return val(node(c, 0).FontSizeKeyword()), nil })
	set("plainText", func(c wjs.FunctionCall) (wjs.Value, error) {
		return val(p.PlainText(node(c, 0), int(num(c, 1)), node(c, 2), int(num(c, 3)))), nil
	})
	set("isProperty", func(c wjs.FunctionCall) (wjs.Value, error) {
		return val(page.IsProperty(str(c, 0))), nil
	})
	// sheetSource, sheetSet(n, src, rules, count, disabled), with rules
	// joined by NUL, null for its text's, and sheetEdit(n, src, i, del,
	// rule, count) give the page the rules of the sheet of style sheet
	// element n as the CSSOM changed them.
	set("sheetSource", func(c wjs.FunctionCall) (wjs.Value, error) { return val(float64(node(c, 0).SheetSource())), nil })
	set("sheetSet", func(c wjs.FunctionCall) (wjs.Value, error) {
		var rules []string
		if v := c.Argument(2); !v.IsNull() && !v.IsUndefined() {
			rules = []string{}
			if num(c, 3) > 0 {
				rules = strings.Split(v.String(), "\x00")
			}
		}
		node(c, 0).SetSheetRules(uint64(num(c, 1)), rules, c.Argument(4).ToBoolean())
		return undef, nil
	})
	// adoptedSet(n, ids) sets the constructed sheets document or shadow
	// root n adopts, by their numbers joined by commas, and is the numbers
	// of those the page was not given, which constructedSet(id, media,
	// rules, disabled) gives it.
	set("adoptedSet", func(c wjs.FunctionCall) (wjs.Value, error) {
		var ids []uint32
		for f := range strings.SplitSeq(str(c, 1), ",") {
			if v, err := strconv.ParseUint(f, 10, 32); err == nil {
				ids = append(ids, uint32(v))
			}
		}
		missing := node(c, 0).SetAdoptedSheets(ids)
		vs := make([]wjs.Value, len(missing))
		for i, id := range missing {
			vs[i] = val(float64(id))
		}
		return array(vs...), nil
	})
	set("constructedSet", func(c wjs.FunctionCall) (wjs.Value, error) {
		p.SetConstructedSheet(uint32(num(c, 0)), str(c, 1), str(c, 2), str(c, 4), c.Argument(3).ToBoolean())
		return undef, nil
	})
	// canonicalDomain is [host, whether it is a public suffix] for host
	// string 0, null if it is none. A suffix of more than one label is
	// listed; one of one label is unless it is a top-level domain no list
	// has.
	set("canonicalDomain", func(c wjs.FunctionCall) (wjs.Value, error) {
		host, ok := parseHost(str(c, 0), false)
		if !ok {
			return val(nil), nil
		}
		ps, icann := publicsuffix.PublicSuffix(host)
		return array(val(host), val(ps == host && (icann || strings.Contains(ps, ".")))), nil
	})
	set("sheetEdit", func(c wjs.FunctionCall) (wjs.Value, error) {
		return val(node(c, 0).EditSheetRules(uint64(num(c, 1)), int(num(c, 2)), int(num(c, 3)), str(c, 4), int(num(c, 5)))), nil
	})
	// sheetText is [text, url, same origin] of the sheet of style sheet
	// element 0, null if a link's file did not load; sheetFile is [text,
	// same origin] of the sheet at URL 0 as style sheet element 1's sheet,
	// if not 0, imports it, null if it did not load.
	set("sheetText", func(c wjs.FunctionCall) (wjs.Value, error) {
		text, from, same, ok := node(c, 0).SheetText()
		if !ok {
			return val(nil), nil
		}
		return array(val(text), val(from), val(same)), nil
	})
	set("sheetURL", func(c wjs.FunctionCall) (wjs.Value, error) { return val(node(c, 0).SheetURL()), nil })
	set("sheetFile", func(c wjs.FunctionCall) (wjs.Value, error) {
		var from page.Node
		if h := num(c, 1); h != 0 {
			from = node(c, 1)
		}
		text, same, ok := p.SheetFile(str(c, 0), from)
		if !ok {
			return val(nil), nil
		}
		return array(val(text), val(same)), nil
	})
	set("validSelector", func(c wjs.FunctionCall) (wjs.Value, error) { return val(p.ValidSelector(str(c, 0))), nil })
	set("supportsDecl", func(c wjs.FunctionCall) (wjs.Value, error) {
		return val(p.SupportsDecl(str(c, 0), str(c, 1))), nil
	})
	// declExpand(name, value, important) is the declarations, in the form
	// js/decls.go gives, that declaration name: value gives a block, null
	// if it is not valid; declText(decls) and declValue(decls, name) are
	// a block's text and a property's value in it, declLonghands(name) a
	// shorthand's longhands, NUL-separated, and declShorthands() the
	// shorthands made from their longhands.
	set("declExpand", func(c wjs.FunctionCall) (wjs.Value, error) {
		ds, ok := cssom.Expand(str(c, 0), str(c, 1), c.Argument(2).ToBoolean(), p.SupportsDecl)
		if !ok {
			return val(nil), nil
		}
		return sval(declsText(ds)), nil
	})
	set("declText", func(c wjs.FunctionCall) (wjs.Value, error) { return sval(cssom.Text(declsOf(str(c, 0)))), nil })
	set("mathText", func(c wjs.FunctionCall) (wjs.Value, error) { return sval(cssom.MathText(str(c, 0))), nil })
	set("declValue", func(c wjs.FunctionCall) (wjs.Value, error) {
		return sval(cssom.Value(declsOf(str(c, 0)), str(c, 1))), nil
	})
	set("declLonghands", func(c wjs.FunctionCall) (wjs.Value, error) {
		return val(strings.Join(cssom.Longhands(str(c, 0)), "\x00")), nil
	})
	set("declShorthands", func(c wjs.FunctionCall) (wjs.Value, error) {
		return val(strings.Join(cssom.Shorthands(), "\x00")), nil
	})
	set("imageURL", func(c wjs.FunctionCall) (wjs.Value, error) { return val(node(c, 0).ImageURL()), nil })
	set("styleAgain", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).StyleSetAgain()
		return undef, nil
	})
	set("imagePending", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).ImagePending(c.Argument(1).ToBoolean())
		return undef, nil
	})
	// The document's font faces, by the ids page.FontFace gives them, and
	// their statuses as numbers: unloaded, loading, loaded, error.
	faceList := func(fs []page.FontFace) wjs.Value {
		vs := make([]wjs.Value, len(fs))
		for i, f := range fs {
			d := make([]wjs.Value, 0, 3+page.FaceDescriptors)
			d = append(d, val(f.ID), val(f.Family), val(int(f.Status)))
			for _, s := range f.Descriptors {
				d = append(d, val(s))
			}
			vs[i] = array(d...)
		}
		return array(vs...)
	}
	set("cssFaces", func(wjs.FunctionCall) (wjs.Value, error) { return faceList(p.CSSFontFaces()), nil })
	set("faceChanges", func(wjs.FunctionCall) (wjs.Value, error) {
		cs := p.FontFaceChanges()
		vs := make([]wjs.Value, 0, 2*len(cs))
		for _, c := range cs {
			vs = append(vs, val(c.ID), val(int(c.Status)))
		}
		return array(vs...), nil
	})
	set("loadFace", func(c wjs.FunctionCall) (wjs.Value, error) {
		return val(int(p.LoadFontFace(uint32(num(c, 0))))), nil
	})
	// newFace makes a face of family, from the CSS text of its sources or
	// the bytes of its font, and descriptors, an array of their texts, and
	// is its id, status and, failed, its error's name and message.
	set("newFace", func(c wjs.FunctionCall) (wjs.Value, error) {
		var desc [page.FaceDescriptors]string
		ds := c.Argument(2)
		for i := range desc {
			v, err := ds.Get(strconv.Itoa(i))
			if err != nil {
				return undef, err
			}
			desc[i] = v.String()
		}
		src := c.Argument(1)
		data, isData := r.vm.Bytes(src)
		text := ""
		if isData {
			// The bytes are the buffer's, which scripts may change.
			data = bytes.Clone(data)
		} else {
			text = src.String()
		}
		id, st, name, msg := p.NewFontFace(str(c, 0), text, data, isData, desc)
		vs := []wjs.Value{val(id), val(int(st)), val(name), val(msg)}
		for _, d := range p.FontFaceDescriptors(id) {
			vs = append(vs, val(d))
		}
		return array(vs...), nil
	})
	set("setFaceDescriptor", func(c wjs.FunctionCall) (wjs.Value, error) {
		if s, ok := p.SetFontFaceDescriptor(uint32(num(c, 0)), int(num(c, 1)), str(c, 2)); ok {
			return val(s), nil
		}
		return val(nil), nil
	})
	set("setFaceFamily", func(c wjs.FunctionCall) (wjs.Value, error) {
		p.SetFontFaceFamily(uint32(num(c, 0)), str(c, 1))
		return undef, nil
	})
	set("addFace", func(c wjs.FunctionCall) (wjs.Value, error) {
		p.AddFontFace(uint32(num(c, 0)))
		return undef, nil
	})
	set("deleteFace", func(c wjs.FunctionCall) (wjs.Value, error) {
		p.DeleteFontFace(uint32(num(c, 0)))
		return undef, nil
	})
	set("dropFace", func(c wjs.FunctionCall) (wjs.Value, error) {
		p.DropFontFace(uint32(num(c, 0)))
		return undef, nil
	})
	set("matchFaces", func(c wjs.FunctionCall) (wjs.Value, error) {
		ids, ok := p.MatchFontFaces(str(c, 0), str(c, 1))
		if !ok {
			return val(nil), nil
		}
		vs := make([]wjs.Value, len(ids))
		for i, id := range ids {
			vs[i] = val(id)
		}
		return array(vs...), nil
	})
	set("checkFaces", func(c wjs.FunctionCall) (wjs.Value, error) {
		loaded, ok := p.CheckFontFaces(str(c, 0), str(c, 1))
		if !ok {
			return val(nil), nil
		}
		return val(loaded), nil
	})
	set("layOut", func(wjs.FunctionCall) (wjs.Value, error) {
		p.LayOutNow()
		return undef, nil
	})
	// fontWatch has the runtime tell the scripts' FontFaceSet of each
	// layout while on.
	set("fontWatch", func(c wjs.FunctionCall) (wjs.Value, error) {
		r.fontWatch = c.Argument(0).ToBoolean()
		return undef, nil
	})
	set("linkHint", func(c wjs.FunctionCall) (wjs.Value, error) {
		hint, warn := node(c, 0).LinkHint()
		if warn != "" && r.opt.Console != nil {
			r.opt.Console("warn", warn)
		}
		return val(hint), nil
	})
	set("fetchHint", func(c wjs.FunctionCall) (wjs.Value, error) {
		switch err := node(c, 0).FetchHint(str(c, 1)); {
		case err == nil:
			return val(true), nil
		case errors.Is(err, page.ErrPending):
			return val("pending"), nil
		}
		return val(false), nil
	})
	set("unusedPreloads", func(c wjs.FunctionCall) (wjs.Value, error) {
		return val(strings.Join(p.UnusedPreloads(), "\x00")), nil
	})
	set("linkSheet", func(c wjs.FunctionCall) (wjs.Value, error) {
		switch err := node(c, 0).SheetLoaded(); {
		case err == nil:
			return val(true), nil
		case errors.Is(err, page.ErrPending):
			return val("pending"), nil
		case errors.Is(err, page.ErrNoSheet):
			return val(nil), nil
		}
		return val(false), nil
	})
	set("bounds", func(c wjs.FunctionCall) (wjs.Value, error) {
		n := node(c, 0)
		x, y, w, ht, ok := n.Bounds()
		if !ok {
			return val(nil), nil
		}
		sx, sy := n.DocumentScroll()
		return array(val(x-sx), val(y-sy), val(w), val(ht)), nil
	})
	set("corner", func(c wjs.FunctionCall) (wjs.Value, error) {
		n := node(c, 0)
		x, y, ok := n.Corner()
		if !ok {
			return val(nil), nil
		}
		sx, sy := n.DocumentScroll()
		return array(val(x-sx), val(y-sy)), nil
	})
	// localPoint is client point (1, 2) in the coordinates of element 0's
	// border box, if transforms do more than move it, else null.
	set("localPoint", func(c wjs.FunctionCall) (wjs.Value, error) {
		n := node(c, 0)
		x, _ := c.Argument(1).ToNumber()
		y, _ := c.Argument(2).ToNumber()
		sx, sy := n.DocumentScroll()
		lx, ly, turned, ok := n.Local(x+sx, y+sy)
		if !ok || !turned {
			return val(nil), nil
		}
		return array(val(lx), val(ly)), nil
	})
	// anonTop is how far below the top of block 1's border box the
	// anonymous block inline 0's line is in starts, or null if none.
	set("anonTop", func(c wjs.FunctionCall) (wjs.Value, error) {
		dy, ok := node(c, 0).AnonTop(node(c, 1))
		if !ok {
			return val(nil), nil
		}
		return val(dy), nil
	})
	set("rects", func(c wjs.FunctionCall) (wjs.Value, error) {
		n := node(c, 0)
		rs := n.Rects()
		if rs == nil {
			return val(nil), nil
		}
		sx, sy := n.DocumentScroll()
		vs := make([]wjs.Value, 0, 4*len(rs))
		for _, r := range rs {
			vs = append(vs, val(r[0]-sx), val(r[1]-sy), val(r[2]), val(r[3]))
		}
		return array(vs...), nil
	})
	set("layoutBounds", func(c wjs.FunctionCall) (wjs.Value, error) {
		x, y, w, ht, ok := node(c, 0).LayoutBounds()
		if !ok {
			return val(nil), nil
		}
		return array(val(x), val(y), val(w), val(ht)), nil
	})

	set("offset", func(c wjs.FunctionCall) (wjs.Value, error) {
		parent, x, y, w, ht := node(c, 0).Offset()
		pv := val(0)
		if !parent.IsZero() {
			pv = handle(parent)
		}
		return array(pv, val(x), val(y), val(w), val(ht)), nil
	})

	// keyframes gives keyframe effect id its keyframes, each [offset,
	// easing, name, value, ...]; null drops them.
	set("keyframes", func(c wjs.FunctionCall) (wjs.Value, error) {
		id := uint32(num(c, 0))
		v := c.Argument(1)
		if v.IsNull() || v.IsUndefined() {
			p.SetKeyframes(id, nil)
			return undef, nil
		}
		n, _ := v.Length()
		kfs := make([]page.Keyframe, 0, n)
		for i := range n {
			k, err := v.GetIndex(i)
			if err != nil {
				return undef, err
			}
			l, _ := k.Length()
			at := func(j int64) wjs.Value {
				x, _ := k.GetIndex(j)
				return x
			}
			off, _ := at(0).ToNumber()
			kf := page.Keyframe{Offset: off, Easing: at(1).String()}
			for j := int64(2); j+1 < l; j += 2 {
				kf.Props = append(kf.Props, [2]string{at(j).String(), at(j + 1).String()})
			}
			kfs = append(kfs, kf)
		}
		p.SetKeyframes(id, kfs)
		return undef, nil
	})
	// effects sets the keyframe effects on an element, in composite
	// order: [id, progress, running, ...].
	set("effects", func(c wjs.FunctionCall) (wjs.Value, error) {
		v := c.Argument(1)
		n, _ := v.Length()
		es := make([]page.EffectAt, 0, n/3)
		for i := int64(0); i+2 < n; i += 3 {
			id, _ := v.GetIndex(i)
			pr, _ := v.GetIndex(i + 1)
			run, _ := v.GetIndex(i + 2)
			idn, _ := id.ToNumber()
			prn, _ := pr.ToNumber()
			es = append(es, page.EffectAt{ID: uint32(idn), Progress: prn, Running: run.ToBoolean()})
		}
		node(c, 0).SetEffects(es)
		return undef, nil
	})
	// cssAnims are the CSS animations and transitions at timeline time
	// now, in seconds, styling a changed document first if fresh: each
	// [id, element, pseudo, transition, name, index, generation, duration,
	// delay, iterations, direction, fill, easing, start, hold, held, new,
	// cancelled].
	set("cssAnims", func(c wjs.FunctionCall) (wjs.Value, error) {
		as := p.CSSAnims(num(c, 0), c.Argument(1).ToBoolean())
		vs := make([]wjs.Value, 0, len(as)*18)
		for _, a := range as {
			vs = append(vs, val(float64(a.ID)), handle(a.Owner), val(int(a.Pseudo)), val(a.Transition), val(a.Name), val(a.Index),
				val(float64(a.Generation)), val(a.Duration), val(a.Delay), val(a.Iterations), val(a.Direction), val(a.Fill), val(a.Easing),
				val(a.Start), val(a.Hold), val(a.Held), val(a.New), val(a.Cancelled))
		}
		return array(vs...), nil
	})
	// setCSSAnim sets the clock of CSS animation or transition id as a
	// script set it: started at start, or held at hold, or cancelled.
	set("setCSSAnim", func(c wjs.FunctionCall) (wjs.Value, error) {
		p.SetCSSAnim(uint64(num(c, 0)), num(c, 1), num(c, 2), c.Argument(3).ToBoolean(), c.Argument(4).ToBoolean())
		return undef, nil
	})
	// setCSSAnimTiming sets members of the timing of CSS animation id as
	// updateTiming did: [id, set bits, duration, delay, endDelay,
	// iterations, iterationStart, direction, fill, bezier x1, y1, x2, y2,
	// steps, jump], in seconds.
	set("setCSSAnimTiming", func(c wjs.FunctionCall) (wjs.Value, error) {
		t := page.AnimTiming{Set: uint8(num(c, 1)), Duration: num(c, 2), Delay: num(c, 3), EndDelay: num(c, 4), Iterations: num(c, 5),
			IterStart: num(c, 6), Direction: c.Argument(7).String(), Fill: c.Argument(8).String(),
			Bezier: [4]float64{num(c, 9), num(c, 10), num(c, 11), num(c, 12)}, Steps: int(num(c, 13)), Jump: c.Argument(14).String()}
		p.SetCSSAnimTiming(uint64(num(c, 0)), t)
		return undef, nil
	})
	set("boxes", func(c wjs.FunctionCall) (wjs.Value, error) {
		b, in, l, t, ok := node(c, 0).Boxes()
		if !ok {
			return val(nil), nil
		}
		return array(val(b[0]), val(b[1]), val(in[0]), val(in[1]), val(l), val(t)), nil
	})
	set("client", func(c wjs.FunctionCall) (wjs.Value, error) {
		w, ht := node(c, 0).Client()
		pw, ph := node(c, 0).ScrollSize()
		return array(val(w), val(ht), val(pw), val(ph)), nil
	})
	set("clientEdges", func(c wjs.FunctionCall) (wjs.Value, error) {
		l, t := node(c, 0).ClientEdges()
		return array(val(l), val(t)), nil
	})

	set("totalLength", func(c wjs.FunctionCall) (wjs.Value, error) {
		return val(node(c, 0).TotalLength()), nil
	})
	set("pointAtLength", func(c wjs.FunctionCall) (wjs.Value, error) {
		x, y, ok := node(c, 0).PointAtLength(num(c, 1))
		if !ok {
			return val(nil), nil
		}
		return array(val(x), val(y)), nil
	})
	set("bbox", func(c wjs.FunctionCall) (wjs.Value, error) {
		b, ok := node(c, 0).BBox()
		if !ok {
			return val(nil), nil
		}
		return array(val(b[0]), val(b[1]), val(b[2]), val(b[3])), nil
	})
	set("svgTransform", func(c wjs.FunctionCall) (wjs.Value, error) {
		m, ok := node(c, 0).SVGTransform()
		if !ok {
			return val(nil), nil
		}
		return array(val(m[0]), val(m[1]), val(m[2]), val(m[3]), val(m[4]), val(m[5])), nil
	})
	set("hit", func(c wjs.FunctionCall) (wjs.Value, error) {
		return val(node(c, 0).Hit(num(c, 1), num(c, 2), c.Argument(3).ToBoolean())), nil
	})
	// textChars is a text content element's characters, eight numbers
	// each: x, y, advance, angle, ascent, descent, UTF-16 length and text
	// item.
	set("textChars", func(c wjs.FunctionCall) (wjs.Value, error) {
		cs := node(c, 0).TextChars()
		out := make([]float64, 0, 8*len(cs))
		for _, ch := range cs {
			out = append(out, float64(ch.X), float64(ch.Y), float64(ch.Advance), float64(ch.Angle), float64(ch.Ascent), float64(ch.Descent),
				float64(ch.Units), float64(ch.Item))
		}
		return val(out), nil
	})

	// Making nodes.
	set("createElement", func(c wjs.FunctionCall) (wjs.Value, error) {
		n, err := p.CreateElement(str(c, 0))
		return handle(n), err
	})
	set("createElementNS", func(c wjs.FunctionCall) (wjs.Value, error) {
		n, err := p.CreateElementNS(str(c, 0), str(c, 1))
		return handle(n), err
	})
	set("createText", func(c wjs.FunctionCall) (wjs.Value, error) { return handle(p.CreateTextNode(str(c, 0))), nil })
	set("createComment", func(c wjs.FunctionCall) (wjs.Value, error) { return handle(p.CreateComment(str(c, 0))), nil })
	set("createPI", func(c wjs.FunctionCall) (wjs.Value, error) { return handle(p.CreatePI(str(c, 0), str(c, 1))), nil })
	set("createFragment", func(wjs.FunctionCall) (wjs.Value, error) { return handle(p.CreateFragment()), nil })
	set("createDocument", func(c wjs.FunctionCall) (wjs.Value, error) {
		return handle(p.CreateDocument(str(c, 0), c.Argument(1).ToBoolean())), nil
	})
	// docOf is the document whose tree node 0 is in, 0 if none is.
	set("docOf", func(c wjs.FunctionCall) (wjs.Value, error) {
		n := node(c, 0)
		for up := n.Parent(); !up.IsZero(); up = up.Parent() {
			n = up
		}
		if n.Type() != page.DocumentNode {
			return val(0), nil
		}
		return handle(n), nil
	})

	// Focus and activation.
	set("target", func(c wjs.FunctionCall) (wjs.Value, error) {
		p.SetTarget(node(c, 0))
		return undef, nil
	})
	set("focus", func(c wjs.FunctionCall) (wjs.Value, error) {
		if c.Argument(1).ToBoolean() {
			node(c, 0).FocusInPlace()
		} else {
			node(c, 0).Focus()
		}
		return undef, nil
	})
	optStr := func(c wjs.FunctionCall, i int) (string, bool) {
		if v := c.Argument(i); !v.IsNull() && !v.IsUndefined() {
			return v.String(), true
		}
		return "", false
	}
	set("showDialog", func(c wjs.FunctionCall) (wjs.Value, error) { return undef, node(c, 0).ShowDialog() })
	set("showModal", func(c wjs.FunctionCall) (wjs.Value, error) { return undef, node(c, 0).ShowModal(page.Node{}) })
	set("closeDialog", func(c wjs.FunctionCall) (wjs.Value, error) {
		v, ok := optStr(c, 1)
		node(c, 0).CloseDialog(v, ok)
		return undef, nil
	})
	set("requestClose", func(c wjs.FunctionCall) (wjs.Value, error) {
		v, ok := optStr(c, 1)
		node(c, 0).RequestClose(v, ok)
		return undef, nil
	})
	// The close watchers of the scripts' CloseWatchers, by id.
	set("cwNew", func(wjs.FunctionCall) (wjs.Value, error) { return r.val(r.page.NewCloseWatcher()), nil })
	set("cwRequestClose", func(c wjs.FunctionCall) (wjs.Value, error) {
		r.page.RequestCloseWatcher(int(num(c, 0)))
		return undef, nil
	})
	set("cwClose", func(c wjs.FunctionCall) (wjs.Value, error) {
		r.page.CloseCloseWatcher(int(num(c, 0)))
		return undef, nil
	})
	set("cwDestroy", func(c wjs.FunctionCall) (wjs.Value, error) {
		r.page.DestroyCloseWatcher(int(num(c, 0)))
		return undef, nil
	})
	get("returnValue", func(n page.Node) any { return n.ReturnValue() })
	set("setReturnValue", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).SetReturnValue(str(c, 1))
		return undef, nil
	})
	get("closedBy", func(n page.Node) any { return n.ClosedBy() })
	set("showPopover", func(c wjs.FunctionCall) (wjs.Value, error) { return undef, node(c, 0).ShowPopover(node(c, 1)) })
	set("hidePopover", func(c wjs.FunctionCall) (wjs.Value, error) { return undef, node(c, 0).HidePopover() })
	set("togglePopover", func(c wjs.FunctionCall) (wjs.Value, error) {
		on, err := node(c, 0).TogglePopover(int(num(c, 1)), node(c, 2))
		return val(on), err
	})
	set("attrElement", func(c wjs.FunctionCall) (wjs.Value, error) { return handle(node(c, 0).AttrElement(str(c, 1))), nil })
	set("setAttrElement", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).SetAttrElement(str(c, 1), node(c, 2))
		return undef, nil
	})
	// attrElements is the elements an element's attribute names, or null.
	set("attrElements", func(c wjs.FunctionCall) (wjs.Value, error) {
		els, ok := node(c, 0).AttrElements(str(c, 1))
		if !ok {
			return val(nil), nil
		}
		return handles(els), nil
	})
	// setAttrElements sets an element's attribute to name the elements of
	// an array of handles, or removes it for null.
	set("setAttrElements", func(c wjs.FunctionCall) (wjs.Value, error) {
		v := c.Argument(2)
		if v.IsNull() {
			node(c, 0).SetAttrElements(str(c, 1), nil, false)
			return undef, nil
		}
		n, _ := v.Length()
		els := make([]page.Node, 0, n)
		for i := range n {
			h, _ := v.GetIndex(i)
			id, _ := h.ToNumber()
			els = append(els, p.NodeOf(uint32(id)))
		}
		node(c, 0).SetAttrElements(str(c, 1), els, true)
		return undef, nil
	})
	get("invokerCommand", func(n page.Node) any { return page.Command(n) })
	get("popoverAction", func(n page.Node) any { return page.PopoverTargetAction(n) })
	set("blur", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).Blur()
		return undef, nil
	})
	set("formOwner", func(c wjs.FunctionCall) (wjs.Value, error) {
		f := node(c, 0).FormOwner()
		if f.IsZero() {
			return val(0), nil
		}
		return handle(f), nil
	})
	set("formObject", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.formObject(node(c, 0), c.Argument(1), c.Argument(2))
	})
	set("formControls", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.formControls(node(c, 0), c.Argument(1), c.Argument(2))
	})
	set("radioNodes", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.radioNodes(node(c, 0), str(c, 1), c.Argument(2))
	})
	set("formLength", func(c wjs.FunctionCall) (wjs.Value, error) { return val(p.FormLength(node(c, 0))), nil })
	set("radioLength", func(c wjs.FunctionCall) (wjs.Value, error) {
		return val(len(p.FormNamed(node(c, 0), str(c, 1), nil))), nil
	})
	set("formControlsNamed", func(c wjs.FunctionCall) (wjs.Value, error) {
		ns := p.FormControlsNamed(node(c, 0), str(c, 1), nil)
		hs := make([]wjs.Value, len(ns))
		for i, n := range ns {
			hs[i] = handle(n)
		}
		return r.vm.NewArray(hs...)
	})
	set("lengthKey", func(c wjs.FunctionCall) (wjs.Value, error) {
		r.lengthKey = c.Argument(0).Keep()
		return undef, nil
	})
	// collection(root, kind, arg, nodes, proto) is a live collection of
	// root of page.CollectionKind kind, a NodeList if nodes.
	set("collection", func(c wjs.FunctionCall) (wjs.Value, error) {
		coll := node(c, 0).NewCollection(page.CollectionKind(num(c, 1)), str(c, 2))
		return r.collectionObject(coll, c.Argument(3).ToBoolean(), c.Argument(4), r.wrapIn(c.This))
	})
	// tokenList(el, attr, proto) is el's DOMTokenList of attribute attr,
	// of prototype proto, whose indexed properties are its tokens.
	set("tokenList", func(c wjs.FunctionCall) (wjs.Value, error) {
		el := node(c, 0)
		return r.vm.NewInterceptedObject(nil, r.hold(r.blankIn(el), tokenIndexed{r: r, el: el, attr: str(c, 1)}), c.Argument(2))
	})
	// staticList(handles, nodes, proto) is a collection of the nodes of
	// handles that never changes, a NodeList if nodes.
	set("staticList", func(c wjs.FunctionCall) (wjs.Value, error) {
		ns, err := nodes(c.Argument(0))
		if err != nil {
			return undef, err
		}
		return r.collectionObject(p.NewStatic(ns), c.Argument(1).ToBoolean(), c.Argument(2), r.wrapIn(c.This))
	})
	// qsaList(root, selectors, proto) is the NodeList querySelectorAll
	// gives.
	set("qsaList", func(c wjs.FunctionCall) (wjs.Value, error) {
		ns, err := node(c, 0).QuerySelectorAll(str(c, 1))
		if err != nil {
			return undef, err
		}
		return r.collectionObject(p.NewStatic(ns), true, c.Argument(2), r.wrapIn(c.This))
	})
	set("selectObject", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.selectObject(node(c, 0), c.Argument(1), c.Argument(2))
	})
	set("selectOptions", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.selectOptions(node(c, 0), c.Argument(1), c.Argument(2))
	})
	set("selectedOptions", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.selectedOptions(node(c, 0), c.Argument(1))
	})
	set("selectLength", func(c wjs.FunctionCall) (wjs.Value, error) {
		return val(p.SelectLength(node(c, 0), c.Argument(1).ToBoolean())), nil
	})
	set("selectItem", func(c wjs.FunctionCall) (wjs.Value, error) {
		o, ok := p.SelectItem(node(c, 0), c.Argument(1).ToBoolean(), int(num(c, 2)))
		if !ok {
			return val(0), nil
		}
		return handle(o), nil
	})
	get("selected", func(n page.Node) any { return n.Selected() })
	set("setSelected", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).SetSelected(c.Argument(1).ToBoolean())
		return undef, nil
	})
	set("setSelectedness", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).SetSelectedness(c.Argument(1).ToBoolean())
		return undef, nil
	})
	get("selectedIndex", func(n page.Node) any { return n.SelectedIndex() })
	set("setSelectedIndex", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).SetSelectedIndex(int(num(c, 1)))
		return undef, nil
	})
	get("optionIndex", func(n page.Node) any { return n.OptionIndex() })
	set("ownerSelect", func(c wjs.FunctionCall) (wjs.Value, error) {
		s := node(c, 0).OwnerSelect()
		if s.IsZero() {
			return val(0), nil
		}
		return handle(s), nil
	})
	set("submitForm", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).Submit(node(c, 1), c.Argument(2).ToBoolean())
		return undef, nil
	})
	set("click", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).Click()
		return undef, nil
	})
	set("active", func(wjs.FunctionCall) (wjs.Value, error) { return handle(p.ActiveElement()), nil })
	set("focusWindow", func(wjs.FunctionCall) (wjs.Value, error) { return wjs.Value{}, nil })
	set("setDesignMode", func(c wjs.FunctionCall) (wjs.Value, error) {
		p.SetDesignMode(p.Document(), c.Argument(0).ToBoolean())
		return wjs.Value{}, nil
	})
	set("hasFocus", func(wjs.FunctionCall) (wjs.Value, error) { return val(p.HasFocus()), nil })
	set("capture", func(c wjs.FunctionCall) (wjs.Value, error) {
		if c.Argument(1).ToBoolean() {
			node(c, 0).SetPointerCapture()
		} else {
			node(c, 0).ReleasePointerCapture()
		}
		return undef, nil
	})
	get("hasCapture", func(n page.Node) any { return n.HasPointerCapture() })
	get("fileGen", func(n page.Node) any {
		_, gen := n.Files()
		return gen
	})
	files := func(fs []page.File) (wjs.Value, error) {
		vs := make([]wjs.Value, len(fs))
		for i, f := range fs {
			data, err := vm.NewArrayBuffer(f.Data)
			if err != nil {
				return undef, err
			}
			vs[i] = array(val(f.Name), val(f.Type), data, val(f.Modified.UnixMilli()), val(f.RelativePath))
		}
		return array(vs...), nil
	}
	// formEntries begins the entry list of a form for a submitter, 0 for
	// none: its entries, as formEntriesValue gives them, -1 if the
	// submitter is not a submit button, -2 if it is not the form's, null
	// if the form is making one already.
	set("formEntries", func(c wjs.FunctionCall) (wjs.Value, error) {
		f, s := node(c, 0), node(c, 1)
		if !s.IsZero() {
			if !s.IsSubmitButton() {
				return val(-1), nil
			}
			if s.FormOwner() != f {
				return val(-2), nil
			}
		}
		es, ok := f.StartEntries(s)
		if !ok {
			return val(nil), nil
		}
		return r.formEntriesValue(es)
	})
	// setFiles gives a file input the files a script set, each [name, type,
	// bytes, modified].
	set("setFiles", func(c wjs.FunctionCall) (wjs.Value, error) {
		list := c.Argument(1)
		n, _ := list.Length()
		fs := make([]page.File, 0, n)
		for i := range n {
			e, _ := list.GetIndex(i)
			at := func(k int64) wjs.Value {
				x, _ := e.GetIndex(k)
				return x
			}
			data, _ := vm.Bytes(at(2))
			ms, _ := at(3).ToNumber()
			f := page.File{Name: at(0).String(), Type: at(1).String(), Data: append([]byte(nil), data...), Modified: time.UnixMilli(int64(ms))}
			if rel := at(4); rel.IsString() {
				f.RelativePath = rel.String()
			}
			fs = append(fs, f)
		}
		node(c, 0).SetFiles(fs, false)
		return undef, nil
	})
	set("formEntriesDone", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).EndEntries()
		return undef, nil
	})
	set("files", func(c wjs.FunctionCall) (wjs.Value, error) {
		fs, _ := node(c, 0).Files()
		return files(fs)
	})
	set("dt", func(c wjs.FunctionCall) (wjs.Value, error) {
		d := p.Drag()
		if d == nil {
			if k := str(c, 0); k == "types" || k == "items" || k == "files" || k == "fileTypes" {
				return array(), nil
			}
			return val(""), nil
		}
		switch str(c, 0) {
		case "effect":
			return val(d.DropEffect()), nil
		case "setEffect":
			d.SetDropEffect(str(c, 1))
		case "allowed":
			return val(d.EffectAllowed()), nil
		case "setAllowed":
			d.SetEffectAllowed(str(c, 1))
		case "types", "items":
			ts := d.Types()
			if str(c, 0) == "items" {
				ts = d.Items()
			}
			vs := make([]wjs.Value, len(ts))
			for i, t := range ts {
				vs[i] = val(t)
			}
			return array(vs...), nil
		case "set":
			d.SetData(str(c, 1), str(c, 2))
		case "get":
			return val(d.Data(str(c, 1))), nil
		case "clear":
			d.ClearData(str(c, 1))
		case "files":
			fs, _ := d.Files()
			return files(fs)
		case "fileTypes":
			_, ts := d.Files()
			vs := make([]wjs.Value, len(ts))
			for i, t := range ts {
				vs[i] = val(t)
			}
			return array(vs...), nil
		}
		return undef, nil
	})

	// Node objects hold their nodes.
	set("hold", func(c wjs.FunctionCall) (wjs.Value, error) {
		return undef, vm.SetHostData(c.Argument(0), node(c, 1).Hold())
	})
	get("connected", func(n page.Node) any { return n.IsConnected() })
	nodeOf("treeRoot", page.Node.TreeRoot)
	nodeOf("templateOf", page.Node.TemplateOf)
	get("domConnected", func(n page.Node) any { return n.Connected() })

	// Text fields, their offsets in UTF-16 code units.
	get("textField", func(n page.Node) any { return n.IsTextField() })
	get("controlValue", func(n page.Node) any { return n.ControlValue() })
	get("checked", func(n page.Node) any { return n.Checked() })
	set("setChecked", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).SetChecked(c.Argument(1).ToBoolean())
		return undef, nil
	})
	get("indeterminate", func(n page.Node) any { return n.Indeterminate() })
	set("setIndeterminate", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).SetIndeterminate(c.Argument(1).ToBoolean())
		return undef, nil
	})
	set("formReset", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).Reset()
		return undef, nil
	})

	// Form-associated custom elements, for ElementInternals.
	set("formAssociate", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).FormAssociate()
		return undef, nil
	})
	get("isFace", func(n page.Node) any { return n.FormAssociated() })
	set("faceState", func(c wjs.FunctionCall) (wjs.Value, error) {
		f, dis := node(c, 0).FaceState()
		return array(handle(f), val(dis)), nil
	})
	set("setInternalsElements", func(c wjs.FunctionCall) (wjs.Value, error) {
		var els []page.Node
		if v := c.Argument(2); !v.IsNull() {
			n, err := v.Length()
			if err != nil {
				return undef, err
			}
			els = make([]page.Node, 0, n)
			for i := range n {
				x, err := v.GetIndex(i)
				if err != nil {
					return undef, err
				}
				n, _ := x.ToNumber()
				els = append(els, p.NodeOf(uint32(n)))
			}
		}
		node(c, 0).SetInternalsElements(str(c, 1), els)
		return undef, nil
	})
	set("setInternalsAria", func(c wjs.FunctionCall) (wjs.Value, error) {
		v := c.Argument(2)
		node(c, 0).SetInternalsAria(str(c, 1), v.String(), !v.IsNull())
		return undef, nil
	})
	set("faceOwnerChanges", func(c wjs.FunctionCall) (wjs.Value, error) {
		cs := p.FaceChanges(node(c, 0))
		vs := make([]wjs.Value, len(cs))
		for i, s := range cs {
			vs[i] = array(handle(s.Element), handle(s.Form), val(s.Disabled), val(s.FormMoved), val(s.DisabledSet))
		}
		return array(vs...), nil
	})
	set("setFormValue", func(c wjs.FunctionCall) (wjs.Value, error) {
		var es []page.FormEntry
		if v := c.Argument(1); !v.IsNull() {
			es = r.formEntriesOf(v)
		}
		n := node(c, 0)
		n.SetFormValue(es, c.Argument(2).ToBoolean())
		n.SetFaceState(r.strings(c.Argument(3)))
		return undef, nil
	})
	set("takeFaceState", func(c wjs.FunctionCall) (wjs.Value, error) {
		st := node(c, 0).TakeFaceState()
		if st == nil {
			return undef, nil
		}
		vs := make([]wjs.Value, len(st))
		for i, s := range st {
			vs[i] = val(s)
		}
		return array(vs...), nil
	})
	set("setFaceValidity", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).SetFaceValidity(css.Validity(num(c, 1)), str(c, 2), node(c, 3))
		return undef, nil
	})
	set("setStates", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).SetCustomStates(r.strings(c.Argument(1)))
		return undef, nil
	})

	// Constraint validation.
	get("willValidate", func(n page.Node) any { return n.WillValidate() })
	get("validity", func(n page.Node) any { return int(n.Validity()) })
	get("validationMessage", func(n page.Node) any { return n.ValidationMessage() })
	set("setCustomValidity", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).SetCustomValidity(str(c, 1))
		return undef, nil
	})
	set("checkValidity", func(c wjs.FunctionCall) (wjs.Value, error) {
		return val(node(c, 0).CheckValidity()), nil
	})
	set("reportValidity", func(c wjs.FunctionCall) (wjs.Value, error) {
		return val(node(c, 0).ReportValidity()), nil
	})
	set("setValue", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).SetValue(str(c, 1))
		return undef, nil
	})
	get("valueAsNumber", func(n page.Node) any { return n.ValueAsNumber() })
	set("setValueAsNumber", func(c wjs.FunctionCall) (wjs.Value, error) {
		return undef, node(c, 0).SetValueAsNumber(num(c, 1))
	})
	set("valueAsDate", func(c wjs.FunctionCall) (wjs.Value, error) {
		ms, ok := node(c, 0).ValueAsDate()
		if !ok {
			return val(nil), nil
		}
		return val(ms), nil
	})
	set("setValueAsDate", func(c wjs.FunctionCall) (wjs.Value, error) {
		return undef, node(c, 0).SetValueAsDate(num(c, 1))
	})
	set("stepUp", func(c wjs.FunctionCall) (wjs.Value, error) {
		return undef, node(c, 0).StepUp(num(c, 1))
	})
	set("selection", func(c wjs.FunctionCall) (wjs.Value, error) {
		n := node(c, 0)
		a, b, back := n.Selection()
		v := n.Value()
		return array(val(units(v[:a])), val(units(v[:b])), val(back)), nil
	})
	set("setSelection", func(c wjs.FunctionCall) (wjs.Value, error) {
		n := node(c, 0)
		v := n.Value()
		if n.SetSelection(byteAt(v, num(c, 1)), byteAt(v, num(c, 2)), c.Argument(3).ToBoolean()) {
			n.ScriptSelected()
		}
		return undef, nil
	})
	set("execField", func(c wjs.FunctionCall) (wjs.Value, error) {
		return val(node(c, 0).ExecEdit(str(c, 1), str(c, 2))), nil
	})
	set("select", func(c wjs.FunctionCall) (wjs.Value, error) {
		if n := node(c, 0); n.Select() {
			n.ScriptSelected()
		}
		return undef, nil
	})
	set("setRangeText", func(c wjs.FunctionCall) (wjs.Value, error) {
		n, v := node(c, 0), str(c, 1)
		if n.SetRangeText(v, byteAt(v, num(c, 2)), byteAt(v, num(c, 3))) {
			n.ScriptSelected()
		}
		return undef, nil
	})
	set("dragSelection", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).DragSelection(str(c, 1), str(c, 2), node(c, 3))
		return undef, nil
	})
	set("deleteDragged", func(c wjs.FunctionCall) (wjs.Value, error) {
		p.DeleteDragged()
		return undef, nil
	})
	set("dropBegins", func(c wjs.FunctionCall) (wjs.Value, error) {
		p.DropBegins(int(num(c, 0)), node(c, 1))
		return undef, nil
	})
	set("selectionAway", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).SelectionAway(c.Argument(1).ToBoolean())
		return undef, nil
	})
	set("selectionChanged", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).SelectionChanged()
		return undef, nil
	})

	// Events.
	set("listen", func(c wjs.FunctionCall) (wjs.Value, error) {
		lid := new(page.ListenerID)
		*lid = node(c, 0).AddEventListener(str(c, 1), r.listener(lid), page.ListenerOptions{
			Capture: c.Argument(2).ToBoolean(), Once: c.Argument(3).ToBoolean(), Passive: c.Argument(4).ToBoolean(),
		})
		return val(uint64(*lid)), nil
	})
	set("unlisten", func(c wjs.FunctionCall) (wjs.Value, error) {
		node(c, 0).RemoveEventListener(page.ListenerID(num(c, 1)))
		return undef, nil
	})
	set("dispatch", func(c wjs.FunctionCall) (wjs.Value, error) {
		obj := c.Argument(1).Keep()
		ev := &page.Event{Type: str(c, 2), Bubbles: c.Argument(3).ToBoolean(), Cancelable: c.Argument(4).ToBoolean(),
			Composed: c.Argument(5).ToBoolean(), Data: obj}
		r.events.add(ev, obj)
		return val(node(c, 0).Dispatch(ev)), nil
	})
	event := func(c wjs.FunctionCall) *page.Event {
		if x, ok := r.events.byID[int(num(c, 0))]; ok {
			return x.ev
		}
		return nil
	}
	set("evPath", func(c wjs.FunctionCall) (wjs.Value, error) {
		if ev := event(c); ev != nil {
			return handles(ev.Path()), nil
		}
		return handles(nil), nil
	})
	set("evStop", func(c wjs.FunctionCall) (wjs.Value, error) {
		if ev := event(c); ev != nil {
			if c.Argument(1).ToBoolean() {
				ev.StopImmediatePropagation()
			} else {
				ev.StopPropagation()
			}
		}
		return undef, nil
	})
	set("evPrevent", func(c wjs.FunctionCall) (wjs.Value, error) {
		if ev := event(c); ev != nil {
			ev.PreventDefault()
		}
		return undef, nil
	})
	set("evPrevented", func(c wjs.FunctionCall) (wjs.Value, error) {
		ev := event(c)
		return val(ev != nil && ev.DefaultPrevented()), nil
	})

	// Timers and frames.
	set("timer", func(c wjs.FunctionCall) (wjs.Value, error) {
		d := time.Duration(max(num(c, 0), 0) * float64(time.Millisecond))
		repeat, user := c.Argument(1).ToBoolean(), c.Argument(2).ToBoolean()
		if repeat || r.firing > 0 && user {
			// A timer a script sets from a timer, or one repeating, waits
			// at least a millisecond, so time moves on while it fires. The
			// page's own tasks, which Chrome posts rather than times, wait
			// for nothing more than the nesting clamp.
			d = max(d, time.Millisecond)
		}
		// Only the timers scripts set nest: the page's own tasks are
		// posted, as Chrome's are, neither clamped nor nesting what they
		// set (HTML's timer nesting level).
		level := 0
		if r.firing > 0 && user {
			level = r.level
		}
		if level > 5 {
			d = max(d, nestedDelay)
		}
		if !user {
			level = -1
		}
		q := &r.timers
		q.next++
		if q.live == nil {
			q.live = map[int]bool{}
		}
		q.live[q.next] = true
		due := r.timerDue(d)
		if !user && d == 0 && r.catching {
			// A task the page posts runs after those posted before it and
			// before the timers that come due while the task posting it
			// runs, which Chrome's sequence manager queues only once that
			// task is done (MoveReadyDelayedTasksToWorkQueue).
			due = r.now
		}
		t := timer{id: q.next, due: due, level: level + 1, user: user}
		if repeat {
			t.every = d
		}
		q.push(t)
		return val(q.next), nil
	})
	set("clearTimer", func(c wjs.FunctionCall) (wjs.Value, error) {
		delete(r.timers.live, int(num(c, 0)))
		return undef, nil
	})
	set("wantFrame", func(wjs.FunctionCall) (wjs.Value, error) {
		r.wantRAF = true
		return undef, nil
	})
	// checkpoint runs the microtasks queued, as a browser does when a
	// callback it called from no script returns.
	set("checkpoint", func(wjs.FunctionCall) (wjs.Value, error) {
		if err := r.vm.PerformMicrotaskCheckpoint(); err != nil {
			r.report(err)
		}
		return undef, nil
	})
	r.scriptHost(set)
	r.xpathHost(set)
	r.clipboardHost(set)
	// userActive is whether the user's activation is transient, and clipField
	// cuts from or pastes in a text field.
	set("userActive", func(c wjs.FunctionCall) (wjs.Value, error) { return val(p.UserActive()), nil })
	set("clipField", func(c wjs.FunctionCall) (wjs.Value, error) {
		return val(node(c, 0).ClipboardEdit(str(c, 1), str(c, 2), c.Argument(3).ToBoolean())), nil
	})
	return h
}

// ScriptError is an exception a script threw and did not catch, in an
// event listener, a timer or an animation frame.
type ScriptError struct{ Message string }

func (e *ScriptError) Error() string { return "js: uncaught " + e.Message }

// units is the length of s in UTF-16 code units.
func units(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// byteAt is the byte offset in s of UTF-16 offset u, at the start of the
// character it is in, or the end.
func byteAt(s string, u float64) int {
	for i, r := range s {
		k := float64(utf16.RuneLen(r))
		if u < k {
			return i
		}
		u -= k
	}
	return len(s)
}

// orNull is s, or nil for the empty string.
func orNull(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// behavior is argument i, the behavior of a scroll's options the
// prelude passes: 1 for instant, 2 for smooth, else auto.
func behavior(c wjs.FunctionCall, i int) page.ScrollBehavior {
	switch v, _ := c.Argument(i).ToInteger(); v {
	case 1:
		return page.ScrollInstant
	case 2:
		return page.ScrollSmooth
	}
	return page.ScrollAuto
}
