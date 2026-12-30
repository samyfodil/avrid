package pdf

import (
	"bytes"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Info is the document's information dictionary (§14.3.3), its text
// strings decoded: Title, Author, Subject, Keywords, Creator, Producer,
// CreationDate and ModDate as the file gives them, those it lacks
// absent. Chrome's viewer shows these, not the XMP metadata.
func (d *Document) Info() (out map[string]string) {
	out = map[string]string{}
	defer func() {
		if recover() != nil {
			out = map[string]string{}
		}
	}()
	info, _ := d.resolve(d.trailer["Info"]).(Dict)
	for _, k := range [...]Name{"Title", "Author", "Subject", "Keywords", "Creator", "Producer", "CreationDate", "ModDate"} {
		if s, ok := d.resolve(info[k]).(String); ok {
			out[string(k)] = TextString(s)
		}
	}
	return out
}

// Version is the PDF version the file's header gives, as PDFium's
// FPDF_GetFileVersion reads it: "1.7" for "%PDF-1.7".
func (d *Document) Version() string {
	h := d.b[min(len(d.b), 5):min(len(d.b), 16)]
	i := 0
	for i < len(h) && (h[i] >= '0' && h[i] <= '9' || h[i] == '.') {
		i++
	}
	return string(h[:i])
}

// Linearized reports whether the file is linearized for fast web view
// (Annex F): its first object a linearization dictionary.
func (d *Document) Linearized() bool {
	head := d.b[:min(len(d.b), 1024)]
	i := bytes.Index(head, []byte("obj"))
	if i < 0 {
		return false
	}
	j := bytes.Index(head[i:], []byte("endobj"))
	if j < 0 {
		j = len(head) - i
	}
	return bytes.Contains(head[i:i+j], []byte("/Linearized"))
}

// TextString decodes a text string (§7.9.2.2): UTF-16BE or UTF-8 after
// their byte order marks, else PDFDocEncoding.
func TextString(s String) string { return string(textString(s)) }

// textString is text string s's characters (TextString).
func textString(s []byte) []rune {
	switch {
	case len(s) >= 2 && s[0] == 0xfe && s[1] == 0xff:
		u := make([]uint16, 0, len(s)/2)
		for k := 2; k+1 < len(s); k += 2 {
			u = append(u, uint16(s[k])<<8|uint16(s[k+1]))
		}
		return utf16.Decode(u)
	case len(s) >= 3 && s[0] == 0xef && s[1] == 0xbb && s[2] == 0xbf:
		return []rune(strings.ToValidUTF8(string(s[3:]), "\uFFFD"))
	}
	out := make([]rune, len(s))
	for k, c := range s {
		r := rune(c)
		switch {
		case c >= 0x18 && c <= 0x1f:
			r = pdfDocLow[c-0x18]
		case c >= 0x80 && c <= 0xa0:
			r = pdfDocHigh[c-0x80]
		case c == 0xad:
			r = utf8.RuneError
		}
		out[k] = r
	}
	return out
}

// The characters of PDFDocEncoding that are not Latin-1's (Annex D.2).
var (
	pdfDocLow  = [8]rune{'˘', 'ˇ', 'ˆ', '˙', '˝', '˛', '˚', '˜'}
	pdfDocHigh = [33]rune{'•', '†', '‡', '…', '—', '–', 'ƒ', '⁄', '‹', '›', '−', '‰', '„', '“', '”', '‘',
		'’', '‚', '™', 'ﬁ', 'ﬂ', 'Ł', 'Œ', 'Š', 'Ÿ', 'Ž', 'ı', 'ł', 'œ', 'š', 'ž', utf8.RuneError, '€'}
)
