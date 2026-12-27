package opus

// decodePulses is decode_pulses: the PVQ codeword of n dimensions and k
// pulses, into y, returning the sum of the squares of its values.
func decodePulses(y []int, n, k int, rd *rangeDecoder) float32 {
	return cwrsi(n, k, rd.uint(pvqV(n, k)), y)
}

// cwrsi is cwrsi, the codeword i's pulses.
func cwrsi(n, k int, i uint32, y []int) float32 {
	var yy float32
	put := func(v int) {
		y[0] = v
		y = y[1:]
		yy += float32(float32(v) * float32(v))
	}
	for n > 2 {
		if k >= n {
			row := pvqURow[n]
			p := pvqU[row+k+1]
			s := 0
			if i >= p {
				s = -1
				i -= p
			}
			k0 := k
			q := pvqU[row+n]
			if q > i {
				k = n
				for {
					k--
					p = pvqUAt(k, n)
					if p <= i {
						break
					}
				}
			} else {
				for p = pvqU[row+k]; p > i; p = pvqU[row+k] {
					k--
				}
			}
			i -= p
			put((k0 - k + s) ^ s)
		} else {
			p := pvqUAt(k, n)
			q := pvqUAt(k+1, n)
			if p <= i && i < q {
				i -= p
				put(0)
			} else {
				s := 0
				if i >= q {
					s = -1
					i -= q
				}
				k0 := k
				for {
					k--
					p = pvqUAt(k, n)
					if p <= i {
						break
					}
				}
				i -= p
				put((k0 - k + s) ^ s)
			}
		}
		n--
	}
	p := uint32(2*k + 1)
	s := 0
	if i >= p {
		s = -1
		i -= p
	}
	k0 := k
	k = int((i + 1) >> 1)
	if k != 0 {
		i -= uint32(2*k - 1)
	}
	put((k0 - k + s) ^ s)
	s = -int(i)
	put((k + s) ^ s)
	return yy
}
