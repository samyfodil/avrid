package pdf

import (
	"bytes"
	"errors"
	"fmt"
)

// Errors Open fails with.
var (
	ErrNotPDF = errors.New("pdf: not a PDF file")
	// ErrEncrypted is a file encrypted by a security handler other than
	// the standard one.
	ErrEncrypted = errors.New("pdf: the file is encrypted in a way not supported")
	// ErrPassword is a file that needs a password to open, or was given
	// a wrong one.
	ErrPassword = errors.New("pdf: the file needs a password")
	ErrNoPages  = errors.New("pdf: the file has no pages")
)

// Limits bound what a file may make the reader do.
type Limits struct {
	// Decoded is the most bytes the file's streams may decode to, all
	// together, while it is opened and while each page is drawn or read
	// (0: 1 GiB).
	Decoded int
	// Objects is the most objects the file may have (0: 1<<22).
	Objects int
	// Password opens an encrypted file, as its owner's or its user's;
	// empty, a file opens only if its user password is empty.
	Password string
}

// A Document is an open PDF file.
type Document struct {
	b       []byte
	xref    map[int]xrefEntry
	trailer Dict
	cache   map[int]Object
	busy    map[int]bool
	lim     Limits
	used    int // bytes decoded so far, against lim.Decoded
	// overBudget counts the streams not decoded for want of room.
	overBudget int
	crypt      *crypt
	pages      []Dict
	// pageOf is the index of the page of each page object's number.
	pageOf map[int]int
	stms   map[int]*objStream
	// genAP is the appearances made for pages' annotations, genSize
	// their bytes.
	genAP   map[int]*pageAP
	genSize int
	// fns is the functions loaded from streams, which shadings and
	// color spaces load again each time they are used.
	fns map[*Stream]*function
}

// xrefEntry is where object n is: at offset off in the file, or the
// index-th object of object stream stm.
type xrefEntry struct {
	off   int
	gen   int
	stm   int
	index int
	inStm bool
}

type objStream struct {
	data []byte
	offs []int // byte offset of each object, after First
	nums []int
}

// Open reads the structure of PDF file b, which it keeps: its cross
// reference tables or streams, following its incremental updates, or, if
// they are broken, the objects found in it as PDFium's
// CPDF_Parser::RebuildCrossRef finds them; and its page tree.
func Open(b []byte, lim Limits) (d *Document, err error) {
	defer func() {
		if r := recover(); r != nil {
			d, err = nil, fmt.Errorf("pdf: %v", r)
		}
	}()
	if lim.Decoded <= 0 {
		lim.Decoded = 1 << 30
	}
	if lim.Objects <= 0 {
		lim.Objects = 1 << 22
	}
	// The header may follow up to 1024 bytes of junk (§7.5.2, PDFium's
	// GetHeaderOffset), whose offsets then count from it.
	h := bytes.Index(b[:min(len(b), 1024+8)], []byte("%PDF-"))
	if h < 0 {
		return nil, ErrNotPDF
	}
	d = &Document{b: b[h:], lim: lim, cache: map[int]Object{}, busy: map[int]bool{}, stms: map[int]*objStream{}}
	if !d.readXref() || d.catalog() == nil {
		d.rebuild()
	}
	if d.catalog() == nil {
		return nil, ErrNotPDF
	}
	if enc, ok := d.resolve(d.trailer["Encrypt"]).(Dict); ok {
		if err := d.decrypt(enc, lim.Password); err != nil {
			return nil, err
		}
	}
	d.collectPages()
	if len(d.pages) == 0 {
		d.rebuild()
		d.cache, d.stms = map[int]Object{}, map[int]*objStream{}
		d.collectPages()
		if len(d.pages) == 0 {
			return nil, ErrNoPages
		}
	}
	return d, nil
}

func (d *Document) catalog() Dict {
	c, _ := d.resolve(d.trailer["Root"]).(Dict)
	return c
}

