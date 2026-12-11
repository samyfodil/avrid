package style

import (
	"testing"
)

func TestGridProperties(t *testing.T) {
	s := styledFull(t, `<!doctype html><style>
#c { display: grid; grid-template-columns: [a] 100px repeat(auto-fill, [r] minmax(10%, 1fr)) fit-content(50px) [b];
     grid-template-rows: auto min-content; grid-auto-rows: 20px 2fr; grid-auto-flow: column dense;
     justify-items: right; place-content: center space-between }
#i { grid-area: hd / 2 / span 3 }
#j { grid-column: -1 / span x; grid-row: 2 x / auto; place-self: end stretch }
#t { display: inline-grid; grid-template: "a a b" 30px [m] "c . b" / 1fr 2fr 3fr }
#bad { grid-template-columns: 10px; grid-template-columns: repeat(auto-fill, 1fr); grid-row: span 0 }
#g { grid: auto-flow dense 15px / 40px 40px }
</style>
<div id=c><p id=i>i</p><p id=j>j</p></div><div id=t></div><div id=bad></div><div id=g></div>`)
	c := s("c")
	if c.Flags&FlexBox == 0 || !c.Grid || c.Display != DisplayBlock {
		t.Fatalf("display: grid = %d %#x %v", c.Display, c.Flags, c.Grid)
	}
	cols := GridTracks(c.m, c.GridTemplate[0])
	if len(cols.Tracks) != 3 || cols.Rep != 1 || cols.RepN != 1 || cols.Fit {
		t.Errorf("columns = %+v", cols)
	} else {
		if tr := cols.Tracks[0]; tr.MinKind != TrackLength || tr.MinPx != 100 || tr.MaxKind != TrackLength || tr.MaxPx != 100 {
			t.Errorf("100px = %+v", tr)
		}
		if tr := cols.Tracks[1]; tr.MinKind != TrackLength || tr.MinPct != 10 || tr.MaxKind != TrackFr || tr.MaxPx != 1 {
			t.Errorf("minmax(10%%, 1fr) = %+v", tr)
		}
		if tr := cols.Tracks[2]; tr.MinKind != TrackAuto || tr.MaxKind != TrackFit || tr.MaxPx != 50 {
			t.Errorf("fit-content(50px) = %+v", tr)
		}
	}
	want := []struct {
		line uint32
		name string
	}{{0, "a"}, {1, "r"}, {3, "b"}}
	if len(cols.Names) != len(want) {
		t.Errorf("names = %+v", cols.Names)
	} else {
		for i, w := range want {
			if nm := cols.Names[i]; nm.Line != w.line || nm.Hash != GridHash([]byte(w.name)) || string(cols.Name(nm)) != w.name {
				t.Errorf("name %d = %+v %q, want %+v", i, nm, cols.Name(nm), w)
			}
		}
	}
	if rows := GridTracks(c.m, c.GridTemplate[1]); len(rows.Tracks) != 2 || rows.Tracks[1].MinKind != TrackMinContent {
		t.Errorf("rows = %+v", rows)
	}
	if auto := GridTracks(c.m, c.GridAuto[1]); len(auto.Tracks) != 2 || auto.Tracks[1].MaxKind != TrackFr || auto.Tracks[1].MaxPx != 2 {
		t.Errorf("grid-auto-rows = %+v", auto)
	}
	if c.GridFlow != GridFlowColumn|GridFlowDense || c.JustifyItems != BoxRight ||
		c.AlignContent != BoxCenter || c.Justify != BoxSpaceBetween {
		t.Errorf("flow %d, justify-items %d, content %d %d", c.GridFlow, c.JustifyItems, c.AlignContent, c.Justify)
	}
	hd, x := GridHash([]byte("hd")), GridHash([]byte("x"))
	// lines is p without the names' text, which it checks is name.
	lines := func(p [4]GridLine, name string) [4]GridLine {
		for i := range p {
			if p[i].Name != 0 && string(Text(c.m, p[i].Text)) != name {
				t.Errorf("line %d's name = %q, want %q", i, Text(c.m, p[i].Text), name)
			}
			p[i].Text = 0
		}
		return p
	}
	if p := lines(s("i").GridPlace, "hd"); p != [4]GridLine{{N: 2, Kind: GridAt, Num: true}, {}, {N: 1, Name: hd, Kind: GridAt}, {N: 3, Kind: GridSpan, Num: true}} {
		t.Errorf("grid-area: hd / 2 / span 3 = %+v", p)
	}
	j := s("j")
	if p := lines(j.GridPlace, "x"); p != [4]GridLine{{N: -1, Kind: GridAt, Num: true}, {N: 1, Name: x, Kind: GridSpan}, {N: 2, Name: x, Kind: GridAt, Num: true}, {}} {
		t.Errorf("#j lines = %+v", p)
	}
	if j.AlignSelf != BoxEnd || j.JustifySelf != BoxStretch {
		t.Errorf("place-self = %d %d", j.AlignSelf, j.JustifySelf)
	}
	tt := s("t")
	if tt.Display != DisplayInlineBlock || !tt.Grid {
		t.Errorf("inline-grid = %d %v", tt.Display, tt.Grid)
	}
	rows, ncols, areas := GridAreas(tt.m, tt.GridAreas)
	if rows != 2 || ncols != 3 || len(areas) != 3 {
		t.Fatalf("areas = %d %d %+v", rows, ncols, areas)
	}
	if areas[0] != (GridArea{GridHash([]byte("a")), 1, 3, 1, 2}) || areas[1] != (GridArea{GridHash([]byte("b")), 3, 4, 1, 3}) {
		t.Errorf("areas = %+v", areas)
	}
	if r := GridTracks(tt.m, tt.GridTemplate[1]); len(r.Tracks) != 2 || r.Tracks[0].MaxPx != 30 || r.Tracks[1].MaxKind != TrackAuto ||
		len(r.Names) != 1 || r.Names[0].Line != 1 || string(r.Name(r.Names[0])) != "m" {
		t.Errorf("template rows = %+v", r)
	}
	bad := s("bad")
	if cols := GridTracks(bad.m, bad.GridTemplate[0]); len(cols.Tracks) != 1 || cols.Tracks[0].MaxPx != 10 {
		t.Errorf("invalid auto-repeat replaced the valid value: %+v", cols)
	}
	if bad.GridPlace[2] != (GridLine{}) {
		t.Errorf("span 0 accepted: %+v", bad.GridPlace[2])
	}
	g := s("g")
	if g.GridFlow != GridFlowDense || GridTracks(g.m, g.GridAuto[1]).Tracks[0].MaxPx != 15 || len(GridTracks(g.m, g.GridTemplate[0]).Tracks) != 2 ||
		g.GridTemplate[1] != 0 {
		t.Errorf("grid shorthand: flow %d", g.GridFlow)
	}
}
