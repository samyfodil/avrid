package js

import (
	"errors"
	"fmt"

	wjs "github.com/samyfodil/warp/js"

	"github.com/samyfodil/avrid/page"
)

// xpathHost gives the prelude what document.evaluate runs on.
//
// xpath(src, resolve, at, attr, value, html, as) compiles expression src,
// calling resolve, if a function, with each prefix it names, for its
// namespace or undefined; with at not undefined it evaluates it at node
// at, or at its attribute attr, of value value if at is 0, in an HTML
// document if html, making of the value what as, a page.XPathAs, says.
// The value is [0, nodes] for a node-set, nodes each node's handle and the
// name of its attribute, or "" for the node itself, a handle of 0 being
// the attribute evaluated at; or [1, number], [2, string] or [3, boolean].
func (r *Runtime) xpathHost(set func(string, func(wjs.FunctionCall) (wjs.Value, error))) {
	set("xpath", func(c wjs.FunctionCall) (wjs.Value, error) {
		var resolve func(string) (string, bool)
		var callErr error
		if fn := c.Argument(1); fn.IsFunction() {
			resolve = func(prefix string) (string, bool) {
				if callErr != nil {
					return "", false
				}
				v, err := fn.Call(wjs.Value{}, r.val(prefix))
				if err != nil {
					callErr = err
					return "", false
				}
				if v.IsUndefined() {
					return "", false
				}
				return v.String(), true
			}
		}
		x, err := page.CompileXPath(c.Argument(0).String(), resolve)
		if callErr != nil {
			return wjs.Value{}, callErr
		}
		var xe *page.XPathError
		if errors.As(err, &xe) {
			if xe.Namespace {
				return wjs.Value{}, fmt.Errorf("NamespaceError: %s", xe.Error())
			}
			return wjs.Value{}, fmt.Errorf("SyntaxError: %s", xe.Error())
		}
		if err != nil {
			return wjs.Value{}, err
		}
		if c.Argument(2).IsUndefined() {
			return wjs.Value{}, nil
		}
		h, err := c.Argument(2).ToNumber()
		if err != nil {
			return wjs.Value{}, err
		}
		as, err := c.Argument(6).ToNumber()
		if err != nil {
			return wjs.Value{}, err
		}
		at := page.XPathNode{Node: r.page.NodeOf(uint32(h))}
		if a := c.Argument(3); !a.IsUndefined() {
			at.Attr, at.Value = a.String(), c.Argument(4).String()
		}
		res, err := r.page.EvaluateXPath(x, at, c.Argument(5).ToBoolean(), page.XPathAs(as))
		if errors.Is(err, page.ErrXPathType) {
			return wjs.Value{}, fmt.Errorf("SyntaxError: %s", err)
		}
		if err != nil {
			return wjs.Value{}, err
		}
		switch res.Kind {
		case page.XPathNumber:
			return r.val([]any{1, res.Number}), nil
		case page.XPathString:
			return r.val([]any{2, res.String}), nil
		case page.XPathBool:
			return r.val([]any{3, res.Bool}), nil
		}
		ns := make([]any, 0, 2*len(res.Nodes))
		for _, n := range res.Nodes {
			var h uint32
			if !n.Node.IsZero() {
				h = r.give(n.Node)
			}
			ns = append(ns, h, n.Attr)
		}
		return r.val([]any{0, ns}), nil
	})
	// treeVersion changes as the document's tree, attributes or text are
	// edited (page.Edits), which invalidates an XPath iterator; quietEdits
	// stops and resumes counting them.
	set("treeVersion", func(wjs.FunctionCall) (wjs.Value, error) { return r.val(float64(r.page.Edits())), nil })
	set("quietEdits", func(c wjs.FunctionCall) (wjs.Value, error) {
		r.page.QuietEdits(c.Argument(0).ToBoolean())
		return wjs.Value{}, nil
	})
}
