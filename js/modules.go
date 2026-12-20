package js

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/samyfodil/avrid/page"
	wjs "github.com/samyfodil/warp/js"
)

// Modules are module scripts compiled as they came, ahead of the pages
// that run them: a browser compiles each module script it fetches to
// fetch what it imports at once, and the page that asks for the module
// takes it compiled rather than compiling it again.
type Modules struct {
	mu    sync.Mutex
	progs map[string]*wjs.Program
	// asked are the modules a page asked for before they were compiled,
	// which it compiled itself.
	asked map[string]bool
}

// Compile compiles the module script src, at url, for a page to take, and
// gives the specifiers of the JavaScript modules it imports; none if it
// does not parse.
func (m *Modules) Compile(url string, src []byte) []string {
	p, err := wjs.CompileModule(url, string(src))
	if err != nil {
		return nil
	}
	m.mu.Lock()
	if !m.asked[url] {
		if m.progs == nil {
			m.progs = map[string]*wjs.Program{}
		}
		m.progs[url] = p
	}
	m.mu.Unlock()
	var specs []string
	for _, req := range p.Requests() {
		if len(req.Attributes) == 0 {
			specs = append(specs, req.Specifier)
		}
	}
	return specs
}

// take is the module compiled from src, at url, nil if none was: a page
// takes each once.
func (m *Modules) take(url, src string) *wjs.Program {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.progs[url]
	if !ok {
		if m.asked == nil {
			m.asked = map[string]bool{}
		}
		m.asked[url] = true
		return nil
	}
	delete(m.progs, url)
	if p.Source() != src {
		return nil
	}
	return p
}

// A module's key is its URL, but for a module of another type than
// JavaScript, which is its type, a space, then its URL: HTML's module map
// keys a module by both.

// moduleKey is the key of the module at url of type typ, "" for
// JavaScript.
func moduleKey(url, typ string) string {
	if typ == "" {
		return url
	}
	return typ + " " + url
}

// moduleOf is the URL of the module whose key is key and the kind of
// resource it is.
func moduleOf(key string) (string, page.Kind) {
	switch typ, u, _ := strings.Cut(key, " "); typ {
	case "json":
		return u, page.KindJSONModule
	case "css":
		return u, page.KindCSSModule
	}
	return key, page.KindModule
}

// moduleType is the type of module the import attributes attrs ask for,
// "" for JavaScript, or why Chrome takes no module for them.
func moduleType(attrs map[string]string) (string, error) {
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if k != "type" {
			return "", fetchError(`Invalid attribute key "` + k + `".`)
		}
	}
	typ, ok := attrs["type"]
	switch {
	case !ok:
		return "", nil
	case typ == "json", typ == "css":
		return typ, nil
	}
	return "", fetchError(`"` + typ + `" is not a valid module type.`)
}

// A ModuleMIMEError is the error of a fetch of a module script of Kind
// whose response is of content type Type, which it does not take.
type ModuleMIMEError struct {
	URL  string
	Kind page.Kind
	Type string
}

func (e *ModuleMIMEError) Error() string {
	return e.URL + ": a module of MIME type " + strconv.Quote(e.Type)
}

// Message is what Chrome logs for e, as Blink's
// ModuleScriptFetcher::WasModuleLoadSuccessful words it.
func (e *ModuleMIMEError) Message() string {
	name := "JavaScript-or-Wasm"
	switch e.Kind.Base() {
	case page.KindJSONModule:
		name = "JSON"
	case page.KindCSSModule:
		name = "CSS"
	}
	essence, _, _ := strings.Cut(e.Type, ";")
	return "Failed to load module script: Expected a " + name + " module script but the server responded with a MIME type of \"" +
		strings.ToLower(strings.TrimSpace(essence)) + "\". Strict MIME type checking is enforced for module scripts per HTML spec."
}

// ModuleMIME reports whether a resource of kind may be one with content
// type typ, as HTML has a module script's: a JavaScript module one of a
// JavaScript MIME type, a JSON module of a JSON MIME type, and a CSS
// module of text/css. Any may be another kind of resource.
func ModuleMIME(kind page.Kind, typ string) bool {
	essence, _, _ := strings.Cut(typ, ";")
	essence = strings.ToLower(strings.TrimSpace(essence))
	switch kind.Base() {
	case page.KindModule:
		return page.JavaScriptMIME(essence)
	case page.KindJSONModule:
		_, sub, _ := strings.Cut(essence, "/")
		return essence == "application/json" || essence == "text/json" || strings.HasSuffix(sub, "+json")
	case page.KindCSSModule:
		return essence == "text/css"
	}
	return true
}

// moduleSource is the source of the module of kind whose file is b: its
// text for a JavaScript module; for a JSON module, one whose default
// export is the value the text parses to, and for a CSS module, the
// constructed style sheet of its rules.
func moduleSource(kind page.Kind, b []byte) string {
	if kind == page.KindModule {
		return string(b)
	}
	text, err := json.Marshal(string(b))
	if err != nil {
		panic(err)
	}
	if kind == page.KindJSONModule {
		return "export default JSON.parse(" + string(text) + ");\n"
	}
	return "const sheet = new CSSStyleSheet();\nsheet.replaceSync(" + string(text) + ");\nexport default sheet;\n"
}
