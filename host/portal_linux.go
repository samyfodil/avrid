//go:build linux

package host

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
)

const (
	portalName    = "org.freedesktop.portal.Desktop"
	portalPath    = "/org/freedesktop/portal/desktop"
	chooserIface  = "org.freedesktop.portal.FileChooser"
	requestIface  = "org.freedesktop.portal.Request"
	portalNoReply = "org.freedesktop.DBus.Error.ServiceUnknown"
)

// errNoPortal is a dialog no desktop portal shows.
var errNoPortal = errors.New("window: no desktop portal")

// portalTokens make each request's handle token the process's own.
var portalTokens atomic.Uint64

// portalFiles has xdg-desktop-portal's FileChooser show d, its SaveFile
// if save, else its OpenFile, as a dialog of window parent, a handle as
// the portal takes one, "" for none, and returns the paths chosen. It is
// errNoPortal where no portal answers.
func portalFiles(save bool, d FileDialog, parent string) ([]string, error) {
	type response struct {
		code    uint32
		results []any
	}
	responses := make(chan response, 1)
	var want atomic.Pointer[string]
	c, err := dialSessionBus(func(m *dbusMsg) {
		p := want.Load()
		if m.typ != 4 || m.iface != requestIface || m.member != "Response" || p == nil || m.path != *p || len(m.body) < 2 {
			return
		}
		code, _ := m.body[0].(uint32)
		results, _ := m.body[1].([]any)
		select {
		case responses <- response{code, results}:
		default:
		}
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errNoPortal, err)
	}
	defer c.close()
	token := fmt.Sprintf("avrid%d_%d", os.Getpid(), portalTokens.Add(1))
	path := portalPath + "/request/" + strings.ReplaceAll(strings.TrimPrefix(c.name, ":"), ".", "_") + "/" + token
	want.Store(&path)
	rule := "type='signal',interface='" + requestIface + "',member='Response',path='" + path + "'"
	if _, err := c.call(busName, busPath, busIface, "AddMatch", "s", rule); err != nil {
		return nil, fmt.Errorf("%w: %v", errNoPortal, err)
	}
	method, title := "OpenFile", "Open"
	if save {
		method, title = "SaveFile", "Save"
	}
	if d.Title != "" {
		title = d.Title
	}
	r, err := c.call(portalName, portalPath, chooserIface, method, "ssa{sv}", parent, title, portalOptions(save, d, token))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errNoPortal, err)
	}
	// A portal older than handle tokens answers on a path of its own.
	if len(r.body) > 0 {
		if p, ok := r.body[0].(dbusPath); ok && string(p) != path {
			s := string(p)
			want.Store(&s)
			rule := "type='signal',interface='" + requestIface + "',member='Response',path='" + s + "'"
			if _, err := c.call(busName, busPath, busIface, "AddMatch", "s", rule); err != nil {
				return nil, err
			}
		}
	}
	res := <-responses
	if res.code != 0 {
		return nil, nil
	}
	var paths []string
	for _, kv := range res.results {
		kv, ok := kv.([]any)
		if !ok || len(kv) != 2 || kv[0] != "uris" {
			continue
		}
		v, _ := kv[1].(dbusVariant)
		uris, _ := v.v.([]any)
		for _, u := range uris {
			s, _ := u.(string)
			if p, err := url.Parse(s); err == nil && p.Scheme == "file" && p.Path != "" {
				paths = append(paths, p.Path)
			}
		}
	}
	return paths, nil
}

// portalOptions are the FileChooser's options for d, and handle_token
// token.
func portalOptions(save bool, d FileDialog, token string) []any {
	opt := func(k, sig string, v any) []any { return []any{k, dbusVariant{sig, v}} }
	opts := []any{opt("handle_token", "s", token), opt("modal", "b", true)}
	if !save {
		opts = append(opts, opt("multiple", "b", d.Multiple), opt("directory", "b", d.Directory))
	}
	if !d.Directory {
		if fs := dialogFilters(d); !allFiles(fs) {
			var filters []any
			for _, f := range fs {
				var pats []any
				if f.exts == nil {
					pats = []any{[]any{uint32(0), "*"}}
				}
				for _, g := range globs(f.exts) {
					pats = append(pats, []any{uint32(0), g})
				}
				filters = append(filters, []any{f.name, pats})
			}
			opts = append(opts, opt("filters", "a(sa(us))", filters), opt("current_filter", "(sa(us))", filters[0]))
		}
	}
	if d.Folder != "" {
		opts = append(opts, opt("current_folder", "ay", append([]byte(d.Folder), 0)))
	}
	if save && d.Name != "" {
		opts = append(opts, opt("current_name", "s", d.Name))
	}
	return opts
}
