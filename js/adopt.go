package js

import (
	"github.com/samyfodil/avrid/page"
	wjs "github.com/samyfodil/warp/js"
)

// forward is what a host function panics with when the node it was given
// first is of the document of window to, another in the VM, whose host
// function of that name, of web.js's if web, runs in its place, as each
// realm's DOM methods work on the nodes of the others in Chrome.
type forward struct {
	to  *Runtime
	web bool
}

// forwarded runs host function name of f's window with call c.
func (f forward) forwarded(name string, c wjs.FunctionCall) (wjs.Value, error) {
	o := f.to.hostObj
	if f.web {
		o = f.to.webObj
	}
	fn, err := o.Get(name)
	if err != nil {
		return wjs.Value{}, err
	}
	return fn.Call(c.This, c.Arguments...)
}

// foreign is the window of another page in r's VM whose node the Handle
// id names, and that node, or nil and the zero Node if no other has it.
func (r *Runtime) foreign(id uint32) (*Runtime, page.Node) {
	v := r.vmRuntime()
	if len(v.guests) == 0 {
		return nil, page.Node{}
	}
	for i := -1; i < len(v.guests); i++ {
		o := v
		if i >= 0 {
			o = v.guests[i]
		}
		if o.page == r.page || o.gone {
			continue
		}
		if n := o.page.NodeOf(id); !n.IsZero() {
			return o, n
		}
	}
	return nil, page.Node{}
}

// receiver is the node the Handle id names, which a host function of
// web.js's if web was given first: one of another window's document in
// the VM has that window's run in its place (see forward).
func (r *Runtime) receiver(id uint32, web bool) page.Node {
	n := r.page.NodeOf(id)
	if n.IsZero() && id != 0 {
		if o, _ := r.foreign(id); o != nil {
			panic(forward{o, web})
		}
	}
	return n
}

// anyNode is the node the Handle id names, of r's page or another in its
// VM, as a canvas, an image or a video drawn from one, or a canvas that
// moved to another's document with the contexts r keeps of it.
func (r *Runtime) anyNode(id uint32) page.Node {
	if n := r.page.NodeOf(id); !n.IsZero() || id == 0 {
		return n
	}
	_, n := r.foreign(id)
	return n
}

// adoptFrom moves node n of window from's document into r's page, as
// adopting a node does, and hands r's realm the objects of n and of what
// moved with it.
func (r *Runtime) adoptFrom(from *Runtime, n page.Node) page.Node {
	frames := n.Type() == page.ElementNode && hasFrame(n)
	m, ids := r.page.Adopt(n)
	if frames {
		from.removedFrames()
	}
	if len(ids) == 0 {
		return m
	}
	vs := make([]wjs.Value, len(ids))
	for i, id := range ids {
		vs[i] = r.val(id)
	}
	a, err := r.vm.NewArray(vs...)
	if err == nil {
		var objs wjs.Value
		if objs, err = from.yieldNodes.Call(wjs.Value{}, a); err == nil {
			_, err = r.takeNodes.Call(wjs.Value{}, a, objs)
		}
	}
	if err != nil {
		r.report(err)
	}
	return m
}

// moveIn moves the node the Handle id names, of another window's document
// in r's VM, into r's page.
func (r *Runtime) moveIn(id uint32) page.Node {
	from, n := r.foreign(id)
	if from == nil {
		return n
	}
	return r.adoptFrom(from, n)
}

// inserting is what call c, of host function insert or replace on parent,
// puts in it, and the node it goes before or replaces: a node of another
// window's document in the VM moves to the page once the call can go on,
// and a fragment's children do, the fragment staying where it is, as
// Chrome adopts them.
func (r *Runtime) inserting(parent page.Node, c wjs.FunctionCall) (child, at page.Node, err error) {
	id := func(i int) uint32 {
		f, err := c.Argument(i).ToNumber()
		if err != nil {
			panic(err)
		}
		return uint32(f)
	}
	p := r.page
	child = p.NodeOf(id(1))
	a := id(2)
	at = p.NodeOf(a)
	if a != 0 && at.IsZero() {
		return child, at, page.ErrNotFound
	}
	if !child.IsZero() {
		return child, at, nil
	}
	from, n := r.foreign(id(1))
	if from == nil {
		return child, at, nil
	}
	if t := parent.Type(); t != page.ElementNode && t != page.DocumentNode && t != page.FragmentNode {
		return child, at, page.ErrHierarchy
	}
	if !at.IsZero() && at.Parent() != parent {
		return child, at, page.ErrNotFound
	}
	switch n.Type() {
	case page.DocumentNode, page.WindowNode:
		return child, at, page.ErrHierarchy
	case page.FragmentNode:
		f := p.CreateFragment()
		for _, k := range n.ChildNodes() {
			if err := f.InsertBefore(r.adoptFrom(from, k), page.Node{}); err != nil {
				return child, at, err
			}
		}
		return f, at, nil
	}
	return r.adoptFrom(from, n), at, nil
}
