package page

import "testing"

func TestIsSVG(t *testing.T) {
	for _, c := range []struct {
		src  string
		want bool
	}{
		{`<svg xmlns="http://www.w3.org/2000/svg"/>`, true},
		{"\xef\xbb\xbf \n<?xml version='1.0'?>\n<!-- a > b -->\n<!DOCTYPE svg PUBLIC 'x' 'y'><svg>", true},
		{`<!DOCTYPE svg [<!ENTITY a "<b>">]><svg/>`, true},
		{"<svg\tviewBox='0 0 1 1'>", true},
		{`<svgx>`, false},
		{`<html><svg>`, false},
		{`<?xml version="1.0"`, false},
		{"\x89PNG\r\n", false},
		{``, false},
	} {
		if got := isSVG([]byte(c.src)); got != c.want {
			t.Errorf("isSVG(%q) = %v", c.src, got)
		}
	}
}
