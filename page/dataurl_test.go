package page

import (
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

func TestDataURL(t *testing.T) {
	m, err := pagemem.New(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	var a pagemem.Arena
	a.Init(m)
	defer m.Close()
	for _, c := range []struct {
		in, want string
		ok       bool
	}{
		{"text/css,a{b:c}", "a{b:c}", true},
		{",%41%zz%4", "A%zz%4", true},
		{"text/plain;base64,aGk=", "hi", true},
		{"text/plain;charset=utf-8; BASE64 ,aG k\n=", "hi", true},
		{";base64,aGk", "hi", true},
		{";base64,a", "", false},
		{"text/css;base64x,aGk=", "aGk=", true},
		{"text/css,x#frag", "x", true},
		{"no comma", "", false},
	} {
		got, err := dataURL(&a, c.in)
		if (err == nil) != c.ok || err == nil && string(got) != c.want {
			t.Errorf("dataURL(%q) = %q, %v; want %q ok %v", c.in, got, err, c.want, c.ok)
		}
	}
}
