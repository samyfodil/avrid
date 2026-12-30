package pdf

// Changing a document as read: its objects replaced, added or taken
// away, which it then resolves, draws and writes (Write) as changed.

// Object is object n as the document has it now, nil if it has none.
func (d *Document) Object(n int) Object { return d.get(n) }

// SetObject puts o in place of object n, or adds it as object n; nil
// takes the object away. A page's object changes the page, and the
// appearances made for annotations that lack one are made again. The
// document keeps o, which is not to be changed after.
func (d *Document) SetObject(n int, o Object) {
	if n <= 0 {
		return
	}
	d.cache[n] = o
	d.genAP, d.genSize = nil, 0
	if _, ok := d.pageOf[n]; ok {
		d.collectPages()
	}
}

// ResetObject has object n as the file has it again.
func (d *Document) ResetObject(n int) {
	delete(d.cache, n)
	d.genAP, d.genSize = nil, 0
	if _, ok := d.pageOf[n]; ok {
		d.collectPages()
	}
}

// NewObject is the number of an object the document does not have yet,
// held for SetObject.
func (d *Document) NewObject() int {
	n := d.maxObject() + 1
	d.cache[n] = nil
	return n
}

// maxObject is the highest object number the document has or held.
func (d *Document) maxObject() int {
	m := 0
	for n := range d.xref {
		m = max(m, n)
	}
	for n := range d.cache {
		m = max(m, n)
	}
	if s, ok := num(d.resolve(d.trailer["Size"])); ok && int(s)-1 > m && s < 1<<23 {
		m = int(s) - 1
	}
	return m
}

// Decoded is stream s's data, its filters undone.
func (d *Document) Decoded(s *Stream) ([]byte, error) { return d.decode(s) }

// Root is the document's catalog's object number.
func (d *Document) Root() int {
	r, _ := d.trailer["Root"].(Ref)
	return r.Num
}

// PageObject is the object number of page i, 0 if it is not one of its
// own.
func (d *Document) PageObject(i int) int {
	for n, k := range d.pageOf {
		if k == i {
			return n
		}
	}
	return 0
}

// Clone is a copy of the dictionary, its values shared.
func (dict Dict) Clone() Dict {
	out := make(Dict, len(dict)+2)
	for k, v := range dict {
		out[k] = v
	}
	return out
}

// PageMatrix is the transform from page i's default user space to its
// space as the viewer has it: points, y down, from its crop box's top
// left, turned by its rotation.
func (d *Document) PageMatrix(i int) [6]float64 {
	if i < 0 || i >= len(d.pages) {
		return [6]float64{1, 0, 0, 1, 0, 0}
	}
	return d.pageMatrix(i, 1, 1, 0)
}

// Resolve is o, or the object it refers to.
func (d *Document) Resolve(o Object) Object { return d.resolve(o) }
