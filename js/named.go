package js

import wjs "github.com/samyfodil/warp/js"

// windowProperties is h.windowProperties(proto, resolve): the window's
// named properties object, as WebIDL has a [Global] interface's, of
// prototype proto. Its string properties are what the document names on
// the window (page.WindowNamed): resolve(name, handles) is name's value,
// given the handles of the elements named it in tree order, or undefined
// where the name is not visible for an own property of the objects before
// this one; a property of the name on proto or its prototypes hides it
// without asking. Blink makes it the same way, with named property
// handlers on an object template.
func (r *Runtime) windowProperties(c wjs.FunctionCall) (wjs.Value, error) {
	return r.vm.NewInterceptedObject(r.hold(nil, windowNamed{r, c.Argument(0).Keep(), c.Argument(1).Keep()}), nil, c.Argument(0))
}

type windowNamed struct {
	r              *Runtime
	proto, resolve wjs.Value
}

func (w windowNamed) Get(_, key wjs.Value) (wjs.Value, bool, error) {
	if key.IsSymbol() {
		return wjs.Value{}, false, nil
	}
	// Most names looked up are of such a property.
	if _, found, err := w.r.vm.RealFlags(w.proto, key); err != nil || found {
		return wjs.Value{}, false, err
	}
	name := key.String()
	r := w.r
	ns := r.page.WindowNamed(name, r.named[:0])
	r.named = ns[:0]
	if len(ns) == 0 {
		return wjs.Value{}, false, nil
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
	v, err := w.resolve.Call(wjs.Value{}, key, arr)
	if err != nil {
		return wjs.Value{}, false, err
	}
	return v, !v.IsUndefined(), nil
}

// Set drops a store of a string key to the object itself, which Chrome
// does not keep; one to an object inheriting from it is the engine's,
// which makes it that object's own property.
func (windowNamed) Set(_, key, _ wjs.Value, _, _ bool) (bool, error) { return !key.IsSymbol(), nil }

func (w windowNamed) Query(o, key wjs.Value) (wjs.PropertyFlags, bool, error) {
	_, ok, err := w.Get(o, key)
	return wjs.Writable | wjs.Configurable, ok, err
}

func (w windowNamed) Delete(o, key wjs.Value) (bool, bool, error) {
	_, ok, err := w.Get(o, key)
	return false, ok, err
}

// Define refuses a string key, as Chrome does.
func (w windowNamed) Define(_, key, _ wjs.Value) (bool, error) {
	if key.IsSymbol() {
		return false, nil
	}
	return true, w.r.vm.ThrowTypeError("Failed to set a named property '%s' on 'WindowProperties': Named property setter is not supported.", key.String())
}

// Descriptor leaves a named property to Query's flags and Get's value.
func (windowNamed) Descriptor(_, _ wjs.Value) (wjs.Value, bool, error) {
	return wjs.Value{}, false, nil
}

func (windowNamed) Keys(wjs.Value) ([]wjs.Value, error) { return nil, nil }

var _ wjs.Interceptor = windowNamed{}

// namedDocument is h.namedDocument(document, resolve): gives the window's
// document the named properties its elements give it as they come and go,
// each a native data property whose value resolve makes from the handles
// of the elements named so, as Blink's NamedItemAdded and NamedItemRemoved
// put them on the document's wrapper. A name the document has its own
// property of already, as location, keeps it.
func (r *Runtime) namedDocument(c wjs.FunctionCall) (wjs.Value, error) {
	doc, resolve := c.Argument(0).Keep(), c.Argument(1).Keep()
	// The engine keeps the accessors of the properties, which reach what
	// they read through l.
	l := r.held(nil, func(c wjs.FunctionCall) (wjs.Value, error) {
		ns := r.page.DocumentNamed(c.Argument(0).String(), r.named[:0])
		r.named = ns[:0]
		if len(ns) == 0 {
			return wjs.Value{}, nil
		}
		hs := make([]wjs.Value, len(ns))
		for i, n := range ns {
			hs[i] = r.handleOf(n)
		}
		clear(ns)
		arr, err := r.vm.NewArray(hs...)
		if err != nil {
			return wjs.Value{}, err
		}
		return resolve.Call(wjs.Value{}, arr)
	}, nil)
	get := func(name string) func() (wjs.Value, error) {
		return func() (wjs.Value, error) {
			r, fn := l.r, l.fn
			if r == nil {
				return wjs.Value{}, nil
			}
			return fn(wjs.FunctionCall{Arguments: []wjs.Value{r.val(name)}})
		}
	}
	r.page.WatchDocumentNames(func(name string, added bool) {
		if !added {
			doc.Delete(name)
			return
		}
		if _, _, own, err := doc.OwnDataProperty(r.val(name)); err == nil && !own {
			doc.SetNativeDataProperty(name, get(name), nil, true)
		}
	})
	return wjs.Value{}, nil
}
