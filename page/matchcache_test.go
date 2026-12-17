package page

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"testing"
	"time"
)

const matchCachePage = `<!DOCTYPE html><style>
body{margin:4px;font:12px sans-serif}
div{width:40px;height:8px;background:#ccc;margin:1px}
.a{background:red} .b{width:60px}
div:hover{background:blue}
div:nth-child(3n){height:12px}
div:first-child+div{background:green}
div~.a{outline:1px solid black}
div:empty{border-left:3px solid purple}
section:has(.b){padding-left:10px}
section:focus-within{background:yellow}
[data-x="1"]{width:90px}
div::before{content:attr(data-x);font-size:8px}
.anim{animation:w 1s infinite alternate}
@keyframes w{from{width:10px}to{width:100px}}
input:focus{outline:2px solid red}
button:default{background:orange} input:checked+span{color:green} input:placeholder-shown{width:30px}
:not(.a)>span{color:red}
</style><body><form><button id=b0>b</button><button id=b1>c</button><input id=i1 type=checkbox checked><span>d</span></form><section id=s0><div id=d0>x</div><div id=d1></div><div id=d2 class=anim></div><input id=i0 placeholder=p><span>c</span></section><section id=s1><div id=d3></div><div id=d4><span>t</span></div></section>`

// TestMatchCachePixels changes two copies of a page alike, one styling
// with the rules its elements matched last and the styles it made kept and
// the other matching, styling and laying out afresh each time, whatever
// changed, and checks that every render paints them alike.
func TestMatchCachePixels(t *testing.T) {
	pa, pb := openLive(t, matchCachePage), openLive(t, matchCachePage)
	r := rand.New(rand.NewPCG(11, 12))
	ids := []string{"d0", "d1", "d2", "d3", "d4"}
	next := 5
	now := time.Duration(0)
	for step := range 400 {
		id := ids[r.IntN(len(ids))]
		var op string
		do := func(p *Page) {
			n := p.ElementByID(id)
			switch k := r.IntN(12); k {
			case 0:
				op = "class"
				n.SetClass([]string{"a", "b"}[step%2], step%3 != 0)
			case 1:
				op = "data-x"
				if step%3 == 0 {
					n.RemoveAttr("data-x")
				} else {
					n.SetAttr("data-x", fmt.Sprint(step%2))
				}
			case 2:
				op = "append"
				d, err := p.CreateElement("div")
				if err != nil {
					t.Fatal(err)
				}
				d.SetAttr("id", fmt.Sprint("d", next))
				p.ElementByID([]string{"s0", "s1"}[step%2]).AppendChild(d)
			case 3:
				op = "remove"
				if len(ids) > 2 {
					n.Remove()
				}
			case 4:
				op = "text"
				n.SetText([]string{"", "y"}[step%2])
			case 5:
				op = "hover"
				p.MouseMove(float64(step%60), float64(step*7%120), Mods{})
			case 6:
				op = "focus"
				if step%2 == 0 {
					p.ElementByID("i0").Focus()
				} else {
					p.MouseDown(250, 150, 0, 1, Mods{})
					p.MouseUp(250, 150, 0, Mods{})
				}
			case 7:
				op = "time"
				p.SetTime(now + 70*time.Millisecond)
			case 8:
				op = "innerHTML"
				if err := n.SetInnerHTML([]string{`<div class=b>h</div><span>s</span>`, ``}[step%2]); err != nil {
					t.Fatal(err)
				}
			case 9:
				op = "sheet"
				st, err := p.CreateElement("style")
				if err != nil {
					t.Fatal(err)
				}
				texts := []string{`.a{height:5px}`, `#` + id + `{width:20px}`, `div{border-top:1px solid}`, `[data-x]{background:teal}`,
					`section>.b{margin-left:3px}`, `span{font-size:15px}`, `*{color:navy}`, `@layer l{div{height:3px}}`,
					`.b:has(span){width:70px}`, `div+div::after{content:"z"}`, `:root{font-size:14px}`, `#s1>*{width:25px}`,
					`.b *{color:olive}`, `section :not(div){font-weight:bold}`}
				st.SetText(texts[step%len(texts)])
				if h := p.Head(); step%3 == 0 {
					h.InsertBefore(st, h.FirstChild())
				} else {
					h.AppendChild(st)
				}
			case 10:
				op = "type"
				b := p.ElementByID([]string{"b0", "b1", "i0", "i1"}[step%4])
				b.SetAttr("type", []string{"button", "submit", "checkbox", "text"}[step/4%4])
			default:
				op = "none"
			}
		}
		seed := r.Uint64()
		r = rand.New(rand.NewPCG(seed, 1))
		do(pa)
		r = rand.New(rand.NewPCG(seed, 1))
		do(pb)
		switch op {
		case "append":
			ids = append(ids, fmt.Sprint("d", next))
			next++
		case "remove":
			if len(ids) > 2 {
				for i, v := range ids {
					if v == id {
						ids = append(ids[:i], ids[i+1:]...)
						break
					}
				}
			}
		case "time":
			now += 70 * time.Millisecond
		}
		pb.matches.Reset()
		pb.changed()
		pb.forgetStyles()
		if err := pa.Render(); err != nil {
			t.Fatal(err)
		}
		if err := pb.Render(); err != nil {
			t.Fatal(err)
		}
		if a, b := pa.Image(), pb.Image(); !bytes.Equal(a.Pix, b.Pix) {
			t.Fatalf("step %d (%s on %s): the page styled with its matches kept paints otherwise", step, op, id)
		}
	}
}

