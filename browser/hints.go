package browser

import (
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/samyfodil/avrid/js"
	"golang.org/x/net/publicsuffix"
)

// clientHints are the client hints the browser sends, as Chrome sends
// them: the user agent's brand, mobility and platform with every request
// to a potentially trustworthy URL, and the hints an origin's pages ask for
// in Accept-CH with requests to it, its pages' own and theirs.
type clientHints struct {
	mu sync.Mutex
	// accepted holds the hints each origin asked for, lower case.
	accepted map[string][]string
	dark     bool
	// viewport is the viewport's width and height, the width in the high
	// 32 bits, 0 if unknown.
	viewport atomic.Uint64
}

// lowEntropy are the hints sent unasked.
var lowEntropy = [...]string{"sec-ch-ua", "sec-ch-ua-mobile", "sec-ch-ua-platform"}

// value is hint name's value on a request to `to`, false if the browser
// does not give it.
func (c *clientHints) value(name string, to *url.URL) (string, bool) {
	switch name {
	case "sec-ch-ua":
		return js.BrandList(js.Brands(false)), true
	case "sec-ch-ua-full-version-list":
		return js.BrandList(js.Brands(true)), true
	case "sec-ch-ua-full-version":
		return `"` + js.ChromeFullVersion + `"`, true
	case "sec-ch-ua-mobile", "sec-ch-ua-wow64":
		return "?0", true
	case "sec-ch-ua-platform":
		return `"` + js.UAPlatform() + `"`, true
	case "sec-ch-ua-platform-version":
		v, _ := js.PlatformVersion()
		return `"` + v + `"`, true
	case "sec-ch-ua-arch":
		return `"` + js.Arch() + `"`, true
	case "sec-ch-ua-bitness":
		return `"` + js.Bitness() + `"`, true
	case "sec-ch-ua-model":
		return `""`, true
	case "sec-ch-ua-form-factors":
		return `"Desktop"`, true
	case "sec-ch-prefers-color-scheme":
		if c.dark {
			return "dark", true
		}
		return "light", true
	case "sec-ch-prefers-reduced-motion", "sec-ch-prefers-reduced-transparency":
		return "no-preference", true
	case "device-memory", "sec-ch-device-memory":
		return strconv.FormatFloat(js.DeviceMemory(), 'f', -1, 64), true
	case "dpr", "sec-ch-dpr":
		return "1", true
	case "viewport-width", "sec-ch-viewport-width", "sec-ch-viewport-height":
		v := c.viewport.Load()
		if v == 0 {
			return "", false
		}
		if name == "sec-ch-viewport-height" {
			return strconv.Itoa(int(uint32(v))), true
		}
		return strconv.Itoa(int(v >> 32)), true
	case "rtt", "downlink", "ect":
		host := ""
		if to != nil {
			host = to.Hostname()
		}
		ect, rtt, downlink := js.NetworkQuality(host)
		switch name {
		case "rtt":
			return strconv.Itoa(rtt), true
		case "downlink":
			return strconv.FormatFloat(downlink, 'f', -1, 64), true
		}
		return ect, true
	}
	return "", false
}

// setViewport has the hints give a viewport w by h.
func (c *clientHints) setViewport(w, h int) { c.viewport.Store(uint64(w)<<32 | uint64(uint32(h))) }

// add sets the hints a request to `to` sends in h: the low-entropy ones,
// and those the origin of the page at from asked for if it is to's, or for
// a navigation, those to's origin asked for. It reports the hints sent.
func (c *clientHints) add(h http.Header, to *url.URL, from string, nav bool) []string {
	if !trustworthy(to) {
		return nil
	}
	sent := lowEntropy[:]
	origin := to.Scheme + "://" + to.Host
	if !nav {
		if f, err := initiatorURL(from); err != nil || f.Scheme+"://"+f.Host != origin {
			origin = ""
		}
	}
	if origin != "" {
		c.mu.Lock()
		if acc := c.accepted[origin]; len(acc) > 0 {
			sent = append(sent[:len(sent):len(sent)], acc...)
		}
		c.mu.Unlock()
	}
	var out []string
	for _, name := range sent {
		if _, done := h[name]; done {
			continue
		}
		if v, ok := c.value(name, to); ok {
			h[name] = []string{v}
			out = append(out, name)
		}
	}
	return out
}

// accept keeps the hints a top-level page's response from u asks for in
// Accept-CH, in place of those its origin asked for before. It reports
// whether the response's Critical-CH names one of them that sent, the
// hints its request sent, leaves out, for which Chrome asks again.
func (c *clientHints) accept(u *url.URL, resp http.Header, sent []string) bool {
	vs, ok := resp["Accept-Ch"]
	if !ok || !trustworthy(u) {
		return false
	}
	var acc []string
	for _, name := range headerTokens(vs) {
		if _, known := c.value(name, u); known && !isLowEntropy(name) {
			acc = append(acc, name)
		}
	}
	c.mu.Lock()
	if c.accepted == nil {
		c.accepted = map[string][]string{}
	}
	c.accepted[u.Scheme+"://"+u.Host] = acc
	c.mu.Unlock()
	for _, name := range headerTokens(resp["Critical-Ch"]) {
		if isLowEntropy(name) {
			continue
		}
		in := false
		for _, a := range acc {
			in = in || a == name
		}
		missing := true
		for _, s := range sent {
			missing = missing && s != name
		}
		if in && missing {
			return true
		}
	}
	return false
}

func isLowEntropy(name string) bool {
	for _, l := range lowEntropy {
		if l == name {
			return true
		}
	}
	return false
}

// headerTokens is the comma-separated tokens of header values vs, lower
// case.
func headerTokens(vs []string) []string {
	var out []string
	for _, v := range vs {
		for _, t := range strings.Split(v, ",") {
			if t = strings.ToLower(strings.TrimSpace(t)); t != "" {
				out = append(out, t)
			}
		}
	}
	return out
}

// trustworthy reports whether u is potentially trustworthy, as the
// browser sends client hints and Fetch metadata only to such URLs.
func trustworthy(u *url.URL) bool { return js.Trustworthy(u) }

// fetchSite is the Sec-Fetch-Site of a request to `to` from the page at
// from: none for one the user asked for in the browser itself.
func fetchSite(from string, to *url.URL) string {
	if from == "" {
		return "none"
	}
	f, err := initiatorURL(from)
	switch {
	case err != nil:
		return "cross-site"
	case f.Scheme == to.Scheme && f.Host == to.Host:
		return "same-origin"
	case f.Scheme == to.Scheme && site(f.Hostname()) == site(to.Hostname()):
		return "same-site"
	}
	return "cross-site"
}

// site is host's registrable domain, or host itself if it has none, as an
// IP address has not.
func site(host string) string {
	if _, err := netip.ParseAddr(host); err == nil {
		return host
	}
	if d, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
		return d
	}
	return host
}

// widerSite is the Sec-Fetch-Site of a request that redirects from one URL
// whose is a to another whose is b: the least related of the two.
func widerSite(a, b string) string {
	rank := map[string]int{"none": 0, "same-origin": 1, "same-site": 2, "cross-site": 3}
	if a == "none" || rank[b] <= rank[a] {
		return a
	}
	return b
}
