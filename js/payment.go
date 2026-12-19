package js

import (
	"cmp"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	wjs "github.com/samyfodil/warp/js"
	"golang.org/x/net/publicsuffix"
)

// ShowWithoutActivation reports whether a PaymentRequest may show without
// the user's activation, as the tab's first such show in a page load may,
// and counts it if so.
func (t *Tab) ShowWithoutActivation() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.shownWithout {
		return false
	}
	t.shownWithout = true
	return true
}

// UserNavigated lets a PaymentRequest show once more without the user's
// activation, as a navigation the user starts does.
func (t *Tab) UserNavigated() {
	t.mu.Lock()
	t.shownWithout = false
	t.mu.Unlock()
}

// netCodes are the numbers of the network errors Chrome names, for those
// a payment manifest's download fails with.
var netCodes = map[string]int{
	"ERR_FAILED": -2, "ERR_ABORTED": -3, "ERR_TIMED_OUT": -7, "ERR_ACCESS_DENIED": -10, "ERR_BLOCKED_BY_CLIENT": -20,
	"ERR_BLOCKED_BY_RESPONSE": -27, "ERR_CONNECTION_CLOSED": -100, "ERR_CONNECTION_RESET": -101,
	"ERR_CONNECTION_REFUSED": -102, "ERR_CONNECTION_ABORTED": -103, "ERR_CONNECTION_FAILED": -104,
	"ERR_NAME_NOT_RESOLVED": -105, "ERR_INTERNET_DISCONNECTED": -106, "ERR_ADDRESS_UNREACHABLE": -109,
}

func (r *Runtime) paymentHost(set func(string, func(wjs.FunctionCall) (wjs.Value, error))) {
	// payShow reports whether a show without the user's activation may go
	// on: once a page load for the tab.
	set("payShow", func(c wjs.FunctionCall) (wjs.Value, error) {
		if r.page.ConsumeUserActivation() {
			return r.val(true), nil
		}
		return r.val(r.opt.Tab.ShowWithoutActivation()), nil
	})
	// payConsole(level, message) logs what Blink's checks log to the
	// console.
	set("payConsole", func(c wjs.FunctionCall) (wjs.Value, error) {
		if r.opt.Console != nil {
			r.opt.Console(c.Argument(0).String(), c.Argument(1).String())
		}
		return wjs.Value{}, nil
	})
	// payAllowed is whether the permissions policy lets the document make
	// a PaymentRequest.
	set("payAllowed", func(c wjs.FunctionCall) (wjs.Value, error) { return r.val(r.policyAllows("payment", "")), nil })
	// payReason is the reason phrase of an HTTP status, as Chrome's
	// net::GetHttpReasonPhrase has it, Unknown for one it does not know.
	set("payReason", func(c wjs.FunctionCall) (wjs.Value, error) {
		n, _ := c.Argument(0).ToNumber()
		return r.val(cmp.Or(http.StatusText(int(n)), "Unknown")), nil
	})
	// paySameSite(a, b) is whether URLs a and b are of one site, as
	// SameDomainOrHost has it.
	set("paySameSite", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.val(sameSite(c.Argument(0).String(), c.Argument(1).String())), nil
	})
	// payFetch(head, url, done) downloads a payment manifest as Chrome's
	// PaymentManifestDownloader does, without credentials or referrer:
	// done(status, final URL, Link header, body), or done(error), the
	// network error as Chrome names it, "ERR_FAILED (-2)".
	set("payFetch", func(c wjs.FunctionCall) (wjs.Value, error) {
		method := http.MethodGet
		if c.Argument(0).ToBoolean() {
			method = http.MethodHead
		}
		done := c.Argument(2).Keep()
		req := &Request{Method: method, URL: c.Argument(1).String(), Header: http.Header{}, Mode: "no-cors",
			Credentials: "omit", ReferrerPolicy: "no-referrer", Dest: "empty"}
		r.fetchLater(req, func(resp *Response, err error) {
			if err != nil {
				code, _ := strings.CutPrefix(err.Error(), "net::")
				n, ok := netCodes[code]
				if !ok {
					code, n = "ERR_FAILED", -2
				}
				r.call(done, r.val(code+" ("+strconv.Itoa(n)+")"))
				return
			}
			status := resp.Status
			if status == 0 {
				status = 200
			}
			r.call(done, r.val(status), r.val(cmp.Or(resp.URL, req.URL)), r.val(strings.Join(resp.Header.Values("Link"), ", ")),
				r.val(string(resp.Body)))
		})
		return wjs.Value{}, nil
	})
}

// sameSite reports whether URLs a and b have one host or one registrable
// domain.
func sameSite(a, b string) bool {
	ua, err1 := url.Parse(a)
	ub, err2 := url.Parse(b)
	if err1 != nil || err2 != nil {
		return false
	}
	ha, hb := ua.Hostname(), ub.Hostname()
	if strings.EqualFold(ha, hb) {
		return true
	}
	da, err1 := publicsuffix.EffectiveTLDPlusOne(ha)
	db, err2 := publicsuffix.EffectiveTLDPlusOne(hb)
	return err1 == nil && err2 == nil && strings.EqualFold(da, db)
}
