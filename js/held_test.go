//go:build !race

package js

import (
	"testing"

	wjs "github.com/samyfodil/warp/js"
)

// TestHeldInterceptorAllocs checks the interceptor the engine is given for
// the window's named properties allocates nothing of its own as it
// declines a name its prototypes have, as most names looked up are.
func TestHeldInterceptorAllocs(t *testing.T) {
	r, _ := open(t, `<!doctype html>`)
	proto, err := r.Run("proto", "EventTarget.prototype")
	if err != nil {
		t.Fatal(err)
	}
	key := r.val("addEventListener")
	named := windowNamed{r: r, proto: proto}
	held := r.hold(nil, named)
	direct := testing.AllocsPerRun(1000, func() { named.Get(wjs.Value{}, key) })
	if n := testing.AllocsPerRun(1000, func() { held.Get(wjs.Value{}, key) }); n != direct {
		t.Errorf("a held lookup allocates %v times, a direct one %v", n, direct)
	}
}
