package page

import (
	"bytes"
	"encoding/base64"
	"strings"

	"github.com/samyfodil/avrid/pagemem"
)

// load fetches url through opt.Resources, decoding a data: URL (RFC 2397)
// itself into arena a.
func load(opt *Options, a *pagemem.Arena, url string, kind Kind, by Initiator) ([]byte, error) {
	if kind == KindImage || kind == KindStyle {
		kind |= by.cors
	}
	kind |= by.policy
	ref := ""
	if by.Type == "css" {
		ref = opt.sheetRefs[url]
	}
	if opt.cache != nil {
		opt.cache.pending = false
		return opt.cache.load(opt, a, url, kind, by, ref)
	}
	return fetchURL(opt, a, url, kind, ref)
}

// fetchURL is load without the cache, of what a style sheet at ref asks
// for if ref is set: by the document's referrer policy unless kind has
// one, or, for a sheet's, by the default one, its URL the referrer.
func fetchURL(opt *Options, a *pagemem.Arena, url string, kind Kind, ref string) ([]byte, error) {
	if len(url) >= 5 && strings.EqualFold(url[:5], "data:") {
		return dataURL(a, url[5:])
	}
	if opt.blobs != nil && len(url) >= 5 && strings.EqualFold(url[:5], "blob:") {
		if b, ok := opt.blobs(url); ok {
			return b, nil
		}
		return nil, errFailed
	}
	if ref != "" && opt.Referred != nil {
		return opt.Referred(url, kind, ref)
	}
	if kind&KindPolicy == 0 {
		kind |= ReferrerPolicy(opt.ReferrerPolicy)
	}
	if s := opt.preloads; s != nil {
		if e := s.at(url, kind); e != nil {
			return s.fetch(e, func() ([]byte, error) { return opt.Resources(url, kind) })
		}
	}
	return opt.Resources(url, kind)
}

type dataError struct{}

func (dataError) Error() string { return "malformed data: URL" }

// DataURL is the body of data: URL u, decoded on the Go heap, for a
// goroutine other than the page's.
func DataURL(u string) ([]byte, error) {
	m, err := pagemem.New(max(64<<10, 2*len(u)))
	if err != nil {
		return nil, err
	}
	defer m.Close()
	b, err := dataURL(pagemem.NewArena(m), u[5:])
	return bytes.Clone(b), err
}

// dataURL decodes the part of a data: URL after the scheme: an optional
// media type and ";base64", a comma, then the percent-encoded data, its
// fragment dropped.
func dataURL(a *pagemem.Arena, s string) ([]byte, error) {
	if i := strings.IndexByte(s, '#'); i >= 0 {
		s = s[:i]
	}
	comma := strings.IndexByte(s, ',')
	if comma < 0 {
		return nil, dataError{}
	}
	b := percentDecode(arenaBytes(a, len(s)-comma-1), s[comma+1:])
	// Base64 if the media type ends in ";", spaces, then "base64".
	meta := strings.TrimRight(s[:comma], " \t\n\r\f")
	if len(meta) < 6 || !strings.EqualFold(meta[len(meta)-6:], "base64") ||
		!strings.HasSuffix(strings.TrimRight(meta[:len(meta)-6], " "), ";") {
		return b, nil
	}
	return forgivingBase64(a, b)
}

func arenaBytes(a *pagemem.Arena, n int) []byte {
	if n == 0 {
		return nil
	}
	return a.Memory().Slice(a.AllocUninit(uint32(n), 1), uint32(n))[:0:n]
}

// percentDecode appends s, percent-decoded, to b, which has room for it.
func percentDecode(b []byte, s string) []byte {
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) && isHex(s[i+1]) && isHex(s[i+2]) {
			b = append(b, unhex(s[i+1])<<4|unhex(s[i+2]))
			i += 2
			continue
		}
		b = append(b, s[i])
	}
	return b
}

func isHex(c byte) bool { return c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'f' }

func unhex(c byte) byte {
	if c <= '9' {
		return c - '0'
	}
	return c | 0x20 - 'a' + 10
}

// forgivingBase64 decodes b as the Infra standard's forgiving-base64
// decode does: ASCII whitespace is skipped and padding is optional.
func forgivingBase64(a *pagemem.Arena, b []byte) ([]byte, error) {
	k := 0
	for _, c := range b {
		if c != ' ' && c != '\t' && c != '\n' && c != '\r' && c != '\f' {
			b[k] = c
			k++
		}
	}
	b = b[:k]
	if len(b)%4 == 0 {
		for n := 0; n < 2 && len(b) > 0 && b[len(b)-1] == '='; n++ {
			b = b[:len(b)-1]
		}
	}
	if len(b)%4 == 1 {
		return nil, dataError{}
	}
	out := arenaBytes(a, base64.RawStdEncoding.DecodedLen(len(b)))
	out = out[:cap(out)]
	n, err := base64.RawStdEncoding.Decode(out, b)
	if err != nil {
		return nil, dataError{}
	}
	return out[:n], nil
}

// SetBlobs gives the page what answers blob: URLs, which a script engine
// keeps: the body of the blob url stands for, and whether it stands for
// one.
func (p *Page) SetBlobs(blobs func(url string) ([]byte, bool)) { p.opt.blobs = blobs }
