package mp3

func l1Unscale(n, mant, sf int) int32 {
	shift := int(scaleFactorModshift[sf])
	mod := shift & 3
	shift = shift>>2 + n
	val := int64(int32(mant+(-1<<n)+1)) * int64(scaleFactorMult[n-1][mod])
	return int32((val + 1<<(shift-1)) >> shift)
}

func l2UnscaleGroup(steps, mant, sf int) int32 {
	shift := int(scaleFactorModshift[sf])
	mod := shift & 3
	shift >>= 2
	val := int32(mant-steps>>1) * scaleFactorMult2[steps>>2][mod]
	if shift > 0 {
		val = (val + 1<<(shift-1)) >> shift
	}
	return val
}

// layer1 is mp_decode_layer1.
func (d *Decoder) layer1() int {
	var alloc, sfs [2][sbLimit]uint8
	gb := &d.gb
	bound := sbLimit
	if d.mode == modeJStereo {
		bound = (d.modeExt + 1) * 4
	}
	for i := 0; i < bound; i++ {
		for ch := 0; ch < d.nbChannels; ch++ {
			alloc[ch][i] = uint8(gb.bits(4))
		}
	}
	for i := bound; i < sbLimit; i++ {
		alloc[0][i] = uint8(gb.bits(4))
	}
	for i := 0; i < bound; i++ {
		for ch := 0; ch < d.nbChannels; ch++ {
			if alloc[ch][i] != 0 {
				sfs[ch][i] = uint8(gb.bits(6))
			}
		}
	}
	for i := bound; i < sbLimit; i++ {
		if alloc[0][i] != 0 {
			sfs[0][i] = uint8(gb.bits(6))
			sfs[1][i] = uint8(gb.bits(6))
		}
	}
	for j := 0; j < 12; j++ {
		for i := 0; i < bound; i++ {
			for ch := 0; ch < d.nbChannels; ch++ {
				var v int32
				if n := int(alloc[ch][i]); n != 0 {
					v = l1Unscale(n, gb.bits(uint(n+1)), int(sfs[ch][i]))
				}
				d.sbSamples[ch][j*sbLimit+i] = v
			}
		}
		for i := bound; i < sbLimit; i++ {
			var v0, v1 int32
			if n := int(alloc[0][i]); n != 0 {
				mant := gb.bits(uint(n + 1))
				v0 = l1Unscale(n, mant, int(sfs[0][i]))
				v1 = l1Unscale(n, mant, int(sfs[1][i]))
			}
			d.sbSamples[0][j*sbLimit+i] = v0
			d.sbSamples[1][j*sbLimit+i] = v1
		}
	}
	return 12
}

// l2SelectTable is ff_mpa_l2_select_table.
func l2SelectTable(bitrate, channels, freq, lsf int) int {
	if lsf != 0 {
		return 4
	}
	chBitrate := bitrate / channels
	switch {
	case freq == 48000 && chBitrate >= 56 || chBitrate >= 56 && chBitrate <= 80:
		return 0
	case freq != 48000 && chBitrate >= 96:
		return 1
	case freq != 32000 && chBitrate <= 48:
		return 2
	}
	return 3
}

