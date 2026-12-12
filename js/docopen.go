package js

import "github.com/samyfodil/avrid/page"

// openPage empties the page's document for a new parser, as
// document.open does once the parser that loaded the document is done:
// the document and the window lose their listeners and event handlers,
// and the document is in no-quirks mode and loading again, with its URL,
// its window, the window's globals and its timers kept, as in Chrome.
func (r *Runtime) openPage() {
	if r.opened != nil {
		r.opened.Abandon()
		r.opened = nil
	}
	doc := r.page.Document()
	r.call(r.erase, r.val(r.give(doc)))
	r.call(r.erase, r.val(r.give(r.page.Window())))
	s, err := r.page.OpenDocument(doc, r.parsed)
	if err != nil {
		r.report(err)
		return
	}
	r.opened, r.closing, r.reopened = s, false, true
	r.loaded, r.fired = false, false
	r.page.SetQuirks(false)
	r.readiness(r.setReady, doc, "loading")
}

// closePage ends the input of the parser document.open made, as
// document.close does, and finishes loading the document as the parser
// that loaded it did: it is interactive, the scripts it left for after it
// run, DOMContentLoaded fires at it, and once nothing delays it, it is
// complete and load and pageshow fire at the window.
func (r *Runtime) closePage() {
	s := r.opened
	r.opened, r.closing = nil, false
	s.Close()
	r.page.SetQuirks(s.Quirks())
	r.loaded = true
	r.bindNew()
	doc := r.page.Document()
	r.readiness(r.setReady, doc, "interactive")
	r.later = true
	for _, q := range r.waiting {
		for _, s := range q {
			r.exec(s)
		}
	}
	r.waiting = [2][]page.Node{}
	r.later = false
	r.bindNew()
	r.task(func() {
		doc.Dispatch(&page.Event{Type: "DOMContentLoaded", Bubbles: true, Trusted: true})
	})
	r.syncFrames()
	r.loadWhenReady(false)
}
