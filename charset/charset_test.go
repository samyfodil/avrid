package charset

import (
	"testing"
	"unicode/utf8"
)

func TestLookup(t *testing.T) {
	for _, c := range []struct {
		label string
		want  Encoding
		ok    bool
	}{
		{"utf-8", UTF8, true},
		{" \tUTF8\n", UTF8, true},
		{"unicode-1-1-utf-8", UTF8, true},
		{"latin1", Windows1252, true},
		{"ISO-8859-1", Windows1252, true},
		{"us-ascii", Windows1252, true},
		{"csisolatin2", ISO8859_2, true},
		{"iso-8859-8-i", ISO8859_8I, true},
		{"koi8-ru", KOI8U, true},
		{"x-sjis", ShiftJIS, true},
		{"gb2312", GBK, true},
		{"x-x-big5", Big5, true},
		{"cseucpkdfmtjapanese", EUCJP, true},
		{"iso-2022-kr", Replacement, true},
		{"utf-16", UTF16LE, true},
		{"unicodefffe", UTF16BE, true},
		{"x-user-defined", XUserDefined, true},
		{"utf-7", 0, false},
		{"", 0, false},
		{"utf 8", 0, false},
		{"a-label-that-is-much-too-long", 0, false},
	} {
		if e, ok := Lookup([]byte(c.label)); e != c.want || ok != c.ok {
			t.Errorf("Lookup(%q) = %v, %v; want %v, %v", c.label, e, ok, c.want, c.ok)
		}
	}
	if Windows1252.String() != "windows-1252" || ShiftJIS.String() != "Shift_JIS" {
		t.Errorf("names: %v, %v", Windows1252, ShiftJIS)
	}
}

func TestBOM(t *testing.T) {
	for _, c := range []struct {
		src  string
		want Encoding
		n    int
	}{
		{"\xef\xbb\xbfa", UTF8, 3},
		{"\xfe\xff", UTF16BE, 2},
		{"\xff\xfea", UTF16LE, 2},
		{"\xef\xbb", 0, 0},
		{"a", 0, 0},
	} {
		if e, n := BOM([]byte(c.src)); e != c.want || n != c.n {
			t.Errorf("BOM(%q) = %v, %d; want %v, %d", c.src, e, n, c.want, c.n)
		}
	}
}

