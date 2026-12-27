package aac

// windows is the long and short windows of a window shape.
func windows(kb bool, short bool) (long, sh []float32) {
	switch {
	case kb && short:
		return kbd960, kbd120
	case kb:
		return kbd1024, kbd128
	case short:
		return sine960, sine120
	}
	return sine1024, sine128
}

// imdctAndWindow is imdct_and_windowing, and imdct_and_windowing_960 for
// 960-sample frames: n is 1024 or 960.
func (d *Decoder) imdctAndWindow(c *channel, n int) {
	s := &c.ics
	in, out, saved := c.coeffs[:], c.output, c.saved[:]
	buf, temp := d.bufMDCT[:], d.temp[:]
	short := n == 960
	_, sw := windows(s.useKBWindow[0], short)
	lwp, swp := windows(s.useKBWindow[1], short)
	m := n / 8   // a short window's length
	h := m / 2   // half of it
	q := n/2 - h // where a short overlap starts
	if s.windowSequence[0] == eightShort {
		for i := 0; i < 8; i++ {
			d.mdctShort.transform(buf[i*m:(i+1)*m], in[i*128:i*128+m])
		}
	} else {
		d.mdctLong.transform(buf[:n], in[:n])
	}
	ws0, ws1 := s.windowSequence[0], s.windowSequence[1]
	if (ws1 == onlyLong || ws1 == longStop) && (ws0 == onlyLong || ws0 == longStart) {
		vectorFmulWindow(out, saved, buf, lwp, n/2)
	} else {
		copy(out[:q], saved[:q])
		if ws0 == eightShort {
			vectorFmulWindow(out[q:], saved[q:], buf[0:], swp, h)
			vectorFmulWindow(out[q+m:], buf[h:], buf[m:], sw, h)
			vectorFmulWindow(out[q+2*m:], buf[m+h:], buf[2*m:], sw, h)
			vectorFmulWindow(out[q+3*m:], buf[2*m+h:], buf[3*m:], sw, h)
			vectorFmulWindow(temp, buf[3*m+h:], buf[4*m:], sw, h)
			copy(out[q+4*m:q+4*m+h], temp[:h])
		} else {
			vectorFmulWindow(out[q:], saved[q:], buf, swp, h)
			copy(out[q+m:q+m+q], buf[h:h+q])
		}
	}
	switch ws0 {
	case eightShort:
		copy(saved[:h], temp[h:m])
		vectorFmulWindow(saved[h:], buf[4*m+h:], buf[5*m:], sw, h)
		vectorFmulWindow(saved[h+m:], buf[5*m+h:], buf[6*m:], sw, h)
		vectorFmulWindow(saved[h+2*m:], buf[6*m+h:], buf[7*m:], sw, h)
		copy(saved[q:q+h], buf[7*m+h:8*m])
	case longStart:
		copy(saved[:q], buf[n/2:n/2+q])
		copy(saved[q:q+h], buf[7*m+h:8*m])
	default:
		copy(saved[:n/2], buf[n/2:n])
	}
}

// imdctAndWindowLD is imdct_and_windowing_ld.
func (d *Decoder) imdctAndWindowLD(c *channel) {
	in, out, saved := c.coeffs[:], c.output, c.saved[:]
	buf := d.bufMDCT[:]
	d.mdct512.transform(buf[:512], in[:512])
	if c.ics.useKBWindow[1] {
		copy(out[:192], saved[:192])
		vectorFmulWindow(out[192:], saved[192:], buf, sine128, 64)
		copy(out[320:512], buf[64:256])
	} else {
		vectorFmulWindow(out, saved, buf, sine512, 256)
	}
	copy(saved[:256], buf[256:512])
}

// imdctAndWindowELD is imdct_and_windowing_eld: the low-delay filterbank
// of ER AAC ELD.
func (d *Decoder) imdctAndWindowELD(c *channel) {
	in, out, saved := c.coeffs[:], c.output, c.saved[:]
	buf := d.bufMDCT[:]
	n := 512
	win := eldWindow512[:]
	if d.oc[1].m4ac.frameLengthShort {
		n, win = 480, eldWindow480[:]
	}
	n2, n4 := n/2, n/4
	for i := 0; i < n2; i += 2 {
		t := in[i]
		in[i] = -in[n-1-i]
		in[n-1-i] = t
		t = -in[i+1]
		in[i+1] = in[n-2-i]
		in[n-2-i] = t
	}
	if n == 480 {
		d.mdct480.transform(buf[:n], in[:n])
	} else {
		d.mdct512.transform(buf[:n], in[:n])
	}
	for i := 0; i < n; i += 2 {
		buf[i] = -1 * buf[i]
		buf[i+1] = 1 * buf[i+1]
	}
	for i := n4; i < n2; i++ {
		out[i-n4] = float32(buf[n2-1-i]*win[i-n4]) + float32(saved[i+n2]*win[i+n-n4]) +
			float32(-saved[n+n2-1-i]*win[i+2*n-n4]) + float32(-saved[2*n+n2+i]*win[i+3*n-n4])
	}
	for i := 0; i < n2; i++ {
		out[n4+i] = float32(buf[i]*win[i+n2-n4]) + float32(-saved[n-1-i]*win[i+n2+n-n4]) +
			float32(-saved[n+i]*win[i+n2+2*n-n4]) + float32(saved[2*n+n-1-i]*win[i+n2+3*n-n4])
	}
	for i := 0; i < n4; i++ {
		out[n2+n4+i] = float32(buf[i+n2]*win[i+n-n4]) + float32(-saved[n2-1-i]*win[i+2*n-n4]) +
			float32(-saved[n+n2+i]*win[i+3*n-n4])
	}
	copy(saved[n:3*n], saved[:2*n])
	copy(saved[:n], buf[:n])
}
