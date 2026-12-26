package js

import (
	"strconv"

	"github.com/samyfodil/avrid/page"
	wjs "github.com/samyfodil/warp/js"
)

// A form element, its elements collection and its RadioNodeLists, and a
// select element, its options and its selected options, are legacy
// platform objects (WebIDL) whose indexed and named properties are the
// form's controls or the select's options, which Blink gives them with
// indexed and named property handlers on their object templates.

type formKind uint8

const (
	// formElement is the form element itself, whose named properties
	// ([LegacyOverrideBuiltIns, LegacyUnenumerableNamedProperties]) come
	// before its other properties, are listed nowhere, and stay while the
	// element they found is the form's (HTML's past names map).
	formElement formKind = iota
	// formControls is its HTMLFormControlsCollection, whose named
	// properties are listed and hidden by a property of the name.
	formControls
	// radioNodes is its RadioNodeList of name, which has no named
	// properties.
	radioNodes
	// selectElement is a select element, whose indexed properties are its
	// options, set by its indexed setter.
	selectElement
	// selectOptions is its HTMLOptionsCollection, whose indexed setter is
	// the select's, and whose named properties, as an HTMLCollection's,
	// are listed but not enumerable and hidden by a property of the name.
	selectOptions
	// selectedOptions is its HTMLCollection of the options selected.
	selectedOptions
	// collection is an HTMLCollection of a page.Collection.
	collection
	// nodeList is a NodeList of a page.Collection, which has no named
	// properties.
	nodeList
)

type formList struct {
	r *Runtime
	// form is the form or select element.
	form page.Node
	kind formKind
	name string
	// iface is the interface the object implements, which errors name.
	iface string
	// resolve(name, handles) is the value of named property name, given
	// the handles of the elements of the name in tree order; undefined,
	// the first element.
	resolve wjs.Value
	// setIndex(select, index, value, iface) is the select's indexed
	// setter; undefined where there is none.
	setIndex wjs.Value
	past     map[string]page.Node
	coll     *page.Collection
	// wrap is the wrap of the realm whose object this is, which makes
	// the objects of its nodes; undefined for the page's.
	wrap wjs.Value
}

// value is the object of node n in the realm of l.
func (l *formList) value(n page.Node) (wjs.Value, error) {
	if l.wrap.IsUndefined() {
		return l.r.Value(n)
	}
	return l.wrap.Call(wjs.Value{}, l.r.val(l.r.give(n)))
}

// owner is the about:blank window whose document the list is of, nil for
// the page's own: that of its form or select, or of the wrap it was made
// with.
func (l *formList) owner() *blankWin {
	if !l.form.IsZero() {
		return l.r.blankIn(l.form)
	}
	if l.wrap.IsUndefined() {
		return nil
	}
	for _, b := range l.r.blanks {
		if b.wrap.StrictEquals(l.wrap) {
			return b
		}
	}
	return nil
}

// formObject is h.formObject(form, proto, resolve): the object of form
// element form, of prototype proto.
func (r *Runtime) formObject(form page.Node, proto, resolve wjs.Value) (wjs.Value, error) {
	l := &formList{r: r, form: form, kind: formElement, iface: "HTMLFormElement", resolve: resolve.Keep()}
	return r.vm.NewInterceptedObject(r.hold(l.owner(), formNamed{l}), r.hold(l.owner(), formIndexed{l}), proto)
}

// formControls is h.formControls(form, proto, resolve): the elements
// collection of form, of prototype proto.
func (r *Runtime) formControls(form page.Node, proto, resolve wjs.Value) (wjs.Value, error) {
	l := &formList{r: r, form: form, kind: formControls, iface: "HTMLFormControlsCollection", resolve: resolve.Keep()}
	return r.vm.NewInterceptedObject(r.hold(l.owner(), formNamed{l}), r.hold(l.owner(), formIndexed{l}), proto)
}