// readXref reads the cross-reference sections from the last, following
// Prev, earlier sections giving way to later ones.
func (d *Document) readXref() bool {
	tail := d.b[max(0, len(d.b)-1024):]
	i := bytes.LastIndex(tail, []byte("startxref"))
	if i < 0 {
		return false
	}
	l := parser{lexer: lexer{b: tail, pos: i + 9}}
	t := l.next()
	off, ok := number(t.text)
	if !ok {
		return false
	}
	d.xref = map[int]xrefEntry{}
	seen := map[int]bool{}
	at, _ := off.(int64)
	for n := 0; at > 0 && at < int64(len(d.b)) && !seen[int(at)] && n < 1024; n++ {
		seen[int(at)] = true
		tr, ok := d.xrefSection(int(at))
		if !ok {
			return d.trailer != nil
		}
		if d.trailer == nil {
			d.trailer = tr
		}
		// A hybrid file's table names the stream with the objects it
		// leaves out (§7.5.8.4), which come before those of earlier
		// sections.
		if s, ok := num(tr["XRefStm"]); ok && !seen[int(s)] {
			seen[int(s)] = true
			d.xrefSection(int(s))
		}
		p, ok := num(tr["Prev"])
		if !ok {
			break
		}
		at = int64(p)
	}
	return d.trailer != nil
}

// xrefSection reads the table or stream at off into d.xref, keeping the
// entries already there, and gives its trailer.
func (d *Document) xrefSection(off int) (Dict, bool) {
	p := parser{lexer: lexer{b: d.b, pos: off}, refs: true}
	p.skip()
	if bytes.HasPrefix(d.b[p.pos:], []byte("xref")) {
		p.pos += 4
		return d.xrefTable(&p)
	}
	o, ok := d.objectAt(off, -1)
	s, isStream := o.(*Stream)
	if !ok || !isStream {
		return nil, false
	}
	return d.xrefStream(s)
}

func (d *Document) xrefTable(p *parser) (Dict, bool) {
	for {
		p.skip()
		if bytes.HasPrefix(d.b[p.pos:], []byte("trailer")) {
			p.pos += 7
			o, _, _ := p.object(0)
			tr, ok := o.(Dict)
			return tr, ok
		}
		start, ok1 := number(p.next().text)
		count, ok2 := number(p.next().text)
		s, _ := start.(int64)
		c, _ := count.(int64)
		if !ok1 || !ok2 || s < 0 || c < 0 || s+c > int64(d.lim.Objects) {
			return nil, false
		}
		for k := int64(0); k < c; k++ {
			o, ok1 := number(p.next().text)
			g, ok2 := number(p.next().text)
			t := p.next()
			if !ok1 || !ok2 || t.kind != 'w' {
				return nil, false
			}
			n := int(s + k)
			if _, have := d.xref[n]; have {
				continue
			}
			off, _ := o.(int64)
			gen, _ := g.(int64)
			if string(t.text) == "n" && off > 0 {
				d.xref[n] = xrefEntry{off: int(off), gen: int(gen)}
			} else {
				d.xref[n] = xrefEntry{off: -1}
			}
		}
	}
}

// xrefStream reads cross-reference stream s (§7.5.8).
func (d *Document) xrefStream(s *Stream) (Dict, bool) {
	data, err := d.decode(s)
	if err != nil {
		return nil, false
	}
	w, _ := s.Dict["W"].(Array)
	if len(w) < 3 {
		return nil, false
	}
	var ws [3]int
	row := 0
	for i := range ws {
		v, _ := num(w[i])
		if v < 0 || v > 8 {
			return nil, false
		}
		ws[i] = int(v)
		row += ws[i]
	}
	if row == 0 {
		return nil, false
	}
	size, _ := num(s.Dict["Size"])
	index := Array{int64(0), int64(size)}
	if a, ok := s.Dict["Index"].(Array); ok {
		index = a
	}
	field := func(b []byte, def int) int {
		if len(b) == 0 {
			return def
		}
		v := 0
		for _, c := range b {
			v = v<<8 | int(c)
		}
		return v
	}
	pos := 0
	for i := 0; i+1 < len(index); i += 2 {
		start, _ := num(index[i])
		count, _ := num(index[i+1])
		if start < 0 || count < 0 || start+count > float64(d.lim.Objects) {
			return nil, false
		}
		for k := 0; k < int(count); k++ {
			if pos+row > len(data) {
				return s.Dict, true
			}
			r := data[pos : pos+row]
			pos += row
			typ := field(r[:ws[0]], 1)
			f2 := field(r[ws[0]:ws[0]+ws[1]], 0)
			f3 := field(r[ws[0]+ws[1]:], 0)
			n := int(start) + k
			if _, have := d.xref[n]; have {
				continue
			}
			switch typ {
			case 1:
				d.xref[n] = xrefEntry{off: f2, gen: f3}
			case 2:
				d.xref[n] = xrefEntry{stm: f2, index: f3, inStm: true}
			default:
				d.xref[n] = xrefEntry{off: -1}
			}
		}
	}
	return s.Dict, true
}

