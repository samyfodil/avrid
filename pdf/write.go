package pdf

import (
	"bytes"
	"compress/zlib"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
)

// Write writes the document whole, as it is now, as Chrome 143's viewer
// saves a PDF (PDFium's CPDF_Creator, FPDF_SaveAsCopy without flags):
// not as an incremental update but every object again under its number,
// object and cross-reference streams left out, each object in a classic
// cross-reference table, lines ended with CR LF, dictionaries' keys in
// order, streams without filters compressed, and a new file identifier.
// An encrypted document stays encrypted with its key.
func (d *Document) Write(w io.Writer) error {
	var b bytes.Buffer
	b.WriteString("%PDF-" + d.Version() + "\r\n%\xa1\xb3\xc5\xd7\r\n")
	encNum := 0
	if r, ok := d.trailer["Encrypt"].(Ref); ok {
		encNum = r.Num
	}
	top := d.maxObject()
	offs := make(map[int]int)
	var zw *zlib.Writer
	for n := 1; n <= top; n++ {
		o := d.get(n)
		if o == nil {
			continue
		}
		if s, ok := o.(*Stream); ok {
			if t, _ := d.resolve(s.Dict["Type"]).(Name); t == "ObjStm" || t == "XRef" {
				continue
			}
		}
		if dict, ok := o.(Dict); ok {
			if _, lin := dict["Linearized"]; lin {
				continue
			}
		}
		var c *crypt
		if n != encNum {
			c = d.crypt
		}
		obj, err := d.writable(o, n, c, &zw)
		if err != nil {
			return err
		}
		offs[n] = b.Len()
		b.WriteString(strconv.Itoa(n))
		b.WriteString(" 0 obj\r\n")
		writeObject(&b, obj, c, n)
		b.WriteString("\r\nendobj\r\n")
	}
	xref := b.Len()
	b.WriteString("xref\r\n")
	nums := make([]int, 0, len(offs)+1)
	nums = append(nums, 0)
	for n := range offs {
		nums = append(nums, n)
	}
	sort.Ints(nums)
	for i := 0; i < len(nums); {
		j := i + 1
		for j < len(nums) && nums[j] == nums[j-1]+1 {
			j++
		}
		fmt.Fprintf(&b, "%d %d\r\n", nums[i], j-i)
		for _, n := range nums[i:j] {
			if n == 0 {
				b.WriteString("0000000000 65535 f\r\n")
			} else {
				fmt.Fprintf(&b, "%010d 00000 n\r\n", offs[n])
			}
		}
		i = j
	}
	b.WriteString("trailer\r\n<<")
	for _, k := range []Name{"Info", "Root"} {
		if v, ok := d.trailer[k]; ok {
			writeName(&b, k)
			writeObject(&b, v, nil, 0)
		}
	}
	fmt.Fprintf(&b, "/Size %d", top+1)
	if encNum > 0 {
		fmt.Fprintf(&b, "/Encrypt %d 0 R ", encNum)
	}
	id := make([]byte, 16)
	rand.Read(id)
	first := id
	if old, ok := d.resolve(d.trailer["ID"]).(Array); ok && len(old) > 0 {
		if s, ok := d.resolve(old[0]).(String); ok && len(s) > 0 {
			first = s
		}
	}
	fmt.Fprintf(&b, "/ID[<%X><%X>]>>\r\nstartxref\r\n%d\r\n%%%%EOF\r\n", []byte(first), id, xref)
	_, err := w.Write(b.Bytes())
	return err
}

// writable is object o, number n, as it is written: a stream with its
// data as written, a stream without filters compressed (CPDF_FlateEncoder),
// encrypted with c as the file's are; *zw is the compressor, made once.
func (d *Document) writable(o Object, n int, c *crypt, zw **zlib.Writer) (Object, error) {
	s, ok := o.(*Stream)
	if !ok {
		return o, nil
	}
	dict := s.Dict.Clone()
	raw := s.Raw
	fromFile := s.ref.Num != 0
	_, filtered := dict["Filter"]
	if !filtered {
		data := raw
		if fromFile && d.crypt != nil {
			data = d.crypt.stream(s, raw)
		}
		var z bytes.Buffer
		if *zw == nil {
			*zw = zlib.NewWriter(&z)
		} else {
			(*zw).Reset(&z)
		}
		(*zw).Write(data)
		if err := (*zw).Close(); err != nil {
			return nil, err
		}
		raw = z.Bytes()
		dict["Filter"] = Name("FlateDecode")
		delete(dict, "DecodeParms")
		if c != nil {
			raw = c.encrypt(raw, Ref{Num: n}, c.stmAES, c.stmNone)
		}
	} else if c != nil && !fromFile {
		raw = c.encrypt(raw, Ref{Num: n}, c.stmAES, c.stmNone)
	}
	dict["Length"] = int64(len(raw))
	return &Stream{Dict: dict, Raw: raw, ref: s.ref}, nil
}

