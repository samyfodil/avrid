package js

import (
	"strconv"

	wjs "github.com/samyfodil/warp/js"
)

// undetectable is h.undetectable(handler, proto): an object of prototype proto with ECMAScript's
// [[IsHTMLDDA]] slot, as HTML's document.all has, made as Blink makes it from an object template
// marked undetectable with a call handler and indexed and named property handlers. A call is
// handler.call(...arguments); its array-index and string properties are handler.index(key) and
// handler.named(key), undefined for none, as WebIDL's read-only indexed properties and
// unenumerable named properties; handler.length() counts the indexed ones and handler.names() lists
// the named ones. The handler lives as long as the runtime.
func (r *Runtime) undetectable(c wjs.FunctionCall) (wjs.Value, error) {
	handler := c.Argument(0).Keep()
	t := r.vm.NewObjectTemplate()
	b := r.blankOfHost(c.This)
	t.SetHandler(r.hold(b, collectionHooks{r, handler, false}), r.hold(b, collectionHooks{r, handler, true}))
	t.MarkAsUndetectable()
	call := r.held(b, func(call wjs.FunctionCall) (wjs.Value, error) {
		return handlerCall(handler, "call", call.Arguments...)
	}, nil)
	if err := t.SetCallAsFunctionHandler(call.body("call")); err != nil {
		return wjs.Value{}, err
	}
	return t.NewInstance(c.Argument(1))
}

func handlerCall(handler wjs.Value, name string, args ...wjs.Value) (wjs.Value, error) {
	f, err := handler.Get(name)
	if err != nil {
		return wjs.Value{}, err
	}
	return f.Call(handler, args...)
}

// collectionHooks are the indexed or the named property handlers of an undetectable object.
type collectionHooks struct {
	r       *Runtime
	handler wjs.Value
	indexed bool
}

func (h collectionHooks) Get(_, key wjs.Value) (wjs.Value, bool, error) {
	if key.IsSymbol() {
		return wjs.Value{}, false, nil
	}
	name := "named"
	if h.indexed {
		name = "index"
	}
	v, err := handlerCall(h.handler, name, key)
	if err != nil {
		return wjs.Value{}, false, err
	}
	return v, !v.IsUndefined(), nil
}

// Set leaves a store to the engine, which refuses one to an indexed property, read-only, and makes a
// named one an own property.
func (collectionHooks) Set(_, _, _ wjs.Value, _, _ bool) (bool, error) { return false, nil }

func (h collectionHooks) Query(o, key wjs.Value) (wjs.PropertyFlags, bool, error) {
	_, ok, err := h.Get(o, key)
	if h.indexed {
		return wjs.Enumerable | wjs.Configurable, ok, err
	}
	return wjs.Configurable, ok, err
}

func (h collectionHooks) Delete(o, key wjs.Value) (bool, bool, error) {
	_, ok, err := h.Get(o, key)
	return false, ok, err
}

func (collectionHooks) Define(_, _, _ wjs.Value) (bool, error) { return false, nil }

func (h collectionHooks) Descriptor(o, key wjs.Value) (wjs.Value, bool, error) {
	v, ok, err := h.Get(o, key)
	if !ok || err != nil {
		return wjs.Value{}, false, err
	}
	d, err := h.r.vm.NewObject()
	if err != nil {
		return wjs.Value{}, false, err
	}
	for _, f := range []struct {
		k string
		v any
	}{{"value", v}, {"writable", false}, {"enumerable", h.indexed}, {"configurable", true}} {
		if err := d.Set(f.k, f.v); err != nil {
			return wjs.Value{}, false, err
		}
	}
	return d, true, nil
}

func (h collectionHooks) Keys(wjs.Value) ([]wjs.Value, error) {
	if !h.indexed {
		names, err := handlerCall(h.handler, "names")
		if err != nil {
			return nil, err
		}
		return h.r.vm.Iterate(names)
	}
	l, err := handlerCall(h.handler, "length")
	if err != nil {
		return nil, err
	}
	n, err := l.ToNumber()
	if err != nil {
		return nil, err
	}
	keys := make([]wjs.Value, int(n))
	for i := range keys {
		if keys[i], err = h.r.vm.ToValue(strconv.Itoa(i)); err != nil {
			return nil, err
		}
	}
	return keys, nil
}
