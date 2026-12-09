package page

import (
	"fmt"
	"strings"
	"testing"
)

// TestInnerText checks innerText against what Chrome gives: white space
// collapsed in each inline formatting context, as white-space has it, but
// kept around atomic inlines, line breaks for br, blocks, paragraphs, table
// rows and options, tabs between cells, nothing from what display: none,
// visibility: hidden or scripting leaves out, spaces collapsed across
// floats and out-of-flow boxes, and textContent for an element that is not
// rendered.
func TestInnerText(t *testing.T) {
	const src = `<!doctype html><meta charset=utf-8><body>
<div id=t1>  Hello   <b> big </b>  world  </div>
<div id=t2><p>one</p><p>two</p>three<div>four</div> five </div>
<div id=t3>a<br>b<br><br>c</div>
<div id=t4><span style="display:none">x</span>y<span style="visibility:hidden">z<b style="visibility:visible">v</b></span>w</div>
<div id=t5 style="white-space:pre">  a  b
  c  </div>
<div id=t6 style="white-space:pre-line">  a   b
   c  </div>
<div id=t7 style="text-transform:uppercase">hello <span style="text-transform:lowercase">ÀB</span></div>
<table id=t8><tr><td>a</td><td>b</td></tr><tr><td>c</td><td> d </td></tr></table>
<div id=t9>a <span style="display:inline-block"> b </span> c <img> d</div>
<div id=t10>x<noscript>ns</noscript><script>var q=1</script><style>.zz{}</style>y</div>
<ul id=t11><li>one</li><li>two</li></ul>
<div id=t12>a<span style="display:block">b</span>c<span style="float:left">f</span>d<span style="position:absolute">p</span>e</div>
<div id=t13>a<div style="display:contents">b<p>c</p></div>d</div>
<div id=t14>text <input value=v> <textarea>ta</textarea> <select><option>o1</option><option>o2</option></select> <button>btn</button> end</div>
<div id=t15>a<span style="display:inline-flex"> f1 <span>f2</span> </span>b</div>
<div id=t16>tab	sep  and&nbsp;&nbsp;nbsp</div>
<div id=t17><div>  </div><p></p>x<p> </p>y</div>
<div id=t18 style="white-space:nowrap">  n  o  </div>
<div id=t19>A<span> B </span> C</div>
<div id=t20>caption<table><caption>cap</caption><tr><td>1</td></tr></table>after</div>
<div id=e1 style="display:contents"> a <p>b</p> c </div>
<div id=e2 style="display:none"> a <p>b</p> c </div>
<div id=e3>x&nbsp;y &nbsp; z</div>
<div id=e4>a<div style="visibility:hidden">h<span style="visibility:visible">v</span></div>b<p style="visibility:hidden">q</p>c</div>
<div id=e5>a <span style="display:inline-block"></span> b <span style="display:inline-block">   </span> c</div>
<div id=e6><span>a </span><span> b</span></div>
<div id=e7>a<span style="white-space:pre">  b  </span> c</div>
<div id=e8>  <span> </span>  a</div>
<table id=e9><thead><tr><td>h</td></tr></thead><tbody><tr><td>1</td><td>2</td></tr></tbody><tfoot><tr><td>f</td></tr></tfoot></table>
<div id=e10><select><optgroup label=g><option> x  y </option></optgroup><option>z</option></select></div>
<div id=e11>a<br> b <br>c </div>
<div id=e12 style="display:flex"><span>a</span> <span>b</span>c</div>
<div id=e13>q<span style="position:absolute">abs</span>r</div>
<div id=e14>a<!-- c -->b<template>t</template>c</div>
<div id=e15><ol><li>x</li></ol><dl><dt>t</dt><dd>d</dd></dl><hr>z</div>
<div id=e16>a&#9;b&#10;c&#13;d</div>
<div id=f1>a <img style="float:left"> b</div>
<div id=f2>q <span style="position:absolute">x</span> r</div>
<div id=f3> <span style="float:left">x</span> ab</div>
<div id=f4>a<img style="position:absolute">b</div>
<div id=f5>ab <span style="float:left">xy</span> <span style="float:left">z</span> cd</div>
<div id=f6>a <span style="float:left;visibility:hidden">x</span> b</div>
<div id=f7>a <span style="float:left"> x </span> b</div>
<div id=f8>a <span style="position:absolute"></span> b</div>
<div id=f9>a<br> <span style="float:left">x</span> b</div>
<div id=f10>a <span style="float:left">x</span><br>b</div>`
	chrome := map[string]string{
		"t1": "Hello big world", "t2": "one\n\ntwo\n\nthree\nfour\nfive", "t3": "a\nb\n\nc", "t4": "yvw",
		"t5": "  a  b\n  c  ", "t6": "a b\nc", "t7": "HELLO àb", "t8": "a\tb\nc\td", "t9": "a b c  d", "t10": "xy",
		"t11": "one\ntwo", "t12": "a\nb\nc\nf\nd\np\ne", "t13": "ab\n\nc\n\nd", "t14": "text   \no1\no2\n btn end",
		"t15": "af1\nf2\nb", "t16": "tab sep and\u00a0\u00a0nbsp", "t17": "x\n\ny", "t18": "n o", "t19": "A B C",
		"t20": "caption\ncap\n1\nafter",
		"e1":  "a\n\nb\n\nc", "e2": " a b c ", "e3": "x\u00a0y \u00a0 z", "e4": "avbc", "e5": "a  b  c", "e6": "a b",
		"e7": "a  b   c", "e8": "a", "e9": "h\n1\t2\nf", "e10": "x y\nz", "e11": "a\nb\nc", "e12": "a\nb\nc",
		"e13": "q\nabs\nr", "e14": "abc", "e15": "x\nt\nd\nz", "e16": "a b c d",
		"f1": "a \nb", "f2": "q \nx\nr", "f3": "x\nab", "f4": "a\nb", "f5": "ab \nxy\nz\ncd", "f6": "a b",
		"f7": "a \nx\nb", "f8": "a \nb", "f9": "a\n\nx\nb", "f10": "a\nx\n\nb",
	}
	p, err := Open([]byte(src), Options{Width: 800, Height: 600, Scripting: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for id, want := range chrome {
		if got := p.ElementByID(id).InnerText(); got != want {
			t.Errorf("%s: %q, Chrome's %q", id, got, want)
		}
	}
}

// TestTextTransformCase checks text-transform against Chrome's innerText:
// capitalize titlecases the first character of each word as Chromium's
// ICU finds words, colons and full stops not joining letters, Han and
// Hangul not taken for letters, after the character Blink takes to come
// before each text, found across inline and out-of-flow boxes but not
// blocks, floats or atomic inlines; uppercase and lowercase map characters
// in full, and lowercase a final sigma as one.
func TestTextTransformCase(t *testing.T) {
	const src = `<!doctype html><meta charset=utf-8><body style="text-transform:capitalize">
<div id=c1>a&#x2019;b a&#x2018;b a&#x2024;b a.1 1.a a:1 a&#xfe52;b a&#xff07;b a&#x5f3;b a&#x5f4;b a&#x2027;b a&#xb7;b</div>
<div id=c2>fooBar &#xe9;lan &#xdf;tra&#xdf;e &#x1c6;emal &#x149;x &#xfb01;ne a&#xad;b x&nbsp;y a&#x2013;b &#xbd;x &#x2177;x &#x2460;x x&#xb2;y</div>
<div id=c3>ab'cd 'ab' &#x2018;ab&#x2019; "ab" a'1 1'a a''b a'.b a.'b .ab ..ab a..b</div>
<div id=c4>&#x65e5;&#x672c; abc&#x65e5; &#x30ab;&#x30bf;abc &#x133;ssel &#x1c9;ubljana i&#xe7; &#xd55c;a &#xe01;a &#x3042;a &#x1100;a a&#x3005;b a&#x30fc;b &#xff41;&#xff42; &#xff41;_&#xff42;</div>
<div id=c5>a_b _ab 3rd a1b ab_ _1a a&#x203f;b &#xe9;x e&#x301;x <span>e&#x301;</span>x a&#x200b;b a&#x200d;b a&#x2060;b</div>
<div id=c6>a:b a&#xfe55;b a&#xff1a;b a&#xff0e;b a&#xfe50;b a;b a,b a&#x387;b a&#xfe13;b &#x24d0;b &#x1f3; &#x1c4;a &#x1fb3;x &#x250;b</div>
<div id=x1>a<b>bc</b></div>
<div id=x2><div>ab</div>cd</div>
<div id=x3>x<span style="display:inline-block">y</span>z</div>
<div id=x4>a'<b>b</b> a'b</div>
<div id=x5>a<br>b ab<img>cd</div>
<div id=x6 style="text-transform:none"><span>ab</span><span style="text-transform:capitalize">cd</span></div>
<div id=x7>ab<span style="display:inline-block"></span>cd</div>
<div id=x8><span style="float:left">ab</span>cd ef<span style="position:absolute">gh</span>ij</div>
<div id=x9>a<span style="text-transform:none">b</span>c d<span style="text-transform:uppercase">e</span>f</div>
<div id=y1>ef<span style="position:absolute">gh</span> ef <span style="position:absolute">gh</span></div>
<div id=y2>ef<span style="float:left">gh</span> ef<span style="display:block">gh</span>ij</div>
<div id=y3>ef<span style="display:inline-flex">gh</span>ij</div>
<div id=w1>a<span>b<div>c</div>d</span></div>
<div id=w2>ab<span style="float:left">x<img></span>cd ab<span style="display:inline-block">x<b></b></span>cd</div>
<div id=w3>ab<span style="display:inline-block">x<div>y</div></span>cd</div>
<div id=w4>ab<span style="display:contents">cd<b style="display:contents">ef</b></span>gh ab<!--c--><span></span>cd</div>
<div id=w5>ab<input>cd ab<button>xy</button>cd</div>
<div id=w6><span style="position:absolute">x</span>ab ab<span style="position:absolute"></span>cd</div>
<div id=u1 style="text-transform:uppercase">stra&#xdf;e &#x149; &#xfb01; &#x1fb3; &#xfb06; &#x390; i &#x131;</div>
<div id=u2 style="text-transform:lowercase">&#x130; &#x3a3;&#x391;&#x3a3; &#x3a3;&#x391;&#x3a3;. &#x3a3; A&#x3a3;b &#x391;&#x3a3;1</div>`
	chrome := map[string]string{
		"c1": "A\u2019b A\u2018b A\u2024b A.1 1.A A:1 A\ufe52b A\uff07b A\u05f3b A\u05f4b A\u2027b A\u00b7b",
		"c2": "FooBar \u00c9lan \u00dftra\u00dfe \u01c5emal \u0149x \ufb01ne A\u00adb X\u00a0Y A\u2013B \u00bdX \u2167x \u2460X X\u00b2Y",
		"c3": "Ab'cd 'Ab' \u2018Ab\u2019 \"Ab\" A'1 1'A A''B A'.B A.'B .Ab ..Ab A..B",
		"c4": "\u65e5\u672c Abc\u65e5 \u30ab\u30bfAbc \u0132ssel \u01c8ubljana I\u00e7 \ud55cA \u0e01a \u3042A \u1100a A\u3005B A\u30fcB \uff21\uff42 \uff21_\uff42",
		"c5": "A_b _ab 3rd A1b Ab_ _1a A\u203fb \u00c9x E\u0301x E\u0301X A\u200bB A\u200db A\u2060b",
		"c6": "A:B A\ufe55B A\uff1aB A\uff0eB A\ufe50B A;B A,B A\u0387b A\ufe13b \u24b6b \u01f2 \u01c5a \u1fbcx \u2c6fb",
		"x1": "Abc", "x2": "Ab\nCd", "x3": "XYz", "x4": "A'B A'b", "x5": "A\nB AbCd", "x6": "abcd", "x7": "AbCd",
		"x8": "Ab\ncd Ef\ngh\nij", "x9": "Abc DEf",
		"y1": "Ef\ngh\n Ef\nGh", "y2": "Ef\nGh\n Ef\nGh\nIj", "y3": "EfGhij",
		"w1": "Ab\nC\nd", "w2": "Ab\nX\nCd AbXcd", "w3": "AbX\nY\ncd", "w4": "Abcdefgh Abcd", "w5": "AbCd Abxycd",
		"w6": "X\nab Ab\ncd",
		"u1": "STRASSE \u02bcN FI \u0391\u0399 ST \u0399\u0308\u0301 I I",
		"u2": "i\u0307 \u03c3\u03b1\u03c2 \u03c3\u03b1\u03c2. \u03c3 a\u03c3b \u03b1\u03c21",
	}
	p, err := Open([]byte(src), Options{Width: 800, Height: 600, Scripting: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for id, want := range chrome {
		if got := p.ElementByID(id).InnerText(); got != want {
			t.Errorf("%s: %+q, Chrome's %+q", id, got, want)
		}
	}
}

// TestTextTransformLayout checks that layout draws text transformed as
// innerText gives it: each line as wide as its text as Chrome transforms
// it, written out.
func TestTextTransformLayout(t *testing.T) {
	var src strings.Builder
	src.WriteString(`<!doctype html><meta charset=utf-8><style>div{display:inline-block;font:16px sans-serif}</style><body>`)
	cases := [][2]string{
		{`world-wide x.y a:b a_b fooBar`, `World-Wide X.Y A:B A_b FooBar`},
		{`x<span style="display:inline-block">y</span>z ab<span style="position:absolute;top:0">x</span>cd`, `X<span style="display:inline-block">Y</span>z Ab<span style="position:absolute;top:0">X</span>cd`},
		{`<span style="text-transform:uppercase">stra&#xdf;e &#xfb01;x</span>`, `STRASSE FIX`},
	}
	for i, c := range cases {
		fmt.Fprintf(&src, `<div id=a%d style="text-transform:capitalize">%s</div><br><div id=b%d>%s</div><br>`, i, c[0], i, c[1])
	}
	p, err := Open([]byte(src.String()), Options{Width: 800, Height: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for i := range cases {
		a, b := p.ElementByID(fmt.Sprint("a", i)).Rects(), p.ElementByID(fmt.Sprint("b", i)).Rects()
		if len(a) != 1 || len(b) != 1 || a[0][2] != b[0][2] {
			t.Errorf("case %d: %v, Chrome's text %v", i, a, b)
		}
	}
}
