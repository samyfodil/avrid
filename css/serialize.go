package css

import (
	"strconv"
	"unicode/utf8"

	"github.com/samyfodil/avrid/pagemem"
)

// AppendTokens appends to b the CSS text of tokens t, viewing m, as
// Chrome serializes a custom property's value: whitespace at either end
// left out, a run of it inside as one space, a number as written and a
// dimension's or percentage's in its shortest form.
func AppendTokens(b []byte, m *pagemem.Memory, t []Token) []byte {
	for len(t) > 0 && t[0].Kind == Whitespace {
		t = t[1:]
	}
	for len(t) > 0 && t[len(t)-1].Kind == Whitespace {
		t = t[:len(t)-1]
	}
	for i := range t {
		x := &t[i]
		switch x.Kind {
		case Ident:
			b = appendIdent(b, Text(m, x))
		case Function:
			b = append(appendIdent(b, Text(m, x)), '(')
		case AtKeyword:
			b = appendIdent(append(b, '@'), Text(m, x))
		case Hash:
			b = appendName(append(b, '#'), Text(m, x))
		case String:
			b = appendString(b, Text(m, x))
		case URL:
			b = append(b, "url("...)
			for _, c := range Text(m, x) {
				switch {
				case c == '(' || c == ')' || c == '"' || c == '\'' || c == '\\' || isWS(c):
					b = append(b, '\\', c)
				default:
					b = append(b, c)
				}
			}
			b = append(b, ')')
		case Delim:
			b = utf8.AppendRune(b, rune(x.Ref))
		case Number:
			if x.Len > 0 {
				b = append(b, Text(m, x)...)
			} else {
				b = appendNum(b, x)
			}
		case Percentage:
			b = append(appendNum(b, x), '%')
		case Dimension:
			b = appendName(appendNum(b, x), Text(m, x))
		case Whitespace:
			b = append(b, ' ')
		case CDO:
			b = append(b, "<!--"...)
		case CDC:
			b = append(b, "-->"...)
		case Colon:
			b = append(b, ':')
		case Semicolon:
			b = append(b, ';')
		case Comma:
			b = append(b, ',')
		case LBracket:
			b = append(b, '[')
		case RBracket:
			b = append(b, ']')
		case LParen:
			b = append(b, '(')
		case RParen:
			b = append(b, ')')
		case LBrace:
			b = append(b, '{')
		case RBrace:
			b = append(b, '}')
		}
	}
	return b
}

func appendNum(b []byte, x *Token) []byte {
	if x.Flag&FlagSign != 0 && x.Num >= 0 {
		b = append(b, '+')
	}
	return strconv.AppendFloat(b, x.Num, 'f', -1, 64)
}

// appendIdent serializes an identifier as CSSOM does.
func appendIdent(b []byte, s []byte) []byte {
	if len(s) == 1 && s[0] == '-' {
		return append(b, '\\', '-')
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isDigit(c) && (i == 0 || i == 1 && s[0] == '-') {
			b = appendCodeEscape(b, c)
			continue
		}
		b = appendNameByte(b, c)
	}
	return b
}

// appendName serializes the code points of a name, escaping those that
// are not name code points.
func appendName(b []byte, s []byte) []byte {
	for _, c := range s {
		b = appendNameByte(b, c)
	}
	return b
}

func appendNameByte(b []byte, c byte) []byte {
	switch {
	case c == 0:
		return utf8.AppendRune(b, utf8.RuneError)
	case c < 0x20 || c == 0x7f:
		return appendCodeEscape(b, c)
	case c >= 0x80 || c == '-' || c == '_' || isDigit(c) || c|0x20 >= 'a' && c|0x20 <= 'z':
		return append(b, c)
	}
	return append(b, '\\', c)
}

func appendCodeEscape(b []byte, c byte) []byte {
	b = append(b, '\\')
	b = strconv.AppendUint(b, uint64(c), 16)
	return append(b, ' ')
}

// appendString serializes a string as CSSOM does, in double quotes.
func appendString(b []byte, s []byte) []byte {
	b = append(b, '"')
	for _, c := range s {
		switch {
		case c == 0:
			b = utf8.AppendRune(b, utf8.RuneError)
		case c < 0x20 || c == 0x7f:
			b = appendCodeEscape(b, c)
		case c == '"' || c == '\\':
			b = append(b, '\\', c)
		default:
			b = append(b, c)
		}
	}
	return append(b, '"')
}
