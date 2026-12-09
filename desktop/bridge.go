package desktop

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/samyfodil/avrid/browser"
)

// bridgePath is where under Origin the page's runtime script talks to Go.
const bridgePath = "/__desktop/"

//go:embed runtime.js
var runtimeJS []byte

// runtimeScript is the runtime script with the bound methods' names.
func runtimeScript(bs []*bound) []byte {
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
	s.WriteString("(() => {\n'use strict';\nconst bindings = ")
	s.Write(table)
	s.WriteString(";\n")
	s.Write(runtimeJS)
	s.WriteString("})();\n")
	return s.Bytes()
}

// runtimeTag loads the runtime script.
const runtimeTag = `<script src="` + bridgePath + `runtime.js"></script>`

// withRuntime is the HTML document doc with the runtime script loaded
// before anything in it: after its doctype, and the comments before it,
// which must come first for the document not to be in quirks mode. A
// document in UTF-16 is left alone.
func withRuntime(doc []byte) []byte {
	if bytes.HasPrefix(doc, []byte{0xfe, 0xff}) || bytes.HasPrefix(doc, []byte{0xff, 0xfe}) {
		return doc
	}
	at := 0
	if bytes.HasPrefix(doc, []byte("\xef\xbb\xbf")) {
		at = 3
	}
	for i := at; ; {
		rest := bytes.TrimLeft(doc[i:], " \t\n\f\r")
		i = len(doc) - len(rest)
		if bytes.HasPrefix(rest, []byte("<!--")) {
			end := bytes.Index(rest[4:], []byte("-->"))
			if end < 0 {
				break
			}
			i += 4 + end + 3
			continue
		}
		if len(rest) >= 9 && bytes.EqualFold(rest[:9], []byte("<!doctype")) {
			if end := bytes.IndexByte(rest, '>'); end >= 0 {
				at = i + end + 1
			}
		}
		break
	}
	out := make([]byte, 0, len(doc)+len(runtimeTag))
	out = append(out, doc[:at]...)
	out = append(out, runtimeTag...)
	return append(out, doc[at:]...)
}

// eventsWait is how long the page's request for events waits for one
// before it is answered with none and asks again.
const eventsWait = 20 * time.Second

// bridge answers the runtime script's request for op.
func (a *App) bridge(r *browser.Request, op string) *response {
	if op == "runtime.js" {
		return reply(http.StatusOK, "text/javascript; charset=utf-8", a.runtime)
	}
	// Only the app's own pages talk to Go.
	if from, err := url.Parse(r.Referrer); err != nil || from.Scheme+"://"+from.Host != Origin {
		return failed(http.StatusForbidden)
	}
	if r.Method != http.MethodPost {
		return failed(http.StatusMethodNotAllowed)
	}
	var req struct {
		Method string            `json:"method"`
		Args   []json.RawMessage `json:"args"`
		Name   string            `json:"name"`
		Data   json.RawMessage   `json:"data"`
		After  int64             `json:"after"`
		Title  string            `json:"title"`
	}
	if len(r.Body) > 0 {
		if err := json.Unmarshal(r.Body, &req); err != nil {
			return failed(http.StatusBadRequest)
		}
	}
	switch op {
	case "call":
		m, ok := a.methods[req.Method]
		if !ok {
			return result(nil, fmt.Errorf("no bound method %s", req.Method))
		}
		v, err := m.call(a.ctx, req.Args)
		if p, ok := errors.AsType[*panicked](err); ok {
			fmt.Fprintf(os.Stderr, "desktop: %v\n%s", p.error, p.stack)
		}
		return result(v, err)
	case "emit":
		if len(req.Data) == 0 {
			req.Data = json.RawMessage("null")
		}
		a.events.notify(req.Name, req.Data)
		return result(nil, nil)
	case "events":
		evs := a.events.take(req.After, eventsWait, a.done)
		if evs == nil {
			evs = []event{}
		}
		return result(evs, nil)
	case "ready":
		if a.opt.OnDomReady != nil {
			a.opt.OnDomReady(a.ctx)
		}
		return result(nil, nil)
	case "title":
		a.SetTitle(req.Title)
		return result(nil, nil)
	case "quit":
		a.Quit()
		return result(nil, nil)
	}
	return failed(http.StatusNotFound)
}

// result is the bridge's answer: {"result": v} or {"error": message}.
func result(v any, err error) *response {
	var body []byte
	if err == nil {
		body, err = json.Marshal(struct {
			Result any `json:"result"`
		}{v})
	}
	if err != nil {
		body, err = json.Marshal(struct {
			Error string `json:"error"`
		}{err.Error()})
		if err != nil {
			panic(err)
		}
	}
	return reply(http.StatusOK, "application/json", body)
}
