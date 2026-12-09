package page

import (
	"strings"
	"testing"
)

const formPage = `<!doctype html><form id=f action="/search"><input id=q name=q value="a b&c=d/é~*"><input type=checkbox name=c checked><input type=checkbox name=u><select name=s><option>One  two</option><option value=2 selected>x</option></select><textarea name=t>l1
l2</textarea><input name=d disabled value=x><input type=hidden name=h value=1><button id=go name=go value=yes>Go<span id=in>!</span></button><button id=no type=button name=no>No</button><button id=alt formaction="other?x=1#top" name=alt value=1>Alt</button></form>
<form id=one action="https://other.test/find"><input id=only name=only value=v><input type=checkbox name=c checked></form>
<form id=two action="/two"><input id=a name=a><input name=b></form>
<form id=post method=post action="/p"><input id=pq name=pq><button id=pb>Go</button></form>
<input id=out type=hidden form=one name=out value=o>`

// TestFormSubmit checks that a form submits its data as a get query, as
// Chrome encodes it, when its submit button is clicked or Enter is
// pressed in one of its text fields; that a submit event canceled stops
// it; that the button's formaction overrides the form's action; that a
// form without a button submits on Enter only with one text field; and
// that a post form sends its data as the body by OnPost.
func TestFormSubmit(t *testing.T) {
	p, err := Open([]byte(formPage), Options{Width: 400, Height: 300, BaseURL: "https://x.test/dir/page?old=1"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var went []string
	p.OnNavigate(func(_ Node, u, _ string) { went = append(went, u) })
	p.OnPost(func(_ Node, u, _, typ string, body []byte) { went = append(went, "POST "+u+" "+typ+" "+string(body)) })
	check := func(what string, want ...string) {
		t.Helper()
		if len(went) != len(want) {
			t.Fatalf("%s: went to %q, want %q", what, went, want)
		}
		for i := range want {
			if went[i] != want[i] {
				t.Fatalf("%s: went to %q, want %q", what, went, want)
			}
		}
		went = nil
	}
	const full = "https://x.test/search?q=a+b%26c%3Dd%2F%C3%A9%7E*&c=on&s=2&t=l1%0D%0Al2&h=1"
	p.ElementByID("go").Click()
	check("button", full+"&go=yes")
	p.ElementByID("in").Click()
	check("inside the button", full+"&go=yes")
	p.ElementByID("no").Click()
	check("type=button")
	p.ElementByID("alt").Click()
	check("formaction", "https://x.test/dir/other?q=a+b%26c%3Dd%2F%C3%A9%7E*&c=on&s=2&t=l1%0D%0Al2&h=1&alt=1#top")
	p.ElementByID("q").Focus()
	p.KeyDown("Enter", "Enter", Mods{})
	check("enter", full+"&go=yes")
	p.ElementByID("only").Focus()
	p.KeyDown("Enter", "Enter", Mods{})
	check("enter, one field", "https://other.test/find?only=v&c=on&out=o")
	p.ElementByID("a").Focus()
	p.KeyDown("Enter", "Enter", Mods{})
	check("enter, two fields")
	p.ElementByID("pb").Click()
	check("post", "POST https://x.test/p application/x-www-form-urlencoded pq=")
	p.ElementByID("f").AddEventListener("submit", func(e *Event) { e.PreventDefault() }, ListenerOptions{})
	p.ElementByID("go").Click()
	check("canceled")
	p.ElementByID("f").Submit(Node{}, false)
	check("form.submit()", full)
}

func TestMultipart(t *testing.T) {
	es := []FormEntry{{Name: "a", Value: "1\n2"}, {Name: `f"`, Value: "x.txt", File: &File{Name: "x.txt", Type: "text/plain", Data: []byte("hi")}}}
	got := string(multipart(es, "B"))
	want := "--B\r\nContent-Disposition: form-data; name=\"a\"\r\n\r\n1\r\n2\r\n" +
		"--B\r\nContent-Disposition: form-data; name=\"f%22\"; filename=\"x.txt\"\r\nContent-Type: text/plain\r\n\r\nhi\r\n--B--\r\n"
	if got != want {
		t.Errorf("multipart:\n%q\nwant\n%q", got, want)
	}
	if !strings.HasPrefix(formBoundary(), "----WebKitFormBoundary") || len(formBoundary()) != 38 {
		t.Errorf("boundary %q", formBoundary())
	}
}
