package page

import (
	"strings"
	"testing"
)

// TestUserValidity replays what a user does to a form's controls and
// checks which match :user-invalid (I) or :user-valid (V), and the change
// events they fire, against what Chrome 143 does with the same input.
func TestUserValidity(t *testing.T) {
	p := openLive(t, `<style>body{margin:0;font:16px sans-serif} input,select,textarea,button{display:block;width:200px;height:20px;margin:0}</style>
<form id=f><input id=t required><input id=t2 required><input id=c type=checkbox required><input id=r1 type=radio name=g required><input id=r2 type=radio name=g>
<textarea id=ta required></textarea><input id=n type=number min=5><input id=v value=x required><button id=b type=button>b</button></form>
<form id=g><input id=gt required></form>`)
	state := func(ids ...string) string {
		var b strings.Builder
		for _, id := range ids {
			e := p.ElementByID(id)
			inv, _ := e.Matches(":user-invalid")
			val, _ := e.Matches(":user-valid")
			switch {
			case inv:
				b.WriteByte('I')
			case val:
				b.WriteByte('V')
			default:
				b.WriteByte('-')
			}
		}
		return b.String()
	}
	var log []string
	for _, id := range []string{"t", "ta", "c"} {
		for _, ty := range []string{"change", "blur"} {
			p.ElementByID(id).AddEventListener(ty, func(*Event) { log = append(log, id+":"+ty) }, ListenerOptions{})
		}
	}
	take := func() string {
		s := strings.Join(log, ",")
		log = log[:0]
		return s
	}
	click := func(id string) {
		x, y, w, h, ok := p.ElementByID(id).Bounds()
		if !ok {
			t.Fatalf("no box for #%s", id)
		}
		p.Click(x+w/2, y+h/2, Mods{})
	}
	check := func(step, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s: got %q, want %q", step, got, want)
		}
	}

	check("init", state("t", "t2", "c", "r1", "r2", "ta", "n", "v", "gt"), "---------")
	click("t")
	p.Type("a")
	p.KeyDown("Backspace", "Backspace", Mods{})
	check("typed and deleted, focused", state("t"), "-")
	p.KeyDown("Tab", "Tab", Mods{})
	check("blurred", state("t", "t2"), "I-")
	check("blurred events", take(), "t:blur")
	p.KeyDown("Tab", "Tab", Mods{})
	check("focused and blurred unedited", state("t2"), "-")
	click("c")
	check("checked", state("c"), "V")
	click("c")
	check("unchecked", state("c"), "I")
	check("checkbox events", take(), "c:change,c:change")
	click("r2")
	check("radio", state("r1", "r2"), "--")
	check("radio events", take(), "c:blur")
	click("ta")
	p.Type("x")
	check("text area typed", state("ta"), "-")
	click("b")
	check("text area blurred", state("ta"), "V")
	check("text area events", take(), "ta:change,ta:blur")
	click("n")
	p.Type("3")
	click("b")
	check("number underflow", state("n"), "I")
	p.ElementByID("v").SetValue("")
	check("script emptied", state("v"), "-")

	click("t")
	p.Type("c")
	p.KeyDown("Backspace", "Backspace", Mods{})
	click("b")
	check("typed and undone", take(), "t:blur")
	click("t")
	p.Type("d")
	p.ElementByID("t").SetValue("zz")
	click("b")
	check("typed then set by script", take(), "t:change,t:blur")

	p.ElementByID("f").Reset()
	check("after reset", state("t", "c", "ta", "n"), "----")
	g := p.ElementByID("g")
	g.AddEventListener("submit", func(e *Event) { e.PreventDefault() }, ListenerOptions{})
	gt := p.ElementByID("gt")
	gt.SetValue("y")
	g.Submit(Node{}, true)
	check("after requestSubmit", state("gt"), "V")
	gt.SetValue("")
	check("emptied after requestSubmit", state("gt"), "I")
	g.Reset()
	check("reset after requestSubmit", state("gt"), "-")
	c := p.ElementByID("t").Clone(false)
	p.Body().AppendChild(c)
	if inv, _ := c.Matches(":user-invalid"); inv {
		t.Error("a clone matches :user-invalid")
	}
}
