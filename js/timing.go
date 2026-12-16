package js

import (
	"net/http"
	"strings"
	"time"

	"github.com/samyfodil/avrid/internal/mono"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/panics"
	wjs "github.com/samyfodil/warp/js"
)

// The page's resource and paint timing: the resources its documents
// fetched, each as a PerformanceResourceTiming entry, its document's
// fetch as its navigation entry, and its first paints.

func (r *Runtime) timingHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	// beacon(url, type, body, mode, done) posts body, of content type
	// type, to url, as sendBeacon does, in the background, calling done
	// once it is sent.
	set("beacon", func(c wjs.FunctionCall) (wjs.Value, error) {
		req := &Request{Method: http.MethodPost, URL: c.Argument(0).String(), Header: http.Header{}, Mode: c.Argument(3).String(),
			Credentials: "include", Referrer: r.page.URL(), ReferrerPolicy: r.page.ReferrerPolicy(), Isolation: r.isolation()}
		if t := c.Argument(1); t.IsString() {
			req.Header.Set("Content-Type", t.String())
		}
		if b, ok := r.vm.Bytes(c.Argument(2)); ok {
			req.Body = append([]byte(nil), b...)
		}
		done := c.Argument(4).Keep()
		fetch := r.opt.Fetch
		panics.Go(func() {
			var resp *Response
			if fetch != nil {
				resp, _ = r.try(fetch, req)
			}
			r.toMail(func() {
				if resp != nil {
					r.timed(page.Timed{URL: req.URL, Initiator: page.Initiator{Type: "beacon"}, Timing: resp.Timing})
				}
				r.call(done)
			})
		}, r.failLater)
		return wjs.Value{}, nil
	})
}

// takeTimed adds the entries of the resources the page fetched since it
// was last asked.
func (r *Runtime) takeTimed() {
	for _, t := range r.page.TakeTimed() {
		r.timed(t)
	}
}

// Timed adds the entry of resource t, which the browser fetched for the
// document, to its performance timeline.
func (r *Runtime) Timed(t page.Timed) {
	defer r.guard()
	r.timed(t)
}

// timed adds resource t's entry to the page's performance timeline.
func (r *Runtime) timed(t page.Timed) {
	if t.Start.IsZero() {
		return
	}
	r.call(r.resourced, r.val("resource"), r.val(t.URL), r.val(t.Type), r.val(t.Blocking), r.timingArgs(t.Timing))
}

// timingArgs is the times of timing t, as the page's clock has them, in
// ms, 0 for those it does not have, and its protocol, coding, status and
// sizes after them.
func (r *Runtime) timingArgs(t page.Timing) wjs.Value {
	now, at := r.ms(), mono.Now()
	ms := func(v time.Time) wjs.Value {
		if v.IsZero() {
			return r.val(0)
		}
		return r.val(max(now-float64(at.Sub(v))/float64(time.Millisecond), 0))
	}
	v, err := r.vm.NewArray(ms(t.Start), ms(t.RedirectStart), ms(t.RedirectEnd), ms(t.FetchStart), ms(t.DNSStart), ms(t.DNSEnd),
		ms(t.ConnectStart), ms(t.SecureStart), ms(t.ConnectEnd), ms(t.RequestStart), ms(t.InterimStart), ms(t.ResponseStart), ms(t.End),
		r.val(t.Protocol), r.val(t.Encoding), r.val(t.Status), r.val(t.Transfer), r.val(t.Encoded), r.val(t.Decoded))
	if err != nil {
		return wjs.Value{}
	}
	return v
}

// navigated gives the document's navigation entry the timing of its
// fetch, Options.Navigation.
func (r *Runtime) navigated() {
	if t := r.opt.Navigation; t != nil && !t.Start.IsZero() {
		r.call(r.resourced, r.val("navigation"), r.val(""), r.val("navigation"), r.val(false), r.timingArgs(*t))
	}
}

// Presented tells the runtime the browser showed its page as it was last
// rendered, which the first paints of the page's documents are timed by.
func (r *Runtime) Presented() {
	if r.outside() {
		r.in(func() error {
			r.Presented()
			return nil
		})
		return
	}
	defer r.guard()
	r.presented()
}

