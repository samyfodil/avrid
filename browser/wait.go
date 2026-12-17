package browser

import (
	"context"
	"encoding/json"
	"fmt"

	browserv1 "github.com/samyfodil/avrid/gen/avrid/browser/v1"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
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
	return p.waitForFunction(ctx, target{}, src, arg)
}

// WaitForFunction is the page's WaitForFunction in f's window, started
// again in each document the frame goes to.
func (f *Frame) WaitForFunction(ctx context.Context, src string, arg any) (json.RawMessage, error) {
	return f.p.waitForFunction(ctx, f.target(), src, arg)
}

// waitForFunction is WaitForFunction in the window of the document tg
// finds, or the page's for none.
func (p *Page) waitForFunction(ctx context.Context, tg target, src string, arg any) (json.RawMessage, error) {
	var a []byte
	if arg != nil {
		var err error
		if a, err = json.Marshal(arg); err != nil {
			return nil, err
		}
	}
	if ch := p.c.child; ch != nil {
		res, err := act(ctx, ch, p, ch.client.Evaluate, &browserv1.EvaluateRequest{PageId: p.id, Source: src, Arg: a, Target: tg.wire(), Poll: true})
		return res.GetResult(), err
	}
	ctx, cancel := bounded(ctx, p.c.opt.ActionTimeout)
	defer cancel()
	var out json.RawMessage
	err := p.do(ctx, func(t *Tab) (func() (bool, error), error) {
		var rt *js.Runtime
		var at page.Node
		var done bool
		var result error
		try := func() (bool, error) {
			now, doc := t.rt, page.Node{}
			if !tg.none() {
				n, w, err := p.find(t, tg)
				if err != nil || w != "" {
					return err != nil, err
				}
				if now, doc = scriptedOrTop(t.rt, n), n; doc == now.Page().Document() {
					doc = page.Node{}
				}
			}
			if now != rt || doc != at {
				rt, at = now, doc
				in, inDoc := rt, doc
				rt.Poll(ctx, doc, src, a, func(v []byte, err error) {
					if in == rt && inDoc == at {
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
	return p.waitForURL(ctx, target{}, pattern, opt)
}

// WaitForURL is the page's WaitForURL for f's document.
func (f *Frame) WaitForURL(ctx context.Context, pattern URLPattern, opt GotoOptions) error {
	return f.p.waitForURL(ctx, f.target(), pattern, opt)
}

// WaitForSelector is the page's WaitForSelector in f's document.
func (f *Frame) WaitForSelector(ctx context.Context, selector string, state ElementState) error {
	return f.Locator(selector).First().WaitFor(ctx, state)
}

func (p *Page) waitForURL(ctx context.Context, tg target, pattern URLPattern, opt GotoOptions) error {
	if ch := p.c.child; ch != nil {
		req := &browserv1.WaitForURLRequest{PageId: p.id, WaitUntil: string(opt.WaitUntil), Target: tg.wire()}
		req.Glob, req.Regexp = pattern.wire()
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
			if t.rt == nil {
				return false, nil
			}
			if tg.none() {
				return pattern.Match(t.url) && reached(t, t.rt, until), nil
			}
			n, w, err := p.find(t, tg)
			if err != nil || w != "" {
				return err != nil, err
			}
			rt := scriptedOrTop(t.rt, n)
			return pattern.Match(docURL(t, n)) && reached(t, rt, until), nil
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
	return reached(t, rt, until) || t.rt != rt
}

// reached reports whether the document of rt, t's or a frame's, has
// loaded as far as until says: the network is idle when none of t's
// page, its frames too, has been asked for in a while, and the document
// waits on no request it made, which its runtime counts before the
// network is asked: a fetch a load listener makes, the network asked
// in the background, is not yet in flight there.
func reached(t *Tab, rt *js.Runtime, until WaitUntil) bool {
	switch until {
	case WaitDOMContentLoaded:
		return rt.ContentLoaded()
	case WaitLoad:
		return rt.Loaded()
	case WaitNetworkIdle:
		return rt.Loaded() && !rt.Fetching() && t.gate.idle() >= networkIdle
	}
	return true
}
