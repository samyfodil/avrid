package browser

import (
	"context"
	"encoding/json"
	"fmt"

	browserv1 "github.com/samyfodil/avrid/gen/avrid/browser/v1"
	"github.com/samyfodil/avrid/js"
)

// WaitForSelector waits until the first element selector finds is as
// state says, as Playwright's waitForSelector does: Visible or Attached
// for one found that is, Hidden or Detached for none found, or a first
// one that is not visible, or none at all. Locator.WaitFor waits for
// what a locator finds, which must be one element. ctx and the context's
// ActionTimeout bound it.
func (p *Page) WaitForSelector(ctx context.Context, selector string, state ElementState) error {
	return p.Locator(selector).First().WaitFor(ctx, state)
}

// WaitForFunction calls function src with arg, as Evaluate does, at
// each animation frame of the page until what it gives is truthy, and
// returns that, settled if a promise, as JSON. A script that is not a
// function is evaluated again each time. It starts again in each
// document the page goes to; what it throws ends it. ctx and the
// context's ActionTimeout bound it.
func (p *Page) WaitForFunction(ctx context.Context, src string, arg any) (json.RawMessage, error) {
	var a []byte
	if arg != nil {
		var err error
		if a, err = json.Marshal(arg); err != nil {
			return nil, err
		}
	}
	if ch := p.c.child; ch != nil {
		res, err := act(ctx, ch, p, ch.client.Evaluate, &browserv1.EvaluateRequest{PageId: p.id, Source: src, Arg: a, Poll: true})
		return res.GetResult(), err
	}
	ctx, cancel := bounded(ctx, p.c.opt.ActionTimeout)
	defer cancel()
	var out json.RawMessage
	err := p.do(ctx, func(t *Tab) (func() (bool, error), error) {
		var rt *js.Runtime
		var done bool
		var result error
		try := func() (bool, error) {
			if t.rt != rt {
				rt = t.rt
				in := rt
				rt.Poll(ctx, src, a, func(v []byte, err error) {
					if in == rt {
						done, out, result = true, v, err
					}
				})
			}
			return done, result
		}
		if d, err := try(); d {
			return nil, err
		}
		return try, nil
	})
	return out, err
}

// WaitForURL waits until the page is at a URL that pattern matches, and
// has loaded as far as opt says, as Playwright's waitForURL does: at once
// if it is there and has loaded, or once a navigation, of its document or
// within it, takes it there. ctx and the context's NavigationTimeout
// bound it.
func (p *Page) WaitForURL(ctx context.Context, pattern URLPattern, opt GotoOptions) error {
	if ch := p.c.child; ch != nil {
		req := &browserv1.WaitForURLRequest{PageId: p.id, Glob: pattern.glob, WaitUntil: string(opt.WaitUntil)}
		if pattern.glob == "" && pattern.re != nil {
			req.Regexp = pattern.re.String()
		}
		ctx, cancel := bounded(ctx, ch.opt.NavigationTimeout)
		defer cancel()
		_, err := call(ctx, ch, p, ch.client.WaitForURL, req)
		return err
	}
	until, err := waitUntil(opt)
	if err != nil {
		return err
	}
	ctx, cancel := bounded(ctx, p.c.opt.NavigationTimeout)
	defer cancel()
	return p.do(ctx, func(t *Tab) (func() (bool, error), error) {
		there := func() (bool, error) {
			if t.rt == nil || !pattern.Match(t.url) {
				return false, nil
			}
			return loadedTo(t, t.rt, until), nil
		}
		if d, err := there(); d {
			return nil, err
		}
		return there, nil
	})
}

// waitUntil is opt's WaitUntil, WaitLoad if empty.
func waitUntil(opt GotoOptions) (WaitUntil, error) {
	switch opt.WaitUntil {
	case "":
		return WaitLoad, nil
	case WaitCommit, WaitDOMContentLoaded, WaitLoad, WaitNetworkIdle:
		return opt.WaitUntil, nil
	}
	return "", fmt.Errorf("browser: no such WaitUntil: %q", opt.WaitUntil)
}

// loadedTo reports whether document rt of tab t has loaded as far as
// until says, or is not t's any more.
func loadedTo(t *Tab, rt *js.Runtime, until WaitUntil) bool {
	switch until {
	case WaitDOMContentLoaded:
		return rt.ContentLoaded() || t.rt != rt
	case WaitLoad:
		return rt.Loaded() || t.rt != rt
	case WaitNetworkIdle:
		return rt.Loaded() && t.gate.idle() >= networkIdle || t.rt != rt
	}
	return true
}
