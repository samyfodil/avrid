package audio

// A Listener is AudioListenerHandler: the listener's position, forward
// and up vectors as params.
type Listener struct {
	ctx                                *Context
	PosX, PosY, PosZ, FwdX, FwdY, FwdZ *Param
	UpX, UpY, UpZ                      *Param
	last                               [9]float32
	dirty                              bool
	vals                               [9][]float32
	valsAt                             int
}

func newListener(c *Context) *Listener {
	p := func(name string, def float32) *Param {
		return c.newParam("AudioListener."+name, def, -maxFloat, maxFloat, true, false)
	}
	l := &Listener{ctx: c,
		PosX: p("positionX", 0), PosY: p("positionY", 0), PosZ: p("positionZ", 0),
		FwdX: p("forwardX", 0), FwdY: p("forwardY", 0), FwdZ: p("forwardZ", -1),
		UpX: p("upX", 0), UpY: p("upY", 1), UpZ: p("upZ", 0),
	}
	l.last = l.values()
	l.valsAt = -1
	return l
}

func (l *Listener) params() [9]*Param {
	return [9]*Param{l.PosX, l.PosY, l.PosZ, l.FwdX, l.FwdY, l.FwdZ, l.UpX, l.UpY, l.UpZ}
}

func (l *Listener) values() [9]float32 {
	var v [9]float32
	for i, p := range l.params() {
		v[i] = p.value
	}
	return v
}

// update is AudioListenerHandler::UpdateState: whether the listener moved
// since the last quantum.
func (l *Listener) update() {
	var v [9]float32
	for i, p := range l.params() {
		v[i] = p.audioValue()
	}
	l.dirty = v != l.last
	l.last = v
}

// quantumValues is the listener's params' sample-accurate values for the
// current quantum, computed once per quantum.
func (l *Listener) quantumValues(frames int) *[9][]float32 {
	if l.valsAt != l.ctx.frame || l.vals[0] == nil {
		for i, p := range l.params() {
			if l.vals[i] == nil {
				l.vals[i] = make([]float32, quantum)
			}
			p.sampleAccurateValues(l.vals[i][:frames])
		}
		l.valsAt = l.ctx.frame
	}
	return &l.vals
}

// Params are the listener's params: position, forward and up.
func (l *Listener) Params() []*Param {
	p := l.params()
	return p[:]
}
