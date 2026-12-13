package browser

import (
	"context"
	"os"
	"runtime"
	"testing"
)

// TestViewportOverflowChrome checks what the viewport scrolls across
// against Chrome 143, run with its scroll bars shown: the root's
// clientWidth, clientHeight, scrollWidth and scrollHeight for content
// reaching past its right edge, or its left one in a right-to-left
// viewport, which takes in the boxes and lines laid out, moved by their
// offsets and transforms, but not empty ones, those a box clips, fixed
// ones, margins, outlines or shadows, and content reaching below what a
// later box's negative margin pulls back or that transforms move down,
// which the body's scrollHeight takes in too; and the viewport
// drawn with its horizontal bar, both bars and their corner, and none
// where overflow-x hides it, the page rastered in tiles as wide as what it
// scrolls.
func TestViewportOverflowChrome(t *testing.T) {
	const style = `<!doctype html><style>body{margin:0;font:16px sans-serif}</style>`
	const size = `() => [document.documentElement.clientWidth, document.documentElement.clientHeight, document.documentElement.scrollWidth, document.documentElement.scrollHeight].join(' ')`
	box := `height:20px;background:#ccc`
	for _, c := range []struct{ name, body, want string }{
		{"empty", `<div style="width:600px;height:0"></div>`, "420 280 420 280"},
		{"empty among", `<div style="width:600px;height:0"></div><div style="height:20px"></div>`, "420 280 420 280"},
		{"bordered", `<div style="width:600px;height:0;border-top:1px solid"></div>`, "420 265 600 265"},
		{"in empty", `<div style="height:0"><div style="width:600px;height:10px"></div></div>`, "420 265 600 265"},
		{"margin", `<div style="margin-left:500px;width:50px;` + box + `"></div>`, "420 265 550 265"},
		{"absolute", `<div style="position:absolute;left:500px;top:10px;width:50px;` + box + `"></div>`, "420 265 550 265"},
		{"moved", `<div style="width:100px;` + box + `;transform:translateX(400px)"></div>`, "420 265 500 265"},
		{"moved back", `<div style="width:600px;` + box + `;transform:translateX(-180px)"></div>`, "420 280 420 280"},
		{"scaled", `<div style="width:500px;` + box + `;transform:scale(0.5)"></div>`, "420 280 420 280"},
		{"clipped", `<div style="overflow:hidden;width:200px"><div style="width:600px;` + box + `"></div></div>`, "420 280 420 280"},
		{"clipped wide", `<div style="overflow:hidden;width:420px"><div style="width:600px;` + box + `"></div></div>`, "420 280 420 280"},
		{"fixed", `<div style="position:fixed;left:500px;top:10px;width:50px;` + box + `"></div>`, "420 280 420 280"},
		{"text", `<div>aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa</div>`, "420 265 756 265"},
		{"padding", `<div style="width:300px;padding-right:200px;` + box + `"></div>`, "420 265 500 265"},
		{"rounded down", `<div style="width:500.4px;` + box + `"></div>`, "420 265 500 265"},
		{"rounded up", `<div style="width:500.6px;` + box + `"></div>`, "420 265 501 265"},
		{"float", `<div style="float:left;margin-left:450px;width:50px;` + box + `"></div>`, "420 265 500 265"},
		{"outline", `<div style="width:100px;height:20px;outline:200px solid #ccc;box-shadow:400px 0 #000"></div>`, "420 280 420 280"},
		{"flex", `<div style="display:flex"><div style="flex:none;width:600px;` + box + `"></div></div>`, "420 265 600 265"},
		{"right margin", `<div style="width:300px;margin-right:300px;` + box + `"></div><div style="width:430px;` + box + `"></div>`, "420 265 430 265"},
		{"relative", `<div style="position:relative;left:300px;width:200px;` + box + `"></div>`, "420 265 500 265"},
		{"image", `<img style="width:500px;height:20px;display:block" src="data:image/gif;base64,R0lGODlhAQABAIAAAP///wAAACH5BAEAAAAALAAAAAABAAEAAAICRAEAOw==">`, "420 265 500 265"},
		{"svg", `<svg width=500 height=20 style="display:block"></svg>`, "420 265 500 265"},
		{"left", `<div style="margin-left:-100px;width:300px;` + box + `"></div><div style="position:absolute;left:-50px;top:150px;width:100px;` + box + `"></div>`, "420 280 420 280"},
		{"both", `<div style="width:410px;height:500px"></div>`, "405 265 410 500"},
		{"across", `<div style="width:600px;height:260px"></div>`, "420 265 600 265"},
		{"hidden", `<style>html{overflow-x:hidden}</style><div style="width:600px;` + box + `"></div>`, "420 280 600 280"},
		{"body hidden", `<style>body{overflow-x:hidden}</style><div style="width:600px;` + box + `"></div>`, "420 280 600 280"},
		{"ltr body", `<html dir=rtl><body dir=ltr><div style="width:600px;` + box + `"></div>`, "420 265 600 265"},
		{"rtl", `<html dir=rtl><div style="width:600px;` + box + `"></div>`, "420 265 600 265"},
		{"rtl body", `<body dir=rtl><div style="width:600px;` + box + `"></div>`, "420 265 600 265"},
		{"rtl reach", `<html dir=rtl><div style="width:300px;margin-left:-200px;height:100px"></div><div style="position:absolute;left:-90px;top:120px;width:20px;height:20px;transform:translateX(-30px)"></div><div style="position:absolute;right:-300px;top:150px;width:20px;height:20px"></div>`, "420 265 540 265"},
		{"pulled back", `<div style="height:600px;width:50px;background:#c33"></div><div style="height:20px;width:40px;background:#fa0;margin-top:-600px"></div>`, "405 280 405 600"},
		{"pulled back in", `<div style="height:100px"><div style="height:600px;width:50px;background:#c33"></div><div style="height:20px;margin-top:-600px;background:#fa0;width:40px"></div></div>`, "405 280 405 600"},
		{"pulled back clipped", `<div style="overflow:hidden;height:100px"><div style="height:600px;width:50px;background:#c33"></div><div style="height:20px;margin-top:-600px;background:#fa0;width:40px"></div></div>`, "420 280 420 280"},
		{"moved down", `<div style="transform:translateY(500px);height:100px;width:50px;background:#c33"></div>`, "405 280 405 600"},
		{"moved down a fraction", `<div style="transform:translateY(300.5px);height:100px;width:50px;background:#c33"></div>`, "405 280 405 401"},
		{"turned", `<div style="transform:rotate(90deg);height:100px;width:600px;background:#c33"></div>`, "405 280 405 350"},
		{"moved up", `<div style="transform:translateY(-50px);height:100px;width:50px;background:#c33"></div><div style="height:600px;margin-top:-600px"></div>`, "420 280 420 280"},
	} {
		p, srv := newAutomated(t, ContextOptions{Width: 420, Height: 280}, map[string]string{"/": style + c.body})
		if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		if got := evalString(t, p, size, nil); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
	for _, c := range []struct{ name, body, want string }{
		{"moved down a fraction", `<div style="transform:translateY(300.5px);height:100px;width:50px;background:#c33"></div>`, "401"},
		{"turned", `<div style="transform:rotate(90deg);height:100px;width:600px;background:#c33"></div>`, "350"},
	} {
		p, srv := newAutomated(t, ContextOptions{Width: 420, Height: 280}, map[string]string{"/": style + c.body})
		if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		if got := evalString(t, p, `() => String(document.body.scrollHeight)`, nil); got != c.want {
			t.Errorf("%s: body scrollHeight %s, want %s", c.name, got, c.want)
		}
	}
	for _, name := range []string{"both", "across", "hidden"} {
		t.Run(name, func(t *testing.T) {
			page, err := os.ReadFile("testdata/viewbar/" + name + ".html")
			if err != nil {
				t.Fatal(err)
			}
			p, srv := newAutomated(t, ContextOptions{Width: 420, Height: 280}, map[string]string{"/": string(page)})
			if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
				t.Fatal(err)
			}
			if d := nearShotBy(t, p, "testdata/viewbar/"+name+".png", nil); d != "" {
				t.Error(d)
			}
		})
	}
}

