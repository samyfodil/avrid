package html

import (
	"fmt"
	"slices"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

func TestScan(t *testing.T) {
	const src = `<!doctype html><html><head><base href="https://cdn.example/">
<link rel=stylesheet href=" a.css "><link rel="preload" as="font" href="f.woff2"><link rel=icon href=i.png>
<link rel="modulepreload" href=m.js><style>img{background:url(no.png)} <img src=no2.png></style>
<script src=s.js></script><script>document.write('<img src=no3.png>')</script><script type=text/template src=no4.js></script>
<title><img src=no5.png></title></head><body><img src="p.png"><textarea><script src=no6.js></textarea>
<script type=module src=mod.js></script><img src="">`
	m, err := pagemem.New(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	var got []string
	Scan([]byte(src), pagemem.NewArena(m), func(u string, k Preload, _ string) { got = append(got, fmt.Sprint(k, " ", u)) })
	want := []string{"0 https://cdn.example/", "2 a.css", "4 f.woff2", "5 m.js", "1 s.js", "3 p.png", "5 mod.js"}
	if !slices.Equal(got, want) {
		t.Errorf("found %q, want %q", got, want)
	}
}
