package webrtc

import (
	"strconv"
	"strings"
)

// ICEServer is a STUN or TURN server of an RTCConfiguration.
type ICEServer struct {
	TURN, TLS bool
	Host      string
	Port      int
	TCP       bool
	Username  string
	Password  string
}

const regName = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~%!$&'()*+,;="

func syntaxError(msg string) *Error {
	return &Error{"SyntaxError", "ICE server parsing failed: " + msg}
}

// ParseICEServerURL is ParseIceServerUrl, with its errors.
func ParseICEServerURL(url, username, password string) (*ICEServer, *Error) {
	if url == "" {
		return nil, syntaxError("Empty uri.")
	}
	tokens := strings.Split(url, "?")
	s := &ICEServer{Username: username, Password: password}
	if len(tokens) == 2 {
		t := strings.Split(tokens[1], "=")
		if t[0] != "transport" {
			return nil, syntaxError("Invalid transport parameter key.")
		}
		if len(t) < 2 {
			return nil, syntaxError("Transport parameter missing value.")
		}
		switch t[1] {
		case "udp":
		case "tcp":
			s.TCP = true
		default:
			return nil, syntaxError("Transport parameter should always be udp or tcp.")
		}
	}
	scheme, host, ok := strings.Cut(tokens[0], ":")
	switch {
	case !ok || host == "":
		return nil, syntaxError("Invalid transport parameter in ICE URI")
	case scheme == "stun":
	case scheme == "stuns":
		s.TLS = true
	case scheme == "turn":
		s.TURN = true
	case scheme == "turns":
		s.TURN, s.TLS = true, true
	default:
		return nil, syntaxError("Invalid transport parameter in ICE URI")
	}
	if !s.TURN && len(tokens) > 1 {
		return nil, syntaxError("Invalid stun url with query parameters")
	}
	port := 3478
	if s.TURN && s.TLS {
		port = 5349
	}
	if strings.Contains(host, "@") {
		return nil, syntaxError("Invalid url with long deprecated user@host syntax")
	}
	h, p, ok := hostPort(host, port)
	if !ok {
		return nil, syntaxError("Invalid hostname format")
	}
	if p <= 0 || p > 0xffff {
		return nil, syntaxError("Invalid port")
	}
	s.Host, s.Port = h, p
	if s.TURN {
		if username == "" || password == "" {
			return nil, &Error{"InvalidAccessError", "ICE server parsing failed: TURN server with empty username or password"}
		}
		if len(username) > 509 {
			return nil, &Error{"InvalidAccessError", "ICE server parsing failed: TURN server username is too long"}
		}
	}
	return s, nil
}

// hostPort is ParseHostnameAndPortFromString.
func hostPort(s string, port int) (string, int, bool) {
	if s == "" {
		return "", 0, false
	}
	var host string
	if s[0] == '[' {
		end := strings.LastIndexByte(s, ']')
		if end < 0 {
			return "", 0, false
		}
		if strings.IndexByte(s[end:], ':') >= 0 {
			p, ok := parsePort(s[min(end+2, len(s)):])
			if !ok {
				return "", 0, false
			}
			port = p
		}
		host = s[1:end]
	} else {
		host = s
		if i := strings.IndexByte(s, ':'); i >= 0 {
			p, ok := parsePort(s[i+1:])
			if !ok {
				return "", 0, false
			}
			port, host = p, s[:i]
		}
		for _, c := range []byte(host) {
			if strings.IndexByte(regName, c) < 0 {
				return "", 0, false
			}
		}
	}
	return host, port, host != ""
}

// parsePort is ParsePort: all digits, as an int that fits. A port with
// another character in it is 0, which then fails as out of range.
func parsePort(s string) (int, bool) {
	for _, c := range []byte(s) {
		if c < '0' || c > '9' {
			return 0, true
		}
	}
	n, err := strconv.ParseInt(s, 10, 32)
	return int(n), err == nil
}
