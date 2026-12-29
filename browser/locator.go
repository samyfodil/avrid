package browser

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
)

// A Match is how a locator matches the text it looks for with an
// element's, both normalized as Playwright normalizes text: zero-width
// spaces and soft hyphens dropped and each run of white space made one
// space, trimmed; a regular expression is matched with the text as it
// is. Contains, Exact and Regexp make one; the zero Match matches any
// text.
type Match struct {
	kind matchKind
	s    string
	re   *regexp.Regexp
}

type matchKind uint8

const (
	matchAny matchKind = iota
	matchContains
	matchExact
	matchRegexp
	// matchOwn is text="..." in a selector, as Playwright's legacy text
	// engine has it: the element's own text, its text nodes', exactly.
	matchOwn
)

// Contains matches text that has s in it, in any case.
func Contains(s string) Match { return Match{kind: matchContains, s: strings.ToLower(normalize(s))} }

// Exact matches text that is s, in its case.
func Exact(s string) Match { return Match{kind: matchExact, s: normalize(s)} }

// Regexp matches text that re matches.
func Regexp(re *regexp.Regexp) Match { return Match{kind: matchRegexp, s: re.String(), re: re} }

// matches reports whether m matches text raw, normalized as norm.
func (m Match) matches(raw, norm string) bool {
	switch m.kind {
	case matchContains:
		return strings.Contains(strings.ToLower(norm), m.s)
	case matchExact, matchOwn:
		return norm == m.s
	case matchRegexp:
		return m.re.MatchString(raw)
	}
	return true
}

// matchesRaw is matches with raw normalized here.
func (m Match) matchesRaw(raw string) bool {
	if m.kind == matchRegexp || m.kind == matchAny {
		return m.matches(raw, "")
	}
	return m.matches(raw, normalize(raw))
}

func (m Match) String() string {
	switch m.kind {
	case matchExact:
		return strconv.Quote(m.s) + " exactly"
	case matchRegexp:
		return "/" + m.s + "/"
	}
	return strconv.Quote(m.s)
}

// normalize drops zero-width spaces and soft hyphens from s and makes
// each run of white space, as JavaScript's \s has it, one space, trimmed.
func normalize(s string) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		switch {
		case r == '\u200b' || r == '\u00ad':
			continue
		case jsSpace(r):
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	return b.String()
}

func jsSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', '\u00a0', '\u1680', '\u2028', '\u2029', '\u202f', '\u205f', '\u3000', '\ufeff':
		return true
	}
	return r >= '\u2000' && r <= '\u200a'
}

// RoleOptions narrow the elements GetByRole finds, as Playwright's
// getByRole options do. A nil state matches any.
type RoleOptions struct {
	// Name matches the element's accessible name.
	Name Match
	// Checked, Disabled, Expanded, Pressed and Selected match the
	// element's states.
	Checked, Disabled, Expanded, Pressed, Selected *bool
	// Level matches a heading's level, or a list item's or tree item's
	// (0: any).
	Level int
	// IncludeHidden finds elements the accessibility tree leaves out as
	// hidden too.
	IncludeHidden bool
}

// FilterOptions narrow the elements a locator finds, as Playwright's
// filter options do.
type FilterOptions struct {
	// HasText and HasNotText match the text of the element, its
	// descendants' included.
	HasText, HasNotText Match
	// Has and HasNot find elements inside the element, as their locators
	// would from it.
	Has, HasNot *Locator
	// Visible keeps the elements that are visible, or that are not.
	Visible *bool
}

// A Locator finds elements of a page each time a call uses it, as
// Playwright's locators do: by CSS, text, role, label, placeholder, alt
// text, title or test id, inside what the locator it was made from finds,
// narrowed by a filter or to the nth. A call that acts on one element
// waits for the locator to find one, and fails if it finds more.
type Locator struct {
	p     *Page
	steps []locStep
	err   error
}

type stepKind uint8

const (
	stepCSS stepKind = iota + 1
	stepText
	stepRole
	stepLabel
	stepAttr
	stepNth
	stepVisible
	stepHas
	stepHasNot
	stepHasText
	stepHasNotText
	// stepFrame finds the document of the frame of each iframe found,
	// stepFrameMatch the first frame inside that sel names and url
	// matches, stepOwner the iframe of each frame's document.
	stepFrame
	stepFrameMatch
	stepOwner
	// stepXPath finds the elements an XPath expression selects.
	stepXPath
)

