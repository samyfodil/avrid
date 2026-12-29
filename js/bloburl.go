package js

import (
	crand "crypto/rand"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	wjs "github.com/samyfodil/warp/js"
)

// blobURL is the blob a blob: URL a script made stands for.
type blobURL struct {
	body []byte
	typ  string
}

// objectURL gives body, of type typ, a blob: URL of the page's origin, as
// URL.createObjectURL does.
func (r *Runtime) objectURL(body []byte, typ string) string {
	origin := "null"
	if u, ok := parseURL(r.page.URL(), nil, nil, stNone); ok {
		origin = u.origin()
	}
	u := newBlobURL(origin)
	if r.blobs == nil {
		r.blobs = map[string]blobURL{}
	}
	r.blobs[u] = blobURL{append([]byte(nil), body...), typ}
	return u
}

// newBlobURL is a new blob: URL of origin.
func newBlobURL(origin string) string {
	var id [16]byte
	crand.Read(id[:])
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	return fmt.Sprintf("blob:%s/%x-%x-%x-%x-%x", origin, id[0:4], id[4:6], id[6:8], id[8:10], id[10:])
}

// blob is the blob blob: URL u stands for, its fragment aside.
func (r *Runtime) blob(u string) (blobURL, bool) {
	u, _, _ = strings.Cut(u, "#")
	b, ok := r.blobs[u]
	return b, ok
}

func isBlobURL(u string) bool { return len(u) >= 5 && strings.EqualFold(u[:5], "blob:") }

// fetchBlob answers a request for blob: URL req.URL.
func (r *Runtime) fetchBlob(req *Request) (*Response, error) {
	b, ok := r.blob(req.URL)
	if !ok || req.Method != http.MethodGet {
		return nil, fetchError("js: cannot load " + req.URL)
	}
	h := http.Header{}
	h.Set("Content-Type", b.typ)
	h.Set("Content-Length", strconv.Itoa(len(b.body)))
	return &Response{Header: h, Body: b.body}, nil
}

func (r *Runtime) blobHost(set func(string, func(wjs.FunctionCall) (wjs.Value, error))) {
	set("objectURL", func(c wjs.FunctionCall) (wjs.Value, error) {
		b, _ := r.vm.Bytes(c.Argument(0))
		return r.val(r.objectURL(b, c.Argument(1).String())), nil
	})
	set("revokeObjectURL", func(c wjs.FunctionCall) (wjs.Value, error) {
		delete(r.blobs, c.Argument(0).String())
		return wjs.Value{}, nil
	})
}
