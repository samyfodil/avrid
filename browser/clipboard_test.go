package browser

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

// TestContextClipboard sets the clipboard a context's pages share and
// reads it back: what a page pastes and reads is what was set, and what
// it copies is what the clipboard then holds, in a child process too.
func TestContextClipboard(t *testing.T) {
	linuxKeys(t)
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{Permissions: []string{"clipboard-read"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if got, err := c.Clipboard(ctx); err != nil || len(got) != 0 {
		t.Fatalf("empty: %v %v", got, err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, `<div id=e contenteditable></div><div id=s>copied <b>text</b></div>`)
	}))
	defer srv.Close()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := c.SetClipboard(ctx, ClipboardItem{"text/plain", []byte("set")}, ClipboardItem{"text/html", []byte("<i>set</i>")}, ClipboardItem{"text/plain", []byte("dropped")}); err != nil {
		t.Fatal(err)
	}
	if err := p.Locator("#e").Click(ctx); err != nil {
		t.Fatal(err)
	}
	if err := p.Keyboard().Press(ctx, "Control+v"); err != nil {
		t.Fatal(err)
	}
	v, err := p.Evaluate(ctx, `async () => [document.getElementById('e').innerHTML, await navigator.clipboard.readText()].join(' | ')`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := `"<i>set</i> | set"`; string(v) != want {
		t.Errorf("pasted: got %s, want %s", v, want)
	}
	if _, err := p.Evaluate(ctx, `() => { getSelection().selectAllChildren(document.getElementById('s')); document.execCommand('copy'); }`, nil); err != nil {
		t.Fatal(err)
	}
	got, err := c.Clipboard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var types []string
	for _, it := range got {
		types = append(types, it.Type)
		if it.Type == "text/plain" && string(it.Data) != "copied text" {
			t.Errorf("copied text/plain: %q", it.Data)
		}
	}
	if len(types) != 2 || types[0] != "text/plain" || types[1] != "text/html" {
		t.Errorf("copied types: %v", types)
	}
}
