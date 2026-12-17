package css

import (
	"bytes"
	"strings"

	"github.com/samyfodil/avrid/pagemem"
)

// PseudoArg is the pseudo-element getComputedStyle's argument s names, as
// Blink's CSSSelectorParser::ParsePseudoElement reads it, tokenized into
// a: PseudoElementNone for the element's own style, PseudoOther for one
// Chrome styles that avrid matches no rules for, named name in lower case,
// and ok false for a string that names none, whose style has no values.
func PseudoArg(a *pagemem.Arena, s string) (kind uint8, name string, ok bool) {
	toks := pagemem.NewVec[Token](a, len(s)/4+8)
	Tokenize(a, a.Bytes([]byte(s)), uint32(len(s)), &toks)
	t := toks.Slice()
	colons := 0
	for colons < 2 && t[colons].Kind == Colon {
		colons++
	}
	t = t[colons:]
	if t[0].Kind == Ident {
		name := Text(a.Memory(), &t[0])
		if bytes.ContainsFunc(name, func(r rune) bool { return r >= 0x80 }) || t[1].Kind != EOF {
			return 0, "", false
		}
		// The old pseudo-elements take one colon or none.
		if k := legacyPseudoElement(name); k != 0 {
			return k, "", true
		}
		lower := strings.ToLower(string(name))
		if colons == 2 && (strings.HasPrefix(lower, "-webkit-") && !webkitScrollbar(lower) || strings.HasPrefix(lower, "-internal-")) {
			return PseudoElementNone, "", true
		}
	}
	if colons != 2 {
		return PseudoElementNone, "", colons == 0
	}
	switch t[0].Kind {
	case Ident:
		if t[1].Kind != EOF {
			return 0, "", false
		}
		switch name := strings.ToLower(string(Text(a.Memory(), &t[0]))); name {
		case "marker":
			return PseudoMarker, "", true
		case "backdrop":
			return PseudoBackdrop, "", true
		case "placeholder":
			return PseudoPlaceholder, "", true
		case "selection":
			return PseudoSelection, "", true
		case "file-selector-button":
			return PseudoFileButton, "", true
		case "cue":
			return PseudoElementNone, "", true
		case "target-text":
			return PseudoTargetText, "", true
		case "spelling-error":
			return PseudoSpellingError, "", true
		case "grammar-error":
			return PseudoGrammarError, "", true
		case "view-transition", "column", "details-content",
			"checkmark", "picker-icon", "scroll-marker-group":
			return PseudoOther, name, true
		default:
			if webkitScrollbar(name) {
				return PseudoOther, name, true
			}
		}
	case Function:
		name := strings.ToLower(string(Text(a.Memory(), &t[0])))
		i := 1
		for t[i].Kind == Whitespace {
			i++
		}
		// Most take one identifier, ::scroll-button() also *.
		ident := t[i].Kind == Ident
		star := t[i].Kind == Delim && t[i].Ref == '*'
		empty := t[i].Kind == RParen
		if ident || star {
			i++
		}
		for t[i].Kind == Whitespace {
			i++
		}
		one := t[i].Kind == RParen && t[i+1].Kind == EOF
		switch name {
		case "part", "slotted":
			depth := 1
			for i = 1; t[i].Kind != EOF && depth > 0; i++ {
				switch t[i].Kind {
				case Function, LParen:
					depth++
				case RParen:
					depth--
				}
			}
			return PseudoElementNone, "", !empty && depth == 0 && t[i].Kind == EOF
		case "highlight", "picker", "view-transition-group", "view-transition-image-pair", "view-transition-old",
			"view-transition-new":
			if ident && one {
				return PseudoOther, name, true
			}
		case "scroll-button":
			if (ident || star) && one {
				return PseudoOther, name, true
			}
		}
	}
	return 0, "", false
}

// webkitScrollbar reports whether lower-case name is one of the scroll
// bar's pseudo-elements, which Blink knows apart from other -webkit- ones.
func webkitScrollbar(name string) bool {
	switch name {
	case "-webkit-scrollbar", "-webkit-scrollbar-button", "-webkit-scrollbar-corner", "-webkit-scrollbar-thumb",
		"-webkit-scrollbar-track", "-webkit-scrollbar-track-piece", "-webkit-resizer":
		return true
	}
	return false
}