func (r *Runtime) presented() {
	if r.outside() {
		r.in(func() error {
			r.presented()
			return nil
		})
		return
	}
	now := r.ms()
	if !r.firstPaint[1] && !r.hidden {
		painted, content := r.page.Painted()
		if (painted || content) && !r.firstPaint[0] {
			r.firstPaint[0] = true
			r.call(r.painted, r.val("first-paint"), r.val(now))
		}
		if content {
			r.firstPaint[1] = true
			r.call(r.painted, r.val("first-contentful-paint"), r.val(now))
		}
	}
	if r.firstPaint[1] && !r.hidden {
		w, h := r.top().page.ClientSize()
		c, ok, timed := r.page.Paints(float64(w)*float64(h), r.timedPaints[:0])
		load := func(c page.Painted) wjs.Value {
			if c.Loaded.IsZero() {
				return r.val(0)
			}
			return r.val(min(max(now-float64(mono.Since(c.Loaded))/float64(time.Millisecond), 0), now))
		}
		for _, t := range timed {
			rect, err := r.vm.NewArray(r.val(t.Rect[0]), r.val(t.Rect[1]), r.val(t.Rect[2]), r.val(t.Rect[3]))
			if err != nil {
				continue
			}
			r.call(r.elementPainted, r.val(r.give(t.Node)), r.val(t.Image), rect, r.val(t.W), r.val(t.H), r.val(t.URL), load(t),
				r.val(now), r.val(t.Shadow))
		}
		r.timedPaints = timed
		if ok {
			r.call(r.contentful, r.val(r.give(c.Node)), r.val(c.Size), r.val(c.URL), load(c), r.val(now), r.val(c.Shadow))
		}
	}
	if !r.hidden {
		r.shifted(now)
	}
	r.laidOut()
	for _, fd := range r.frames {
		if fd.rt != nil {
			fd.rt.presented()
		}
	}
}

// eventTimed tells the page's scripts of the dispatch of trusted event e,
// which started at start and ended now, for its entry, which its next
// frame reports.
func (r *Runtime) eventTimed(e *page.Event, start float64) {
	r.eventsWait = true
	r.call(r.eventTimer, r.val(e.Type), r.val(r.give(e.Target)), r.val(e.Cancelable), r.val(e.Stamp), r.val(start), r.val(r.ms()),
		r.val(e.Code), r.val(e.Detail))
}

// framed reports the entries of the events dispatched before the frame
// the page was just rendered in.
func (r *Runtime) framed() {
	if r.eventsWait {
		r.eventsWait = false
		r.call(r.eventsPainted)
	}
	r.laidOut()
}

// laidOut tells the document's FontFaceSet the document was laid out, if
// it watches for that.
func (r *Runtime) laidOut() {
	if r.fontWatch {
		r.call(r.fontsLaidOut)
	}
}

// shifted reports the layout shifts of the frame shown at now.
func (r *Runtime) shifted(now float64) {
	for _, sh := range r.page.LayoutShifts(now) {
		sources := make([]wjs.Value, 0, len(sh.Sources))
		for _, src := range sh.Sources {
			v, err := r.vm.NewArray(r.val(r.give(src.Node)), r.val(src.Shadow), r.val(src.Before[0]), r.val(src.Before[1]), r.val(src.Before[2]),
				r.val(src.Before[3]), r.val(src.After[0]), r.val(src.After[1]), r.val(src.After[2]), r.val(src.After[3]))
			if err == nil {
				sources = append(sources, v)
			}
		}
		list, err := r.vm.NewArray(sources...)
		if err != nil {
			continue
		}
		r.call(r.layoutShifted, r.val(sh.Value), r.val(sh.Recent), r.val(sh.Input), r.val(sh.At), list)
	}
}

// frameInitiator is the initiator type of the fetch of the document of
// frame element el.
func frameInitiator(el page.Node) string {
	if n := strings.ToLower(el.LocalName()); n != "" {
		return n
	}
	return "iframe"
}

// inHead reports whether element n is in its document's head.
func inHead(n page.Node) bool {
	for p := n.Parent(); !p.IsZero(); p = p.Parent() {
		switch strings.ToLower(p.LocalName()) {
		case "head":
			return true
		case "body":
			return false
		}
	}
	return false
}

// loaf is how the page's tasks are timed, for its long tasks, and the
// frames they are in, for its long animation frames, as Chrome times them:
// a frame runs from the start of its first task to the end of its
// rendering, or of that task if it left none to do.
type loaf struct {
	// on is whether the page's tasks are timed: a window's, whose clock is
	// the real one.
	on bool
	// tasks is how deep the running task is nested in tasks, at when the
	// outermost began, ms, and called whether the browser called a script
	// in it, which a long task is reported for, not one whose scripts
	// only reacted to a promise.
	tasks  int
	at     float64
	called bool
	// open is whether a frame is open, since start.
	open  bool
	start float64
	// longest is the frame's longest task and blocking how long its others
	// went over 50ms.
	longest, blocking float64
	// firstUI is the timeStamp of the first UI event a listener was called
	// for since the last rendering, which the next long frame rendered
	// reports.
	firstUI float64
	// style is when its rendering's style and layout began.
	style float64
	// scripting is how deep the running script is nested in scripts, and
	// scripts whether one of the frame was long enough to list.
	scripting int
	scripts   bool
}

// longTaskMs is how long a long task is and a long animation frame at
// least, and longScriptMs the least a script of a long animation frame
// runs to be listed.
const (
	longTaskMs   = 50
	longScriptMs = 5
)

// task runs fn as a task of the page's event loop, after the entries of
// the resources the page fetched since are in its timeline, as a fetch's
// entry is once it ends, before the task that fires its load event.
func (r *Runtime) task(fn func()) {
	r.takeTimed()
	r.taskBegins()
	defer r.taskEnds()
	fn()
	r.captureCanvases()
}

