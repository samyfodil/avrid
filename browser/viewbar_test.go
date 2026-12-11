package browser

import (
	"context"
	"os"
	"testing"
)

// TestViewportOverflowChrome checks what the viewport scrolls across
// against Chrome 143, run with its scroll bars shown: the root's
// clientWidth, clientHeight, scrollWidth and scrollHeight for content
// reaching past its right edge, which takes in the boxes and lines laid
// out, moved by their offsets and transforms, but not empty ones, those a
// box clips, fixed ones, margins, outlines or shadows; and the viewport
// drawn with its horizontal bar, both bars and their corner, and none
// where overflow-x hides it, the page rastered in tiles as wide as what it
// scrolls. The ends of the bars' thumbs are up to 3 levels off, as those
// of scroll containers' are.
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
	} {
		p, srv := newAutomated(t, ContextOptions{Width: 420, Height: 280}, map[string]string{"/": style + c.body})
		if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		if got := evalString(t, p, size, nil); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
	bars := []nearBox{{[4]int{0, 265, 420, 280}, 3}, {[4]int{405, 0, 420, 280}, 3}}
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
			if d := nearShotBy(t, p, "testdata/viewbar/"+name+".png", bars); d != "" {
				t.Error(d)
			}
		})
	}
}