// radioNodes is h.radioNodes(form, name, proto): the RadioNodeList of the
// elements form names name, of prototype proto.
func (r *Runtime) radioNodes(form page.Node, name string, proto wjs.Value) (wjs.Value, error) {
	l := &formList{r: r, form: form, kind: radioNodes, name: name, iface: "RadioNodeList"}
	return r.vm.NewInterceptedObject(r.hold(l.owner(), formNamed{l}), r.hold(l.owner(), formIndexed{l}), proto)
}

// collectionObject is the HTMLCollection, or NodeList, of c, of prototype
// proto, whose items wrap makes, or the page's wrap if it is undefined.
func (r *Runtime) collectionObject(c *page.Collection, nodes bool, proto, wrap wjs.Value) (wjs.Value, error) {
	l := &formList{r: r, kind: collection, iface: "HTMLCollection", coll: c, wrap: wrap}
	if nodes {
		l.kind, l.iface = nodeList, "NodeList"
	}
	return r.vm.NewInterceptedObject(r.hold(l.owner(), formNamed{l}), r.hold(l.owner(), formIndexed{l}), proto)
}

// selectObject is h.selectObject(select, proto, setIndex): the object of
// select element select, of prototype proto.
func (r *Runtime) selectObject(sel page.Node, proto, setIndex wjs.Value) (wjs.Value, error) {
	l := &formList{r: r, form: sel, kind: selectElement, iface: "HTMLSelectElement", setIndex: setIndex.Keep()}
	return r.vm.NewInterceptedObject(nil, r.hold(l.owner(), formIndexed{l}), proto)
}

// selectOptions is h.selectOptions(select, proto, setIndex): the options
// collection of select, of prototype proto.
func (r *Runtime) selectOptions(sel page.Node, proto, setIndex wjs.Value) (wjs.Value, error) {
	l := &formList{r: r, form: sel, kind: selectOptions, iface: "HTMLOptionsCollection", setIndex: setIndex.Keep()}
	return r.vm.NewInterceptedObject(r.hold(l.owner(), formNamed{l}), r.hold(l.owner(), formIndexed{l}), proto)
}

// selectedOptions is h.selectedOptions(select, proto): the collection of
// the options of select selected, of prototype proto.
func (r *Runtime) selectedOptions(sel page.Node, proto wjs.Value) (wjs.Value, error) {
	l := &formList{r: r, form: sel, kind: selectedOptions, iface: "HTMLCollection"}
	return r.vm.NewInterceptedObject(r.hold(l.owner(), formNamed{l}), r.hold(l.owner(), formIndexed{l}), proto)
}

func (l *formList) item(i int) (page.Node, bool) {
	p := l.r.page
	switch l.kind {
	case radioNodes:
		ns := p.FormNamed(l.form, l.name, nil)
		if i < 0 || i >= len(ns) {
			return page.Node{}, false
		}
		return ns[i], true
	case selectElement, selectOptions, selectedOptions:
		return p.SelectItem(l.form, l.kind == selectedOptions, i)
	case collection, nodeList:
		return l.coll.Item(i)
	}
	return p.FormElement(l.form, i)
}

func (l *formList) length() int {
	p := l.r.page
	switch l.kind {
	case radioNodes:
		return len(p.FormNamed(l.form, l.name, nil))
	case selectElement, selectOptions, selectedOptions:
		return p.SelectLength(l.form, l.kind == selectedOptions)
	case collection, nodeList:
		return l.coll.Len()
	}
	return p.FormLength(l.form)
}