// A locStep is one of a locator's: what it finds in each element the steps
// before it found, or how it narrows them.
type locStep struct {
	kind stepKind
	// sel is a CSS selector, a role or an attribute's name.
	sel  string
	m    Match
	n    int
	on   bool
	role RoleOptions
	sub  []locStep
	css  []complexSel
	url  URLPattern
	// xpath is an XPath step's expression, and rel the same made relative
	// to the element it finds inside, as Playwright makes one that starts
	// with /; nil if it does not.
	xpath, rel *page.XPath
}

func (p *Page) root() *Locator { return &Locator{p: p} }

func (l *Locator) with(s locStep) *Locator {
	return &Locator{p: l.p, steps: append(slices.Clip(l.steps), s), err: l.err}
}

// Locator finds the elements selector finds: a CSS selector, which
// pierces open shadow roots, or Playwright's text=, id=, data-testid=,
// nth=, visible= or xpath= selector, or several joined with >>, each
// finding inside what the one before found.
func (p *Page) Locator(selector string) *Locator { return p.root().Locator(selector) }

// GetByRole finds elements with ARIA role role, as Playwright computes
// it, narrowed as opt says.
func (p *Page) GetByRole(role string, opt RoleOptions) *Locator { return p.root().GetByRole(role, opt) }

// GetByText finds the elements whose text m matches, none of whose
// children's does: the deepest that hold it.
func (p *Page) GetByText(m Match) *Locator { return p.root().GetByText(m) }

// GetByLabel finds the elements whose label m matches: the text of the
// elements its aria-labelledby names, else its aria-label, else the text
// of a form control's label elements.
func (p *Page) GetByLabel(m Match) *Locator { return p.root().GetByLabel(m) }

// GetByPlaceholder finds the elements whose placeholder m matches.
func (p *Page) GetByPlaceholder(m Match) *Locator { return p.root().GetByPlaceholder(m) }

// GetByAltText finds the elements whose alt text m matches.
func (p *Page) GetByAltText(m Match) *Locator { return p.root().GetByAltText(m) }

// GetByTitle finds the elements whose title m matches.
func (p *Page) GetByTitle(m Match) *Locator { return p.root().GetByTitle(m) }

// GetByTestID finds the elements whose test id is id: their data-testid
// attribute, or the attribute ContextOptions.TestIDAttribute names.
func (p *Page) GetByTestID(id string) *Locator { return p.root().GetByTestID(id) }

// Locator finds what selector finds inside each element l finds, as
// Page.Locator's selector.
func (l *Locator) Locator(selector string) *Locator {
	steps, err := parseSelector(selector)
	if err != nil {
		return &Locator{p: l.p, steps: l.steps, err: errors.Join(l.err, err)}
	}
	out := l
	for _, s := range steps {
		out = out.with(s)
	}
	return out
}

// GetByRole is Page.GetByRole inside each element l finds.
func (l *Locator) GetByRole(role string, opt RoleOptions) *Locator {
	return l.with(locStep{kind: stepRole, sel: role, role: opt})
}

// GetByText is Page.GetByText inside each element l finds.
func (l *Locator) GetByText(m Match) *Locator { return l.with(locStep{kind: stepText, m: m}) }

// GetByLabel is Page.GetByLabel inside each element l finds.
func (l *Locator) GetByLabel(m Match) *Locator { return l.with(locStep{kind: stepLabel, m: m}) }

// GetByPlaceholder is Page.GetByPlaceholder inside each element l finds.
func (l *Locator) GetByPlaceholder(m Match) *Locator {
	return l.with(locStep{kind: stepAttr, sel: "placeholder", m: m})
}

// GetByAltText is Page.GetByAltText inside each element l finds.
func (l *Locator) GetByAltText(m Match) *Locator {
	return l.with(locStep{kind: stepAttr, sel: "alt", m: m})
}

// GetByTitle is Page.GetByTitle inside each element l finds.
func (l *Locator) GetByTitle(m Match) *Locator {
	return l.with(locStep{kind: stepAttr, sel: "title", m: m})
}

// GetByTestID is Page.GetByTestID inside each element l finds.
func (l *Locator) GetByTestID(id string) *Locator {
	return l.with(locStep{kind: stepAttr, sel: l.p.testID(), m: Match{kind: matchExact, s: id}})
}

// Nth is the nth element l finds, from 0, or for n negative, -n from the
// last.
func (l *Locator) Nth(n int) *Locator { return l.with(locStep{kind: stepNth, n: n}) }

// First is the first element l finds.
func (l *Locator) First() *Locator { return l.Nth(0) }

// Last is the last element l finds.
func (l *Locator) Last() *Locator { return l.Nth(-1) }