// TestMatchCacheUniversalAdded checks that a sheet added with rules whose
// subjects name no id, class, attribute or tag restyles the elements they
// match, the document element for :root and those under an element their
// ancestor compounds name for others.
func TestMatchCacheUniversalAdded(t *testing.T) {
	p := openLive(t, `<!DOCTYPE html><style>p{color:black}</style><div class=box><p id=in>a</p><div><p id=deep>c</p></div></div><p id=out>b</p>`)
	if c := p.ElementByID("in").ComputedStyle("color"); c != "rgb(0, 0, 0)" {
		t.Fatalf("color %s before", c)
	}
	st, err := p.CreateElement("style")
	if err != nil {
		t.Fatal(err)
	}
	st.SetText(`.box>*{color:red} .box div *{color:blue} :root{background-color:green}`)
	p.Head().AppendChild(st)
	for id, want := range map[string]string{"in": "rgb(255, 0, 0)", "deep": "rgb(0, 0, 255)", "out": "rgb(0, 0, 0)"} {
		if c := p.ElementByID(id).ComputedStyle("color"); c != want {
			t.Errorf("#%s color %s, want %s", id, c, want)
		}
	}
	if c := p.DocumentElement().ComputedStyle("background-color"); c != "rgb(0, 128, 0)" {
		t.Errorf("root background %s, want green", c)
	}
}

// TestMatchCacheDefaultButton checks that the rules a form's buttons
// matched are matched again when one before stops being a submit button,
// which makes the next its form's default, and when one comes first.
func TestMatchCacheDefaultButton(t *testing.T) {
	p := openLive(t, `<!DOCTYPE html><style>button:default{background:orange} [type=submit]{color:red}</style><form><span id=s></span><button id=b0>a</button><button id=b1>b</button></form>`)
	b1 := p.ElementByID("b1")
	if c := b1.ComputedStyle("background-color"); c == "rgb(255, 165, 0)" {
		t.Fatalf("second button styled as the default first")
	}
	p.ElementByID("b0").SetAttr("type", "button")
	if c := b1.ComputedStyle("background-color"); c != "rgb(255, 165, 0)" {
		t.Errorf("second button's background %s once the first is no submit button, want orange", c)
	}
	b, _ := p.CreateElement("button")
	p.ElementByID("s").AppendChild(b)
	if c := b1.ComputedStyle("background-color"); c == "rgb(255, 165, 0)" {
		t.Errorf("second button styled as the default once a submit button came first")
	}
}