// encrypt is b encrypted for object r, as the file's security handler
// encrypts (§7.6.3): RC4, or AES-CBC after a random IV.
func (c *crypt) encrypt(b []byte, r Ref, aesMode, none bool) []byte {
	if none {
		return b
	}
	k := c.objKey(r, aesMode)
	if !aesMode {
		return rc4Bytes(k, b)
	}
	blk, err := aes.NewCipher(k)
	if err != nil {
		return b
	}
	pad := 16 - len(b)%16
	out := make([]byte, 16+len(b)+pad)
	rand.Read(out[:16])
	copy(out[16:], b)
	for i := range pad {
		out[16+len(b)+i] = byte(pad)
	}
	cipher.NewCBCEncrypter(blk, out[:16]).CryptBlocks(out[16:], out[16:])
	return out
}

// writeObject writes o as CPDF_Object::WriteTo does: numbers, booleans,
// null and references after a space (a reference with one after it too),
// the others right after what came before; strings encrypted with c for
// object n.
func writeObject(b *bytes.Buffer, o Object, c *crypt, n int) {
	switch v := o.(type) {
	case nil:
		b.WriteString(" null")
	case bool:
		if v {
			b.WriteString(" true")
		} else {
			b.WriteString(" false")
		}
	case int64:
		b.WriteByte(' ')
		b.WriteString(strconv.FormatInt(v, 10))
	case int:
		b.WriteByte(' ')
		b.WriteString(strconv.Itoa(v))
	case float64:
		b.WriteByte(' ')
		b.Write(appendNum(b.AvailableBuffer(), v))
	case Ref:
		fmt.Fprintf(b, " %d 0 R ", v.Num)
	case Name:
		writeName(b, v)
	case String:
		if c != nil && !c.strNone {
			v = String(c.encrypt(v, Ref{Num: n}, c.strAES, false))
		}
		writeString(b, v)
	case Array:
		b.WriteByte('[')
		for _, x := range v {
			writeObject(b, x, c, n)
		}
		b.WriteByte(']')
	case Dict:
		writeDict(b, v, c, n)
	case *Stream:
		writeDict(b, v.Dict, c, n)
		b.WriteString("stream\r\n")
		b.Write(v.Raw)
		b.WriteString("\r\nendstream")
	}
}

func writeDict(b *bytes.Buffer, v Dict, c *crypt, n int) {
	keys := make([]string, 0, len(v))
	for k := range v {
		keys = append(keys, string(k))
	}
	sort.Strings(keys)
	b.WriteString("<<")
	for _, k := range keys {
		writeName(b, Name(k))
		writeObject(b, v[Name(k)], c, n)
	}
	b.WriteString(">>")
}

// writeString writes s as a literal string (PDF_EncodeString).
func writeString(b *bytes.Buffer, s String) { b.Write(appendString(b.AvailableBuffer(), s)) }

// appendString appends s as a literal string, as PDF_EncodeString writes
// one: parentheses and backslashes escaped, CR and LF as \r and \n.
func appendString(b []byte, s []byte) []byte {
	b = append(b, '(')
	for _, ch := range s {
		b = appendStringByte(b, ch)
	}
	return append(b, ')')
}

func appendStringByte(b []byte, ch byte) []byte {
	switch ch {
	case '(', ')', '\\':
		return append(b, '\\', ch)
	case '\r':
		return append(b, `\r`...)
	case '\n':
		return append(b, `\n`...)
	}
	return append(b, ch)
}

func writeName(b *bytes.Buffer, n Name) {
	b.Write(appendName(append(b.AvailableBuffer(), '/'), n))
}

// appendName appends name n without its slash, its irregular characters
// as #xx (PDF_NameEncode).
func appendName(b []byte, n Name) []byte {
	for i := 0; i < len(n); i++ {
		ch := n[i]
		if ch <= 0x20 || ch >= 0x7f || ch == '#' || isDelim(ch) {
			b = append(b, '#', "0123456789ABCDEF"[ch>>4], "0123456789ABCDEF"[ch&15])
		} else {
			b = append(b, ch)
		}
	}
	return b
}

// appendNum appends a real number as Chrome 143's PDFium writes one, in an
// object (CPDF_Number) and in the content it makes (WriteFloat): as a
// float, to eight significant digits, without a leading zero.
func appendNum(b []byte, v float64) []byte {
	f := float64(float32(v))
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return append(b, '0')
	}
	if f == math.Trunc(f) && math.Abs(f) < 1<<31 {
		return strconv.AppendInt(b, int64(f), 10)
	}
	n := len(b)
	b = strconv.AppendFloat(b, f, 'g', 8, 64)
	if bytes.IndexByte(b[n:], 'e') >= 0 {
		b = strconv.AppendFloat(b[:n], f, 'f', -1, 32)
	}
	if bytes.IndexByte(b[n:], '.') >= 0 {
		b = bytes.TrimRight(b, "0")
	}
	switch {
	case len(b)-n > 1 && b[n] == '0':
		b = append(b[:n], b[n+1:]...)
	case len(b)-n > 2 && b[n] == '-' && b[n+1] == '0':
		b = append(b[:n+1], b[n+2:]...)
	}
	return b
}
