package js

import (
	"testing"

	"github.com/samyfodil/avrid/page"
)

// TestValueAfterClose checks that values Go kept of a window that has
// closed are undefined there, and that calling one or setting a property
// on it fails rather than reaching into the window's released memory.
func TestValueAfterClose(t *testing.T) {
	var fn, obj Value
	r, err := Open([]byte(`<script>keep(s => s + '!', {a: 'b', n: 2, d: new Uint8Array([1])})</script>`),
		page.Options{Width: 100, Height: 100, BaseURL: "https://x.test/"},
		Options{Bindings: map[string]Func{"keep": func(c *Call) (any, error) {
			fn, obj = c.Arg(0).Keep(), c.Arg(1).Keep()
			return nil, nil
		}}})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := fn.Call("before"); err != nil || got.String() != "before!" {
		t.Fatalf("Call before Close = %q, %v", got.String(), err)
	}
	r.Close()
	if got, err := fn.Call("after"); err == nil {
		t.Errorf("Call after Close = %q, want an error", got.String())
	}
	if err := obj.Set("a", "c"); err == nil {
		t.Error("Set after Close succeeded")
	}
	if d, err := obj.Data(); d != nil || err != nil {
		t.Errorf("Data after Close = %v, %v, want nil", d, err)
	}
	if b, ok := obj.Get("d").Bytes(); ok || b != nil {
		t.Errorf("Bytes after Close = %v, %v", b, ok)
	}
	if !fn.IsUndefined() || fn.Type() != "undefined" || fn.String() != "undefined" || obj.Get("a").String() != "undefined" ||
		obj.Get("n").Int() != 0 || obj.Len() != 0 || obj.Keys() != nil || obj.Index(0).Bool() || obj.Keep().Type() != "undefined" {
		t.Error("a value of a closed window is not undefined")
	}
	if _, ok := obj.Node(); ok {
		t.Error("Node after Close")
	}
}
