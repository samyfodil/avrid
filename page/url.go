package page

// URL resolution in caller-provided buffers, so loading a page's images
// costs the Go heap nothing: RFC 3986 section 5.2 reference resolution, with
// the WHATWG URL parser's input cleanup (surrounding spaces and controls
// trimmed, tabs and newlines removed, spaces, controls, non-ASCII and
// "<>`{} percent-encoded). Fragments are dropped: they are not fetched.

// cleanURL appends the cleaned-up form of s to dst, which must have room
// for 3*len(s) more bytes.
func cleanURL(dst, s []byte) []byte {
	for len(s) > 0 && s[0] <= ' ' {
		s = s[1:]
	}
	for len(s) > 0 && s[len(s)-1] <= ' ' {
		s = s[:len(s)-1]
	}
	const hex = "0123456789ABCDEF"
	for _, c := range s {
		switch {
		case c == '\t' || c == '\n' || c == '\r':
		case c <= ' ' || c >= 0x7f || c == '"' || c == '<' || c == '>' || c == '`' || c == '{' || c == '}':
			dst = append(dst, '%', hex[c>>4], hex[c&15])
		default:
			dst = append(dst, c)
		}
	}
	return dst
}

type urlParts struct {
	scheme, auth, path, query []byte
	hasScheme, hasAuth, hasQ  bool
}

func splitURL(u []byte) urlParts {
	var p urlParts
	for i, c := range u {
		if c == ':' && i > 0 {
			p.scheme, p.hasScheme, u = u[:i], true, u[i+1:]
			break
		}
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && (c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.')) {
			break
		}
	}
	for i, c := range u {
		if c == '#' {
			u = u[:i]
			break
		}
	}
	if len(u) >= 2 && u[0] == '/' && u[1] == '/' {
		u = u[2:]
		i := 0
		for i < len(u) && u[i] != '/' && u[i] != '?' {
			i++
		}
		p.auth, p.hasAuth, u = u[:i], true, u[i:]
	}
	for i, c := range u {
		if c == '?' {
			p.query, p.hasQ, u = u[i+1:], true, u[:i]
			break
		}
	}
	p.path = u
	return p
}

// removeDots appends path with "." and ".." segments removed (RFC 3986
// section 5.2.4) to dst.
func removeDots(dst, in []byte) []byte {
	start := len(dst)
	slash := []byte{'/'}
	has := func(p string) bool { return len(in) >= len(p) && string(in[:len(p)]) == p }
	for len(in) > 0 {
		switch {
		case has("../"):
			in = in[3:]
		case has("./"):
			in = in[2:]
		case has("/./"):
			in = in[2:]
		case string(in) == "/.":
			in = slash
		case has("/../") || string(in) == "/..":
			if len(in) == 3 {
				in = slash
			} else {
				in = in[3:]
			}
			i := len(dst) - 1
			for i >= start && dst[i] != '/' {
				i--
			}
			dst = dst[:max(i, start)]
		case string(in) == "." || string(in) == "..":
			in = nil
		default:
			i := 1
			for i < len(in) && in[i] != '/' {
				i++
			}
			dst = append(dst, in[:i]...)
			in = in[i:]
		}
	}
	return dst
}

// resolveURL appends ref resolved against base (both cleaned) to dst, using
// tmp for the merged path. dst and tmp need room for len(base)+len(ref)+4
// more bytes.
func resolveURL(dst, tmp, base, ref []byte) []byte {
	b, r := splitURL(base), splitURL(ref)
	var t urlParts
	switch {
	case r.hasScheme:
		t = r
		t.path = removeDots(tmp[:0], r.path)
	case r.hasAuth:
		t = r
		t.scheme, t.hasScheme = b.scheme, b.hasScheme
		t.path = removeDots(tmp[:0], r.path)
	default:
		t = b
		switch {
		case len(r.path) == 0:
			if r.hasQ {
				t.query, t.hasQ = r.query, true
			}
		case r.path[0] == '/':
			t.path, t.query, t.hasQ = removeDots(tmp[:0], r.path), r.query, r.hasQ
		default:
			m := tmp[:0]
			if b.hasAuth && len(b.path) == 0 {
				m = append(m, '/')
			} else {
				i := len(b.path) - 1
				for i >= 0 && b.path[i] != '/' {
					i--
				}
				m = append(m, b.path[:i+1]...)
			}
			m = append(m, r.path...)
			// Dot removal reads the merged path from the front while writing
			// behind it, so it can run in place.
			t.path, t.query, t.hasQ = removeDots(m[:0:len(m)], m), r.query, r.hasQ
		}
	}
	if t.hasScheme {
		dst = append(append(dst, t.scheme...), ':')
	}
	if t.hasAuth {
		dst = append(append(dst, '/', '/'), t.auth...)
	}
	dst = append(dst, t.path...)
	if t.hasQ {
		dst = append(append(dst, '?'), t.query...)
	}
	return dst
}
