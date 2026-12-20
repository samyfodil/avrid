package html

import "unsafe"

//go:generate go run ./internal/genentities -o entities_table.go

type entity struct{ name, value string }

const (
	longestEntity = 32 // without the ';'
	longestLegacy = 6  // the longest name that matches without a ';'
)

// entityTable is an open-addressing hash table of indexes+1 into entities.
var entityTable = func() (tab [4096]uint16) {
	for i := range entities {
		h := entityHash(sbytes(entities[i].name))
		for tab[h] != 0 {
			h = (h + 1) & (len(tab) - 1)
		}
		tab[h] = uint16(i + 1)
	}
	return tab
}()

func entityHash(name []byte) int {
	h := uint32(2166136261)
	for _, c := range name {
		h = (h ^ uint32(c)) * 16777619
	}
	return int((h ^ h>>12) & 4095)
}

func lookupEntity(name []byte) (string, bool) {
	for h := entityHash(name); ; h = (h + 1) & (len(entityTable) - 1) {
		i := entityTable[h]
		if i == 0 {
			return "", false
		}
		if e := &entities[i-1]; e.name == string(name) {
			return e.value, true
		}
	}
}

// namedCharRef matches the longest named reference at pos, just past '&'.
func (t *tokenizer) namedCharRef() {
	rest := t.src[t.pos:]
	n := 0
	for n < len(rest) && n < longestEntity && isAlnumInt(int(rest[n])) {
		n++
	}
	if n == len(rest) {
		t.ranOut = true
	}
	var val string
	matched := 0
	if n < len(rest) && rest[n] == ';' {
		if v, ok := lookupEntity(rest[:n+1]); ok {
			val, matched = v, n+1
		}
	}
	for l := min(n, longestLegacy); matched == 0 && l > 0; l-- {
		if v, ok := lookupEntity(rest[:l]); ok {
			val, matched = v, l
		}
	}
	if matched == 0 {
		t.flushCharRef([]byte("&"))
		t.state = sAmbiguousAmpersand
		return
	}
	t.pos += matched
	t.state = t.returnState
	if t.inAttrValue() && rest[matched-1] != ';' && matched < len(rest) &&
		(rest[matched] == '=' || isAlnumInt(int(rest[matched]))) {
		t.flushCharRef([]byte("&"))
		t.flushCharRef(rest[:matched])
		return
	}
	t.flushCharRef(unsafe.Slice(unsafe.StringData(val), len(val)))
}

// c1Replacements maps numeric references to C1 controls 0x80-0x9F to the
// windows-1252 characters authors meant.
var c1Replacements = [32]rune{
	0x20AC, 0x81, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021,
	0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0x8D, 0x017D, 0x8F,
	0x90, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014,
	0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0x9D, 0x017E, 0x0178,
}

func numericRef(c int) rune {
	switch {
	case c == 0, c > 0x10FFFF, c >= 0xD800 && c <= 0xDFFF:
		return 0xFFFD
	case c >= 0x80 && c <= 0x9F:
		return c1Replacements[c-0x80]
	}
	return rune(c)
}

// CharRef decodes the character reference at the start of s, just past
// its '&', as Blink's ConsumeHTMLEntity does: the characters it stands
// for and how many bytes of s it takes, or 0 if s starts none. In an
// attribute a named reference without its ';' followed by '=' or an
// alphanumeric is none. A numeric reference needs no ';'.
func CharRef(s []byte, attr bool) (string, int) {
	if len(s) == 0 {
		return "", 0
	}
	if c := s[0]; isAlphaInt(int(c)) {
		n := 0
		for n < len(s) && n < longestEntity && isAlnumInt(int(s[n])) {
			n++
		}
		if n < len(s) && s[n] == ';' {
			if v, ok := lookupEntity(s[:n+1]); ok {
				return v, n + 1
			}
		}
		for l := min(n, longestLegacy); l > 0; l-- {
			if v, ok := lookupEntity(s[:l]); ok {
				if attr && l < len(s) && (s[l] == '=' || isAlnumInt(int(s[l]))) {
					return "", 0
				}
				return v, l
			}
		}
		return "", 0
	} else if c != '#' {
		return "", 0
	}
	i, base := 1, 10
	if i < len(s) && s[i]|0x20 == 'x' {
		base = 16
		i++
	}
	start, code := i, 0
	for ; i < len(s); i++ {
		d := int(s[i]) - '0'
		if d >= 10 || d < 0 {
			if base == 10 || s[i]|0x20 < 'a' || s[i]|0x20 > 'f' {
				break
			}
			d = int(s[i]|0x20-'a') + 10
		}
		if code <= 0x10FFFF {
			code = code*base + d
		}
	}
	if i == start {
		return "", 0
	}
	if i < len(s) && s[i] == ';' {
		i++
	}
	return string(numericRef(code)), i
}
