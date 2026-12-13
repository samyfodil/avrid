package font

import (
	"os"
	"path/filepath"
	"runtime"
	"unicode/utf8"
)

// emojiFiles are where each system keeps the font Chrome draws emoji in
// when the page's fonts lack them: Noto Color Emoji, which fontconfig
// finds on Linux, Apple Color Emoji on macOS and Segoe UI Emoji on
// Windows.
func emojiFiles() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"/System/Library/Fonts/Apple Color Emoji.ttc"}
	case "windows":
		dir := os.Getenv("WINDIR")
		if dir == "" {
			dir = `C:\Windows`
		}
		return []string{filepath.Join(dir, "Fonts", "seguiemj.ttf")}
	}
	return []string{
		"/usr/share/fonts/truetype/noto/NotoColorEmoji.ttf",
		"/usr/share/fonts/noto/NotoColorEmoji.ttf",
		"/usr/share/fonts/google-noto-emoji/NotoColorEmoji.ttf",
		"/usr/share/fonts/noto-emoji/NotoColorEmoji.ttf",
		"/usr/share/fonts/truetype/noto-color-emoji/NotoColorEmoji.ttf",
	}
}

// Emoji is the face of the system's emoji font, loaded the first time it
// is asked for, or -1 if there is none.
func (c *Cache) Emoji() int {
	c.emojiOnce.Do(func() {
		c.emoji = -1
		for _, name := range emojiFiles() {
			b, err := os.ReadFile(name)
			if err != nil {
				continue
			}
			if k, err := c.AddFace(b, 0); err == nil {
				c.emoji = int(k)
				return
			}
		}
	})
	return c.emoji
}

func inRanges(rs [][2]rune, r rune) bool {
	lo, hi := 0, len(rs)
	for lo < hi {
		m := (lo + hi) / 2
		switch {
		case r < rs[m][0]:
			hi = m
		case r > rs[m][1]:
			lo = m + 1
		default:
			return true
		}
	}
	return false
}

// IsEmoji reports whether r has the Emoji property.
func IsEmoji(r rune) bool { return r >= 0x23 && inRanges(emojiRanges[:], r) }

// EmojiPresentation reports whether r is drawn as emoji by default
// (Emoji_Presentation).
func EmojiPresentation(r rune) bool { return r >= 0x231a && inRanges(emojiPresentationRanges[:], r) }

// ExtPict reports whether r is Extended_Pictographic.
func ExtPict(r rune) bool { return r >= 0xa9 && inRanges(extPictRanges[:], r) }

// emojiVariation reports whether r followed by vs asks for emoji or text
// presentation, as Blink takes it: vs is VS15 or VS16 and r an emoji.
func emojiVariation(r, vs rune) bool {
	return (vs == 0xfe0e || vs == 0xfe0f) && IsEmoji(r)
}

func regionalIndicator(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }

func emojiModifier(r rune) bool { return r >= 0x1f3fb && r <= 0x1f3ff }

func keycapBase(r rune) bool { return r >= '0' && r <= '9' || r == '#' || r == '*' }

// Kinds of character to Blink's emoji segmenter.
const (
	esOther = iota
	esEmoji // drawn as text by default
	esPresentation
	esModifierBase
	esModifier
	esRegional
	esKeycapBase
	esKeycap
	esCircle
	esZWJ
	esVS15
	esVS16
	esTagBase
	esTag
	esTagTerm
)

func emojiKind(r rune) uint8 {
	switch {
	case r < 0x23:
		return esOther
	case r == 0x20e3:
		return esKeycap
	case r == 0x20e0:
		return esCircle
	case r == 0x200d:
		return esZWJ
	case r == 0xfe0e:
		return esVS15
	case r == 0xfe0f:
		return esVS16
	case r == 0x1f3f4:
		return esTagBase
	case r >= 0xe0030 && r <= 0xe0039, r >= 0xe0061 && r <= 0xe007a:
		return esTag
	case r == 0xe007f:
		return esTagTerm
	case inRanges(emojiModifierBaseRanges[:], r):
		return esModifierBase
	case emojiModifier(r):
		return esModifier
	case regionalIndicator(r):
		return esRegional
	case keycapBase(r):
		return esKeycapBase
	case EmojiPresentation(r):
		return esPresentation
	case IsEmoji(r):
		return esEmoji
	}
	return esOther
}

