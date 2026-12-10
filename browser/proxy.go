package browser

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"sync/atomic"

	xproxy "golang.org/x/net/proxy"
)

// HTTPCredentials answer the servers that ask for them, with HTTP Basic
// authentication, as Playwright's httpCredentials do: once a server asks,
// in a 401's WWW-Authenticate, and from then on unasked for the URLs in
// the same directory. A server of another origin than Origin, if it is
// set, that asks fails the request with net::ERR_INVALID_AUTH_CREDENTIALS.
type HTTPCredentials struct {
	Username, Password string
	Origin             string
}

// Proxy is a proxy server requests go through, as Playwright's proxy
// option has one, loopback addresses too.
type Proxy struct {
	// Server is the proxy's URL, http://host:port or socks5://host:port;
	// http if it has no scheme.
	Server string
	// Bypass are the hosts that are not proxied, comma separated, as
	// Chrome's bypass rules name them: a host, a host:port, .domain or
	// *.domain for its subdomains, an IP range in CIDR notation, or
	// <local> for host names with no dot.
	Bypass string
	// Username and Password answer the proxy if it asks, in a 407.
	Username, Password string
}

// basicAuth is the Authorization of user and password.
func basicAuth(user, password string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))
}

// asksBasic reports whether h, a 401's or a 407's, asks for HTTP Basic
// authentication.
func asksBasic(h http.Header, key string) bool {
	for _, v := range h.Values(key) {
		if len(v) >= 5 && strings.EqualFold(v[:5], "basic") {
			return true
		}
	}
	return false
}

// authCache is where a network keeps which directories of which origins
// its credentials answered, to send them there unasked.
type authCache struct {
	creds *HTTPCredentials
	mu    sync.Mutex
	dirs  map[string][]string
}

// forOrigin reports whether the credentials are for the origin of u.
func (a *authCache) forOrigin(u *url.URL) bool {
	o := strings.TrimSuffix(strings.ToLower(a.creds.Origin), "/")
	return o == "" || o == webOrigin(u)
}

// remember notes that the credentials answered for u.
func (a *authCache) remember(u *url.URL) {
	dir := u.EscapedPath()
	dir = dir[:strings.LastIndexByte(dir, '/')+1]
	o := webOrigin(u)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.dirs == nil {
		a.dirs = map[string][]string{}
	}
	for _, d := range a.dirs[o] {
		if strings.HasPrefix(dir, d) {
			return
		}
	}
	a.dirs[o] = append(a.dirs[o], dir)
}

// known reports whether the credentials answered for u's directory.
func (a *authCache) known(u *url.URL) bool {
	p := u.EscapedPath()
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, d := range a.dirs[webOrigin(u)] {
		if strings.HasPrefix(p, d) {
			return true
		}
	}
	return false
}

// proxying is how a network uses its proxy.
type proxying struct {
	p   *Proxy
	url *url.URL
	// authed is set once the proxy asked for the credentials, which are
	// then sent unasked.
	authed atomic.Bool
}

func newProxying(p *Proxy) (*proxying, error) {
	if p == nil {
		return nil, nil
	}
	s := p.Server
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("browser: proxy server %q is not a URL", p.Server)
	}
	switch u.Scheme {
	case "http", "https", "socks5":
	default:
		return nil, fmt.Errorf("browser: proxy server %q: scheme %s is not http, https or socks5", p.Server, u.Scheme)
	}
	if u.Scheme == "socks5" && p.Username != "" {
		u.User = url.UserPassword(p.Username, p.Password)
	}
	return &proxying{p: p, url: u}, nil
}

// For is the proxy a request to u goes through, nil if it bypasses it.
func (x *proxying) For(u *url.URL) *url.URL {
	if bypassed(x.p.Bypass, u) {
		return nil
	}
	return x.url
}

// auth is the Proxy-Authorization a request through the proxy sends, ""
// for none.
func (x *proxying) auth() string {
	if x.p.Username == "" || !x.authed.Load() || x.url.Scheme == "socks5" {
		return ""
	}
	return basicAuth(x.p.Username, x.p.Password)
}

// bypassed reports whether u bypasses the proxy, as rules, Chrome's
// bypass rules, have it.
func bypassed(rules string, u *url.URL) bool {
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "ws": "80", "https": "443", "wss": "443"}[u.Scheme]
	}
	for _, rule := range strings.Split(rules, ",") {
		rule = strings.ToLower(strings.TrimSpace(rule))
		if rule == "" {
			continue
		}
		if rule == "<local>" {
			if !strings.Contains(host, ".") && !strings.Contains(host, ":") {
				return true
			}
			continue
		}
		if scheme, rest, ok := strings.Cut(rule, "://"); ok {
			if scheme != u.Scheme {
				continue
			}
			rule = rest
		}
		if _, n, err := net.ParseCIDR(rule); err == nil {
			if ip := net.ParseIP(host); ip != nil && n.Contains(ip) {
				return true
			}
			continue
		}
		h, p := rule, ""
		if i := strings.LastIndexByte(rule, ':'); i >= 0 && !strings.Contains(rule[:i], ":") {
			h, p = rule[:i], rule[i+1:]
		}
		h = strings.Trim(h, "[]")
		if p != "" && p != port {
			continue
		}
		if strings.HasPrefix(h, ".") {
			h = "*" + h
		}
		if ok, err := path.Match(h, host); ok && err == nil {
			return true
		}
	}
	return false
}

// dial connects to addr through the proxy, for a WebSocket: a tunnel an
// HTTP proxy opens with CONNECT, or a SOCKS5 proxy's.
func (x *proxying) dial(ctx context.Context, addr string) (net.Conn, error) {
	if x.url.Scheme == "socks5" {
		d, err := xproxy.FromURL(x.url, xproxy.Direct)
		if err != nil {
			return nil, err
		}
		if cd, ok := d.(xproxy.ContextDialer); ok {
			return cd.DialContext(ctx, "tcp", addr)
		}
		return d.Dial("tcp", addr)
	}
	var d net.Dialer
	c, err := d.DialContext(ctx, "tcp", x.url.Host)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	for try := 0; try < 2; try++ {
		req := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: addr}, Host: addr, Header: http.Header{}}
		if a := x.auth(); a != "" {
			req.Header.Set("Proxy-Authorization", a)
		}
		if err := req.Write(c); err != nil {
			c.Close()
			return nil, err
		}
		br := bufio.NewReader(c)
		resp, err := http.ReadResponse(br, req)
		if err != nil {
			c.Close()
			return nil, err
		}
		resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusOK && br.Buffered() == 0:
			return c, nil
		case resp.StatusCode == http.StatusProxyAuthRequired && try == 0 && x.p.Username != "" && asksBasic(resp.Header, "Proxy-Authenticate"):
			x.authed.Store(true)
			if resp.Close {
				c.Close()
				if c, err = d.DialContext(ctx, "tcp", x.url.Host); err != nil {
					return nil, err
				}
			}
			continue
		}
		c.Close()
		if resp.StatusCode == http.StatusProxyAuthRequired {
			return nil, &NetError{Code: "ERR_PROXY_AUTH_UNSUPPORTED"}
		}
		return nil, &NetError{Code: "ERR_TUNNEL_CONNECTION_FAILED"}
	}
	return nil, &NetError{Code: "ERR_TUNNEL_CONNECTION_FAILED"}
}
