package browser

import (
	"context"
	"encoding/json"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// TestPasteChrome copies, cuts and pastes as each case of
// testdata/paste/paste.json does, by keys, execCommand and
// navigator.clipboard, in a new page of a context whose pages may read
// the clipboard, which holds "INIT" first, and compares the content, the
// selection, the events and the clipboard after with Chrome 143's
// (zz_loc/paste/oracle.mjs).
func TestPasteChrome(t *testing.T) {
	linuxKeys(t)
	chromeCases(t, "testdata/paste/paste", nil, ContextOptions{Permissions: []string{"clipboard-read"}},
		"() => clip({ 'text/plain': 'INIT' })")
}

// pasteTextDiffers are the cases of testdata/paste/text.json whose
// result differs from Chrome's, by why.
var pasteTextDiffers = map[string]string{
	// Chrome writes white-space as its longhands, which a style
	// attribute here keeps whole.
	"tab nowrap": "longhands",
	// Chrome leaves another line break, and in the middle of the bold,
	// the caret before it.
	"lines end of bold":    "lines in bold",
	"lines middle of bold": "lines in bold",
	// Chrome puts the tab alone in the span of white space, and the text
	// after it in the color after.
	"tab middle of color span": "tab in color",
}

// TestPasteTextChrome pastes plain text as each case of
// testdata/paste/text.json does, with tabs, lines, and spaces, where
// white space keeps them or not, and at the ends and in the middle of
// links and elements that style text, whose node of text each piece is
// in the page shows, as TestPasteChrome does, but for the cases
// pasteTextDiffers names.
func TestPasteTextChrome(t *testing.T) {
	linuxKeys(t)
	chromeCases(t, "testdata/paste/text", pasteTextDiffers, ContextOptions{Permissions: []string{"clipboard-read"}},
		"() => clip({ 'text/plain': 'INIT' })")
}

// clickPoint is where a click step ["click", id, dx, dy] presses: dx, dy
// px from the corner of the element of that id.
const clickPoint = `([id, dx, dy]) => {
	const r = document.getElementById(id).getBoundingClientRect();
	return [r.left + +dx, r.top + +dy];
}`

// stepCount is the count at args[i], 1 if there is none.
func stepCount(args []string, i int) int {
	if i < len(args) {
		if n, err := strconv.Atoi(args[i]); err == nil {
			return n
		}
	}
	return 1
}

// chromeCases runs each case of file name+".json" — a name, then steps:
// ["js", src] evaluates src, awaiting what it gives, ["press", keys...]
// presses keys, ["type", s] types s, ["hold", key] and ["release", key]
// hold a key down and let it go, ["click", id, dx, dy, count] clicks
// count times, 1 if left out, at clickPoint, ["down", id, dx, dy, count]
// moves the mouse there and presses its button, as the count-th press
// in a row, ["move", id, dx, dy] moves it there and ["up", count]
// releases it — in a new page of a context with opt that loads
// name+".html" from https://x.test/, as the oracle does, after
// evaluating first if set, and compares what the
// page's dump() gives after, line breaks escaped, with what Chrome 143
// gave, in name+".want", but for the cases differs names.
// linuxKeys skips a test that presses the editing keys Chrome on Linux
// binds to Control, as its references do, on macOS, where Chrome binds them
// to Command.
func linuxKeys(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "darwin" {
		t.Skip("macOS binds the editing keys to Command; the references are Chrome on Linux's")
	}
}

func chromeCases(t *testing.T, name string, differs map[string]string, opt ContextOptions, first string) {
	t.Helper()
	ctx := context.Background()
	html, err := os.ReadFile(name + ".html")
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var cases [][]json.RawMessage
	if err := json.Unmarshal(src, &cases); err != nil {
		t.Fatal(err)
	}
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(opt)
	if err != nil {
		t.Fatal(err)
	}
	err = c.Route(ctx, Glob("https://x.test/"), func(r *Route) {
		r.Fulfill(FulfillOptions{ContentType: "text/html", Body: html})
	})
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(name + ".want")
	if err != nil {
		t.Fatal(err)
	}
	wants := strings.Split(strings.TrimSuffix(string(want), "\n"), "\n")
	if len(wants) != len(cases) {
		t.Fatalf("%d results for %d cases", len(wants), len(cases))
	}
	for i, cs := range cases {
		var name string
		if err := json.Unmarshal(cs[0], &name); err != nil {
			t.Fatal(err)
		}
		p, err := c.NewPage()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Goto(ctx, "https://x.test/", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		if first != "" {
			if _, err := p.Evaluate(ctx, first, nil); err != nil {
				t.Fatal(err)
			}
		}
		k := p.Keyboard()
		for _, raw := range cs[1:] {
			var step []string
			if err := json.Unmarshal(raw, &step); err != nil {
				t.Fatal(err)
			}
			switch op, args := step[0], step[1:]; op {
			case "js":
				_, err = p.Evaluate(ctx, "src => (0, eval)(src)", args[0])
			case "type":
				err = k.Type(ctx, args[0])
			case "press":
				for _, key := range args {
					if err = k.Press(ctx, key); err != nil {
						break
					}
				}
			case "hold":
				err = k.Down(ctx, args[0])
			case "release":
				err = k.Up(ctx, args[0])
			case "up":
				err = p.Mouse().Up(ctx, MouseOptions{ClickCount: stepCount(args, 0)})
			case "click", "down", "move":
				var raw json.RawMessage
				var at [2]float64
				if raw, err = p.Evaluate(ctx, clickPoint, args[:3]); err == nil {
					if err = json.Unmarshal(raw, &at); err == nil {
						n := MouseOptions{ClickCount: stepCount(args, 3)}
						switch op {
						case "click":
							err = p.Mouse().Click(ctx, at[0], at[1], n)
						case "move":
							err = p.Mouse().Move(ctx, at[0], at[1])
						default:
							if err = p.Mouse().Move(ctx, at[0], at[1]); err == nil {
								err = p.Mouse().Down(ctx, n)
							}
						}
					}
				}
			}
			if err != nil {
				t.Fatalf("%s: %v: %v", name, step, err)
			}
		}
		got := name + ": " + strings.ReplaceAll(evalString(t, p, "() => dump()", nil), "\n", `\n`)
		p.Close()
		_, known := differs[name]
		switch {
		case got != wants[i] && !known:
			t.Errorf("got  %s\nwant %s", got, wants[i])
		case got == wants[i] && known:
			t.Errorf("%s: as Chrome has it, no longer to be in the known differences", name)
		}
	}
}