func anyEmoji(k uint8) bool {
	return k == esEmoji || k == esPresentation || k == esModifierBase || k == esKeycapBase || k == esTagBase
}

// EmojiSequence is the length of the sequence at the start of text that
// Blink's emoji segmenter (the grammar of Chrome 143's
// emoji_presentation_scanner) scans as one token, whether it is drawn as
// emoji, and whether it ends in a variation selector, which lets
// fallback ignore it if no font has the sequence. Emoji are characters
// drawn as emoji by default or able to take a skin tone, either followed
// by VS16 (a keycap base with its keycap too), skin tone, flag, tag and
// zero width joiner sequences of them, and those enclosed in a circle
// backslash; a character with the Emoji property followed by VS15 is
// text. Anything else is one character of text.
func EmojiSequence(text []byte) (n int, emoji, vs bool) {
	var ks [3]uint8
	var ns [3]int
	m := 0
	for i := 0; m < len(ks) && i < len(text); m++ {
		r, sz := utf8.DecodeRune(text[i:])
		ks[m], ns[m] = emojiKind(r), i+sz
		i += sz
	}
	if m == 0 {
		return 0, false, false
	}
	k0 := ks[0]
	if !anyEmoji(k0) && k0 != esRegional && k0 != esModifier {
		return ns[0], false, false
	}
	if m >= 2 && (ks[1] == esVS15 || ks[1] == esVS16) && anyEmoji(k0) {
		n = ns[1]
		if k0 == esKeycapBase && m >= 3 && ks[2] == esKeycap {
			n = ns[2]
		}
		if ks[1] == esVS15 {
			return n, false, true
		}
		if e := emojiRun(text); e > n {
			return e, true, false
		}
		return n, true, true
	}
	if e := emojiRun(text); e > 0 {
		return e, true, false
	}
	return ns[0], false, false
}

// emojiRun is the length of the emoji presentation sequence at the start
// of text, or 0.
func emojiRun(text []byte) int {
	at := func(i int) (uint8, int) {
		if i >= len(text) {
			return esOther, 0
		}
		r, sz := utf8.DecodeRune(text[i:])
		return emojiKind(r), sz
	}
	// element is the end of the longest zwj sequence element at i, or i.
	element := func(i int) int {
		k, sz := at(i)
		if !anyEmoji(k) {
			return i
		}
		switch k2, sz2 := at(i + sz); {
		case k2 == esVS16:
			if k3, sz3 := at(i + sz + sz2); k == esKeycapBase && k3 == esKeycap {
				return i + sz + sz2 + sz3
			}
			return i + sz + sz2
		case k == esModifierBase && k2 == esModifier:
			return i + sz + sz2
		}
		return i + sz
	}
	k, sz := at(0)
	best := 0
	switch k {
	case esPresentation, esTagBase, esModifierBase:
		best = sz
	}
	switch k2, sz2 := at(sz); {
	case k == esRegional && k2 == esRegional:
		best = sz + sz2
	case anyEmoji(k) && k2 == esCircle:
		best = sz + sz2
	case k == esTagBase && k2 == esTag:
		i := sz
		for {
			k, n := at(i)
			if k != esTag {
				if k == esTagTerm {
					best = i + n
				}
				break
			}
			i += n
		}
	}
	if e := element(0); e > 0 {
		if e > sz {
			best = max(best, e)
		}
		for {
			k, z := at(e)
			if k != esZWJ {
				break
			}
			n := element(e + z)
			if n == e+z {
				break
			}
			best, e = max(best, n), n
		}
	}
	return best
}
