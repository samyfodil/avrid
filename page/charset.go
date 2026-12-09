package page

import (
	"bytes"

	"github.com/samyfodil/avrid/charset"
	"github.com/samyfodil/avrid/pagemem"
)

// decodeText is src decoded from e to UTF-8, in a's memory unless decoding
// leaves it as it is.
func decodeText(a *pagemem.Arena, e charset.Encoding, src []byte) []byte {
	if charset.Unchanged(e, src) {
		return src
	}
	return charset.Decode(arenaBytes(a, charset.DecodedLen(e, src)), e, src)
}

// decodeSheet decodes a style sheet fetched in the environment encoding
// env: its byte order mark or @charset rule overrides env.
func decodeSheet(a *pagemem.Arena, env charset.Encoding, data []byte) []byte {
	e, n := charset.BOM(data)
	if n == 0 {
		e = sheetCharset(data, env)
	}
	return decodeText(a, e, data[n:])
}

func sheetCharset(data []byte, env charset.Encoding) charset.Encoding {
	const at = `@charset "`
	if !bytes.HasPrefix(data, []byte(at)) {
		return env
	}
	rest := data[len(at):min(len(data), 1024)]
	i := bytes.Index(rest, []byte(`";`))
	if i < 0 {
		return env
	}
	e, ok := charset.Lookup(rest[:i])
	switch {
	case !ok:
		return env
	case e == charset.UTF16BE || e == charset.UTF16LE:
		return charset.UTF8
	}
	return e
}
