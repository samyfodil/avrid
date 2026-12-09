package page

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
)

// TestSVGPatternsMoved checks patterns in SVGs that are not at the corner
// of the page against Chrome's pixels: rect patterns in inline SVGs side
// by side, and a pattern of an image, as Figma exports one, inline and in
// an SVG image, where an image only loads from a data: URL.
func TestSVGPatternsMoved(t *testing.T) {
	const ns = `xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"`
	const png = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAoAAAAKCAIAAAACUFjqAAAAKElEQVR42mOs0DjBgB" +
		"swMeAFBKRZ4Kz2BRZwdmXCCWoYTkCakZYeAwCVzwXl1LcCggAAAABJRU5ErkJggg=="
	figma := func(id string) string {
		return fmt.Sprintf(`<rect x="10" y="10" width="80" height="80" rx="8" fill="url(#%s)"/><defs>`+
			`<pattern id="%[1]s" patternContentUnits="objectBoundingBox" width="1" height="1"><use xlink:href="#%[1]si" transform="scale(0.1)"/></pattern>`+
			`<image id="%[1]si" width="10" height="10" xlink:href="%s"/></defs>`, id, png)
	}
	var b strings.Builder
	b.WriteString(`<!doctype html><style>body{margin:0;background:#fff}div{height:100px;font-size:0}</style><div>`)
	for i, c := range []string{"green", "blue", "red"} {
		fmt.Fprintf(&b, `<svg %s width="100" height="100"><defs><pattern id="r%d" patternUnits="userSpaceOnUse" width="20" height="20">`+
			`<rect width="10" height="10" fill="%s"/></pattern></defs><rect width="100" height="100" fill="url(#r%[2]d)"/></svg>`, ns, i, c)
	}
	fmt.Fprintf(&b, `</div><div><svg %s width="100" height="100"><defs><pattern id="u" patternUnits="userSpaceOnUse" width="20" height="20">`+
		`<image width="10" height="10" xlink:href="%s"/></pattern></defs><rect width="100" height="100" fill="url(#u)"/></svg>`, ns, png)
	fmt.Fprintf(&b, `<svg %s width="100" height="100">%s</svg>`, ns, figma("f"))
	inner := fmt.Sprintf(`<svg %s width="100" height="100">%s</svg>`, ns, figma("g"))
	fmt.Fprintf(&b, `<img width="100" height="100" src="data:image/svg+xml;base64,%s"></div>`, base64.StdEncoding.EncodeToString([]byte(inner)))
	p, err := Load([]byte(b.String()), Options{Width: 300, MinHeight: 200, Resources: goldenResources("testdata")})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	chromeBands(t, p, 100, 0x6352f73183a1b281, 0x9bb700a4733a73f9)
}