// named appends to out the elements of named property key, none where
// it is not visible.
func (l *formList) named(o, key wjs.Value, out []page.Node) ([]page.Node, error) {
	if key.IsSymbol() {
		return out, nil
	}
	r := l.r
	switch l.kind {
	case radioNodes, nodeList, selectElement:
		return out, nil
	case formElement:
	default:
		if _, found, err := r.vm.RealFlags(o, key); err != nil || found {
			return out, err
		}
		var n page.Node
		var ok bool
		switch l.kind {
		case formControls:
			return r.page.FormControlsNamed(l.form, key.String(), out), nil
		case collection:
			n, ok = l.coll.Named(key.String())
		default:
			n, ok = r.page.SelectNamed(l.form, l.kind == selectedOptions, key.String())
		}
		if ok {
			out = append(out, n)
		}
		return out, nil
	}
	name := key.String()
	start := len(out)
	switch out = r.page.FormNamed(l.form, name, out); len(out) - start {
	case 0:
		n, ok := l.past[name]
		if !ok {
			break
		}
		if n.FormOf() != l.form {
			delete(l.past, name)
			break
		}
		out = append(out, n)
	case 1:
		if l.past == nil {
			l.past = map[string]page.Node{}
		}
		l.past[name] = out[start]
	}
	return out, nil
}

type formNamed struct{ l *formList }

// Get answers the prelude's lengthKey with the list's length, for its
// length getter, as well as the named properties.
func (h formNamed) Get(o, key wjs.Value) (wjs.Value, bool, error) {
	l, r := h.l, h.l.r
	if key.IsSymbol() && key.StrictEquals(r.lengthKey) {
		return r.val(l.length()), true, nil
	}
	ns, err := l.named(o, key, r.named[:0])
	r.named = ns[:0]
	if err != nil || len(ns) == 0 {
		return wjs.Value{}, false, err
	}
	if l.resolve.IsUndefined() {
		v, err := l.value(ns[0])
		clear(ns)
		return v, err == nil, err
	}
	hs := make([]wjs.Value, len(ns))
	for i, n := range ns {
		hs[i] = r.handleOf(n)
	}
	clear(ns)
	arr, err := r.vm.NewArray(hs...)
	if err != nil {
		return wjs.Value{}, false, err
	}
	v, err := l.resolve.Call(wjs.Value{}, key, arr)
	if err != nil {
		return wjs.Value{}, false, err
	}
	return v, !v.IsUndefined(), nil
}

func (h formNamed) visible(o, key wjs.Value) (bool, error) {
	r := h.l.r
	ns, err := h.l.named(o, key, r.named[:0])
	clear(ns)
	r.named = ns[:0]
	return len(ns) > 0, err
}

// Set refuses a store to a visible name: with Blink's error where the
// engine says the store is strict, else by leaving it to the engine,
// which refuses it as Query has the property read-only.
func (h formNamed) Set(o, key, _ wjs.Value, _, throw bool) (bool, error) {
	if ok, err := h.visible(o, key); err != nil || !ok || !throw {
		return false, err
	}
	return true, h.l.r.vm.ThrowTypeError("Failed to set a named property '%s' on '%s': Named property setter is not supported.", key.String(), h.l.iface)
}

func (h formNamed) Query(o, key wjs.Value) (wjs.PropertyFlags, bool, error) {
	ok, err := h.visible(o, key)
	if h.l.kind == formControls {
		return wjs.Enumerable | wjs.Configurable, ok, err
	}
	return wjs.Configurable, ok, err
}

// Delete leaves a delete to the engine for the form element, which Chrome
// lets succeed, and refuses one of the collection.
func (h formNamed) Delete(o, key wjs.Value) (bool, bool, error) {
	if h.l.kind == formElement {
		return false, false, nil
	}
	ok, err := h.visible(o, key)
	return false, ok, err
}

func (h formNamed) Define(o, key, _ wjs.Value) (bool, error) {
	if ok, err := h.visible(o, key); err != nil || !ok {
		return false, err
	}
	return true, h.l.r.vm.ThrowTypeError("Failed to set a named property '%s' on '%s': Named property setter is not supported.", key.String(), h.l.iface)
}

func (formNamed) Descriptor(_, _ wjs.Value) (wjs.Value, bool, error) { return wjs.Value{}, false, nil }

