package page

import (
	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/style"
)

// Supports reports whether cond, the condition of an @supports rule,
// holds, as CSS.supports(conditionText) answers.
func (p *Page) Supports(cond string) bool {
	return p.supports(func(s *css.Sheet) bool { return s.Supports(cond) })
}

// IsProperty reports whether name is a CSS property, longhand or
// shorthand, that the style system knows, lower case, as a
// CSSStyleDeclaration has an attribute for each property Chrome supports.
func IsProperty(name string) bool {
	for i := range len(name) {
		if c := name[i]; c >= 'A' && c <= 'Z' {
			return false
		}
	}
	_, ok := style.Props.Lookup([]byte(name))
	return ok
}

// SupportsDecl reports whether property prop takes value, as
// CSS.supports(property, value) answers.
func (p *Page) SupportsDecl(prop, value string) bool {
	k := [2]string{prop, value}
	if ok, found := p.supported[k]; found {
		return ok
	}
	ok := p.supports(func(s *css.Sheet) bool { return s.SupportsDecl(prop, value) })
	if p.failed != nil {
		return ok
	}
	if len(p.supported) >= maxSupported {
		clear(p.supported)
	}
	if p.supported == nil {
		p.supported = make(map[[2]string]bool, 64)
	}
	p.supported[k] = ok
	return ok
}

// maxSupported is how many answers of SupportsDecl a page keeps: those a
// script asks again, as its style sets do the same few values and the
// checks for zero, are not parsed again.
const maxSupported = 1024

func (p *Page) supports(f func(*css.Sheet) bool) (ok bool) {
	if p.failed != nil {
		return false
	}
	var err error
	defer p.failOutOfMemory(&err)
	defer p.scratch.Reset()
	s := &p.supportSheet
	s.Init(&p.scratch, css.Media{}, style.Props)
	return f(s)
}