// TestViewportScrollAcrossChrome checks the viewport scrolled across
// against Chrome 143 with its scroll bars shown: where scripts, the wheel
// (with Shift down across, but on macOS), the keys, a click, a fragment,
// scrollIntoView and dragging the bar's thumb have it, and what it shows
// there, its fixed and sticky boxes where it puts them; and a screenshot
// of the whole page, which Chrome lays out with no scroll bars to take. A
// right-to-left viewport scrolls across to the left of where it starts,
// scrollX from 0 down, the inline start of scrollIntoView at its right,
// as far as its content reaches as that changes.
func TestViewportScrollAcrossChrome(t *testing.T) {
	ctx := context.Background()
	const grid = `<!doctype html><style>body{margin:0}.g{position:absolute;left:0;top:0;width:1200px;height:800px;background:linear-gradient(90deg,#c33,#33c)}.t{position:absolute;width:80px;height:40px;background:#0a0}</style><div class=g></div>`
	const target = `<div id=t class=t style="left:1000px;top:600px"></div>`
	into := func(opts string) string {
		return grid + target + `<script>t.scrollIntoView(` + opts + `);window.zz=[scrollX,scrollY].join()</script>`
	}
	const rgrid = `<!doctype html><html dir=rtl><style>body{margin:0}.g{position:absolute;right:0;top:0;width:1200px;height:800px;background:linear-gradient(90deg,#c33,#33c)}.t{position:absolute;width:80px;height:40px;background:#0a0}</style><div class=g></div>`
	const rtarget = `<div id=t class=t style="right:1000px;top:600px"></div>`
	rinto := func(opts string) string {
		return rgrid + rtarget + `<script>t.scrollIntoView(` + opts + `);window.zz=[scrollX,scrollY].join()</script>`
	}
	at := func(x, y float64) func(*Page) error {
		return func(p *Page) error { return p.Mouse().Move(ctx, x, y) }
	}
	type step = func(*Page) error
	for _, c := range []struct {
		name, page, frag string
		steps            []step
		want, log        string
	}{
		{"wheel", grid, "", []step{at(100, 100), func(p *Page) error { return p.Mouse().Wheel(ctx, 150, 0) }}, "150 0", ""},
		{"arrow", grid, "", []step{func(p *Page) error { return p.Keyboard().Press(ctx, "ArrowRight") }}, "40 0", ""},
		{"end then arrows", grid, "", []step{
			func(p *Page) error { return p.Keyboard().Press(ctx, "End") },
			func(p *Page) error { return p.Keyboard().Press(ctx, "ArrowRight") },
			func(p *Page) error { return p.Keyboard().Press(ctx, "ArrowRight") },
			func(p *Page) error { return p.Keyboard().Press(ctx, "ArrowLeft") },
		}, "40 535", ""},
		{"click", grid + `<button id=b class=t style="left:900px;top:100px" onclick="window.zz=[scrollX,scrollY].join()">b</button>`, "",
			[]step{func(p *Page) error { return p.Locator("#b").Click(ctx) }}, "738 0", "738,0"},
		{"fragment", grid + target, "t", nil, "675 535", ""},
		{"into view", into(""), "", nil, "675 535", "675,535"},
		{"into view centered", into("{inline:'center',block:'center'}"), "", nil, "795 488", "795,488"},
		{"into view start", into("{inline:'start'}"), "", nil, "795 535", "795,535"},
		{"into view end", grid + target + `<script>scrollTo(500,0);t.scrollIntoView({inline:'end',block:'nearest'});window.zz=[scrollX,scrollY].join()</script>`, "", nil, "675 375", "675,375"},
		{"element shot", grid + `<div id=t class=t style="left:700px;top:50px;width:100px"></div>`, "", []step{func(p *Page) error {
			_, err := p.Locator("#t").Screenshot(ctx)
			return err
		}}, "548 0", ""},
		{"apis", grid + `<script>scrollTo(300,0);window.zz=[scrollX];scrollBy(-50,10);zz.push(scrollX,scrollY);scrollTo({left:5000});zz.push(scrollX);document.documentElement.scrollLeft=20;zz.push(scrollX);window.zz=zz.join()</script>`, "", nil, "20 10", "300,250,10,795,20"},
		{"scrollingElement", `<!doctype html><style>body{margin:0}</style><div style="width:600px;height:100px"></div><script>document.scrollingElement.scrollLeft=70;window.zz=[scrollX,pageXOffset,document.documentElement.scrollLeft,document.body.scrollLeft].join()</script>`, "", nil, "70 0", "70,70,70,0"},
		{"hidden", `<!doctype html><style>html{overflow-x:hidden}body{margin:0}</style><div style="width:1200px;height:200px"></div>`, "", []step{
			at(100, 100),
			func(p *Page) error { return p.Mouse().Wheel(ctx, 150, 0) },
			func(p *Page) error { return p.Keyboard().Press(ctx, "ArrowRight") },
		}, "0 0", ""},
		{"far", `<!doctype html><style>body{margin:0}</style><div style="width:300px;height:20000px"></div><div style="position:absolute;left:100000px;top:0;width:10px;height:10px"></div><script>scrollTo(500,300);window.zz=document.documentElement.scrollWidth</script>`, "", nil, "500 300", "100010"},
		{"rtl wheel", rgrid, "", []step{at(100, 100), func(p *Page) error { return p.Mouse().Wheel(ctx, -150, 0) }}, "-150 0", ""},
		{"rtl arrow", rgrid, "", []step{func(p *Page) error { return p.Keyboard().Press(ctx, "ArrowLeft") }}, "-40 0", ""},
		{"rtl end then arrows", rgrid, "", []step{
			func(p *Page) error { return p.Keyboard().Press(ctx, "End") },
			func(p *Page) error { return p.Keyboard().Press(ctx, "ArrowLeft") },
			func(p *Page) error { return p.Keyboard().Press(ctx, "ArrowLeft") },
			func(p *Page) error { return p.Keyboard().Press(ctx, "ArrowRight") },
		}, "-40 535", ""},
		{"rtl click", rgrid + `<button id=b class=t style="right:900px;top:100px" onclick="window.zz=[scrollX,scrollY].join()">b</button>`, "",
			[]step{func(p *Page) error { return p.Locator("#b").Click(ctx) }}, "-738 0", "-738,0"},
		{"rtl fragment", rgrid + rtarget, "t", nil, "-675 535", ""},
		{"rtl into view", rinto(""), "", nil, "-675 535", "-675,535"},
		{"rtl into view centered", rinto("{inline:'center',block:'center'}"), "", nil, "-795 488", "-795,488"},
		{"rtl into view start", rinto("{inline:'start'}"), "", nil, "-795 535", "-795,535"},
		{"rtl into view end", rgrid + rtarget + `<script>scrollTo(-500,0);t.scrollIntoView({inline:'end',block:'nearest'});window.zz=[scrollX,scrollY].join()</script>`, "", nil, "-675 375", "-675,375"},
		{"rtl element shot", rgrid + `<div id=t class=t style="right:700px;top:50px;width:100px"></div>`, "", []step{func(p *Page) error {
			_, err := p.Locator("#t").Screenshot(ctx)
			return err
		}}, "-548 0", ""},
		{"rtl apis", `<!doctype html><html dir=rtl><style>body{margin:0}</style><div id=w style="width:600px;height:100px"></div><script>scrollTo(-100,0);window.zz=[scrollX,document.scrollingElement.scrollLeft,w.getBoundingClientRect().left,w.offsetLeft].join();scrollTo(-1000,0);zz+=";"+[scrollX,w.getBoundingClientRect().left].join();scrollBy(50,0);zz+=";"+scrollX;scrollTo(500,0);zz+=";"+scrollX</script>`, "", nil, "0 0", "-100,-100,-80,-180;-180,0;-130;0"},
		{"rtl scrollingElement", `<!doctype html><html dir=rtl><style>body{margin:0}</style><div style="width:600px;height:100px"></div><script>document.scrollingElement.scrollLeft=-70;window.zz=[scrollX,pageXOffset,document.documentElement.scrollLeft,document.body.scrollLeft].join()</script>`, "", nil, "-70 0", "-70,-70,-70,0"},
		{"rtl reach changed", `<!doctype html><html dir=rtl><style>body{margin:0}</style><div id=a style="width:300px;height:50px"></div><script>let zz=[];a.style.width='900px';zz.push(scrollX,a.getBoundingClientRect().left,document.documentElement.scrollWidth);scrollTo(-200,0);zz.push(scrollX,a.getBoundingClientRect().left);a.style.width='500px';zz.push(scrollX,a.getBoundingClientRect().left,document.documentElement.scrollWidth);a.style.width='100px';zz.push(scrollX,a.getBoundingClientRect().left);window.zz=zz.join()</script>`, "", nil, "0 0", "0,-480,900,-200,-280,-80,0,500,0,320"},
		{"rtl element", `<!doctype html><style>body{margin:0}</style><div id=s dir=rtl style="width:200px;height:100px;overflow:auto"><div style="width:1000px;height:50px;position:relative"><div id=t style="position:absolute;right:600px;top:0;width:50px;height:20px"></div></div></div><script>t.scrollIntoView({inline:'start'});let a=s.scrollLeft;t.scrollIntoView({inline:'end'});let b=s.scrollLeft;t.scrollIntoView({inline:'center'});window.zz=[a,b,s.scrollLeft].join()</script>`, "", nil, "0 0", "-600,-450,-525"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, srv := newAutomated(t, ContextOptions{Width: 420, Height: 280}, map[string]string{"/": c.page})
			url := srv.URL + "/"
			if c.frag != "" {
				url += "#" + c.frag
			}
			if _, err := p.Goto(ctx, url, GotoOptions{}); err != nil {
				t.Fatal(err)
			}
			for _, s := range c.steps {
				if err := s(p); err != nil {
					t.Fatal(err)
				}
			}
			if got := evalString(t, p, `() => [scrollX, scrollY].join(' ')`, nil); got != c.want {
				t.Errorf("scrolled to %s, want %s", got, c.want)
			}
			if got := evalString(t, p, `() => String(window.zz ?? '')`, nil); got != c.log {
				t.Errorf("logged %s, want %s", got, c.log)
			}
		})
	}
	t.Run("shift wheel", func(t *testing.T) {
		p, srv := newAutomated(t, ContextOptions{Width: 420, Height: 280}, map[string]string{"/": grid + `<script>window.zz=[];addEventListener("wheel",e=>zz.push([e.deltaX,e.deltaY,e.shiftKey].join("/")))</script>`})
		if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		for _, s := range []step{at(100, 100),
			func(p *Page) error { return p.Keyboard().Down(ctx, "Shift") },
			func(p *Page) error { return p.Mouse().Wheel(ctx, 0, 100) },
			func(p *Page) error { return p.Mouse().Wheel(ctx, 30, 100) },
			func(p *Page) error { return p.Keyboard().Up(ctx, "Shift") },
		} {
			if err := s(p); err != nil {
				t.Fatal(err)
			}
		}
		want := "130 100"
		if runtime.GOOS == "darwin" {
			want = "30 200"
		}
		if got := evalString(t, p, `() => [scrollX, scrollY].join(' ')`, nil); got != want {
			t.Errorf("scrolled to %s, want %s", got, want)
		}
		if got := evalString(t, p, `() => zz.join()`, nil); got != "0/100/true,30/100/true" {
			t.Errorf("wheel events %s, want 0/100/true,30/100/true", got)
		}
	})
	for _, c := range []struct {
		name  string
		steps []step
		full  bool
	}{
		{"scrolled", nil, false},
		{"pinned", nil, false},
		{"dragged", []step{at(60, 273),
			func(p *Page) error { return p.Mouse().Down(ctx) },
			at(160, 273),
			func(p *Page) error { return p.Mouse().Up(ctx) },
		}, false},
		{"fullwide", nil, true},
		{"fulltall", nil, true},
		{"rtlpinned", nil, false},
		{"rtlfull", nil, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			page, err := os.ReadFile("testdata/viewbar/" + c.name + ".html")
			if err != nil {
				t.Fatal(err)
			}
			p, srv := newAutomated(t, ContextOptions{Width: 420, Height: 280}, map[string]string{"/": string(page)})
			if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
				t.Fatal(err)
			}
			for _, s := range c.steps {
				if err := s(p); err != nil {
					t.Fatal(err)
				}
			}
			want := "testdata/viewbar/" + c.name + ".png"
			if !c.full {
				if d := nearShotBy(t, p, want, nil); d != "" {
					t.Error(d)
				}
				return
			}
			got, err := p.Screenshot(ctx, ScreenshotOptions{FullPage: true})
			if err != nil {
				t.Fatal(err)
			}
			if d := nearPNG(t, got, want, nil); d != "" {
				t.Error(d)
			}
		})
	}
}

