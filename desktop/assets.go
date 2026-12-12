package desktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"strings"

	"github.com/samyfodil/avrid/browser"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/websocket"
)

// A response is what the app answers a request with.
type response struct {
	status int
	header http.Header
	body   []byte
}

func reply(status int, typ string, body []byte) *response {
	h := http.Header{}
	if typ != "" {
		h.Set("Content-Type", typ)
	}
	return &response{status: status, header: h, body: body}
}

func failed(status int) *response {
	return reply(status, "text/plain; charset=utf-8", []byte(http.StatusText(status)))
}

// fetch answers the requests of the app's browser to Origin, from the
// frontend, and leaves the others to the browser's network.
func (a *App) fetch(r *browser.Request) ([]byte, error) {
	u, err := url.Parse(r.URL)
	if err != nil {
		return nil, err
	}
	if u.Scheme+"://"+u.Host != Origin {
		return nil, browser.ErrNetwork
	}
	return answer(r, a.serve(r, u), r.URL)
}

// answer is the body of resp to r, which came from at, filling in r's
// Reply, as the browser's network answers its requests.
func answer(r *browser.Request, resp *response, at string) ([]byte, error) {
	if r.Reply != nil {
		*r.Reply = browser.Reply{Status: resp.status, Header: resp.header, URL: at}
		if r.Kind != page.KindDocument {
			return resp.body, nil
		}
	}
	if resp.status/100 != 2 && (r.Kind != page.KindDocument || len(resp.body) == 0) {
		return nil, fmt.Errorf("%s: %d %s", r.URL, resp.status, http.StatusText(resp.status))
	}
	if ct := resp.header.Get("Content-Type"); !js.ModuleMIME(r.Kind, ct) {
		return nil, fmt.Errorf("%s: a module of MIME type %q", r.URL, ct)
	}
	return resp.body, nil
}

// serve answers a request for the frontend: from Assets, or the
// development server, then from Handler, and a document none of them has
// with index.html, for an app that routes its pages itself.
func (a *App) serve(r *browser.Request, u *url.URL) *response {
	resp := a.source(r, u)
	if resp.status == http.StatusNotFound && r.Kind == page.KindDocument && u.Path != "/" {
		if index := a.source(r, &url.URL{Path: "/"}); index.status/100 == 2 {
			resp = index
		}
	}
	return resp
}

// source answers a request for the frontend from Assets or the
// development server, or else from Handler.
func (a *App) source(r *browser.Request, u *url.URL) *response {
	var resp *response
	switch {
	case a.dev != nil:
		resp = a.proxy(r, u)
	case a.opt.Assets != nil && (r.Method == "" || r.Method == http.MethodGet || r.Method == http.MethodHead):
		resp = a.file(u.Path)
	default:
		resp = failed(http.StatusNotFound)
	}
	if resp.status == http.StatusNotFound && a.opt.Handler != nil {
		resp = a.handle(r, u)
	}
	return resp
}

// file answers with the file of Assets at p, or the index.html of the
// directory there.
func (a *App) file(p string) *response {
	name := strings.TrimPrefix(path.Clean("/"+p), "/")
	if name == "" {
		name = "."
	}
	if !fs.ValidPath(name) {
		return failed(http.StatusNotFound)
	}
	if st, err := fs.Stat(a.opt.Assets, name); err == nil && st.IsDir() {
		name = path.Join(name, "index.html")
	}
	b, err := fs.ReadFile(a.opt.Assets, name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return failed(http.StatusNotFound)
	case err != nil:
		return failed(http.StatusInternalServerError)
	}
	return reply(http.StatusOK, mimeType(name, b), b)
}

// webTypes are the MIME types of the files a frontend is made of, which
// the system's tables do not always give right: Windows' registry may
// have .js as text/plain, which a module script cannot be.
var webTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".htm":   "text/html; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".json":  "application/json",
	".map":   "application/json",
	".wasm":  "application/wasm",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
	".gif":   "image/gif",
	".webp":  "image/webp",
	".ico":   "image/x-icon",
	".woff":  "font/woff",
	".woff2": "font/woff2",
	".ttf":   "font/ttf",
	".otf":   "font/otf",
	".txt":   "text/plain; charset=utf-8",
}