// captureCanvases captures the frames of the canvases tracks capture
// that were drawn on, as CanvasCaptureHandler does once a task ends.
func (r *Runtime) captureCanvases() {
	if r.capturing {
		r.call(r.captureFrames)
	}
}

// inputTask is told as the task of an input begins and ends.
func (r *Runtime) inputTask(begins bool) {
	if begins {
		r.taskBegins()
	} else {
		r.taskEnds()
	}
}

func (r *Runtime) taskBegins() {
	l := &r.loaf
	if l.tasks++; l.tasks == 1 && l.on {
		l.at, l.called = r.ms(), false
		if !l.open {
			l.open, l.start = true, l.at
		}
	}
}

func (r *Runtime) taskEnds() {
	l := &r.loaf
	if l.tasks--; l.tasks > 0 || !l.on {
		return
	}
	end := r.ms()
	d := end - l.at
	r.taskTimed(l.at, d)
	switch {
	case d > l.longest:
		l.blocking += max(l.longest-longTaskMs, 0)
		l.longest = d
	case d > longTaskMs:
		l.blocking += d - longTaskMs
	}
	if !r.needsFrame() {
		r.frameEnds(end, 0)
	}
}

// taskTimed adds the entry of the task from start that took d, if long
// and the browser called a script in it.
func (r *Runtime) taskTimed(start, d float64) {
	if d > longTaskMs && r.loaf.called {
		r.call(r.longTask, r.val(start), r.val(d))
	}
}

// frameEnds ends the open frame at end, after its rendering from render,
// 0 for none, adding its entry if it was long.
func (r *Runtime) frameEnds(end, render float64) {
	l := &r.loaf
	if !l.open {
		return
	}
	style, firstUI := 0.0, 0.0
	longest := l.longest
	if render > 0 {
		style, firstUI, longest = l.style, l.firstUI, longest+end-render
		l.firstUI = 0
	}
	d := end - l.start
	if d >= longTaskMs || l.scripts {
		r.call(r.longFrame, r.val(d >= longTaskMs), r.val(l.start), r.val(d), r.val(render), r.val(style), r.val(firstUI),
			r.val(l.blocking+max(longest-longTaskMs, 0)))
	}
	l.open, l.longest, l.blocking, l.style, l.scripts = false, 0, 0, 0, false
}

// uiEventCalled notes that a listener was called for event ev, the first
// UI event since the last rendering if none was before it.
func (r *Runtime) uiEventCalled(ev *page.Event) {
	if l := &r.loaf; l.firstUI == 0 && ev.Stamp > 0 && uiEvent(ev) {
		l.firstUI = ev.Stamp
	}
}

// uiEvent is whether event ev is a UIEvent, as the page makes it.
func uiEvent(ev *page.Event) bool {
	switch ev.Type {
	case "focus", "blur", "focusin", "focusout", "beforeinput", "wheel", "compositionstart", "compositionupdate", "compositionend",
		"touchstart", "touchmove", "touchend", "touchcancel":
		return true
	case "input":
		return ev.Target.IsTextField()
	}
	return page.InputEvent(ev.Type)
}

// scriptBegins and scriptEnds bracket a script the browser calls, one
// that no script runs below listed among its frame's if it runs long
// enough: scriptBegins gives when it began, -1 for one not timed, and
// scriptEnds when it ended, -1 for one not to list.
func (r *Runtime) scriptBegins() float64 {
	r.loaf.called = true
	return r.reactionBegins()
}

// reactionBegins is scriptBegins for scripts that react to a promise the
// browser settles.
func (r *Runtime) reactionBegins() float64 {
	l := &r.loaf
	if l.scripting++; l.scripting > 1 || !l.on {
		return -1
	}
	return r.ms()
}

func (r *Runtime) scriptEnds(start float64) float64 {
	r.loaf.scripting--
	if start < 0 {
		return -1
	}
	if end := r.ms(); end-start >= longScriptMs {
		r.loaf.scripts = true
		return end
	}
	return -1
}

// scriptHost gives the page's scripts the timing of their scripts.
func (r *Runtime) scriptHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	set("scriptBegins", func(wjs.FunctionCall) (wjs.Value, error) { return r.val(r.scriptBegins()), nil })
	set("scriptEnds", func(c wjs.FunctionCall) (wjs.Value, error) {
		f, _ := c.Argument(0).ToNumber()
		return r.val(r.scriptEnds(f)), nil
	})
	// funcSource is where function fn is defined: [script URL, name,
	// start position], or null.
	set("funcSource", func(c wjs.FunctionCall) (wjs.Value, error) {
		s, ok := r.vm.FunctionSource(c.Argument(0))
		if !ok {
			return r.val(nil), nil
		}
		return r.vm.NewArray(r.val(r.sourceURL(s.Script)), r.val(s.Name), r.val(s.Position))
	})
}

// sourceURL is the URL of the script named name: the document's for one
// of its own.
func (r *Runtime) sourceURL(name string) string {
	if _, inline := r.inline[name]; inline || name == inlineScript {
		return r.page.URL()
	}
	return name
}
