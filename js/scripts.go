package js

import (
	"sync"

	wjs "github.com/samyfodil/warp/js"
)

// Scripts are classic scripts compiled as they came, off the page's
// goroutine, as Chrome hands a script it fetches to V8 to compile on a
// background thread (blink::ScriptStreamer): the page that runs one takes
// it compiled rather than compiling it again.
type Scripts struct {
	mu    sync.Mutex
	progs map[string]*wjs.Program
}

// streamMin is the fewest bytes of a script that Compile compiles:
// smaller ones compile on the page's goroutine as they run, as Chrome
// compiles a script under ScriptStreamer's kSmallScriptThreshold.
const streamMin = 30 << 10

// Compile compiles classic script src, at url, for a page to take. One
// that is small, or does not compile, is left for the page, which throws
// its SyntaxError where it runs.
func (s *Scripts) Compile(url string, src []byte) {
	if len(src) < streamMin {
		return
	}
	p, err := wjs.Compile(url, string(src))
	if err != nil {
		return
	}
	s.mu.Lock()
	if s.progs == nil {
		s.progs = map[string]*wjs.Program{}
	}
	s.progs[url] = p
	s.mu.Unlock()
}

// take is the script compiled from src, at url, nil if none was: a page
// takes each once.
func (s *Scripts) take(url, src string) *wjs.Program {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.progs[url]
	if !ok {
		return nil
	}
	delete(s.progs, url)
	if p.Source() != src {
		return nil
	}
	return p
}
