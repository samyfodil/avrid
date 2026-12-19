package audio

import "math"

type vec3 struct{ x, y, z float32 }

// rad2degF is the float Rad2deg's 180.0f / kPiFloat.
const rad2degF = float32(180) / float32(math.Pi)

func (a vec3) sub(b vec3) vec3 { return vec3{a.x - b.x, a.y - b.y, a.z - b.z} }

func (a vec3) scale(s float32) vec3 {
	return vec3{float32(a.x * s), float32(a.y * s), float32(a.z * s)}
}

func dot3(a, b vec3) float32 { return float32(a.x*b.x) + float32(a.y*b.y) + float32(a.z*b.z) }

func (a vec3) lengthSq() float64 {
	return float64(float64(a.x)*float64(a.x)) + float64(float64(a.y)*float64(a.y)) + float64(float64(a.z)*float64(a.z))
}

func (a vec3) length() float32 { return float32(math.Sqrt(a.lengthSq())) }

// cross is gfx::CrossProduct, in doubles.
func cross3(a, b vec3) vec3 {
	dx, dy, dz := float64(a.x), float64(a.y), float64(a.z)
	return vec3{
		float32(float64(dy*float64(b.z)) - float64(dz*float64(b.y))),
		float32(float64(dz*float64(b.x)) - float64(dx*float64(b.z))),
		float32(float64(dx*float64(b.y)) - float64(dy*float64(b.x))),
	}
}

// normalized is gfx::Vector3dF::GetNormalized.
func (a vec3) normalized() (vec3, bool) {
	l := a.lengthSq()
	if l < 1e-6*1e-6 {
		return a, false
	}
	s := float32(math.Sqrt(l))
	return vec3{a.x / s, a.y / s, a.z / s}, true
}

// angleDeg is gfx::AngleBetweenVectorsInDegrees.
func angleDeg(a, b vec3) float32 {
	c := dot3(a, b) / a.length() / b.length()
	c = float32(math.Max(math.Min(float64(c), 1), -1))
	return acosf(c) * 180 / float32(math.Pi)
}

func finiteOrZero(x float64) float64 {
	if math.IsInf(x, 0) || x != x {
		return 0
	}
	return x
}

// azimuthElevation is PannerHandler::CalculateAzimuthElevation.
func azimuthElevation(pos, lpos vec3, fwd, up vec3) (float64, float64) {
	sl, ok := pos.sub(lpos).normalized()
	if !ok {
		return 0, 0
	}
	right, _ := cross3(fwd, up).normalized()
	fn, _ := fwd.normalized()
	u := cross3(right, fn)
	proj, _ := sl.sub(u.scale(dot3(sl, u))).normalized()
	c := dot3(proj, right)
	if c >= 1 {
		c = 1
	} else if c <= -1 {
		c = -1
	}
	az := finiteOrZero(float64(acosf(c) * rad2degF))
	if float64(dot3(proj, fn)) < 0 {
		az = 360 - az
	}
	if az >= 0 && az <= 270 {
		az = 90 - az
	} else {
		az = 450 - az
	}
	el := finiteOrZero(90 - float64(angleDeg(sl, u)))
	if el > 90 {
		el = 180 - el
	} else if el < -90 {
		el = -180 - el
	}
	return az, el
}

// Distance models, as PannerNode.distanceModel.
const (
	DistanceLinear = iota
	DistanceInverse
	DistanceExponential
)

// Panning models, as PannerNode.panningModel.
const (
	PanEqualPower = iota
	PanHRTF
)

type pannerSettings struct {
	distModel               int
	ref, maxDist, rolloff   float64
	inner, outer, outerGain float64
}

func (p *pannerSettings) distanceGain(d float64) float64 {
	switch p.distModel {
	case DistanceLinear:
		dref, dmax := min(p.ref, p.maxDist), max(p.ref, p.maxDist)
		d = clamp64(d, dref, dmax)
		if dref == dmax {
			return 1 - p.rolloff
		}
		return 1.0 - float64(clamp64(p.rolloff, 0, 1)*(d-dref))/(dmax-dref)
	case DistanceInverse:
		if p.ref == 0 {
			return 0
		}
		d = max(d, p.ref)
		return p.ref / (p.ref + float64(max(p.rolloff, 0)*(d-p.ref)))
	}
	if p.ref == 0 {
		return 0
	}
	d = max(d, p.ref)
	return fdPow(d/p.ref, -max(p.rolloff, 0))
}

