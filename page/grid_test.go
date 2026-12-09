package page

import (
	"fmt"
	"testing"
)

// TestGridRowHeights checks the heights Chrome gives the rows of grids of
// no height given, and the accordions that open and close by them.
func TestGridRowHeights(t *testing.T) {
	const style = `<style>body{margin:0;font:16px/20px sans-serif;width:300px} p{margin:0}
.c{display:grid} .c>*{overflow:hidden}</style>`
	cases := []struct {
		name, html string
		want       map[string]float64
	}{
		// A scroll container's minimum is nothing, which a 0fr row is.
		{"0fr row of a scroll container", `<div id=a class=c style="grid-template-rows:0fr"><div><p>one</p><p>two</p></div></div>`,
			map[string]float64{"a": 0}},
		{"1fr row of a scroll container", `<div id=a class=c style="grid-template-rows:1fr"><div><p>one</p><p>two</p></div></div>`,
			map[string]float64{"a": 40}},
		// Items of a min-height smaller than their content still have
		// auto rows as tall as that.
		{"auto rows over min-height items", `<div id=a style="display:grid;grid-template-columns:1fr 1fr"><div style="min-height:10px">x</div><div style="min-height:10px"><p>one</p><p>two</p></div></div>`,
			map[string]float64{"a": 40}},
		{"auto row of a scroll container", `<div id=a class=c><div><p>one</p><p>two</p></div></div>`,
			map[string]float64{"a": 40}},
		{"accordion", `<div id=a><div id=i1><b>x</b><div class=c style="grid-template-rows:1fr"><div><p>one</p></div></div></div><div id=i2><b>y</b><div class=c style="grid-template-rows:0fr"><div><p>two</p></div></div></div></div>`,
			map[string]float64{"i1": 40, "i2": 20, "a": 60}},
		{"accordion in a column flex box", `<div id=a style="display:flex;flex-direction:column"><div id=i1 style="padding:20px 0"><b>x</b><div class=c style="grid-template-rows:1fr"><div><p>one</p></div></div></div><div id=i2 style="padding:20px 0"><b>y</b><div class=c style="grid-template-rows:0fr"><div><p>two</p></div></div></div></div>`,
			map[string]float64{"i1": 80, "i2": 60, "a": 140}},
		{"accordion items with a bar laid out last", `<div id=a style="display:flex;flex-direction:column;height:100px"><div id=i1 style="padding:20px 0;position:relative"><b>x</b><div class=c style="grid-template-rows:1fr"><div><p>one</p></div></div><i style="position:absolute;left:0;bottom:0;width:100%;height:1px"></i></div><div id=i2 style="padding:20px 0;position:relative"><b>y</b><div class=c style="grid-template-rows:0fr"><div><p>two</p></div></div><i style="position:absolute;left:0;bottom:0;width:100%;height:1px"></i></div></div>`,
			map[string]float64{"i1": 80, "i2": 60, "a": 100}},
		{"accordion items in a short column", `<div id=a style="display:flex;flex-direction:column;height:100px"><div id=i1 style="padding:20px 0"><b>x</b><div class=c style="grid-template-rows:1fr"><div><p>one</p></div></div></div><div id=i2 style="padding:20px 0"><b>y</b><div class=c style="grid-template-rows:0fr"><div><p>two</p></div></div></div></div>`,
			map[string]float64{"i1": 80, "i2": 60, "a": 100}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := openLive(t, style+c.html)
			for id, want := range c.want {
				_, _, _, h, ok := p.ElementByID(id).Bounds()
				if !ok || h != want {
					t.Errorf("#%s is %s tall, want %v", id, fmt.Sprint(h, ok), want)
				}
			}
		})
	}
}