// layer2 is mp_decode_layer2.
func (d *Decoder) layer2() int {
	var (
		bitAlloc, scaleCode [2][sbLimit]uint8
		sfs                 [2][sbLimit][3]uint8
	)
	gb := &d.gb
	table := l2SelectTable(d.bitRate/1000, d.nbChannels, d.sampleRate, d.lsf)
	sblimit := sblimitTable[table]
	at := allocTables[table]
	bound := sblimit
	if d.mode == modeJStereo {
		bound = min((d.modeExt+1)*4, sblimit)
	}

	j := 0
	for i := 0; i < bound; i++ {
		b := uint(at[j])
		for ch := 0; ch < d.nbChannels; ch++ {
			bitAlloc[ch][i] = uint8(gb.bits(b))
		}
		j += 1 << b
	}
	for i := bound; i < sblimit; i++ {
		b := uint(at[j])
		v := uint8(gb.bits(b))
		bitAlloc[0][i], bitAlloc[1][i] = v, v
		j += 1 << b
	}
	for i := 0; i < sblimit; i++ {
		for ch := 0; ch < d.nbChannels; ch++ {
			if bitAlloc[ch][i] != 0 {
				scaleCode[ch][i] = uint8(gb.bits(2))
			}
		}
	}
	for i := 0; i < sblimit; i++ {
		for ch := 0; ch < d.nbChannels; ch++ {
			if bitAlloc[ch][i] == 0 {
				continue
			}
			sf := &sfs[ch][i]
			switch scaleCode[ch][i] {
			case 0:
				sf[0], sf[1], sf[2] = uint8(gb.bits(6)), uint8(gb.bits(6)), uint8(gb.bits(6))
			case 2:
				sf[0] = uint8(gb.bits(6))
				sf[1], sf[2] = sf[0], sf[0]
			case 1:
				sf[0], sf[2] = uint8(gb.bits(6)), uint8(gb.bits(6))
				sf[1] = sf[0]
			case 3:
				sf[0], sf[2] = uint8(gb.bits(6)), uint8(gb.bits(6))
				sf[1] = sf[2]
			}
		}
	}

	for k := 0; k < 3; k++ {
		for l := 0; l < 12; l += 3 {
			row := (k*12 + l) * sbLimit
			j = 0
			for i := 0; i < bound; i++ {
				bab := uint(at[j])
				for ch := 0; ch < d.nbChannels; ch++ {
					s := d.sbSamples[ch][row+i:]
					b := int(bitAlloc[ch][i])
					if b == 0 {
						s[0], s[sbLimit], s[2*sbLimit] = 0, 0, 0
						continue
					}
					scale := int(sfs[ch][i][k])
					q := int(at[j+b])
					bits := quantBits[q]
					if bits < 0 {
						v2 := int(divisionTabs[q][gb.bits(uint(-bits))])
						steps := quantSteps[q]
						s[0] = l2UnscaleGroup(steps, v2&15, scale)
						s[sbLimit] = l2UnscaleGroup(steps, v2>>4&15, scale)
						s[2*sbLimit] = l2UnscaleGroup(steps, v2>>8, scale)
					} else {
						for m := 0; m < 3; m++ {
							s[m*sbLimit] = l1Unscale(bits-1, gb.bits(uint(bits)), scale)
						}
					}
				}
				j += 1 << bab
			}
			for i := bound; i < sblimit; i++ {
				bab := uint(at[j])
				s0, s1 := d.sbSamples[0][row+i:], d.sbSamples[1][row+i:]
				b := int(bitAlloc[0][i])
				if b == 0 {
					for m := 0; m < 3; m++ {
						s0[m*sbLimit], s1[m*sbLimit] = 0, 0
					}
					j += 1 << bab
					continue
				}
				scale0, scale1 := int(sfs[0][i][k]), int(sfs[1][i][k])
				q := int(at[j+b])
				bits := quantBits[q]
				if bits < 0 {
					v := gb.bits(uint(-bits))
					steps := quantSteps[q]
					for m := 0; m < 2; m++ {
						mant := v % steps
						v /= steps
						s0[m*sbLimit] = l2UnscaleGroup(steps, mant, scale0)
						s1[m*sbLimit] = l2UnscaleGroup(steps, mant, scale1)
					}
					s0[2*sbLimit] = l2UnscaleGroup(steps, v, scale0)
					s1[2*sbLimit] = l2UnscaleGroup(steps, v, scale1)
				} else {
					for m := 0; m < 3; m++ {
						mant := gb.bits(uint(bits))
						s0[m*sbLimit] = l1Unscale(bits-1, mant, scale0)
						s1[m*sbLimit] = l1Unscale(bits-1, mant, scale1)
					}
				}
				j += 1 << bab
			}
			for i := sblimit; i < sbLimit; i++ {
				for ch := 0; ch < d.nbChannels; ch++ {
					s := d.sbSamples[ch][row+i:]
					s[0], s[sbLimit], s[2*sbLimit] = 0, 0, 0
				}
			}
		}
	}
	return 3 * 12
}