func (p *pannerSettings) coneGain(src vec3, orient vec3, lpos vec3) float64 {
	if (orient == vec3{}) || (p.inner == 360 && p.outer == 360) {
		return 1
	}
	angle := math.Abs(float64(angleDeg(lpos.sub(src), orient)))
	in, out := math.Abs(p.inner)/2, math.Abs(p.outer)/2
	switch {
	case angle <= in:
		return 1
	case angle >= out:
		return p.outerGain
	}
	x := (angle - in) / (out - in)
	return (1.0 - x) + float64(p.outerGain*x)
}

func (p *pannerSettings) distanceConeGain(pos, orient, lpos vec3) float32 {
	d := float64(pos.sub(lpos).length())
	return float32(float64(p.distanceGain(d) * p.coneGain(pos, orient, lpos)))
}

// equalPowerGains is EqualPowerPanner::CalculateDesiredGain.
func equalPowerGains(az float64, channels int) (float64, float64) {
	az = clamp64(az, -180, 180)
	if az < -90 {
		az = -180 - az
	} else if az > 90 {
		az = 180 - az
	}
	var pos float64
	switch {
	case channels == 1:
		pos = (az + 90) / 180
	case az <= 0:
		pos = (az + 90) / 90
	default:
		pos = az / 90
	}
	return fdCos(math.Pi / 2 * pos), fdSin(math.Pi / 2 * pos)
}

// equalPower pans frames with one azimuth, or one per frame.
func equalPower(az []float64, in, out *bus, frames int) {
	l := in.ch[0].data
	r := l
	if in.channels() > 1 {
		r = in.ch[1].data
	}
	dl, dr := out.ch[0].mutable(), out.ch[1].mutable()
	mono := in.channels() == 1
	var gl, gr, a float64
	for k := range frames {
		if k < len(az) {
			a = az[k]
			if len(az) == 1 {
				a = clamp64(a, -180, 180)
				if a < -90 {
					a = -180 - a
				} else if a > 90 {
					a = 180 - a
				}
			}
			gl, gr = equalPowerGains(az[k], in.channels())
		}
		x := float64(l[k])
		if mono {
			dl[k] = float32(x * gl)
			dr[k] = float32(x * gr)
			continue
		}
		y := float64(r[k])
		if a <= 0 {
			dl[k] = float32(x + float64(y*gl))
			dr[k] = float32(y * gr)
		} else {
			dl[k] = float32(x * gl)
			dr[k] = float32(y + float64(x*gr))
		}
	}
}

// panner is PannerHandler with the equal-power panner.
type panner struct {
	base
	pannerSettings
	model                  int
	px, py, pz, ox, oy, oz *Param
	lastPos, lastOrient    vec3
	azDirty, gainDirty     bool
	azimuth, elevation     float64
	gain                   float32
	vals                   [6][]float32
	az                     []float64
	gains                  []float32
	listener               *Listener
}

// NewPanner is a PannerNode: its position and orientation params.
func (c *Context) NewPanner() (*Node, [6]*Param) {
	p := func(name string, def float32) *Param {
		return c.newParam("Panner."+name, def, -maxFloat, maxFloat, true, false)
	}
	k := &panner{
		pannerSettings: pannerSettings{distModel: DistanceInverse, ref: 1, maxDist: 10000, rolloff: 1, inner: 360, outer: 360},
		px:             p("positionX", 0), py: p("positionY", 0), pz: p("positionZ", 0),
		ox: p("orientationX", 1), oy: p("orientationY", 0), oz: p("orientationZ", 0),
		az:       make([]float64, quantum),
		gains:    make([]float32, quantum),
		listener: c.listener,
	}
	for i := range k.vals {
		k.vals[i] = make([]float32, quantum)
	}
	n := c.newNode(k, []int{1}, []int{2})
	n.count, n.mode = 2, ModeClampedMax
	return n, [6]*Param{k.px, k.py, k.pz, k.ox, k.oy, k.oz}
}

func (n *Node) panner() *panner { return n.impl.(*panner) }

// PanningModel and SetPanningModel are panningModel. HRTF renders as
// equal-power for now.
func (n *Node) PanningModel() int { return n.panner().model }

func (n *Node) SetPanningModel(m int) { n.panner().model = m }

// DistanceModel and SetDistanceModel are distanceModel.
func (n *Node) DistanceModel() int { return n.panner().distModel }

