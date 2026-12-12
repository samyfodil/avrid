package desktop

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/samyfodil/avrid/js"
)

// bindingName is the binding the runtime script calls Go through, which
// it takes off the window before the page's own scripts run.
const bindingName = "__avridDesktop"

//go:embed runtime.js
var runtimeJS []byte

// runtimeScript is the runtime script with the bound methods' names, which
// runs first in each of the app's documents.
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
	s.WriteString("(() => {\n'use strict';\nconst origin = '" + Origin + "';\nconst bindings = ")
	s.Write(table)
	s.WriteString(";\n")
	s.Write(runtimeJS)
	s.WriteString("})();\n")
	return s.String()
}

// deliverEvents hands the top window's runtime script the events Go
// emitted, if it is there to take them, which it reports.
const deliverEvents = `evs => {
	const take = globalThis[Symbol.for('avrid.desktop.events')];
	if (!take) return false;
	take(evs);
	return true;
}`

// binding answers the runtime script's call of the operation its first
// argument names. Only the app's own documents call Go.
func (a *App) binding(_ context.Context, c js.BindingCall) (any, error) {
	if c.Origin != Origin {
		return nil, fmt.Errorf("desktop: %s is not the app's", c.Origin)
	}
	var op string
	if len(c.Args) == 0 || json.Unmarshal(c.Args[0], &op) != nil {
		return nil, errors.New("desktop: no operation")
	}
	args := c.Args[1:]
	str := func(i int) string {
		var s string
		if i < len(args) {
			json.Unmarshal(args[i], &s)
		}
		return s
	}
	switch op {
	case "call":
		m, ok := a.methods[str(0)]
		if !ok {
			return nil, fmt.Errorf("no bound method %s", str(0))
		}
		var in []json.RawMessage
		if len(args) > 1 {
			if err := json.Unmarshal(args[1], &in); err != nil {
				return nil, err
			}
		}
		v, err := m.call(a.ctx, in)
		if p, ok := errors.AsType[*panicked](err); ok {
			fmt.Fprintf(os.Stderr, "desktop: %v\n%s", p.error, p.stack)
		}
		return v, err
	case "emit":
		data := json.RawMessage("null")
		if len(args) > 1 {
			data = args[1]
		}
		a.events.notify(str(0), data)
	case "ready":
		a.events.wake()
	case "title":
		a.SetTitle(str(0))
	case "quit":
		a.Quit()
	default:
		return nil, fmt.Errorf("desktop: no operation %s", op)
	}
	return nil, nil
}
