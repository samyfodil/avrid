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
	return p.supports(func(s *css.Sheet) bool { return s.SupportsDecl(prop, value) })
}

func (p *Page) supports(f func(*css.Sheet) bool) (ok bool) {
	if p.failed != nil {
		return false
	}
	var err error
	defer p.failOutOfMemory(&err)
	defer p.scratch.Reset()
	var s css.Sheet
	s.Init(&p.scratch, css.Media{}, style.Props)
	return f(&s)
}