func (n *Node) SetDistanceModel(m int) { n.panner().distModel = m }

// PannerSettings reports refDistance, maxDistance, rolloffFactor,
// coneInnerAngle, coneOuterAngle and coneOuterGain.
func (n *Node) PannerSettings() [6]float64 {
	p := n.panner()
	return [6]float64{p.ref, p.maxDist, p.rolloff, p.inner, p.outer, p.outerGain}
}

// SetPannerSetting sets one of PannerSettings' values by index, with the
// setters' checks.
func (n *Node) SetPannerSetting(i int, v float64) error {
	p := n.panner()
	switch i {
	case 0:
		if v < 0 {
			return &Error{"RangeError", minBound("refDistance", v, 0)}
		}
		p.ref = v
	case 1:
		if v <= 0 {
			return &Error{"RangeError", minBound("maxDistance", v, 0)}
		}
		p.maxDist = v
	case 2:
		if v < 0 {
			return &Error{"RangeError", minBound("rolloffFactor", v, 0)}
		}
		p.rolloff = v
	case 3:
		p.inner = v
	case 4:
		p.outer = v
	case 5:
		if v < 0 || v > 1 {
			return &Error{"InvalidStateError", outsideRange("coneOuterGain", v, 0, true, 1, true)}
		}
		p.outerGain = v
	}
	p.gainDirty = true
	return nil
}

func (k *panner) params() [6]*Param { return [6]*Param{k.px, k.py, k.pz, k.ox, k.oy, k.oz} }

func (k *panner) processOnlyParams(n *Node, frames int) {
	for i, p := range k.params() {
		p.sampleAccurateValues(k.vals[i][:frames])
	}
}

func paramNow(p *Param) float32 {
	if p.audioRate {
		return p.finalValue()
	}
	return p.audioValue()
}

func (k *panner) position() vec3 { return vec3{paramNow(k.px), paramNow(k.py), paramNow(k.pz)} }

func (k *panner) orientation() vec3 { return vec3{paramNow(k.ox), paramNow(k.oy), paramNow(k.oz)} }

func (k *panner) process(n *Node, frames int) {
	out := n.outputs[0].bus
	in := n.inputs[0].bus()
	l := k.listener
	accurate, aRate := false, false
	for _, p := range k.params() {
		accurate = accurate || p.hasSampleAccurateValues()
		aRate = aRate || p.audioRate
	}
	for _, p := range l.params() {
		accurate = accurate || p.hasSampleAccurateValues()
		aRate = aRate || p.audioRate
	}
	if accurate && aRate {
		for i, p := range k.params() {
			p.sampleAccurateValues(k.vals[i][:frames])
		}
		lv := l.quantumValues(frames)
		for i := range frames {
			pos := vec3{k.vals[0][i], k.vals[1][i], k.vals[2][i]}
			orient := vec3{k.vals[3][i], k.vals[4][i], k.vals[5][i]}
			lpos := vec3{lv[0][i], lv[1][i], lv[2][i]}
			fwd := vec3{lv[3][i], lv[4][i], lv[5][i]}
			up := vec3{lv[6][i], lv[7][i], lv[8][i]}
			k.az[i], _ = azimuthElevation(pos, lpos, fwd, up)
			k.gains[i] = k.distanceConeGain(pos, orient, lpos)
		}
		if frames > 0 {
			k.azimuth, k.gain = k.az[frames-1], k.gains[frames-1]
		}
		equalPower(k.az[:frames], in, out, frames)
		copyWithGains(out, out, k.gains[:frames])
		return
	}
	pos, orient := k.position(), k.orientation()
	if pos != k.lastPos || orient != k.lastOrient {
		k.lastPos, k.lastOrient = pos, orient
		k.azDirty, k.gainDirty = true, true
	}
	lpos := vec3{l.last[0], l.last[1], l.last[2]}
	if k.azDirty || l.dirty {
		k.azimuth, k.elevation = azimuthElevation(pos, lpos, vec3{l.last[3], l.last[4], l.last[5]}, vec3{l.last[6], l.last[7], l.last[8]})
		k.azDirty = false
	}
	equalPower([]float64{k.azimuth}, in, out, frames)
	if k.gainDirty || l.dirty {
		k.gain = k.distanceConeGain(pos, orient, lpos)
		k.gainDirty = false
	}
	copyWithGain(out, out, k.gain)
}