// Keys lists the collection's visible names, each element's id and then
// its name, in tree order, each once; the form element lists none.
func (h formNamed) Keys(o wjs.Value) ([]wjs.Value, error) {
	l, r := h.l, h.l.r
	var ns []string
	switch l.kind {
	case formElement, radioNodes, nodeList, selectElement:
		return nil, nil
	case formControls:
		ns = r.page.FormControlsNames(l.form, nil)
	case collection:
		ns = l.coll.Names(nil)
	default:
		ns = r.page.SelectNames(l.form, l.kind == selectedOptions, nil)
	}
	keys := make([]wjs.Value, 0, len(ns))
	for _, name := range ns {
		k := r.val(name)
		if _, found, err := r.vm.RealFlags(o, k); err != nil {
			return nil, err
		} else if !found {
			keys = append(keys, k)
		}
	}
	return keys, nil
}

type formIndexed struct{ l *formList }

// index is array index key, -1 if it is none.
func index(key wjs.Value) int {
	i, err := strconv.ParseUint(key.String(), 10, 32)
	if err != nil || i == 1<<32-1 {
		return -1
	}
	return int(i)
}

func (h formIndexed) Get(_, key wjs.Value) (wjs.Value, bool, error) {
	n, ok := h.l.item(index(key))
	if !ok {
		return wjs.Value{}, false, nil
	}
	v, err := h.l.value(n)
	return v, err == nil, err
}

// setIndex runs the select's indexed setter for index key.
func (h formIndexed) setIndex(key, v wjs.Value) error {
	l := h.l
	sel, err := l.r.Value(l.form)
	if err != nil {
		return err
	}
	_, err = l.setIndex.Call(wjs.Value{}, sel, l.r.val(index(key)), v, l.r.val(l.iface))
	return err
}

// Set refuses a store to any index, as an interface without an indexed
// setter has it: as formNamed's Set does one of an item, and silently one
// past them.
func (h formIndexed) Set(_, key, v wjs.Value, _, throw bool) (bool, error) {
	if !h.l.setIndex.IsUndefined() {
		return true, h.setIndex(key, v)
	}
	if throw {
		return true, h.l.r.vm.ThrowTypeError("Failed to set an indexed property [%s] on '%s': Indexed property setter is not supported.", key.String(), h.l.iface)
	}
	_, ok := h.l.item(index(key))
	return !ok, nil
}

func (h formIndexed) Query(_, key wjs.Value) (wjs.PropertyFlags, bool, error) {
	_, ok := h.l.item(index(key))
	if !h.l.setIndex.IsUndefined() {
		return wjs.Writable | wjs.Enumerable | wjs.Configurable, ok, nil
	}
	return wjs.Enumerable | wjs.Configurable, ok, nil
}

func (h formIndexed) Delete(_, key wjs.Value) (bool, bool, error) {
	_, ok := h.l.item(index(key))
	return false, ok, nil
}

// Define runs the indexed setter with a data descriptor's value, as
// WebIDL defines an indexed property, and refuses any other.
func (h formIndexed) Define(_, key, desc wjs.Value) (bool, error) {
	if h.l.setIndex.IsUndefined() {
		return true, h.l.r.vm.ThrowTypeError("Failed to set an indexed property [%s] on '%s': Index property setter is not supported.", key.String(), h.l.iface)
	}
	for _, k := range [...]string{"get", "set"} {
		if has, err := desc.Has(k); err != nil || has {
			if err == nil {
				err = h.l.r.vm.ThrowTypeError("Failed to set an indexed property [%s] on '%s': Accessor properties are not allowed.", key.String(), h.l.iface)
			}
			return true, err
		}
	}
	v, err := desc.Get("value")
	if err != nil {
		return true, err
	}
	return true, h.setIndex(key, v)
}

func (formIndexed) Descriptor(_, _ wjs.Value) (wjs.Value, bool, error) {
	return wjs.Value{}, false, nil
}

func (h formIndexed) Keys(wjs.Value) ([]wjs.Value, error) {
	n := h.l.length()
	keys := make([]wjs.Value, n)
	for i := range keys {
		keys[i] = h.l.r.val(strconv.Itoa(i))
	}
	return keys, nil
}
