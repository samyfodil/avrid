package browser

import (
	"bytes"
	"net/url"
	"path"
	"strings"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/html"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// preload fetches in the background the resources the document src, at
// u, names in its tags, for its parser to find on their way, by their
// referrer policy or the document's, policy until a <meta name=referrer>
// sets another.
func preload(src []byte, u, policy string, r *resources) {
	base, err := url.Parse(u)
	if err != nil {
		return
	}
	m, err := pagemem.New(64 << 20)
	if err != nil {
		return
	}
	defer m.Close()
	kinds := [...]page.Kind{html.PreloadScript: page.KindScript, html.PreloadStyle: page.KindStyle, html.PreloadImage: page.KindImage,
		html.PreloadFont: page.KindFont, html.PreloadModule: page.KindModule}
	html.Scan(src, pagemem.NewArena(m), func(s string, kind html.Preload, pol string) {
		if kind == html.PreloadReferrer {
			if p, ok := page.MetaReferrerPolicy(s); ok {
				policy = p
			}
			return
		}
		v, err := base.Parse(s)
		if err != nil {
			return
		}
		if kind == html.PreloadBase {
			base = v
			return
		}
		k := kinds[kind.Base()]
		if kind&html.PreloadCORS != 0 {
			k |= page.KindCORS
		}
		if kind&html.PreloadCredentials != 0 {
			k |= page.KindCredentials
		}
		if p := page.ReferrerPolicy(pol); p != 0 {
			k |= p
		} else {
			k |= page.ReferrerPolicy(policy)
		}
		if v.Scheme == "http" || v.Scheme == "https" {
			r.prefetch(asker{}, v.String(), k)
		}
	})
}

// preloadSheet fetches in the background, for the document by, the
// sheets the style sheet src, at u, imports and the fonts it names,
// which the page asks for one at a time as it reads the sheet, with u
// their referrer.
func preloadSheet(src []byte, u string, r *resources, by asker) {
	by.ref = u
	base, err := url.Parse(u)
	if err != nil || len(src) == 0 {
		return
	}
	m, err := pagemem.New(48*len(src) + 1<<20)
	if err != nil {
		return
	}
	defer m.Close()
	a := pagemem.NewArena(m)
	at := a.AllocUninit(uint32(len(src)), 1)
	copy(m.Slice(at, uint32(len(src))), src)
	toks := pagemem.NewVec[css.Token](a, len(src)/4+16)
	css.Tokenize(a, at, uint32(len(src)), &toks)
	ts := toks.Slice()
	get := func(s []byte, kind page.Kind) {
		v, err := base.Parse(strings.TrimSpace(string(s)))
		if err == nil && (v.Scheme == "http" || v.Scheme == "https") {
			r.prefetch(by, v.String(), kind)
		}
	}
	for i := 0; i < len(ts); i++ {
		t := &ts[i]
		switch t.Kind {
		case css.AtKeyword:
			if bytes.EqualFold(css.Text(m, t), []byte("font-face")) {
				i = preloadFace(m, ts, i, get)
				continue
			}
			if !bytes.EqualFold(css.Text(m, t), []byte("import")) {
				continue
			}
			j := i + 1
			for j < len(ts) && ts[j].Kind == css.Whitespace {
				j++
			}
			if j == len(ts) {
				continue
			}
			switch n := &ts[j]; n.Kind {
			case css.String, css.URL:
				get(css.Text(m, n), page.KindStyle)
			case css.Function:
				if j+1 < len(ts) && ts[j+1].Kind == css.String {
					get(css.Text(m, &ts[j+1]), page.KindStyle)
				}
			}
		case css.URL, css.String:
			s := css.Text(m, t)
			if i > 0 && t.Kind == css.String && ts[i-1].Kind != css.Function {
				continue
			}
			if p, err := url.Parse(strings.TrimSpace(string(s))); err == nil && fontFile(p.Path) {
				get(s, page.KindFont)
			}
		}
	}
}

// preloadModule compiles the module script src, at u, for the document
// by to take, and fetches in the background the modules it imports, which
// the page asks for one at a time as it links the module graph: those
// named by a URL or a path, a bare specifier being the document's import
// map's to resolve. They have u as their referrer, and policy, the
// referrer policy src was fetched by.
func preloadModule(src []byte, u string, policy page.Kind, r *resources, by asker) {
	by.ref = u
	base, err := url.Parse(u)
	if err != nil {
		return
	}
	for _, s := range r.modules.Compile(u, src) {
		if !strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "./") && !strings.HasPrefix(s, "../") {
			if v, err := url.Parse(s); err != nil || v.Scheme == "" {
				continue
			}
		}
		if v, err := base.Parse(s); err == nil && (v.Scheme == "http" || v.Scheme == "https") {
			r.prefetch(by, v.String(), page.KindModule|policy)
		}
	}
}

// preloadFace fetches the fonts of the @font-face rule whose at-keyword is
// ts[i] and returns the index of its last token: those of a rule without
// a unicode-range or one with the space, which the page loads as it reads
// the sheet; it loads the others once its text needs them, if it does.
func preloadFace(m *pagemem.Memory, ts []css.Token, i int, get func([]byte, page.Kind)) int {
	for i < len(ts) && ts[i].Kind != css.LBrace {
		if ts[i].Kind == css.Semicolon {
			return i
		}
		i++
	}
	var urls [][]byte
	var ranges []rune
	depth := 0
	for ; i < len(ts); i++ {
		t := &ts[i]
		switch t.Kind {
		case css.LBrace, css.LParen, css.LBracket, css.Function:
			depth++
		case css.RBrace, css.RParen, css.RBracket:
			depth--
		case css.URL, css.String:
			if t.Kind == css.URL || ts[i-1].Kind == css.Function && bytes.EqualFold(css.Text(m, &ts[i-1]), []byte("url")) {
				if p, err := url.Parse(strings.TrimSpace(string(css.Text(m, t)))); err == nil && fontFile(p.Path) {
					urls = append(urls, css.Text(m, t))
				}
			}
		case css.Ident:
			if depth == 1 && bytes.EqualFold(css.Text(m, t), []byte("unicode-range")) {
				j := i + 1
				for j < len(ts) && ts[j].Kind == css.Whitespace {
					j++
				}
				if j == len(ts) || ts[j].Kind != css.Colon {
					continue
				}
				k := j + 1
				for k < len(ts) && ts[k].Kind != css.Semicolon && ts[k].Kind != css.RBrace {
					k++
				}
				ranges = nil
				if rs, ok := style.UnicodeRanges(m, ts[j+1:k]); ok {
					ranges = rs
				}
				i = k - 1
			}
		}
		if depth == 0 {
			break
		}
	}
	if style.InRanges(ranges, ' ') {
		for _, u := range urls {
			get(u, page.KindFont)
		}
	}
	return i
}

func fontFile(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".woff2", ".woff", ".ttf", ".otf":
		return true
	}
	return false
}
