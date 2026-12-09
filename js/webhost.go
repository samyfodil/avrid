package js

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/samyfodil/avrid/charset"
	wjs "github.com/samyfodil/warp/js"
)

// platformHost adds to web.js's host what its modules call.
func (r *Runtime) platformHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	undef := wjs.Value{}
	str := func(c wjs.FunctionCall, i int) string { return c.Argument(i).String() }
	bytes := func(c wjs.FunctionCall, i int) []byte {
		b, _ := r.vm.Bytes(c.Argument(i))
		return b
	}
	buffer := func(b []byte) (wjs.Value, error) { return r.vm.NewArrayBuffer(b) }

	set("urlParse", func(c wjs.FunctionCall) (wjs.Value, error) {
		var base *webURL
		if b := c.Argument(1); !b.IsUndefined() {
			var ok bool
			if base, ok = parseURL(b.String(), nil, nil, stNone); !ok {
				return r.val(nil), nil
			}
		}
		u, ok := parseURL(str(c, 0), base, nil, stNone)
		if !ok {
			return r.val(nil), nil
		}
		return r.val(u.parts()), nil
	})
	set("urlSet", func(c wjs.FunctionCall) (wjs.Value, error) {
		href, ok := setURL(str(c, 0), str(c, 1), str(c, 2))
		if !ok {
			return r.val(nil), nil
		}
		u, _ := parseURL(href, nil, nil, stNone)
		return r.val(u.parts()), nil
	})
	set("formDecode", func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.val(formDecode(strings.TrimPrefix(str(c, 0), "?"))), nil
	})
	set("formEncode", func(c wjs.FunctionCall) (wjs.Value, error) {
		var pairs []string
		vs, err := r.vm.Iterate(c.Argument(0))
		if err != nil {
			return undef, err
		}
		for _, v := range vs {
			pairs = append(pairs, v.String())
		}
		return r.val(formEncode(pairs)), nil
	})
	set("percentDecode", func(c wjs.FunctionCall) (wjs.Value, error) { return buffer([]byte(unescape(str(c, 0)))) })

	set("encoding", func(c wjs.FunctionCall) (wjs.Value, error) {
		e, ok := charset.Lookup([]byte(str(c, 0)))
		if !ok {
			return r.val(nil), nil
		}
		return r.val(strings.ToLower(e.String())), nil
	})
	set("decode", func(c wjs.FunctionCall) (wjs.Value, error) {
		e, _ := charset.Lookup([]byte(str(c, 0)))
		src := bytes(c, 1)
		fatal, final := c.Argument(2).ToBoolean(), c.Argument(3).ToBoolean()
		s, used, bad := decodeText(e, src, final)
		if bad && fatal {
			return undef, r.throw("TypeError", "Failed to execute 'decode' on 'TextDecoder': The encoded data was not valid.")
		}
		return r.val([]any{s, used}), nil
	})
	set("encode", func(c wjs.FunctionCall) (wjs.Value, error) { return buffer([]byte(clean(str(c, 0)))) })
	set("encodeInto", func(c wjs.FunctionCall) (wjs.Value, error) {
		s, room := clean(str(c, 0)), c.Argument(1)
		n, _ := room.ToNumber()
		out, read := 0, 0
		for _, ch := range s {
			l := utf8.RuneLen(ch)
			if out+l > int(n) {
				break
			}
			out += l
			read += utf16.RuneLen(ch)
		}
		b, err := buffer([]byte(s[:out]))
		if err != nil {
			return undef, err
		}
		return r.val([]any{b, read}), nil
	})
	r.cryptoHost(set, bytes, buffer)
	r.compressionHost(set, bytes, buffer)
	r.wasmHost(set)
}

// throw is an error a host function returns that scripts catch as a new
// error of class name.
func (r *Runtime) throw(name, msg string) error {
	v, err := r.vm.NewError(name, msg)
	if err != nil {
		return err
	}
	return r.vm.Throw(v)
}

// decodeText decodes src from e as TextDecoder does, keeping back, unless
// final, the bytes of a character src ends before the end of: the text,
// how many bytes it took, and whether any were not valid.
func decodeText(e charset.Encoding, src []byte, final bool) (string, int, bool) {
	switch e {
	case charset.UTF8:
		return decodeUTF8(src, final)
	case charset.UTF16LE, charset.UTF16BE:
		n := len(src)
		if !final {
			n &^= 1
			if n >= 2 {
				hi := src[n-2 : n]
				u := uint16(hi[0]) | uint16(hi[1])<<8
				if e == charset.UTF16BE {
					u = uint16(hi[1]) | uint16(hi[0])<<8
				}
				if u >= 0xd800 && u < 0xdc00 {
					n -= 2
				}
			}
		}
		out := string(charset.Decode(nil, e, src[:n]))
		return out, n, strings.ContainsRune(out, utf8.RuneError)
	}
	out := string(charset.Decode(nil, e, src))
	return out, len(src), strings.ContainsRune(out, utf8.RuneError)
}

// decodeUTF8 is the Encoding Standard's UTF-8 decoder: each maximal
// invalid subpart becomes one U+FFFD.
func decodeUTF8(src []byte, final bool) (string, int, bool) {
	if utf8.Valid(src) {
		return string(src), len(src), false
	}
	var b strings.Builder
	bad := false
	i := 0
	for i < len(src) {
		c := src[i]
		if c < 0x80 {
			b.WriteByte(c)
			i++
			continue
		}
		need, lo, hi := 0, byte(0x80), byte(0xbf)
		switch {
		case c >= 0xc2 && c <= 0xdf:
			need = 1
		case c >= 0xe0 && c <= 0xef:
			need = 2
			if c == 0xe0 {
				lo = 0xa0
			} else if c == 0xed {
				hi = 0x9f
			}
		case c >= 0xf0 && c <= 0xf4:
			need = 3
			if c == 0xf0 {
				lo = 0x90
			} else if c == 0xf4 {
				hi = 0x8f
			}
		default:
			b.WriteRune(utf8.RuneError)
			bad = true
			i++
			continue
		}
		j := i + 1
		ok := true
		for k := 0; k < need; k++ {
			if j >= len(src) {
				if !final {
					return b.String(), i, bad
				}
				ok = false
				break
			}
			if src[j] < lo || src[j] > hi {
				ok = false
				break
			}
			lo, hi = 0x80, 0xbf
			j++
		}
		if !ok {
			b.WriteRune(utf8.RuneError)
			bad = true
			i = j
			continue
		}
		b.Write(src[i:j])
		i = j
	}
	return b.String(), len(src), bad
}