func mimeType(name string, body []byte) string {
	ext := strings.ToLower(path.Ext(name))
	if t, ok := webTypes[ext]; ok {
		return t
	}
	if t := mime.TypeByExtension(ext); t != "" {
		return t
	}
	return http.DetectContentType(body)
}

// handle answers a request with Handler.
func (a *App) handle(r *browser.Request, u *url.URL) *response {
	req, err := http.NewRequestWithContext(a.ctx, httpMethod(r), u.String(), bytes.NewReader(r.Body))
	if err != nil {
		return failed(http.StatusBadRequest)
	}
	req.Header = r.Header.Clone()
	if req.Header == nil {
		req.Header = http.Header{}
	}
	rec := httptest.NewRecorder()
	a.opt.Handler.ServeHTTP(rec, req)
	return &response{status: rec.Code, header: rec.Header(), body: rec.Body.Bytes()}
}

func httpMethod(r *browser.Request) string {
	if r.Method == "" {
		return http.MethodGet
	}
	return r.Method
}

// proxy answers a request for the frontend from the development server.
func (a *App) proxy(r *browser.Request, u *url.URL) *response {
	to := *a.dev
	to.Path, to.RawPath, to.RawQuery = u.Path, u.RawPath, u.RawQuery
	resp, _, err := a.send(r, to.String())
	if err != nil {
		return reply(http.StatusBadGateway, "text/plain; charset=utf-8", []byte(err.Error()))
	}
	return resp
}

// socket opens a WebSocket to Origin at the development server, as
// Vite's client opens one for hot module replacement, keeping its path,
// query and protocols; another it leaves to the network.
func (a *App) socket(ctx context.Context, req *js.SocketRequest) (js.Socket, error) {
	u, err := url.Parse(req.URL)
	if err != nil || a.dev == nil || u.Scheme != "wss" || "https://"+u.Host != Origin {
		return nil, browser.ErrNetwork
	}
	to := *a.dev
	to.Scheme = "ws"
	if a.dev.Scheme == "https" {
		to.Scheme = "wss"
	}
	to.Path, to.RawPath, to.RawQuery = u.Path, u.RawPath, u.RawQuery
	key := websocket.NewKey()
	h := [][2]string{{"Host", to.Host}, {"Connection", "Upgrade"}, {"Upgrade", "websocket"}, {"Origin", Origin},
		{"Sec-WebSocket-Version", "13"}, {"Sec-WebSocket-Key", key}}
	if len(req.Protocols) > 0 {
		h = append(h, [2]string{"Sec-WebSocket-Protocol", strings.Join(req.Protocols, ", ")})
	}
	c, _, err := websocket.Dial(ctx, &websocket.Handshake{URL: &to, Header: h, Key: key, Protocols: req.Protocols})
	if err != nil {
		return nil, err
	}
	return js.ConnSocket(c), nil
}

// send sends r to u, and is the response and the URL it came from, after
// redirects.
func (a *App) send(r *browser.Request, u string) (*response, string, error) {
	req, err := http.NewRequestWithContext(a.ctx, httpMethod(r), u, bytes.NewReader(r.Body))
	if err != nil {
		return nil, "", err
	}
	req.Header = r.Header.Clone()
	if req.Header == nil {
		req.Header = http.Header{}
	}
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", accept(r))
	}
	ua := a.opt.Browser.UserAgent
	if ua == "" {
		ua = js.UserAgent
	}
	req.Header.Set("User-Agent", ua)
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	limit := a.opt.Browser.MaxBody
	if limit <= 0 {
		limit = 1 << 30
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return nil, "", err
	}
	if len(body) > limit {
		return nil, "", fmt.Errorf("%s: response body over %d bytes", u, limit)
	}
	return &response{status: resp.StatusCode, header: resp.Header, body: body}, resp.Request.URL.String(), nil
}

// accept is the Accept header of r: a document's asks for HTML first, as
// development servers look for to answer a page's route with index.html.
func accept(r *browser.Request) string {
	if r.Kind == page.KindDocument {
		return "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"
	}
	return "*/*"
}
