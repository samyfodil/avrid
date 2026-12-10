package browser

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/samyfodil/avrid/cookies"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/websocket"
)

// socket opens the WebSocket a page's script asks for as Chrome opens
// it: its handshake's headers in Chrome's order, with the cookies the
// document sends there, as it sends them its subresources, and keeping
// those the server's answer sets.
func (n *network) socket(ctx context.Context, req *js.SocketRequest) (*websocket.Conn, error) {
	u, err := url.Parse(req.URL)
	if err != nil {
		return nil, err
	}
	if unsafePort(u) {
		return nil, errUnsafePort
	}
	f := newFlight(&Request{URL: req.URL, Dest: "websocket", Mode: "websocket", Credentials: "include", Referrer: req.Referrer, Isolation: req.Isolation}, u)
	key := websocket.NewKey()
	h := [][2]string{{"Host", u.Host}, {"Connection", "Upgrade"}, {"Pragma", "no-cache"}, {"Cache-Control", "no-cache"},
		{"User-Agent", n.ua}, {"Upgrade", "websocket"}, {"Origin", req.Origin}, {"Sec-WebSocket-Version", "13"},
		{"Accept-Encoding", acceptEncoding}, {"Accept-Language", n.langs}}
	if line := cookies.Line(n.jar.Cookies(u, f.access(u, http.MethodGet, false))); line != "" {
		h = append(h, [2]string{"Cookie", line})
	}
	h = append(h, [2]string{"Sec-WebSocket-Key", key}, [2]string{"Sec-WebSocket-Extensions", websocket.Extensions})
	if len(req.Protocols) > 0 {
		h = append(h, [2]string{"Sec-WebSocket-Protocol", strings.Join(req.Protocols, ", ")})
	}
	hs := &websocket.Handshake{URL: u, Header: h, Key: key, Protocols: req.Protocols}
	if x := n.proxy; x != nil && x.For(u) != nil {
		hs.Dial = x.dial
	}
	c, resp, err := websocket.Dial(ctx, hs)
	if resp != nil {
		n.takeCookies(f, resp)
	}
	return c, err
}

var errUnsafePort = errors.New("net::ERR_UNSAFE_PORT")

// unsafePort reports whether u is at a port Chrome refuses to connect to,
// one of a service that a request crafted for the web could fool.
func unsafePort(u *url.URL) bool {
	switch u.Port() {
	case "1", "7", "9", "11", "13", "15", "17", "19", "20", "21", "22", "23", "25", "37", "42", "43", "53", "69", "77", "79",
		"87", "95", "101", "102", "103", "104", "109", "110", "111", "113", "115", "117", "119", "123", "135", "137", "139",
		"143", "161", "179", "389", "427", "465", "512", "513", "514", "515", "526", "530", "531", "532", "540", "548", "554",
		"556", "563", "587", "601", "636", "989", "990", "993", "995", "1719", "1720", "1723", "2049", "3659", "4045", "5060",
		"5061", "6000", "6566", "6665", "6666", "6667", "6668", "6669", "6697", "10080":
		return true
	}
	return false
}
