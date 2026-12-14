package page

import (
	"image/png"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestColorSpacesChrome draws colors given in the spaces of color(),
// lab() and its kin, color-mix() in them and gradients interpolated in
// them, as Chrome 143 does, to the pixel, and checks the colors
// getComputedStyle gives, as Chrome 143 gives them: in the space they were
// given in, but for legacy sRGB ones, inherited, as currentColor and from
// shorthands.
func TestColorSpacesChrome(t *testing.T) {
	for _, c := range []struct {
		name string
		w, h int
	}{{"spaces", 400, 300}, {"gradients", 600, 440}, {"relative", 400, 200}, {"conic", 420, 600}, {"powerless", 400, 180}, {"conicrot", 520, 130}, {"flat", 400, 200}} {
		src, err := os.ReadFile("testdata/color/" + c.name + ".html")
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.Open("testdata/color/" + c.name + ".png")
		if err != nil {
			t.Fatal(err)
		}
		want, err := png.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		p, err := Load(src, Options{Width: c.w, Height: c.h, MinHeight: c.h})
		if err != nil {
			t.Fatal(err)
		}
		if n, at := unlikePixels(p.Image(), want); n > 0 {
			t.Errorf("%s: %d pixels unlike Chrome's, first at %v", c.name, n, at)
		}
		p.Close()
	}

	var b strings.Builder
	b.WriteString("<!doctype html><body>")
	for i, c := range colorValues {
		b.WriteString(`<div id=v` + strconv.Itoa(i) + ` style="color:` + c[0] + `"></div>`)
	}
	b.WriteString(colorInheritedPage)
	for i, g := range gradientSpaces {
		b.WriteString(`<div id=g` + strconv.Itoa(i) + ` style="background-image:linear-gradient(in ` + g[0] + `, red, blue)"></div>`)
	}
	p, err := Load([]byte(b.String()), Options{Width: 400, Height: 300})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for i, c := range colorValues {
		if got := p.ElementByID("v" + strconv.Itoa(i)).ComputedStyle("color"); got != c[1] {
			t.Errorf("color: %s is %s, Chrome's %s", c[0], got, c[1])
		}
	}
	for i, g := range gradientSpaces {
		want := "linear-gradient(in " + g[1] + ", rgb(255, 0, 0), rgb(0, 0, 255))"
		if got := p.ElementByID("g" + strconv.Itoa(i)).ComputedStyle("background-image"); got != want {
			t.Errorf("gradient in %s is %s, Chrome's %s", g[0], got, want)
		}
	}
	for _, c := range colorInherited {
		if got := p.ElementByID(c[0]).ComputedStyle(c[1]); got != c[2] {
			t.Errorf("#%s %s is %s, Chrome's %s", c[0], c[1], got, c[2])
		}
	}
}

// gradientSpaces are interpolation spaces and how Chrome writes them back.
var gradientSpaces = [...][2]string{
	{"srgb-linear", "srgb-linear"}, {"display-p3", "display-p3"}, {"a98-rgb", "a98-rgb"},
	{"prophoto-rgb", "prophoto-rgb"}, {"rec2020", "rec2020"}, {"xyz", "xyz-d65"},
	{"xyz-d50", "xyz-d50"}, {"xyz-d65", "xyz-d65"}, {"oklab", "oklab"}, {"lab", "lab"},
}

var colorValues = [...][2]string{
	{"color(display-p3 1 0 0)", "color(display-p3 1 0 0)"},
	{"color(display-p3 0.5 0.25 0.75 / 0.5)", "color(display-p3 0.5 0.25 0.75 / 0.5)"},
	{"color(display-p3 50% 25% 75%)", "color(display-p3 0.5 0.25 0.75)"},
	{"color(srgb 0.2 0.4 0.6)", "color(srgb 0.2 0.4 0.6)"},
	{"color(srgb 20% 40% 60%)", "color(srgb 0.2 0.4 0.6)"},
	{"color(srgb-linear 0.2 0.4 0.6)", "color(srgb-linear 0.2 0.4 0.6)"},
	{"color(a98-rgb 0.3 0.5 0.7)", "color(a98-rgb 0.3 0.5 0.7)"},
	{"color(prophoto-rgb 0.3 0.5 0.7)", "color(prophoto-rgb 0.3 0.5 0.7)"},
	{"color(rec2020 0.3 0.5 0.7)", "color(rec2020 0.3 0.5 0.7)"},
	{"color(xyz 0.2 0.3 0.4)", "color(xyz-d65 0.2 0.3 0.4)"},
	{"color(xyz-d50 0.2 0.3 0.4)", "color(xyz-d50 0.2 0.3 0.4)"},
	{"color(xyz-d65 0.2 0.3 0.4)", "color(xyz-d65 0.2 0.3 0.4)"},
	{"color(display-p3 none 0.5 1)", "color(display-p3 none 0.5 1)"},
	{"color(display-p3 1.2 -0.1 0.5)", "color(display-p3 1.2 -0.1 0.5)"},
	{"color(srgb 0.123456789 0.5 0.5)", "color(srgb 0.123457 0.5 0.5)"},
	{"lab(50 40 30)", "lab(50 40 30)"},
	{"lab(50% 40% 30%)", "lab(50 50 37.5)"},
	{"lab(120 40 30)", "lab(100 40 30)"},
	{"lch(50 40 390)", "lch(50 40 30)"},
	{"lch(50 40 -30)", "lch(50 40 330)"},
	{"oklab(0.5 0.1 -0.1)", "oklab(0.5 0.1 -0.1)"},
	{"oklab(50% 40% 30%)", "oklab(0.5 0.16 0.12)"},
	{"oklch(0.627 0.265 303.9)", "oklch(0.627 0.265 303.9)"},
	{"oklch(62.7% 0.265 303.9 / 50%)", "oklch(0.627 0.265 303.9 / 0.5)"},
	{"oklch(0.5 none 30)", "oklch(0.5 none 30)"},
	{"lab(none 40 30)", "lab(none 40 30)"},
	{"hsl(120 50% 50%)", "rgb(64, 191, 64)"},
	{"hwb(120 10% 20%)", "rgb(26, 204, 26)"},
	{"rgb(10 20 30 / 0.5)", "rgba(10, 20, 30, 0.5)"},
	{"color-mix(in srgb, red, blue)", "color(srgb 0.5 0 0.5)"},
	{"color-mix(in oklch, red, blue)", "oklch(0.539974 0.285457 326.643)"},
	{"color-mix(in display-p3, red 30%, blue)", "color(display-p3 0.275215 0.0599811 0.713223)"},
	{"color-mix(in lab, red, blue)", "lab(41.9277 74.5607 -21.0676)"},
	{"color-mix(in xyz, red, blue)", "color(xyz-d65 0.296439 0.142411 0.484861)"},
	{"color-mix(in hsl, red, blue)", "color(srgb 1 0 1)"},
	{"color(display-p3 calc(0.5 + 0.1) 0 0)", "color(display-p3 0.6 0 0)"},
	{"rgb(from red r g b)", "color(srgb 1 0 0)"},
	{"rgb(from red r g b / 0.5)", "color(srgb 1 0 0 / 0.5)"},
	{"rgb(from rgb(10 20 30) calc(r * 2) g b)", "color(srgb 0.0784314 0.0784314 0.117647)"},
	{"rgb(from #336699 b g r)", "color(srgb 0.6 0.4 0.2)"},
	{"rgb(from rgb(10 20 30 / 0.4) r g b / alpha)", "color(srgb 0.0392157 0.0784314 0.117647 / 0.4)"},
	{"rgb(from red 50% g b)", "color(srgb 0.5 0 0)"},
	{"rgb(from red calc(r - 300) g b)", "color(srgb -0.176471 0 0)"},
	{"rgb(from red none g b)", "color(srgb none 0 0)"},
	{"rgb(from red r g b / none)", "color(srgb 1 0 0 / none)"},
	{"rgb(from red r g)", "rgb(0, 0, 0)"},
	{"rgb(from red calc(r + 10%) g b)", "rgb(0, 0, 0)"},
	{"rgb(from red r g b / 1.5)", "color(srgb 1 0 0)"},
	{"rgb(from color(display-p3 1 0 0) r g b)", "color(srgb 1.09302 -0.22669 -0.150073)"},
	{"rgb(from rgb(10 20 30 / 0.37) r g b)", "color(srgb 0.0392157 0.0784314 0.117647 / 0.368627)"},
	{"hsl(from red calc(h + 120) s l)", "color(srgb 0 1 0)"},
	{"hsl(from hsl(200 30% 40% / 0.6) h s l)", "color(srgb 0.28 0.44 0.52 / 0.6)"},
	{"hsl(from #336699 h s calc(l + 10))", "color(srgb 0.25 0.5 0.75)"},
	{"hsl(from red calc(h + 30deg) s l)", "rgb(0, 0, 0)"},
	{"hsl(from red h calc(s - 20) l)", "color(srgb 0.9 0.1 0.1)"},
	{"hsl(from red h none l)", "color(srgb 0.5 0.5 0.5)"},
	{"hsl(from color(display-p3 1 0 0) h s l)", "color(srgb 1.09302 -0.22669 -0.150074)"},
	{"hsl(from hsl(200.123456 33.3333% 47.77777%) h s l)", "color(srgb 0.318519 0.530209 0.637037)"},
	{"hwb(from #336699 calc(h + 180) w b)", "color(srgb 0.6 0.4 0.2)"},
	{"hwb(from color(display-p3 0 1 0) h w b)", "color(srgb -0.511788 1.0183 -0.310674)"},
	{"lab(from red l a b)", "lab(54.29 80.8198 69.8997)"},
	{"lab(from red calc(l / 2) a b)", "lab(27.145 80.8198 69.8997)"},
	{"lab(from red 120 a b)", "lab(100 80.8198 69.8997)"},
	{"lab(from lch(50 40 30) l a b)", "lab(50 34.641 20)"},
	{"lab(from hsl(200 30% 40%) l a b)", "lab(44.9274 -10.3951 -16.0326)"},
	{"lab(from rgb(10 20 30 / 0.37) l a b)", "lab(5.85066 -1.49351 -8.25527 / 0.368627)"},
	{"lch(from gray l c h)", "lch(53.5843 0.011285 356.609)"},
	{"lch(from red l -10 h)", "lch(54.29 0 40.856)"},
	{"oklab(from red 50% 50% b)", "oklab(0.5 0.2 0.125859)"},
	{"oklch(from oklab(0.5 0.1 -0.1) l c h)", "oklch(0.5 0.141421 315)"},
	{"oklch(from white l c h)", "oklch(0.999994 0.0000497986 23.7884)"},
	{"oklch(from red l c h / 50%)", "oklch(0.627966 0.257704 29.2346 / 0.5)"},
	{"color(from red display-p3 r g b)", "color(display-p3 0.91753 0.200241 0.138502)"},
	{"color(from red srgb-linear r g b)", "color(srgb-linear 1 -1.55705e-8 5.58794e-9)"},
	{"color(from red xyz x y z)", "color(xyz-d65 0.412426 0.212648 0.0193173)"},
	{"color(from lab(50 40 30) a98-rgb r g b)", "color(a98-rgb 0.647228 0.346331 0.285679)"},
	{"color(from red lab l a b)", "rgb(0, 0, 0)"},
	{"lab(from color-mix(in oklch, red, blue) l a b)", "lab(41.7906 82.6273 -56.0012)"},
	{"rgb(from rgb(from red calc(r / 2) g b) calc(r * 2) g b)", "color(srgb 1 0 0)"},
	{"rgb(from red calc(infinity) g b)", "color(srgb 1.33444e+36 0 0)"},
	{"hsl(from red calc(infinity) s l)", "color(srgb 1 0 0)"},
	{"rgb(from red calc(nan) g b)", "color(srgb 0 0 0)"},
	{"lab(from red l calc(a * nan) b)", "lab(54.29 calc(NaN) 69.8997)"},
	{"lab(from red l calc(nan) b)", "lab(54.29 0 69.8997)"},
	{"rgb(from red r g b / calc(alpha * nan))", "color(srgb 1 0 0 / NaN)"},
	{"rgb(from red calc(r / 0) g b)", "color(srgb 1.33444e+36 0 0)"},
	{"rgb(from red calc((r + 0.00001 - r) * 1e6) g b)", "color(srgb 0.0598384 0 0)"},
	{"rgb(from red calc((r + 1e-5 + 1e-5 - r) * 1e6) g b)", "color(srgb 0.0598384 0 0)"},
	{"rgb(from red calc((r - (r - 1e-5)) * 1e6) g b)", "color(srgb 0.0392157 0 0)"},
	{"rgb(from red calc((r * (0.1 * r) * 10 / r - 255) * 1e6) g b)", "color(srgb 0.0598384 0 0)"},
	{"rgb(from red calc((r * 0.7 * (3 * r) / r - 535.5) * 1e6) g b)", "color(srgb 0.239354 0 0)"},
	{"rgb(from red calc((r / 7 * 7 - 255) * 1e9) g b)", "color(srgb 0 0 0)"},
	{"rgb(from red calc((0.1 + 0.2 - 0.3) * 1e20 + r) g b)", "color(srgb 22.7691 0 0)"},
	{"rgb(from red calc(sin(r) * 255) g b)", "color(srgb -0.965926 0 0)"},
	{"rgb(from red calc(sin(1) * 255) g b)", "color(srgb 0.841471 0 0)"},
	{"rgb(from red calc(tan(r) * 255) g b)", "color(srgb 3.73205 0 0)"},
	{"rgb(from red calc(atan(r) / 1deg) g b)", "color(srgb 0.35206 0 0)"},
	{"rgb(from red round(-127.5) g b)", "color(srgb -0.498039 0 0)"},
	{"rgb(from red round(down, r, 100) g b)", "color(srgb 0.784314 0 0)"},
	{"rgb(from red mod(-140, 100) g b)", "color(srgb 0.235294 0 0)"},
	{"rgb(from red rem(-140, 100) g b)", "color(srgb -0.156863 0 0)"},
	{"rgb(from red calc((round(r / 7, 0.001) - 36.429) * 1e6) g b)", "color(srgb 0 0 0)"},
	{"rgb(from red calc((mod(r, 0.7) - 0.2) * 1e6) g b)", "color(srgb 0.0170049 0 0)"},
	{"rgb(from red calc((hypot(r, 1.5) - 255.0044) * 1e7) g b)", "color(srgb 0.598384 0 0)"},
	{"rgb(from red calc((sin(r / 3) - 0.99619) * 1e8) g b)", "color(srgb 1.84658 0 0)"},
	{"rgb(from red max(r, 1e40) g b)", "color(srgb 1.33444e+36 0 0)"},
	{"rgb(from red calc(r * 1% / 1%) g b)", "color(srgb 1 0 0)"},
	{"rgb(from red calc(r * 1px / 1px) g b)", "color(srgb 1 0 0)"},
	{"hsl(from red calc(h * 1deg + 10deg) s l)", "color(srgb 1 0.166667 0)"},
	{"rgb(from red R G B)", "color(srgb 1 0 0)"},
	{"color(srgb 1234567 0 0)", "color(srgb 1.23457e+6 0 0)"},
	{"color(srgb 1e-7 0 0)", "color(srgb 1.00000e-7 0 0)"},
}

const colorInheritedPage = `<div id=a style="color:oklch(0.6 0.2 250)"><p id=b style="border:1px solid">x</p><p id=c style="background-color:currentcolor;color:inherit">y</p><p id=d style="color:red">z</p></div>
<div id=e style="outline:2px solid lab(40 20 10);text-decoration:underline color(display-p3 0 1 0);background:linear-gradient(red,blue) color(srgb 0.1 0.2 0.3);caret-color:lch(50 30 120)"></div>
<div id=f style="border-color:oklab(0.5 0.1 0) red color(xyz 0.1 0.2 0.3) transparent;color:color-mix(in oklch, red 40%, blue)"></div>
<div id=g style="color:light-dark(oklch(0.5 0.1 10), red)"></div>
<svg><linearGradient><stop id=h style="stop-color:lab(30 10 10)"/></linearGradient><filter><feFlood id=i style="flood-color:oklch(0.4 0.1 100)"/></filter></svg>`

var colorInherited = [...][3]string{
	{"a", "color", "oklch(0.6 0.2 250)"},
	{"a", "border-top-color", "oklch(0.6 0.2 250)"},
	{"a", "outline-color", "oklch(0.6 0.2 250)"},
	{"a", "text-decoration-color", "oklch(0.6 0.2 250)"},
	{"a", "caret-color", "oklch(0.6 0.2 250)"},
	{"b", "color", "oklch(0.6 0.2 250)"},
	{"b", "border-top-color", "oklch(0.6 0.2 250)"},
	{"b", "outline-color", "oklch(0.6 0.2 250)"},
	{"b", "text-decoration-color", "oklch(0.6 0.2 250)"},
	{"b", "caret-color", "oklch(0.6 0.2 250)"},
	{"c", "color", "oklch(0.6 0.2 250)"},
	{"c", "border-top-color", "oklch(0.6 0.2 250)"},
	{"c", "background-color", "oklch(0.6 0.2 250)"},
	{"c", "outline-color", "oklch(0.6 0.2 250)"},
	{"c", "text-decoration-color", "oklch(0.6 0.2 250)"},
	{"c", "caret-color", "oklch(0.6 0.2 250)"},
	{"d", "color", "rgb(255, 0, 0)"},
	{"d", "border-top-color", "rgb(255, 0, 0)"},
	{"d", "outline-color", "rgb(255, 0, 0)"},
	{"d", "text-decoration-color", "rgb(255, 0, 0)"},
	{"d", "caret-color", "rgb(255, 0, 0)"},
	{"e", "color", "rgb(0, 0, 0)"},
	{"e", "border-top-color", "rgb(0, 0, 0)"},
	{"e", "border-right-color", "rgb(0, 0, 0)"},
	{"e", "border-bottom-color", "rgb(0, 0, 0)"},
	{"e", "border-left-color", "rgb(0, 0, 0)"},
	{"e", "background-color", "color(srgb 0.1 0.2 0.3)"},
	{"e", "outline-color", "lab(40 20 10)"},
	{"e", "text-decoration-color", "color(display-p3 0 1 0)"},
	{"e", "caret-color", "lch(50 30 120)"},
	{"f", "color", "oklch(0.522375 0.291007 314.124)"},
	{"f", "border-top-color", "oklab(0.5 0.1 0)"},
	{"f", "border-right-color", "rgb(255, 0, 0)"},
	{"f", "border-bottom-color", "color(xyz-d65 0.1 0.2 0.3)"},
	{"f", "border-left-color", "rgba(0, 0, 0, 0)"},
	{"f", "background-color", "rgba(0, 0, 0, 0)"},
	{"f", "outline-color", "oklch(0.522375 0.291007 314.124)"},
	{"f", "text-decoration-color", "oklch(0.522375 0.291007 314.124)"},
	{"f", "caret-color", "oklch(0.522375 0.291007 314.124)"},
	{"g", "color", "oklch(0.5 0.1 10)"},
	{"g", "border-top-color", "oklch(0.5 0.1 10)"},
	{"g", "border-right-color", "oklch(0.5 0.1 10)"},
	{"g", "border-bottom-color", "oklch(0.5 0.1 10)"},
	{"g", "border-left-color", "oklch(0.5 0.1 10)"},
	{"g", "outline-color", "oklch(0.5 0.1 10)"},
	{"g", "text-decoration-color", "oklch(0.5 0.1 10)"},
	{"g", "caret-color", "oklch(0.5 0.1 10)"},
	{"h", "stop-color", "lab(30 10 10)"},
	{"h", "flood-color", "rgb(0, 0, 0)"},
	{"i", "stop-color", "rgb(0, 0, 0)"},
	{"i", "flood-color", "oklch(0.4 0.1 100)"},
}
