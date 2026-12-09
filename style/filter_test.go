package style

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

func TestFilters(t *testing.T) {
	s := styledFull(t, `<!doctype html><style>
#a { filter: blur(2px) brightness(150%) hue-rotate(.5turn) drop-shadow(1px 2px 3px red) }
#b { filter: grayscale() sepia(2) opacity(30%) invert(.5) }
#c { filter: url(#f) saturate(0) url("x.svg#g") }
#d { filter: url(#f) }
#e { filter: blur(1px); filter: blur(-1px) }
#f { filter: blur(1px); filter: brightness(1) bogus(1) }
#g { color: lime; filter: drop-shadow(red 1px 1px) contrast(2) drop-shadow(1em 0) }
#h { filter: blur(1px); filter: none }
</style><div id=a></div><div id=b></div><div id=c></div><div id=d></div><div id=e></div><div id=f></div><div id=g></div><div id=h></div>`)
	for _, c := range []struct {
		id   string
		want []FilterOp
		none bool
	}{
		{"a", []FilterOp{{Kind: FilterBlur, A: 2}, {Kind: FilterBrightness, A: 1.5}, {Kind: FilterHueRotate, A: 180},
			{Kind: FilterDropShadow, A: 3, X: 1, Y: 2, Color: 0xff0000ff}}, false},
		{"b", []FilterOp{{Kind: FilterGrayscale, A: 1}, {Kind: FilterSepia, A: 1}, {Kind: FilterOpacity, A: 0.3},
			{Kind: FilterInvert, A: 0.5}}, false},
		{"c", []FilterOp{{Kind: FilterURL}, {Kind: FilterSaturate, A: 0}, {Kind: FilterURL}}, false},
		{"d", []FilterOp{{Kind: FilterURL}}, false},
		{"e", []FilterOp{{Kind: FilterBlur, A: 1}}, false},
		{"f", []FilterOp{{Kind: FilterBlur, A: 1}}, false},
		{"g", []FilterOp{{Kind: FilterDropShadow, X: 1, Y: 1, Color: 0xff0000ff}, {Kind: FilterContrast, A: 2},
			{Kind: FilterDropShadow, X: 16, Color: 0xff00ff00}}, false},
		{"h", nil, true},
	} {
		x := s(c.id)
		got := Filters(x.m, x.Filter)
		var ids []string
		for i := range got {
			if got[i].Kind == FilterURL {
				if got[i].Color != 0 {
					ids = append(ids, string(Server(x.m, pagemem.Ref(got[i].Color))))
				}
				got[i].Color = 0
			}
		}
		if c.id == "c" && fmt.Sprint(ids) != "[f]" || c.id == "d" && fmt.Sprint(ids) != "[f]" {
			t.Errorf("#%s: ids %q", c.id, ids)
		}
		if (x.Filter == 0) != c.none || !c.none && !reflect.DeepEqual(append([]FilterOp{}, got...), c.want) {
			t.Errorf("#%s: %+v (ref %d), want %+v", c.id, got, x.Filter, c.want)
		}
	}
}

func TestBackdropFilter(t *testing.T) {
	s := styledFull(t, `<!doctype html><style>
#a { backdrop-filter: blur(4px) grayscale(1) }
#b { -webkit-backdrop-filter: invert(1); filter: sepia(1) }
#c { backdrop-filter: blur(1px); backdrop-filter: none }
</style><div id=a></div><div id=b></div><div id=c></div>`)
	a, b, c := s("a"), s("b"), s("c")
	if got := Filters(a.m, a.Backdrop); !reflect.DeepEqual(append([]FilterOp{}, got...), []FilterOp{{Kind: FilterBlur, A: 4}, {Kind: FilterGrayscale, A: 1}}) || a.Filter != 0 {
		t.Errorf("#a: %+v, filter %d", got, a.Filter)
	}
	if got := Filters(b.m, b.Backdrop); len(got) != 0 || len(Filters(b.m, b.Filter)) != 1 {
		t.Errorf("#b: %+v, want none, as Chrome ignores Safari's -webkit-backdrop-filter", got)
	}
	if c.Backdrop != 0 {
		t.Errorf("#c: backdrop %d, want none", c.Backdrop)
	}
}
