package desktop

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"

	"github.com/samyfodil/avrid/desktop/glue"
	"github.com/samyfodil/avrid/js"
)

// opPrefix starts the names of the bindings of the runtime's operations,
// which, as those of the bound methods, the runtime script takes off the
// window before the page's own scripts run.
const opPrefix = "__avrid.desktop."

//go:embed runtime.js
var runtimeJS []byte

// runtimeScript is the runtime script with the bound methods' names, which
// runs first in each document.
func runtimeScript(bs []glue.Type) string {
	names := map[string]map[string][]string{}
	for _, b := range bs {
		if names[b.Path] == nil {
			names[b.Path] = map[string][]string{}
		}
		for _, m := range b.Methods {
			names[b.Path][b.Name] = append(names[b.Path][b.Name], m.Name)
		}
	}
	table, err := json.Marshal(names)
	if err != nil {
		panic(err)
	}
	var s bytes.Buffer
	s.WriteString("(() => {\n'use strict';\nconst origin = " + jsString(Origin) + ", ops = " + jsString(opPrefix) + ";\nconst bindings = ")
	s.Write(table)
	s.WriteString(";\n")
	s.Write(runtimeJS)
	s.WriteString("})();\n")
	return s.String()
}

func jsString(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// own refuses a call from a document that is not the app's.
func (a *App) own(c *js.Call) error {
	if c.Origin != Origin {
		return fmt.Errorf("desktop: %s is not the app's", c.Origin)
	}
	return nil
}

// op is fn as a binding only the app's documents may call.
func (a *App) op(fn js.Func) js.Func {
	return func(c *js.Call) (any, error) {
		if err := a.own(c); err != nil {
			return nil, err
		}
		return fn(c)
	}
}

// bindings are the app's bindings of the page: each bound method, by the
// name the page calls it by, and the runtime's operations.
func (a *App) bindings() map[string]js.Func {
	bs := map[string]js.Func{
		opPrefix + "emit": a.op(func(c *js.Call) (any, error) {
			data, err := c.Arg(1).Data()
			if err != nil {
				return nil, err
			}
			a.events.notify(c.Arg(0).String(), data)
			return nil, nil
		}),
		// ready is called by the top document's runtime once its scripts
		// listen, with the function that hands them an event Go emitted.
		opPrefix + "ready": a.op(func(c *js.Call) (any, error) {
			take := c.Arg(0).Keep()
			a.events.ready(func(name string, data any) error {
				_, err := take.Call(name, data)
				return err
			})
			return nil, nil
		}),
		opPrefix + "title": a.op(func(c *js.Call) (any, error) {
			a.SetTitle(c.Arg(0).String())
			return nil, nil
		}),
		opPrefix + "quit": a.op(func(*js.Call) (any, error) {
			a.Quit()
			return nil, nil
		}),
		opPrefix + "size": a.op(func(c *js.Call) (any, error) {
			a.SetSize(c.Arg(0).Int(), c.Arg(1).Int())
			return nil, nil
		}),
		opPrefix + "minSize": a.op(func(c *js.Call) (any, error) {
			a.SetMinSize(c.Arg(0).Int(), c.Arg(1).Int())
			return nil, nil
		}),
		opPrefix + "maxSize": a.op(func(c *js.Call) (any, error) {
			a.SetMaxSize(c.Arg(0).Int(), c.Arg(1).Int())
			return nil, nil
		}),
		opPrefix + "move": a.op(func(c *js.Call) (any, error) {
			a.SetPosition(c.Arg(0).Int(), c.Arg(1).Int())
			return nil, nil
		}),
		opPrefix + "center": a.op(func(*js.Call) (any, error) {
			a.Center()
			return nil, nil
		}),
		opPrefix + "getSize": a.op(func(*js.Call) (any, error) {
			w, h := a.Size()
			return js.Object{{Name: "w", Value: w}, {Name: "h", Value: h}}, nil
		}),
		opPrefix + "getPosition": a.op(func(*js.Call) (any, error) {
			x, y, ok := a.Position()
			if !ok {
				return nil, nil
			}
			return js.Object{{Name: "x", Value: x}, {Name: "y", Value: y}}, nil
		}),
	}
	for name, fn := range a.dialogOps() {
		bs[name] = a.op(fn)
	}
	for _, t := range a.bound {
		for _, m := range t.Methods {
			bs[t.Page()+"."+m.Name] = a.op(func(c *js.Call) (any, error) { return m.Func(a.ctx, c) })
		}
	}
	return bs
}