// rebuild finds the objects of a file whose cross references are broken
// by scanning it for "n g obj", the last of each number winning, and its
// trailer from its last trailer dictionary or else its catalog.
func (d *Document) rebuild() {
	d.xref = map[int]xrefEntry{}
	d.cache = map[int]Object{}
	var trailer Dict
	b := d.b
	for i := 0; i < len(b); {
		j := bytes.Index(b[i:], []byte("obj"))
		if j < 0 {
			break
		}
		j += i
		i = j + 3
		if i < len(b) && isRegular(b[i]) {
			continue
		}
		// Back over "n g ".
		k := j
		for k > 0 && isSpace(b[k-1]) {
			k--
		}
		g0 := k
		for k > 0 && b[k-1] >= '0' && b[k-1] <= '9' {
			k--
		}
		if k == g0 {
			continue
		}
		gen := atoi(b[k:g0])
		for k > 0 && isSpace(b[k-1]) {
			k--
		}
		n0 := k
		for k > 0 && b[k-1] >= '0' && b[k-1] <= '9' {
			k--
		}
		if k == n0 || k > 0 && isRegular(b[k-1]) {
			continue
		}
		n := atoi(b[k:n0])
		if n <= 0 || n > d.lim.Objects {
			continue
		}
		d.xref[n] = xrefEntry{off: k, gen: gen}
	}
	for i := 0; ; {
		j := bytes.Index(b[i:], []byte("trailer"))
		if j < 0 {
			break
		}
		p := parser{lexer: lexer{b: b, pos: i + j + 7}, refs: true}
		if o, _, _ := p.object(0); o != nil {
			if t, ok := o.(Dict); ok && t["Root"] != nil {
				trailer = t
			}
		}
		i += j + 7
	}
	// Objects in object streams.
	for n := range d.xref {
		if s, ok := d.resolve(Ref{n, d.xref[n].gen}).(*Stream); ok && s.Dict["Type"] == Name("ObjStm") {
			if os := d.objStream(n); os != nil {
				for i, m := range os.nums {
					if _, have := d.xref[m]; !have && m > 0 && m <= d.lim.Objects {
						d.xref[m] = xrefEntry{stm: n, index: i, inStm: true}
					}
				}
			}
		}
		if s, ok := d.resolve(Ref{n, d.xref[n].gen}).(*Stream); ok && s.Dict["Type"] == Name("XRef") && trailer == nil && s.Dict["Root"] != nil {
			trailer = s.Dict
		}
	}
	if trailer == nil || d.catalog2(trailer) == nil {
		trailer = Dict{}
		for n := range d.xref {
			if c, ok := d.resolve(Ref{n, d.xref[n].gen}).(Dict); ok && c["Type"] == Name("Catalog") {
				trailer["Root"] = Ref{n, d.xref[n].gen}
				break
			}
		}
		if d.trailer != nil {
			trailer["Encrypt"] = d.trailer["Encrypt"]
			trailer["ID"] = d.trailer["ID"]
		}
	}
	d.trailer = trailer
	d.cache = map[int]Object{}
}

func (d *Document) catalog2(t Dict) Dict {
	c, _ := d.resolve(t["Root"]).(Dict)
	return c
}

func atoi(b []byte) int {
	v := 0
	for _, c := range b {
		if v > 1<<30 {
			return -1
		}
		v = v*10 + int(c-'0')
	}
	return v
}

// resolve follows o if it is a reference, to the object it names, nil if
// none.
func (d *Document) resolve(o Object) Object {
	for range 8 {
		r, ok := o.(Ref)
		if !ok {
			return o
		}
		o = d.get(r.Num)
	}
	return nil
}

