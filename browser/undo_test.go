package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// TestUndoChrome edits text fields and editable content by keys and
// execCommand, then undoes and redoes, as testdata/undo/cases.json has a
// fresh page do each case, and compares the content, the fields' values
// and selections, the document's selection, the input events and whether
// there is a step to undo and to redo after with Chrome 143's under
// Playwright 1.58 (zz_loc/undo/oracle.mjs).
func TestUndoChrome(t *testing.T) {
	linuxKeys(t)
	ctx := context.Background()
	html, err := os.ReadFile("testdata/undo/undo.html")
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile("testdata/undo/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases [][]json.RawMessage
	if err := json.Unmarshal(src, &cases); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write(html)
	}))
	defer srv.Close()
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, cs := range cases {
		var name string
		if err := json.Unmarshal(cs[0], &name); err != nil {
			t.Fatal(err)
		}
		p, err := c.NewPage()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		k := p.Keyboard()
		for _, raw := range cs[1:] {
			var step []any
			if err := json.Unmarshal(raw, &step); err != nil {
				t.Fatal(err)
			}
			switch op, args := step[0], step[1:]; op {
			case "at":
				_, err = p.Evaluate(ctx, "a => at(...a)", args)
			case "type":
				err = k.Type(ctx, args[0].(string))
			case "press":
				for _, key := range args {
					if err = k.Press(ctx, key.(string)); err != nil {
						break
					}
				}
			case "eval":
				_, err = p.Evaluate(ctx, "src => (0, eval)(src)", args[0])
			}
			if err != nil {
				t.Fatalf("%s: %v: %v", name, step, err)
			}
		}
		got = append(got, name+": "+evalString(t, p, "() => dump()", nil))
		p.Close()
	}
	want, err := os.ReadFile("testdata/undo/undo.want")
	if err != nil {
		t.Fatal(err)
	}
	compareSteps(t, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), got)
}
