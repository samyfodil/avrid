package browser

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// buildLocator is the locator chain describes, as testdata/locators'
// locators.json has them: [method, args...] for each call, in
// Playwright's names, a string /like this/i a regular expression.
func buildLocator(t *testing.T, p *Page, chain []json.RawMessage) *Locator {
	t.Helper()
	l := p.root()
	for _, raw := range chain {
		var call []json.RawMessage
		if err := json.Unmarshal(raw, &call); err != nil {
			t.Fatal(err)
		}
		var m string
		json.Unmarshal(call[0], &m)
		str := func(i int) string {
			var s string
			if err := json.Unmarshal(call[i], &s); err != nil {
				t.Fatalf("%s: argument %d: %v", raw, i, err)
			}
			return s
		}
		var opt struct {
			Exact, IncludeHidden bool
			Name                 *string
			Checked, Pressed     *bool
			Disabled, Expanded   *bool
			Selected, Visible    *bool
			Level                int
			HasText, HasNotText  *string
			Has, HasNot          []json.RawMessage
		}
		if len(call) > 2 {
			if err := json.Unmarshal(call[2], &opt); err != nil {
				t.Fatal(err)
			}
		}
		if (m == "filter") && len(call) > 1 {
			if err := json.Unmarshal(call[1], &opt); err != nil {
				t.Fatal(err)
			}
		}
		match := func(s string, exact bool) Match {
			if len(s) > 1 && s[0] == '/' {
				end := strings.LastIndexByte(s, '/')
				re, err := jsRegexp(s[1:end], s[end+1:])
				if err != nil {
					t.Fatal(err)
				}
				return Regexp(re)
			}
			if exact {
				return Exact(s)
			}
			return Contains(s)
		}
		switch m {
		case "locator":
			l = l.Locator(str(1))
		case "getByText":
			l = l.GetByText(match(str(1), opt.Exact))
		case "getByLabel":
			l = l.GetByLabel(match(str(1), opt.Exact))
		case "getByPlaceholder":
			l = l.GetByPlaceholder(match(str(1), opt.Exact))
		case "getByAltText":
			l = l.GetByAltText(match(str(1), opt.Exact))
		case "getByTitle":
			l = l.GetByTitle(match(str(1), opt.Exact))
		case "getByTestId":
			l = l.GetByTestID(str(1))
		case "getByRole":
			ro := RoleOptions{Checked: opt.Checked, Pressed: opt.Pressed, Disabled: opt.Disabled, Expanded: opt.Expanded,
				Selected: opt.Selected, Level: opt.Level, IncludeHidden: opt.IncludeHidden}
			if opt.Name != nil {
				ro.Name = match(*opt.Name, opt.Exact)
			}
			l = l.GetByRole(str(1), ro)
		case "nth":
			var n int
			json.Unmarshal(call[1], &n)
			l = l.Nth(n)
		case "first":
			l = l.First()
		case "last":
			l = l.Last()
		case "filter":
			fo := FilterOptions{Visible: opt.Visible}
			if opt.HasText != nil {
				fo.HasText = match(*opt.HasText, false)
			}
			if opt.HasNotText != nil {
				fo.HasNotText = match(*opt.HasNotText, false)
			}
			if opt.Has != nil {
				fo.Has = buildLocator(t, p, opt.Has)
			}
			if opt.HasNot != nil {
				fo.HasNot = buildLocator(t, p, opt.HasNot)
			}
			l = l.Filter(fo)
		default:
			t.Fatalf("no locator method %q", m)
		}
	}
	return l
}

// ids is the id of each element l finds, or its tag for one without.
func ids(t *testing.T, l *Locator) string {
	t.Helper()
	v, err := l.EvaluateAll(context.Background(), "els => els.map(e => e.id || e.localName).join(' ')", nil)
	if err != nil {
		t.Fatalf("%s: %v", l, err)
	}
	var s string
	if err := json.Unmarshal(v, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// wantLines are the lines of a .want file of testdata/locators: a
// locator chain as JSON, then " => " and the ids of what Chrome's
// Playwright found.
func wantLines(t *testing.T, path string) [][2]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out [][2]string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if chain, found, ok := strings.Cut(sc.Text(), " => "); ok {
			out = append(out, [2]string{chain, found})
		} else if chain, ok := strings.CutSuffix(sc.Text(), " =>"); ok {
			out = append(out, [2]string{chain, ""})
		}
	}
	return out
}

// TestLocators runs the locators of testdata/locators/main and more on
// their pages, checking what each finds, and in what order, against what
// Playwright 1.58 finds in Chrome 143 (locators.want).
func TestLocators(t *testing.T) {
	for _, set := range []string{"main", "more"} {
		t.Run(set, func(t *testing.T) {
			dir := filepath.Join("testdata", "locators", set)
			src, err := os.ReadFile(filepath.Join(dir, "page.html"))
			if err != nil {
				t.Fatal(err)
			}
			p, srv := newAutomated(t, ContextOptions{Width: 800, Height: 600}, map[string]string{"/": string(src)})
			if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
				t.Fatal(err)
			}
			for _, w := range wantLines(t, filepath.Join(dir, "locators.want")) {
				var chain []json.RawMessage
				if err := json.Unmarshal([]byte(w[0]), &chain); err != nil {
					t.Fatal(err)
				}
				if got := ids(t, buildLocator(t, p, chain)); got != w[1] {
					t.Errorf("%s finds %q, want %q", w[0], got, w[1])
				}
			}
		})
	}
}