// Filter is the elements l finds that opt keeps.
func (l *Locator) Filter(opt FilterOptions) *Locator {
	out := l
	if opt.HasText.kind != matchAny {
		out = out.with(locStep{kind: stepHasText, m: opt.HasText})
	}
	if opt.HasNotText.kind != matchAny {
		out = out.with(locStep{kind: stepHasNotText, m: opt.HasNotText})
	}
	for _, h := range []struct {
		kind stepKind
		l    *Locator
	}{{stepHas, opt.Has}, {stepHasNot, opt.HasNot}} {
		if h.l != nil {
			out = out.with(locStep{kind: h.kind, sub: h.l.steps})
			out.err = errors.Join(out.err, h.l.err)
		}
	}
	if opt.Visible != nil {
		out = out.with(locStep{kind: stepVisible, on: *opt.Visible})
	}
	return out
}

// String is how errors name the locator, as Playwright writes one.
func (l *Locator) String() string { return describeSteps(l.steps) }

func describeSteps(steps []locStep) string {
	var b strings.Builder
	for i, s := range steps {
		if i > 0 {
			b.WriteString(".")
		}
		switch s.kind {
		case stepCSS:
			fmt.Fprintf(&b, "locator(%q)", s.sel)
		case stepText:
			fmt.Fprintf(&b, "getByText(%s)", s.m)
		case stepRole:
			fmt.Fprintf(&b, "getByRole(%q", s.sel)
			if s.role.Name.kind != matchAny {
				fmt.Fprintf(&b, ", name %s", s.role.Name)
			}
			b.WriteString(")")
		case stepLabel:
			fmt.Fprintf(&b, "getByLabel(%s)", s.m)
		case stepAttr:
			fmt.Fprintf(&b, "getByAttribute(%s=%s)", s.sel, s.m)
		case stepNth:
			fmt.Fprintf(&b, "nth(%d)", s.n)
		case stepVisible:
			fmt.Fprintf(&b, "filter(visible %v)", s.on)
		case stepHas, stepHasNot:
			fmt.Fprintf(&b, "filter(has %v %s)", s.kind == stepHas, describeSteps(s.sub))
		case stepHasText, stepHasNotText:
			fmt.Fprintf(&b, "filter(has text %v %s)", s.kind == stepHasText, s.m)
		case stepFrame:
			b.WriteString("contentFrame()")
		case stepFrameMatch:
			fmt.Fprintf(&b, "frame(name %q, url %s)", s.sel, s.url)
		case stepOwner:
			b.WriteString("owner()")
		case stepXPath:
			fmt.Fprintf(&b, "locator(%q)", "xpath="+s.sel)
		}
	}
	return b.String()
}

// parseSelector is the steps of a Playwright selector: parts joined by
// >>, each a CSS selector or engine=body.
func parseSelector(sel string) ([]locStep, error) {
	var steps []locStep
	for _, part := range splitTop(sel, ">>") {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, fmt.Errorf("browser: selector %q: an empty part", sel)
		}
		engine, body := "", part
		if i := strings.IndexByte(part, '='); i > 0 && engineName.MatchString(part[:i]) {
			engine, body = part[:i], strings.TrimSpace(part[i+1:])
		} else if strings.HasPrefix(part, "//") || strings.HasPrefix(part, "..") {
			engine = "xpath"
		} else if part[0] == '"' || part[0] == '\'' {
			engine = "text"
		}
		switch engine {
		case "", "css":
			cs, err := parseCSS(body)
			if err != nil {
				return nil, fmt.Errorf("browser: selector %q: %w", sel, err)
			}
			steps = append(steps, locStep{kind: stepCSS, sel: body, css: cs})
		case "text":
			m, err := textBody(body)
			if err != nil {
				return nil, fmt.Errorf("browser: selector %q: %w", sel, err)
			}
			steps = append(steps, locStep{kind: stepText, m: m})
		case "id", "data-testid", "data-test-id", "data-test", "aria-ref":
			steps = append(steps, locStep{kind: stepAttr, sel: engine, m: Match{kind: matchExact, s: unquote(body)}})
		case "nth":
			n, err := strconv.Atoi(body)
			if err != nil {
				return nil, fmt.Errorf("browser: selector %q: nth=%s is not a number", sel, body)
			}
			steps = append(steps, locStep{kind: stepNth, n: n})
		case "visible":
			if body != "true" && body != "false" {
				return nil, fmt.Errorf("browser: selector %q: visible=%s is neither true nor false", sel, body)
			}
			steps = append(steps, locStep{kind: stepVisible, on: body == "true"})
		case "xpath":
			s, err := xpathStep(body)
			if err != nil {
				return nil, fmt.Errorf("browser: selector %q: %w", sel, err)
			}
			steps = append(steps, s)
		default:
			return nil, fmt.Errorf("browser: selector %q: no selector engine %q", sel, engine)
		}
	}
	return steps, nil
}

