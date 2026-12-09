package font

import (
	"errors"

	"github.com/samyfodil/avrid/inflate"
)

// maxWOFF bounds the font a WOFF file unpacks to.
const maxWOFF = maxFile

var errWOFF = errors.New("font: corrupt WOFF file")

// unWOFF unpacks a WOFF 1.0 file into the TrueType or OpenType file it
// holds.
func unWOFF(b []byte) ([]byte, error) {
	// Chrome's sanitizer turns away a file whose header gives another
	// length, or another size for the font it unpacks to.
	if len(b) < 44 || int64(be.Uint32(b[8:])) != int64(len(b)) {
		return nil, errWOFF
	}
	n := int(be.Uint16(b[12:]))
	if n == 0 || 44+20*n > len(b) {
		return nil, errWOFF
	}
	size := 12 + 16*n
	for i := range n {
		e := b[44+20*i:]
		off, clen, olen := be.Uint32(e[4:]), be.Uint32(e[8:]), be.Uint32(e[12:])
		if clen > olen || uint64(off)+uint64(clen) > uint64(len(b)) || olen > maxWOFF {
			return nil, errWOFF
		}
		size += int(olen+3) &^ 3
		if size > maxWOFF {
			return nil, errWOFF
		}
	}
	if int64(be.Uint32(b[16:])) != int64(size) {
		return nil, errWOFF
	}
	out := make([]byte, size)
	copy(out, b[4:8]) // the flavor: the sfnt version
	be.PutUint16(out[4:], uint16(n))
	var tabs *inflate.Tables
	pos := 12 + 16*n
	for i := range n {
		e := b[44+20*i:]
		off, clen, olen := be.Uint32(e[4:]), be.Uint32(e[8:]), be.Uint32(e[12:])
		d := out[12+16*i:]
		copy(d, e[:4])                         // tag
		be.PutUint32(d[4:], be.Uint32(e[16:])) // checksum
		be.PutUint32(d[8:], uint32(pos))
		be.PutUint32(d[12:], olen)
		src, dst := b[off:off+clen], out[pos:pos+int(olen)]
		if clen == olen {
			copy(dst, src)
		} else {
			if tabs == nil {
				tabs = new(inflate.Tables)
			}
			if err := inflate.Zlib(src, dst, tabs); err != nil {
				return nil, err
			}
		}
		pos += int(olen+3) &^ 3
	}
	return out, nil
}