// ariaRoles are the roles TestLocatorRoles looks for, as the oracle
// looked for them.
var ariaRoles = strings.Fields(`alert alertdialog application article banner blockquote button caption cell checkbox
code columnheader combobox complementary contentinfo definition deletion dialog directory document emphasis
feed figure form generic grid gridcell group heading img insertion link list listbox listitem log main mark
marquee math meter menu menubar menuitem menuitemcheckbox menuitemradio navigation none note option
paragraph presentation progressbar radio radiogroup region row rowgroup rowheader scrollbar search searchbox
separator slider spinbutton status strong subscript superscript switch tab table tablist tabpanel term
textbox time timer toolbar tooltip tree treegrid treeitem`)

// TestLocatorRoles checks the role GetByRole finds each element of
// testdata/locators/roles by, hidden ones included, and how GetByText and
// GetByLabel treat shadow hosts and the sources of a label, against
// Playwright 1.58 in Chrome 143 (roles.want: an id and its roles, or a
// locator and what it finds).
func TestLocatorRoles(t *testing.T) {
	dir := filepath.Join("testdata", "locators", "roles")
	src, err := os.ReadFile(filepath.Join(dir, "page.html"))
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 800, Height: 600}, map[string]string{"/": string(src)})
	if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	roles := map[string][]string{}
	for _, r := range ariaRoles {
		for _, id := range strings.Fields(ids(t, p.GetByRole(r, RoleOptions{IncludeHidden: true}))) {
			roles[id] = append(roles[id], r)
		}
	}
	want, err := os.ReadFile(filepath.Join(dir, "roles.want"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(want)), "\n") {
		if strings.HasPrefix(line, "[") {
			continue
		}
		id, w, _ := strings.Cut(line, " ")
		got := strings.Join(roles[id], ",")
		if got == "" {
			got = "-"
		}
		if got != w {
			t.Errorf("#%s: role %s, want %s", id, got, w)
		}
	}
	for _, w := range wantLines(t, filepath.Join(dir, "roles.want")) {
		var chain []json.RawMessage
		if err := json.Unmarshal([]byte("["+w[0]+"]"), &chain); err != nil {
			t.Fatal(err)
		}
		if got := ids(t, buildLocator(t, p, chain)); got != w[1] {
			t.Errorf("%s finds %q, want %q", w[0], got, w[1])
		}
	}
}

// TestLocatorSelectors checks selectors Locator refuses, XPath that is
// not XPath, names a namespace or selects no nodes among them.
func TestLocatorSelectors(t *testing.T) {
	p, srv := newAutomated(t, ContextOptions{}, map[string]string{"/": `<p id=a>a`})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, sel := range []string{"//p[", "xpath=//x:p", "xpath=count(//p)", "nope=x", "nth=x", "p >>", "> p", "p >", "visible=maybe"} {
		if _, err := p.Locator(sel).Count(ctx); err == nil {
			t.Errorf("%q: no error", sel)
		}
	}
	if n, err := p.Locator("p").Locator("#a, :scope").Count(ctx); err != nil || n != 0 {
		t.Errorf("a scope that finds itself: %d %v", n, err)
	}
	if _, err := p.GetByText(Regexp(regexp.MustCompile("a"))).Count(ctx); err != nil {
		t.Error(err)
	}
	err := p.Locator("p:nth-child(").Click(ctx)
	if err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a bad selector: %v", err)
	}
}

