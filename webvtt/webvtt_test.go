package webvtt

import (
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
)

func serial(ns []*Node) string {
	var b strings.Builder
	for _, n := range ns {
		switch n.Kind {
		case Text:
			b.WriteString(strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", " ", "&nbsp;").Replace(n.Data))
		case Timestamp:
			fmt.Fprintf(&b, "<?timestamp %s?>", n.Data)
		case Element:
			b.WriteString("<" + n.Data)
			if n.HasTitle {
				fmt.Fprintf(&b, " title=%q", n.Title)
			}
			if n.HasLang {
				fmt.Fprintf(&b, " lang=%q", n.Lang)
			}
			if n.HasClass {
				fmt.Fprintf(&b, " class=%q", n.Class)
			}
			b.WriteString(">" + serial(n.Kids) + "</" + n.Data + ">")
		}
	}
	return b.String()
}

// The trees Chrome 143 makes, as innerHTML serializes them.
func TestTree(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"<c>x</c><b>y</b><v A>z</v><lang en>w</lang>", `<span>x</span><b>y</b><span title="A">z</span><span lang="en">w</span>`},
		{"<v  A  B >s</v>", `<span title=" A  B ">s</span>`},
		{"<lang en><c.k>in</c></lang>", `<span lang="en"><span class="k">in</span></span>`},
		{"<ruby>a<rt>b</ruby>c", "<ruby>a<rt>b</rt></ruby>c"},
		{"<rt>x</rt>", "x"},
		{"<b><i>x</b>y", "<b><i>xy</i></b>"},
		{"", ""},
		{"&amp &lt;&gt;&#65;&#x42 &bogus; &", "&amp; &lt;&gt;AB &amp;bogus; &amp;"},
		{"<1:2.3>", ""},
		{"<00:01.000>x<99:00.000>", "<?timestamp 00:00:01.000?>x"},
		{"<b.>x", "<b>x</b>"},
		{"<.a>x", "x"},
		{"<foo.x>y</foo>z", "yz"},
		{"a\x00b", "ab"},
		{"<v.loud Bob>Hi</v> <c.a.b>there</c> <00:00:01.000>later", `<span title="Bob" class="loud">Hi</span> <span class="a b">there</span> <?timestamp 00:00:01.000?>later`},
		{"<ruby>漢<rt>kan</rt></ruby> &lt;tag&gt; &nbsp;x&lrm;", "<ruby>漢<rt>kan</rt></ruby> &lt;tag&gt; &nbsp;x‎"},
	} {
		if got := serial(Tree(c.in)); got != c.want {
			t.Errorf("Tree(%q) = %s, want %s", c.in, got, c.want)
		}
	}
}

func TestParse(t *testing.T) {
	src, err := os.ReadFile("../js/testdata/media/tracks/a.vtt")
	if err != nil {
		t.Fatal(err)
	}
	cues, ok := Parse(src)
	if !ok {
		t.Fatal("not WebVTT")
	}
	auto := func(v float64) string {
		if math.IsNaN(v) {
			return "auto"
		}
		return fmt.Sprint(v)
	}
	var got []string
	for _, c := range cues {
		got = append(got, fmt.Sprintf("%q %v-%v %q v=%s snap=%v line=%s pos=%s size=%v align=%s",
			c.ID, c.Start, c.End, c.Text, c.Vertical, c.SnapToLines, auto(c.Line), auto(c.Position), c.Size, c.Align))
	}
	// Chrome's cues, as js/testdata/media/tracks.chrome has them, in file
	// order.
	want := []string{
		`"intro" 0-1 "Hello <b>bold</b> &amp; <i>it</i>" v= snap=true line=auto pos=auto size=100 align=center`,
		`"2" 0.5-2.25 "<v.loud Bob>Hi</v> <c.a.b>there</c> <00:00:01.000>later" v= snap=true line=0 pos=20 size=50 align=start`,
		`"" 1-3 "<ruby>漢<rt>kan</rt></ruby> &lt;tag&gt; &nbsp;x&lrm;" v=rl snap=true line=-2 pos=auto size=100 align=end`,
		`"" 2-1 "backwards" v= snap=true line=auto pos=auto size=100 align=center`,
		`"" 4-5 "<u>under</u> <lang en>en</lang>" v=lr snap=true line=auto pos=auto size=100 align=center`,
		`"" 6-7 "id with arrow is invalid" v= snap=true line=auto pos=auto size=100 align=center`,
		`"" 7-8 "multi\nline" v= snap=true line=auto pos=auto size=100 align=center`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("cues:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, bad := range []string{"", "WEBVTTX\n", "NOT\n\n00:00.000 --> 00:01.000\nx", "\ufeffWEBVTT-x"} {
		if _, ok := Parse([]byte(bad)); ok {
			t.Errorf("Parse(%q) is WebVTT", bad)
		}
	}
	if c, ok := Parse([]byte("\ufeffWEBVTT\r\n\r\n00:01.000 --> 00:02.000 line:50% size:101%\r\na\r\nb")); !ok || len(c) != 1 || c[0].Text != "a\nb" || c[0].Line != 50 || c[0].SnapToLines || c[0].Size != 100 {
		t.Errorf("CRLF file: %+v %v", c, ok)
	}
}