func TestDecode(t *testing.T) {
	for _, c := range []struct {
		enc       Encoding
		src, want string
	}{
		{Windows1252, "caf\xe9 \x80\x81\x9f", "café €\u0081Ÿ"},
		{Windows1251, "\xcf\xf0\xe8", "При"},
		{KOI8R, "\xf0\xd2\xc9", "При"},
		{ISO8859_7, "\xca\xe1", "Κα"},
		{ISO8859_8I, "\xf9", "ש"},
		{Windows874, "\xdb", "\ufffd"},
		{Macintosh, "\x8e\xa7", "éß"},
		{IBM866, "\x8f\xb0", "П░"},
		{XUserDefined, "a\x80\xff", "a\uf780\uf7ff"},

		{ShiftJIS, "\x93\xfa\x96\x7b", "日本"},
		{ShiftJIS, "\xb6\\\x80", "ｶ\\\u0080"},
		{ShiftJIS, "\xf0\x40", "\ue000"},
		{ShiftJIS, "\x93 a\x93", "\ufffd a\ufffd"},
		{ShiftJIS, "\x93\x80\x93\x7f", "凍\ufffd\x7f"},
		{EUCJP, "\xc6\xfc\xcb\xdc\x8e\xb6", "日本ｶ"},
		{EUCJP, "\x8f\xb0\xa1", "丂"},
		{EUCJP, "\xc6a\xc6", "\ufffda\ufffd"},
		{ISO2022JP, "a\x1b$B\x46\x7c\x4b\x5c\x1b(B b", "a日本 b"},
		{ISO2022JP, "\x1b(J\\~\x1b(I\x36", "¥‾ｶ"},
		{ISO2022JP, "\x1b(B\x1b(Ba", "\ufffda"},
		{ISO2022JP, "a\x1b", "a\ufffd"},
		{ISO2022JP, "a\x1b$", "a\ufffd$"},
		{ISO2022JP, "a\x1b$Z", "a\ufffd$Z"},
		{ISO2022JP, "\x1b$B\x46", "\ufffd"},
		{ISO2022JP, "\x1b$B\x46\x1b(Bz", "\ufffdz"},
		{ISO2022JP, "\x0e\x80", "\ufffd\ufffd"},
		{GBK, "\xd6\xd0\x80", "中€"},
		{GB18030, "\x81\x30\x81\x30", "\u0080"},
		{GB18030, "\x90\x30\x81\x30", "\U00010000"},
		{GB18030, "\x84\x31\xa4\x39", "\uffff"},
		{GB18030, "\x84\x31\xa5\x30", "\ufffd"},
		{GB18030, "\x81\x30\x20", "\ufffd0 "},
		{GB18030, "\x81\x30\x81\x20", "\ufffd0\ufffd "},
		{GB18030, "\x81\x30\x81", "\ufffd"},
		{GB18030, "\xff", "\ufffd"},
		{Big5, "\xa4\xa4\xa4\xe5", "中文"},
		{Big5, "\x88\x62\x88\xa5", "Ê\u0304ê\u030c"},
		{Big5, "\x87\x45", "\U00027267"},
		{Big5, "\xa4 \xa4", "\ufffd \ufffd"},
		{EUCKR, "\xc7\xd1\x8c\x63", "한똠"},
		{EUCKR, "\xc7\x20", "\ufffd "},
		{UTF16LE, "a\x00=\xd8\x00\xde", "a\U0001f600"},
		{UTF16BE, "\x00a\xd8=\xde\x00", "a\U0001f600"},
		{UTF16LE, "=\xd8a\x00", "\ufffda"},
		{UTF16LE, "\x00\xdca", "\ufffd\ufffd"},
		{UTF16BE, "\xd8=", "\ufffd"},
		{Replacement, "abc", "\ufffd"},
		{Replacement, "", ""},
		{UTF8, "caf\xc3\xa9\xff", "caf\xc3\xa9\xff"},
	} {
		got := string(Decode(nil, c.enc, []byte(c.src)))
		if got != c.want {
			t.Errorf("Decode(%v, %q) = %+q; want %+q", c.enc, c.src, got, c.want)
		}
		if n := DecodedLen(c.enc, []byte(c.src)); n != len(got) {
			t.Errorf("DecodedLen(%v, %q) = %d; want %d", c.enc, c.src, n, len(got))
		}
	}
}

func TestUnchanged(t *testing.T) {
	for _, c := range []struct {
		enc  Encoding
		src  string
		want bool
	}{
		{UTF8, "\xff", true},
		{Windows1252, "abc", true},
		{Windows1252, "ab\x80", false},
		{ShiftJIS, "abc", true},
		{ISO2022JP, "abc", true},
		{ISO2022JP, "a\x1b(Jb", false},
		{UTF16LE, "", false},
		{Replacement, "", false},
	} {
		if got := Unchanged(c.enc, []byte(c.src)); got != c.want {
			t.Errorf("Unchanged(%v, %q) = %v", c.enc, c.src, got)
		}
		if c.want && string(Decode(nil, c.enc, []byte(c.src))) != c.src {
			t.Errorf("Decode(%v, %q) changes it", c.enc, c.src)
		}
	}
}

func FuzzDecode(f *testing.F) {
	f.Add([]byte("\x1b$B\x46\x7c\x1b(Ia\x81\x30\x81\x30\x88\x62=\xd8"))
	f.Fuzz(func(t *testing.T, src []byte) {
		for e := range numEncodings {
			b := Decode(nil, e, src)
			if n := DecodedLen(e, src); n != len(b) {
				t.Fatalf("%v: DecodedLen %d, decoded %d bytes", e, n, len(b))
			}
			if e != UTF8 && !utf8.Valid(b) {
				t.Fatalf("%v: invalid UTF-8 %q", e, b)
			}
			if len(b) > 3*len(src)+3 {
				t.Fatalf("%v: %d bytes from %d", e, len(b), len(src))
			}
		}
	})
}