// get is object n.
func (d *Document) get(n int) Object {
	if o, ok := d.cache[n]; ok {
		return o
	}
	if d.busy[n] {
		return nil
	}
	e, ok := d.xref[n]
	if !ok || e.off < 0 && !e.inStm {
		return nil
	}
	d.busy[n] = true
	defer delete(d.busy, n)
	var o Object
	if e.inStm {
		if s := d.objStream(e.stm); s != nil && e.index < len(s.offs) && s.nums[e.index] == n {
			p := parser{lexer: lexer{b: s.data, pos: s.offs[e.index]}, refs: true}
			o, _, _ = p.object(0)
		} else if s != nil {
			for i, m := range s.nums {
				if m == n {
					p := parser{lexer: lexer{b: s.data, pos: s.offs[i]}, refs: true}
					o, _, _ = p.object(0)
					break
				}
			}
		}
	} else {
		o, _ = d.objectAt(e.off, n)
		if d.crypt != nil {
			o = d.crypt.object(o, Ref{n, e.gen})
		}
	}
	d.cache[n] = o
	return o
}

// objectAt parses the indirect object at off, which should be object
// want (-1 for any), and its stream if it has one.
func (d *Document) objectAt(off, want int) (Object, bool) {
	if off < 0 || off >= len(d.b) {
		return nil, false
	}
	p := parser{lexer: lexer{b: d.b, pos: off}, refs: true}
	n, ok1 := number(p.next().text)
	if _, ok := number(p.next().text); !ok || !ok1 {
		return nil, false
	}
	if t := p.next(); t.kind != 'w' || string(t.text) != "obj" {
		return nil, false
	}
	if v, _ := n.(int64); want >= 0 && int(v) != want {
		return nil, false
	}
	o, _, ok := p.object(0)
	if !ok {
		return nil, false
	}
	dict, isDict := o.(Dict)
	if !isDict {
		return o, true
	}
	t := p.tok()
	if t.kind != 'w' || string(t.text) != "stream" {
		return o, true
	}
	pos := p.pos
	// The data starts after the end of line that follows the keyword.
	if pos < len(d.b) && d.b[pos] == '\r' {
		pos++
	}
	if pos < len(d.b) && d.b[pos] == '\n' {
		pos++
	}
	end := -1
	if l, ok := num(d.resolveLength(dict["Length"], want)); ok && l >= 0 && pos+int(l) <= len(d.b) {
		end = pos + int(l)
		// A Length that does not reach endstream is wrong; look for it.
		q := end
		for q < len(d.b) && isSpace(d.b[q]) {
			q++
		}
		if !bytes.HasPrefix(d.b[q:], []byte("endstream")) {
			end = -1
		}
	}
	if end < 0 {
		e := bytes.Index(d.b[pos:], []byte("endstream"))
		if e < 0 {
			end = len(d.b)
		} else {
			end = pos + e
			if end > pos && d.b[end-1] == '\n' {
				end--
			}
			if end > pos && d.b[end-1] == '\r' {
				end--
			}
		}
	}
	s := &Stream{Dict: dict, Raw: d.b[pos:end]}
	if want >= 0 {
		s.ref = Ref{Num: want}
	}
	return s, true
}

// resolveLength is a stream's Length, which may be an object of its own,
// but not the stream itself.
func (d *Document) resolveLength(o Object, self int) Object {
	if r, ok := o.(Ref); ok && r.Num == self {
		return nil
	}
	return d.resolve(o)
}

// objStream is object stream n, parsed (§7.5.7).
func (d *Document) objStream(n int) *objStream {
	if s, ok := d.stms[n]; ok {
		return s
	}
	d.stms[n] = nil
	st, ok := d.resolve(Ref{Num: n, Gen: d.xref[n].gen}).(*Stream)
	if !ok {
		return nil
	}
	data, err := d.decode(st)
	if err != nil {
		return nil
	}
	count, _ := num(st.Dict["N"])
	first, _ := num(st.Dict["First"])
	if count < 0 || count > float64(d.lim.Objects) || first < 0 || int(first) > len(data) {
		return nil
	}
	s := &objStream{data: data}
	p := parser{lexer: lexer{b: data[:int(first)]}}
	for range int(count) {
		a, ok1 := number(p.next().text)
		b, ok2 := number(p.next().text)
		if !ok1 || !ok2 {
			break
		}
		an, _ := a.(int64)
		bn, _ := b.(int64)
		if bn < 0 || int(first)+int(bn) > len(data) {
			break
		}
		s.nums = append(s.nums, int(an))
		s.offs = append(s.offs, int(first)+int(bn))
	}
	d.stms[n] = s
	return s
}