var engineName = regexp.MustCompile(`^[a-zA-Z_0-9-]+$`)

// xpathStep is the step of XPath expression src.
func xpathStep(src string) (locStep, error) {
	s := locStep{kind: stepXPath, sel: src}
	var err error
	if s.xpath, err = page.CompileXPath(src, nil); err != nil {
		return s, err
	}
	if strings.HasPrefix(src, "/") {
		s.rel, err = page.CompileXPath("."+src, nil)
	}
	return s, err
}

// textBody is the Match of a text= selector's body: a quoted string, its
// own text exactly; /pattern/flags; or else any part of the text in any
// case.
func textBody(s string) (Match, error) {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return Match{kind: matchOwn, s: normalize(unquote(s))}, nil
	}
	if len(s) >= 2 && s[0] == '/' {
		if end := strings.LastIndexByte(s, '/'); end > 0 {
			re, err := jsRegexp(s[1:end], s[end+1:])
			if err != nil {
				return Match{}, err
			}
			return Regexp(re), nil
		}
	}
	return Contains(s), nil
}

// jsRegexp is a JavaScript regular expression, as far as Go's syntax and
// its flags i, m and s go.
func jsRegexp(pattern, flags string) (*regexp.Regexp, error) {
	var f string
	for _, c := range flags {
		switch c {
		case 'i', 'm', 's':
			f += string(c)
		case 'g', 'u', 'y', 'd', 'v':
		default:
			return nil, fmt.Errorf("the regular expression flag %q", c)
		}
	}
	if f != "" {
		pattern = "(?" + f + ")" + pattern
	}
	return regexp.Compile(pattern)
}

