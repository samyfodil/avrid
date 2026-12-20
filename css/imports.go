package css

import (
	"bytes"

	"github.com/samyfodil/avrid/pagemem"
)

// Imports calls fn with the URL of each @import rule of style sheet src,
// whatever its conditions, up to the first rule with a block, past which
// none is valid. It tokenizes src in a.
func Imports(a *pagemem.Arena, src []byte, fn func(href []byte)) {
	if len(src) == 0 {
		return
	}
	m := a.Memory()
	at := a.Bytes(src)
	toks := pagemem.NewVec[Token](a, len(src)/4+16)
	Tokenize(a, at, uint32(len(src)), &toks)
	ts := toks.Slice()
	for i := 0; i < len(ts); i++ {
		switch t := &ts[i]; t.Kind {
		case LBrace:
			return
		case AtKeyword:
			if !bytes.EqualFold(Text(m, t), []byte("import")) {
				continue
			}
			j := i + 1
			for j < len(ts) && ts[j].Kind == Whitespace {
				j++
			}
			if j == len(ts) {
				return
			}
			switch n := &ts[j]; n.Kind {
			case String, URL:
				fn(Text(m, n))
			case Function:
				if bytes.EqualFold(Text(m, n), []byte("url")) && j+1 < len(ts) && ts[j+1].Kind == String {
					fn(Text(m, &ts[j+1]))
				}
			}
		}
	}
}
