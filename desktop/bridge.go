package desktop

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"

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
func runtimeScript(bs []*bound) string {
	names := map[string]map[string][]string{}
	for _, b := range bs {
		if names[b.pkg] == nil {
			names[b.pkg] = map[string][]string{}
		}
		for _, m := range b.methods {
			names[b.pkg][b.typ] = append(names[b.pkg][b.typ], m.name[len(b.pkg)+len(b.typ)+2:])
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

// own refuses a call from a document that is not the app's.
func (a *App) own(c *js.Call) error {
	if c.Origin != Origin {
		return fmt.Errorf("desktop: %s is not the app's", c.Origin)
	}
	return nil
}

// bindings are the app's bindings of the page: each bound method, by its
// qualified name, and the runtime's operations.
func (a *App) bindings() map[string]any {
	bs := map[string]any{
		opPrefix + "emit": func(c *js.Call, name string, data any) error {
			if err := a.own(c); err != nil {
				return err
			}
			a.events.notify(name, data)
			return nil
		},
		// ready is called by the top document's runtime once its scripts
		// listen, with the function that hands them an event Go emitted.
		opPrefix + "ready": func(c *js.Call, take func(name string, data any) error) error {
			if err := a.own(c); err != nil {
				return err
			}
			a.events.ready(take)
			return nil
		},
		opPrefix + "title": func(c *js.Call, title string) error {
			if err := a.own(c); err != nil {
				return err
			}
			a.SetTitle(title)
			return nil
		},
		opPrefix + "quit": func(c *js.Call) error {
			if err := a.own(c); err != nil {
				return err
			}
			a.Quit()
			return nil
		},
	}
	for name, m := range a.methods {
		bs[name] = m.binding(a)
	}
	return bs
}