// unquote is s without the quotes around it, if quoted, its escapes
// undone.
func unquote(s string) string {
	if len(s) < 2 || (s[0] != '"' && s[0] != '\'') || s[len(s)-1] != s[0] {
		return s
	}
	var b strings.Builder
	for i := 1; i < len(s)-1; i++ {
		if s[i] == '\\' && i+1 < len(s)-1 {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// splitTop splits s at each sep outside quotes, brackets and parentheses.
func splitTop(s, sep string) []string {
	var parts []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '\\':
			i++
		case c == '"' || c == '\'':
			quote = c
		case c == '(' || c == '[':
			depth++
		case c == ')' || c == ']':
			depth--
		case depth == 0 && strings.HasPrefix(s[i:], sep):
			parts = append(parts, s[start:i])
			start = i + len(sep)
			i += len(sep) - 1
		}
	}
	return append(parts, s[start:])
}

// A complexSel is a complex selector: compound selectors, matched by the
// page, joined by combinators, matched here across the boundaries of
// open shadow roots as Playwright's CSS engine matches them.
type complexSel struct {
	compounds []compound
	// combs[i] joins compounds[i] and compounds[i+1]: ' ', '>', '+' or
	// '~'.
	combs []byte
}

// A compound is a compound selector; scope is set for one that has
// :scope, which only the scope matches, rest being the rest of it.
type compound struct {
	rest  string
	scope bool
}

// parseCSS splits selector list sel into its complex selectors' parts.
func parseCSS(sel string) ([]complexSel, error) {
	var out []complexSel
	for _, cs := range splitTop(sel, ",") {
		var c complexSel
		var cur strings.Builder
		pending := byte(0)
		flush := func() error {
			s := strings.TrimSpace(cur.String())
			cur.Reset()
			if s == "" {
				return nil
			}
			if len(c.compounds) > 0 {
				if pending == 0 {
					pending = ' '
				}
				c.combs = append(c.combs, pending)
			} else if pending != 0 && pending != ' ' {
				return fmt.Errorf("a selector that starts with %q", pending)
			}
			pending = 0
			c.compounds = append(c.compounds, newCompound(s))
			return nil
		}
		depth := 0
		var quote byte
		for i := 0; i < len(cs); i++ {
			ch := cs[i]
			switch {
			case quote != 0:
				if ch == '\\' && i+1 < len(cs) {
					cur.WriteByte(ch)
					i++
					ch = cs[i]
				} else if ch == quote {
					quote = 0
				}
			case ch == '\\' && i+1 < len(cs):
				cur.WriteByte(ch)
				i++
				ch = cs[i]
			case ch == '"' || ch == '\'':
				quote = ch
			case ch == '(' || ch == '[':
				depth++
			case ch == ')' || ch == ']':
				depth--
			case depth == 0 && (ch == '>' || ch == '+' || ch == '~'):
				if err := flush(); err != nil {
					return nil, err
				}
				if pending != 0 && pending != ' ' || len(c.compounds) == 0 {
					return nil, fmt.Errorf("a combinator %q without a selector before it", ch)
				}
				pending = ch
				continue
			case depth == 0 && (ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == '\f'):
				if err := flush(); err != nil {
					return nil, err
				}
				if pending == 0 && len(c.compounds) > 0 {
					pending = ' '
				}
				continue
			}
			cur.WriteByte(ch)
		}
		if err := flush(); err != nil {
			return nil, err
		}
		if len(c.compounds) == 0 || pending != 0 && pending != ' ' {
			return nil, fmt.Errorf("the selector %q", strings.TrimSpace(cs))
		}
		out = append(out, c)
	}
	return out, nil
}

// newCompound is compound selector s, its :scope taken out.
func newCompound(s string) compound {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(', '[':
			depth++
		case ')', ']':
			depth--
		case ':':
			if depth == 0 && strings.HasPrefix(s[i:], ":scope") {
				end := i + len(":scope")
				if r, _ := utf8.DecodeRuneInString(s[end:]); end == len(s) || !(r == '-' || r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r >= 0x80) {
					return compound{rest: s[:i] + s[end:], scope: true}
				}
			}
		}
	}
	return compound{rest: s}
}

// A finder runs locators on a page, keeping what it learns of the page
// for the steps after.
type finder struct {
	top *js.Runtime
	// strict has a step into a frame fail if what the steps before it
	// found is more than one iframe, as for a call on one element; else
	// it takes the first.
	strict bool
	texts  map[page.Node]texts
	labels map[page.Node]map[page.Node][]page.Node
	// refs, if set, are the page's, which aria-ref names elements by.
	refs *refs
}

// byRef is the element the page's ref names, as aria-ref=ref finds it,
// if it is in scope.
func (f *finder) byRef(scope page.Node, ref string) []page.Node {
	if f.refs == nil || f.refs.rt != f.top {
		return nil
	}
	n, ok := f.refs.node[ref]
	if !ok || !present(f.top, n) || !scope.Contains(n) {
		return nil
	}
	return []page.Node{n}
}

// texts are an element's text as it is and normalized.
type texts struct{ raw, norm string }

// newFinder is a finder in the page top scripts, and its frames.
func newFinder(top *js.Runtime) *finder {
	return &finder{top: top, texts: map[page.Node]texts{}, labels: map[page.Node]map[page.Node][]page.Node{}}
}

// textMatches reports whether m matches element n's text.
func (f *finder) textMatches(m Match, n page.Node) bool {
	t := f.text(n)
	return m.matches(t.raw, t.norm)
}

// find is the elements steps find, in order, from the page's document.
func (f *finder) find(steps []locStep) ([]page.Node, error) {
	return f.run([]page.Node{f.top.Page().Document()}, steps)
}

// run is the elements steps find from scopes.
func (f *finder) run(scopes []page.Node, steps []locStep) ([]page.Node, error) {
	cur := scopes
	for i, s := range steps {
		var next []page.Node
		switch s.kind {
		case stepNth:
			i := s.n
			if i < 0 {
				i += len(cur)
			}
			if i >= 0 && i < len(cur) {
				next = []page.Node{cur[i]}
			}
		case stepFrame:
			if len(cur) > 1 {
				if f.strict {
					return nil, strictSteps(steps[:i], cur)
				}
				cur = cur[:1]
			}
			for _, n := range cur {
				// The embed of a PDF document has the viewer's window, as an
				// iframe has its document's.
				w, ok := f.window(n, true)
				if (n.LocalName() != "iframe" || n.Namespace() != nsHTML) && !ok {
					return nil, fmt.Errorf("browser: %s finds %s, not an iframe", describeSteps(steps[:i]), describe(n))
				}
				if ok {
					next = append(next, w.Document)
				}
			}
		case stepFrameMatch:
			for _, n := range cur {
				if d, ok := f.frameMatch(n, s); ok {
					next = []page.Node{d}
					break
				}
			}
		case stepOwner:
			for _, n := range cur {
				if el, _, ok := f.top.FrameElement(n); ok {
					next = append(next, el)
				}
			}
		case stepVisible, stepHasText, stepHasNotText, stepHas, stepHasNot:
			for _, n := range cur {
				keep, err := f.keeps(n, s)
				if err != nil {
					return nil, err
				}
				if keep {
					next = append(next, n)
				}
			}
		default:
			seen := map[page.Node]bool{}
			for _, sc := range cur {
				found, err := f.engine(sc, s)
				if err != nil {
					return nil, err
				}
				for _, n := range found {
					if !seen[n] {
						seen[n] = true
						next = append(next, n)
					}
				}
			}
		}
		cur = next
	}
	return cur, nil
}

// keeps reports whether filter s keeps element n.
func (f *finder) keeps(n page.Node, s locStep) (bool, error) {
	switch s.kind {
	case stepVisible:
		return shown(n) == s.on, nil
	case stepHasText:
		return f.textMatches(s.m, n), nil
	case stepHasNotText:
		return !f.textMatches(s.m, n), nil
	}
	found, err := f.run([]page.Node{n}, s.sub)
	return (len(found) > 0) == (s.kind == stepHas), err
}

// engine is the elements step s finds inside scope.
func (f *finder) engine(scope page.Node, s locStep) ([]page.Node, error) {
	var out []page.Node
	switch s.kind {
	case stepCSS:
		return f.css(scope, s.css)
	case stepText:
		each(scope, func(n page.Node) walk {
			if textSkipped(n) {
				return walkSkip
			}
			if s.m.kind == matchOwn {
				if s.m.matchesRaw(ownText(n)) {
					out = append(out, n)
				}
				return walkOn
			}
			if !f.textMatches(s.m, n) {
				return walkOn
			}
			for c := n.FirstChild(); !c.IsZero(); c = c.NextSibling() {
				if c.Type() == page.ElementNode && !textSkipped(c) && f.textMatches(s.m, c) {
					return walkOn
				}
			}
			out = append(out, n)
			return walkOn
		})
	case stepRole:
		each(scope, func(n page.Node) walk {
			if locatorRole(n) == s.sel && roleMatches(n, s.role) {
				out = append(out, n)
			}
			return walkOn
		})
	case stepLabel:
		each(scope, func(n page.Node) walk {
			for _, t := range f.labelTexts(n) {
				if s.m.matches(t.raw, t.norm) {
					out = append(out, n)
					break
				}
			}
			return walkOn
		})
	case stepXPath:
		x := s.xpath
		if s.rel != nil && scope.Type() != page.DocumentNode {
			x = s.rel
		}
		res, err := scope.Page().EvaluateXPath(x, page.XPathNode{Node: scope}, true, page.XPathAsOrdered)
		if err == nil && res.Kind != page.XPathNodes {
			err = errors.New("the result is not a node set")
		}
		if err != nil {
			return nil, fmt.Errorf("browser: xpath %q: %w", s.sel, err)
		}
		for _, n := range res.Nodes {
			if n.Attr == "" && n.Node.Type() == page.ElementNode {
				out = append(out, n.Node)
			}
		}
	case stepAttr:
		if s.sel == "aria-ref" {
			return f.byRef(scope, s.m.s), nil
		}
		each(scope, func(n page.Node) walk {
			if v, ok := n.Attr(s.sel); ok && s.m.matchesRaw(v) {
				out = append(out, n)
			}
			return walkOn
		})
	}
	return out, nil
}

type walk uint8

const (
	walkOn walk = iota
	walkSkip
	walkStop
)

// each calls fn with each element inside scope, and in the open shadow
// trees in it, in the order Playwright's engines find them: the elements
// of a tree in tree order, then those of the shadow tree of each, in
// turn. fn may skip an element's descendants, or stop.
func each(scope page.Node, fn func(page.Node) walk) bool {
	var roots []page.Node
	if r, closed := scope.ShadowRoot(); !r.IsZero() && !closed {
		roots = append(roots, r)
	}
	for n := scope.FirstChild(); !n.IsZero(); {
		descend := true
		if n.Type() == page.ElementNode {
			switch fn(n) {
			case walkStop:
				return false
			case walkSkip:
				descend = false
			}
			if r, closed := n.ShadowRoot(); descend && !r.IsZero() && !closed {
				roots = append(roots, r)
			}
		}
		n = following(n, scope, descend)
	}
	for _, r := range roots {
		if !each(r, fn) {
			return false
		}
	}
	return true
}

// following is the node after n in tree order inside root, past its
// descendants unless descend.
func following(n, root page.Node, descend bool) page.Node {
	if descend {
		if c := n.FirstChild(); !c.IsZero() {
			return c
		}
	}
	for ; !n.IsZero() && n != root; n = n.Parent() {
		if s := n.NextSibling(); !s.IsZero() {
			return s
		}
	}
	return page.Node{}
}

// composedParent is element n's parent, or its shadow tree's host for a
// child of a shadow root, or the zero Node at the top.
func composedParent(n page.Node) page.Node {
	p := n.Parent()
	if p.IsZero() {
		return p
	}
	if h := p.Host(); !h.IsZero() {
		return h
	}
	if p.Type() != page.ElementNode {
		return page.Node{}
	}
	return p
}

// css is the elements inside scope that selector list sels matches, the
// whole of each selector inside scope but for :scope.
func (f *finder) css(scope page.Node, sels []complexSel) ([]page.Node, error) {
	var all []page.Node
	each(scope, func(n page.Node) walk {
		all = append(all, n)
		return walkOn
	})
	at := make(map[page.Node]int, len(all))
	for i, n := range all {
		at[n] = i
	}
	scopeEl := scope
	if scope.Type() != page.ElementNode {
		for scopeEl = scope.FirstChild(); !scopeEl.IsZero() && scopeEl.Type() != page.ElementNode; scopeEl = scopeEl.NextSibling() {
		}
	}
	matched := map[string][]bool{}
	matches := func(c compound, n page.Node) (bool, error) {
		i, in := at[n]
		if c.scope {
			if n != scopeEl {
				return false, nil
			}
			if c.rest == "" {
				return true, nil
			}
			if !in {
				return n.Matches(c.rest)
			}
		} else if !in {
			return false, nil
		}
		ok, done := matched[c.rest]
		if !done {
			var err error
			if ok, err = scope.Page().MatchEach(c.rest, all); err != nil {
				return false, fmt.Errorf("browser: the selector %q: %w", c.rest, err)
			}
			matched[c.rest] = ok
		}
		return ok[i], nil
	}
	// inside reports whether n is where the selector may match: inside
	// scope, or scope itself for :scope.
	inside := func(n page.Node) bool {
		_, in := at[n]
		return in || n == scopeEl
	}
	var match func(c complexSel, i int, n page.Node) (bool, error)
	match = func(c complexSel, i int, n page.Node) (bool, error) {
		ok, err := matches(c.compounds[i], n)
		if !ok || err != nil || i == 0 {
			return ok, err
		}
		switch c.combs[i-1] {
		case '>':
			p := composedParent(n)
			if p.IsZero() || !inside(p) {
				return false, nil
			}
			return match(c, i-1, p)
		case ' ':
			for p := composedParent(n); !p.IsZero() && inside(p); p = composedParent(p) {
				if ok, err := match(c, i-1, p); ok || err != nil {
					return ok, err
				}
			}
		case '+', '~':
			for s := n.PreviousSibling(); !s.IsZero(); s = s.PreviousSibling() {
				if s.Type() != page.ElementNode {
					continue
				}
				if !inside(s) {
					return false, nil
				}
				if ok, err := match(c, i-1, s); ok || err != nil || c.combs[i-1] == '+' {
					return ok, err
				}
			}
		}
		return false, nil
	}
	var out []page.Node
	for _, n := range all {
		for _, c := range sels {
			ok, err := match(c, len(c.compounds)-1, n)
			if err != nil {
				return nil, err
			}
			if ok {
				out = append(out, n)
				break
			}
		}
	}
	return out, nil
}

// textSkipped reports whether element n and its text are none of what
// locators match by text: a script, style or noscript element, or the
// document's head.
func textSkipped(n page.Node) bool {
	switch n.LocalName() {
	case "script", "style", "noscript", "head":
		return n.Namespace() == nsHTML
	}
	return false
}

// text is element n's text as locators match it: that of the text nodes
// in its tree, but for script, style and noscript elements', or an input
// button's value.
func (f *finder) text(n page.Node) texts {
	if t, ok := f.texts[n]; ok {
		return t
	}
	var raw string
	if v, ok := buttonValue(n); ok {
		raw = v
	} else {
		var b strings.Builder
		for c := n.FirstChild(); !c.IsZero(); c = c.NextSibling() {
			switch c.Type() {
			case page.TextNode:
				b.WriteString(c.Text())
			case page.ElementNode:
				if !textSkipped(c) {
					b.WriteString(f.text(c).raw)
				}
			}
		}
		raw = b.String()
	}
	t := texts{raw, normalize(raw)}
	f.texts[n] = t
	return t
}

// ownText is the text of element n's own text nodes, or an input
// button's value.
func ownText(n page.Node) string {
	if v, ok := buttonValue(n); ok {
		return v
	}
	var b strings.Builder
	for c := n.FirstChild(); !c.IsZero(); c = c.NextSibling() {
		if c.Type() == page.TextNode {
			b.WriteString(c.Text())
		}
	}
	return b.String()
}

// buttonValue is the value of input button n, whose value is its text.
func buttonValue(n page.Node) (string, bool) {
	if n.LocalName() != "input" || n.Namespace() != nsHTML {
		return "", false
	}
	switch n.InputType() {
	case "button", "submit", "reset":
		return n.ControlValue(), true
	}
	return "", false
}

// locatorRole is element n's ARIA role as Playwright computes it for
// GetByRole: the accessibility tree's, but none for a generic element,
// as ARIA in HTML leaves it, and presentation for an image with empty
// alt text.
func locatorRole(n page.Node) string {
	if n.Namespace() == nsSVG && n.LocalName() == "svg" && !n.HasAttr("role") {
		return "img"
	}
	r := n.AXRole()
	switch r {
	case "generic", "sectionheader", "sectionfooter":
		return ""
	case "none":
		if n.HasAttr("role") {
			return r
		}
		if n.LocalName() == "img" {
			return "presentation"
		}
		return ""
	case "button":
		if n.LocalName() == "summary" && !n.HasAttr("role") {
			return ""
		}
	}
	return r
}

// roleMatches reports whether element n, of the role looked for, has the
// name and states opt asks for.
func roleMatches(n page.Node, opt RoleOptions) bool {
	x, hidden := n.AXEvenHidden()
	if hidden && !opt.IncludeHidden {
		return false
	}
	if !opt.Name.matchesRaw(x.Name) {
		return false
	}
	state := func(want *bool, v string) bool {
		return want == nil || v != "" && (v == "true") == *want && v != "mixed"
	}
	if !state(opt.Checked, x.Checked) || !state(opt.Pressed, x.Pressed) || !state(opt.Expanded, x.Expanded) || !state(opt.Selected, x.Selected) {
		return false
	}
	if opt.Disabled != nil && x.Disabled != *opt.Disabled {
		return false
	}
	return opt.Level == 0 || x.Level == opt.Level
}

// labelTexts are element n's labels' texts, as GetByLabel matches them:
// those of the elements its aria-labelledby names, else its aria-label,
// else, for a form control, those of its label elements.
func (f *finder) labelTexts(n page.Node) []texts {
	if v, ok := n.Attr("aria-labelledby"); ok {
		var out []texts
		for _, id := range strings.Fields(v) {
			if e := byID(n.Root(), id); !e.IsZero() {
				out = append(out, f.text(e))
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if v, ok := n.Attr("aria-label"); ok && strings.TrimSpace(v) != "" {
		return []texts{{v, normalize(v)}}
	}
	if !labelable(n) {
		return nil
	}
	root := n.Root()
	ls, ok := f.labels[root]
	if !ok {
		ls = labelsIn(root)
		f.labels[root] = ls
	}
	var out []texts
	for _, l := range ls[n] {
		out = append(out, f.text(l))
	}
	return out
}

// labelable reports whether element n is a form control a label element
// labels.
func labelable(n page.Node) bool {
	if n.Namespace() != nsHTML {
		return false
	}
	switch n.LocalName() {
	case "button", "meter", "output", "progress", "select", "textarea":
		return true
	case "input":
		return n.InputType() != "hidden"
	}
	return false
}

// labelsIn is the label elements of each form control in the tree of
// root: those whose for attribute names it, and the one it is the first
// form control in, in tree order.
func labelsIn(root page.Node) map[page.Node][]page.Node {
	out := map[page.Node][]page.Node{}
	for n := root.FirstChild(); !n.IsZero(); n = following(n, root, true) {
		if n.Type() != page.ElementNode || n.LocalName() != "label" || n.Namespace() != nsHTML {
			continue
		}
		var c page.Node
		if id, ok := n.Attr("for"); ok {
			c = byID(root, id)
		} else {
			for d := n.FirstChild(); !d.IsZero(); d = following(d, n, true) {
				if d.Type() == page.ElementNode && labelable(d) {
					c = d
					break
				}
			}
		}
		if !c.IsZero() && labelable(c) {
			out[c] = append(out[c], n)
		}
	}
	return out
}

// byID is the first element in root's tree whose id is id.
func byID(root page.Node, id string) page.Node {
	if id == "" {
		return page.Node{}
	}
	for n := root.FirstChild(); !n.IsZero(); n = following(n, root, true) {
		if n.Type() == page.ElementNode && n.ID() == id {
			return n
		}
	}
	return page.Node{}
}

const (
	nsHTML = "http://www.w3.org/1999/xhtml"
	nsSVG  = "http://www.w3.org/2000/svg"
)
