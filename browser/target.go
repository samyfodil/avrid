package browser

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	browserv1 "github.com/samyfodil/avrid/gen/avrid/browser/v1"
	"github.com/samyfodil/avrid/page"
)

// ErrStrict is the error of a call that acts on one element when its
// locator finds more, as Playwright's strict mode has it.
var ErrStrict = errors.New("browser: the locator finds more than one element")

// A target is the element a call acts on: the one ref names, or the one
// loc finds. Neither is what has focus, for Press, or the document, for
// Text.
type target struct {
	ref string
	loc *Locator
}

func (tg target) String() string {
	if tg.loc != nil {
		return tg.loc.String()
	}
	return tg.ref
}

func (tg target) none() bool { return tg.loc == nil && tg.ref == "" }

// find is the element tg is in t's page, or what is waited for if there
// is none yet.
func (p *Page) find(t *Tab, tg target) (page.Node, waiting, error) {
	if tg.loc == nil {
		if tg.ref == "" {
			return page.Node{}, "", nil
		}
		n, err := p.resolve(t, tg.ref)
		return n, "", err
	}
	ns, err := tg.loc.run(t, true)
	switch {
	case err != nil:
		return page.Node{}, "", err
	case len(ns) == 0:
		return page.Node{}, "not found", nil
	case len(ns) > 1:
		return page.Node{}, "", strict(tg.loc, ns)
	}
	return ns[0], "", nil
}

// query is what l finds in t's page.
func (l *Locator) query(t *Tab) ([]page.Node, error) { return l.run(t, false) }

// run is what l finds in t's page, strictly, for a call on one element.
func (l *Locator) run(t *Tab, strict bool) ([]page.Node, error) {
	if l.err != nil {
		return nil, l.err
	}
	f := newFinder(t.rt)
	f.strict, f.refs = strict, &l.p.refs
	return f.find(l.steps)
}

// strict is ErrStrict for l, which found ns.
func strict(l *Locator, ns []page.Node) error { return strictSteps(l.steps, ns) }

// strictSteps is ErrStrict for a locator of steps, which found ns.
func strictSteps(steps []locStep, ns []page.Node) error {
	var b strings.Builder
	for i, n := range ns[:min(len(ns), 5)] {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(describe(n))
	}
	if len(ns) > 5 {
		b.WriteString(", …")
	}
	return fmt.Errorf("%w: %s finds %d: %s", ErrStrict, describeSteps(steps), len(ns), b.String())
}

// wire is tg as the child's service takes it.
func (tg target) wire() *browserv1.Target {
	if tg.loc == nil {
		return &browserv1.Target{Ref: tg.ref}
	}
	return &browserv1.Target{Locator: true, Steps: wireSteps(tg.loc.steps)}
}

func wireSteps(steps []locStep) []*browserv1.Step {
	out := make([]*browserv1.Step, len(steps))
	for i, s := range steps {
		w := &browserv1.Step{Kind: int32(s.kind), Sel: s.sel, Match: wireMatch(s.m), N: int64(s.n), On: s.on, Sub: wireSteps(s.sub)}
		w.Glob, w.UrlRegexp = s.url.wire()
		if s.kind == stepRole {
			o := s.role
			w.Role = &browserv1.Role{Name: wireMatch(o.Name), Checked: o.Checked, Disabled: o.Disabled, Expanded: o.Expanded,
				Pressed: o.Pressed, Selected: o.Selected, Level: int32(o.Level), IncludeHidden: o.IncludeHidden}
		}
		out[i] = w
	}
	return out
}

func wireMatch(m Match) *browserv1.Match {
	if m.kind == matchAny {
		return nil
	}
	return &browserv1.Match{Kind: int32(m.kind), S: m.s}
}

// fromWire is the target w is, on page p.
func fromWire(p *Page, w *browserv1.Target) (target, error) {
	if !w.GetLocator() {
		return target{ref: w.GetRef()}, nil
	}
	steps, err := stepsFromWire(w.GetSteps())
	return target{loc: &Locator{p: p, steps: steps}}, err
}

func stepsFromWire(ws []*browserv1.Step) ([]locStep, error) {
	out := make([]locStep, len(ws))
	for i, w := range ws {
		s := locStep{kind: stepKind(w.Kind), sel: w.Sel, n: int(w.N), on: w.On}
		var err error
		if s.m, err = matchFromWire(w.Match); err != nil {
			return nil, err
		}
		if s.sub, err = stepsFromWire(w.Sub); err != nil {
			return nil, err
		}
		if s.url, err = patternFromWire(w.Glob, w.UrlRegexp); err != nil {
			return nil, err
		}
		switch s.kind {
		case stepCSS:
			if s.css, err = parseCSS(s.sel); err != nil {
				return nil, err
			}
		case stepXPath:
			if s, err = xpathStep(s.sel); err != nil {
				return nil, err
			}
		}
		if r := w.Role; r != nil {
			s.role = RoleOptions{Checked: r.Checked, Disabled: r.Disabled, Expanded: r.Expanded, Pressed: r.Pressed,
				Selected: r.Selected, Level: int(r.Level), IncludeHidden: r.IncludeHidden}
			if s.role.Name, err = matchFromWire(r.Name); err != nil {
				return nil, err
			}
		}
		out[i] = s
	}
	return out, nil
}

func matchFromWire(w *browserv1.Match) (Match, error) {
	if w == nil {
		return Match{}, nil
	}
	m := Match{kind: matchKind(w.Kind), s: w.S}
	if m.kind == matchRegexp {
		re, err := regexp.Compile(w.S)
		if err != nil {
			return Match{}, err
		}
		m.re = re
	}
	return m, nil
}