func TestDarkScrollBarsChrome(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name, page string
		hover      bool
	}{
		{"dark", "dark", false},
		{"darkhover", "dark", true},
		{"darkboxes", "darkboxes", false},
		{"darkinner", "darkinner", false},
		{"lightdark", "lightdark", false},
		{"darkbody", "darkbody", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			page, err := os.ReadFile("testdata/viewbar/" + c.page + ".html")
			if err != nil {
				t.Fatal(err)
			}
			p, srv := newAutomated(t, ContextOptions{Width: 420, Height: 280}, map[string]string{"/": string(page)})
			if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
				t.Fatal(err)
			}
			if c.hover {
				if err := p.Mouse().Move(ctx, 412, 40); err != nil {
					t.Fatal(err)
				}
			}
			if d := nearShotBy(t, p, "testdata/viewbar/"+c.name+".png", nil); d != "" {
				t.Error(d)
			}
		})
	}
}

// TestReversedScrollChrome checks flex containers that scroll from their
// bottom or right against Chrome 143, run with its scroll bars shown:
// columns reversed, rows reversed, rows wrapped in reverse, one scrolled
// partway up from its bottom and one reversed in right-to-left text, with
// their bars and thumbs where they start.
func TestReversedScrollChrome(t *testing.T) {
	page, err := os.ReadFile("testdata/viewbar/reversed.html")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 420, Height: 320}, map[string]string{"/": string(page)})
	if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if d := nearShotBy(t, p, "testdata/viewbar/reversed.png", nil); d != "" {
		t.Error(d)
	}
}
