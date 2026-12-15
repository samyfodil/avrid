package gpu

// A vertexArray is what a vertex array object of OES_vertex_array_object
// keeps: each attribute's array and the element buffer. The attributes'
// constant values are the context's.
type vertexArray struct {
	attribs [16]attrib
	elemBuf uint32
}

func (g *GL) CreateVertexArray() uint32 {
	id := g.id()
	g.vertexArrays[id] = &vertexArray{}
	return id
}

func (g *GL) DeleteVertexArray(id uint32) {
	if id == 0 || g.vertexArrays[id] == nil {
		return
	}
	if g.vao == id {
		g.BindVertexArray(0)
	}
	delete(g.vertexArrays, id)
}

// BindVertexArray keeps the arrays of the vertex array object bound in it
// and takes those of id, 0 being the default one.
func (g *GL) BindVertexArray(id uint32) {
	to := g.vertexArrays[id]
	if to == nil {
		g.fail(InvalidOperation)
		return
	}
	from := g.vertexArrays[g.vao]
	for i := range g.attribs {
		a := &g.attribs[i]
		if from != nil {
			from.attribs[i] = attrib{enabled: a.enabled, buf: a.buf, size: a.size, typ: a.typ, normalized: a.normalized,
				stride: a.stride, offset: a.offset, divisor: a.divisor}
		}
		t := to.attribs[i]
		a.enabled, a.buf, a.size, a.typ, a.normalized, a.stride, a.offset, a.divisor =
			t.enabled, t.buf, t.size, t.typ, t.normalized, t.stride, t.offset, t.divisor
	}
	if from != nil {
		from.elemBuf = g.elemBuf
	}
	g.elemBuf, g.vao = to.elemBuf, id
}
