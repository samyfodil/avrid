package js

import "github.com/samyfodil/avrid/page"

// print runs HTML's printing steps for the runtime's document, as
// window.print() does, or, while the document loads, has them run once its
// load event and pageshow are done, as Blink's LocalDOMWindow::print puts
// off a print until the frame has loaded. A sandboxed frame without
// allow-modals does not print, nor a print() during another.
func (r *Runtime) print() {
	switch {
	case r.printing:
		return
	case !r.postLoad:
		r.printLoaded = true
		return
	case r.sandboxed("allow-modals"):
		if r.opt.Console != nil {
			r.opt.Console("error", "Ignored call to 'print()'. The document is sandboxed, and the 'allow-modals' keyword is not set.")
		}
		return
	}
	r.printing = true
	defer func() { r.printing = false }()
	r.printEvent("beforeprint")
	if r.opt.Print != nil {
		r.opt.Print()
	}
	r.printEvent("afterprint")
}

// printEvent fires event typ at the window of the document printed and
// those of its frames, in tree order, as Blink's
// DispatchPrintEventRecursively does.
func (r *Runtime) printEvent(typ string) {
	r.page.Window().Dispatch(&page.Event{Type: typ, Trusted: true})
	for _, fd := range r.frames {
		if fd.rt != nil {
			fd.rt.printEvent(typ)
		}
	}
}
