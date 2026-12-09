package css

import (
	"fmt"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

func newArena(t testing.TB) *pagemem.Arena {
	m, err := pagemem.New(64 << 20)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	return pagemem.NewArena(m)
}

func tokenize(a *pagemem.Arena, src string) []Token {
	v := pagemem.NewVec[Token](a, 8)
	Tokenize(a, a.Bytes([]byte(src)), uint32(len(src)), &v)
	return v.Slice()
}

var kindNames = [...]string{"EOF", "ident", "func", "at", "hash", "str", "badstr", "url", "badurl",
	"delim", "num", "pct", "dim", "ws", "CDO", "CDC", ":", ";", ",", "[", "]", "(", ")", "{", "}"}

func dump(m *pagemem.Memory, toks []Token) string {
	var b strings.Builder
	for i := range toks {
		t := &toks[i]
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(kindNames[t.Kind])
		switch t.Kind {
		case Ident, Function, AtKeyword, String, URL:
			fmt.Fprintf(&b, "(%s)", Text(m, t))
		case Hash:
			fmt.Fprintf(&b, "(%s,%d)", Text(m, t), t.Flag&FlagID)
		case Delim:
			fmt.Fprintf(&b, "(%c)", rune(t.Ref))
		case Number, Percentage:
			fmt.Fprintf(&b, "(%g,%d)", t.Num, t.Flag&FlagInteger/FlagInteger)
		case Dimension:
			fmt.Fprintf(&b, "(%g%s)", t.Num, Text(m, t))
		}
	}
	return b.String()
}

func TestTokenize(t *testing.T) {
	a := newArena(t)
	for _, c := range []struct{ in, want string }{
		{`a{color:red}`, `ident(a) { ident(color) : ident(red) } EOF`},
		{`/* x */ .5em -1.5e2 +3 10% 4px`, `ws dim(0.5em) ws num(-150,0) ws num(3,1) ws pct(10,1) ws dim(4px) EOF`},
		{".5em", "dim(0.5em) EOF"},
		{`#id #1x "s\"t" 'u\
v'`, `hash(id,1) ws hash(1x,0) ws str(s"t) ws str(uv) EOF`},
		{`url( a b )`, `badurl EOF`},
		{`url( "a b" )`, `func(url) ws str(a b) ws ) EOF`},
		{`url(  x.png  )`, `url(x.png) EOF`},
		{`\61 bc \31 x`, `ident(abc) ws ident(1x) EOF`},
		{`--x: {a} -->`, `ident(--x) : ws { ident(a) } ws CDC EOF`},
		{`<!-- @media`, `CDO ws at(media) EOF`},
		{"\"a\nb\"", `badstr ws ident(b) str() EOF`},
		{`1e999 -1e999 1e-999`, `num(1e+300,0) ws num(-1e+300,0) ws num(0,0) EOF`},
		{`a\0 b \0b`, "ident(a\ufffdb) ws ident(\x0b) EOF"},
		{`u+1`, `ident(u) num(1,1) EOF`},
		{"\x00", "ident(\ufffd) EOF"},
		{`1.`, `num(1,1) delim(.) EOF`},
		{`--`, `ident(--) EOF`}, {`- -`, `delim(-) ws delim(-) EOF`},
		{`---a`, `ident(---a) EOF`},
		{`"unterminated`, `str(unterminated) EOF`},
	} {
		got := dump(a.Memory(), tokenize(a, c.in))
		if got != c.want {
			t.Errorf("%q:\n got %s\nwant %s", c.in, got, c.want)
		}
	}
}