// TestLocatorCalls checks what Locator's calls give on
// testdata/locators/calls/page.html against what Playwright 1.58's give
// in Chrome 143, the values below.
func TestLocatorCalls(t *testing.T) {
	src, err := os.ReadFile("testdata/locators/calls/page.html")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 800, Height: 600, ActionTimeout: 3 * time.Second}, map[string]string{"/": string(src)})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	L := p.Locator
	failed := func(err error) string {
		if errors.Is(err, ErrStrict) {
			return "strict"
		}
		return "error"
	}
	box := func(sel string) string {
		b, ok, err := L(sel).BoundingBox(ctx)
		switch {
		case err != nil:
			return failed(err)
		case !ok:
			return "null"
		}
		return fmt.Sprintf("%g %g %g %g", b.X, b.Y, b.Width, b.Height)
	}
	str := func(s string, err error) string {
		if err != nil {
			return failed(err)
		}
		return s
	}
	attr := func(s string, ok bool, err error) string {
		if !ok && err == nil {
			return "null"
		}
		return str(s, err)
	}
	boolean := func(v bool, err error) string { return str(strconv.FormatBool(v), err) }
	count := func(n int, err error) string { return str(strconv.Itoa(n), err) }
	done := func(err error) string { return str("ok", err) }
	eval := func(v json.RawMessage, err error) string { return str(string(v), err) }
	for i, c := range []struct{ got, want string }{
		{box("#b"), "10 20 100 30"},
		{box("#h"), "null"},
		{box("#e"), "0 294 0 0"},
		{attr(L("#b").Attribute(ctx, "data-x")), "1"},
		{attr(L("#b").Attribute(ctx, "nope")), "null"},
		{str(L("#t").InputValue(ctx)), "hi"},
		{str(L("#ta").InputValue(ctx)), "a\nb"},
		{str(L("#s").InputValue(ctx)), "b"},
		{str(L("#sn").InputValue(ctx)), ""},
		{str(L("#b").InputValue(ctx)), "error"},
		{str(L("#ce").InputValue(ctx)), "error"},
		{str(L("#b").TextContent(ctx)), "Go now"},
		{str(L("#b").InnerHTML(ctx)), "Go <b>now</b>"},
		{str(L("#b").Text(ctx)), "Go now"},
		{boolean(L("#c").IsChecked(ctx)), "true"},
		{boolean(L("#r").IsChecked(ctx)), "false"},
		{boolean(L("#ac").IsChecked(ctx)), "true"},
		{boolean(L("#am").IsChecked(ctx)), "false"},
		{boolean(L("#b").IsChecked(ctx)), "error"},
		{boolean(L("#t").IsEditable(ctx)), "true"},
		{boolean(L("#ro").IsEditable(ctx)), "false"},
		{boolean(L("#d").IsEditable(ctx)), "error"},
		{boolean(L("#ce").IsEditable(ctx)), "true"},
		{boolean(L("#art").IsEditable(ctx)), "false"},
		{boolean(L("#b").IsEditable(ctx)), "error"},
		{boolean(L("#s").IsEditable(ctx)), "true"},
		{boolean(L("#art2").IsEditable(ctx)), "true"},
		{boolean(L("#rt").IsEditable(ctx)), "true"},
		{boolean(L("#sr").IsEditable(ctx)), "false"},
		{boolean(L("#dro").IsEditable(ctx)), "false"},
		{boolean(L("#b").IsEnabled(ctx)), "true"},
		{boolean(L("#d").IsEnabled(ctx)), "false"},
		{boolean(L("#t").IsEnabled(ctx)), "true"},
		{boolean(L("#ce").IsEnabled(ctx)), "true"},
		{boolean(L("#b").IsVisible(ctx)), "true"},
		{boolean(L("#h").IsVisible(ctx)), "false"},
		{boolean(L("#vh").IsVisible(ctx)), "false"},
		{boolean(L("#z").IsVisible(ctx)), "false"},
		{boolean(L("#e").IsVisible(ctx)), "false"},
		{boolean(L("#none").IsVisible(ctx)), "false"},
		{boolean(L("#far").IsVisible(ctx)), "true"},
		{boolean(L(".two").IsVisible(ctx)), "strict"},
		{boolean(L("#none").IsHidden(ctx)), "true"},
		{count(L(".two").Count(ctx)), "2"},
		{count(L("#none").Count(ctx)), "0"},
		{done(L(".two").Click(ctx)), "strict"},
		{done(p.GetByRole("button", RoleOptions{Name: Contains("Go")}).Click(ctx)), "ok"},
		{str(L("#log").TextContent(ctx)), "click;"},
		{eval(L("#b").Evaluate(ctx, "(e, a) => e.id + a", "x")), `"bx"`},
		{eval(L("#b").Evaluate(ctx, "1+1", nil)), "2"},
		{eval(L(".two").EvaluateAll(ctx, "(es, a) => es.map(e => e.textContent + a)", "!")), `["one!","two!"]`},
		{eval(L("#none").EvaluateAll(ctx, "es => es.length", nil)), "0"},
		{eval(L(".two").Evaluate(ctx, "e => e.id", nil)), "strict"},
		{done(L("#h").WaitFor(ctx, Hidden)), "ok"},
		{done(L("#none").WaitFor(ctx, Detached)), "ok"},
		{done(L(".two").WaitFor(ctx, Visible)), "strict"},
		{done(L("#t").Focus(ctx)), "ok"},
		{eval(p.Evaluate(ctx, "document.activeElement.id", nil)), `"t"`},
		{done(L("#far").ScrollIntoView(ctx)), "ok"},
		{eval(p.Evaluate(ctx, "scrollY", nil)), "1711"},
		{box("#far"), "0 289 36 21"},
	} {
		if c.got != c.want {
			t.Errorf("%d: %q, want %q", i, c.got, c.want)
		}
	}
	short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	if err := L("#h").WaitFor(short, Visible); err == nil {
		t.Error("#h came to be visible")
	}
	if _, err := p.Evaluate(ctx, "setTimeout(() => document.body.append(Object.assign(document.createElement('i'), {id: 'late', textContent: 'late'})), 100)", nil); err != nil {
		t.Fatal(err)
	}
	if err := L("#late").WaitFor(ctx, Visible); err != nil {
		t.Errorf("an element added later: %v", err)
	}
}
