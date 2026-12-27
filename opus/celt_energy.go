package opus

var (
	predCoef        = [4]float32{29440.0 / 32768, 26112.0 / 32768, 21248.0 / 32768, 16384.0 / 32768}
	betaCoef        = [4]float32{30147.0 / 32768, 22282.0 / 32768, 12124.0 / 32768, 6554.0 / 32768}
	betaIntra       = float32(4915.0 / 32768)
	smallEnergyICDF = []uint8{2, 1, 0}
	laplaceMinP     = uint32(1)
	laplaceNMin     = uint32(16)
	spreadICDF      = []uint8{25, 23, 2, 0}
	trimICDF        = []uint8{126, 124, 119, 109, 87, 41, 19, 9, 4, 2, 0}
	tapsetICDF      = []uint8{2, 1, 0}
	spreadFactor    = [3]int{15, 10, 5}
)

const (
	spreadNone       = 0
	spreadNormal     = 2
	maxPeriod        = 1024
	celtLPCOrder     = 24
	decodeBufferSize = 2048
)

// laplace is ec_laplace_decode.
func (d *rangeDecoder) laplace(fs uint32, decay int) int {
	val := 0
	fm := d.decodeBin(15)
	fl := uint32(0)
	if fm >= fs {
		val++
		fl = fs
		fs = (32768-laplaceMinP*(2*laplaceNMin)-fs)*uint32(16384-decay)>>15 + laplaceMinP
		for fs > laplaceMinP && fm >= fl+2*fs {
			fs *= 2
			fl += fs
			fs = (fs - 2*laplaceMinP) * uint32(decay) >> 15
			fs += laplaceMinP
			val++
		}
		if fs <= laplaceMinP {
			di := (fm - fl) >> 1
			val += int(di)
			fl += 2 * di * laplaceMinP
		}
		if fm < fl+fs {
			val = -val
		} else {
			fl += fs
		}
	}
	d.update(fl, min(fl+fs, 32768), 32768)
	return val
}

// fmax and fmin are MAX32 and MIN32 on floats, whose NaN handling
// differs from Go's max and min.
func fmax(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}

func fmin(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
}

// unquantCoarse is unquant_coarse_energy.
func unquantCoarse(start, end int, old *[2 * nbEBands]float32, intra bool, rd *rangeDecoder, c, lm int) {
	prob := eProbModel[lm*84:]
	var coef, beta float32
	if intra {
		prob = prob[42:]
		beta = betaIntra
	} else {
		beta = betaCoef[lm]
		coef = predCoef[lm]
	}
	var prev [2]float32
	budget := int(rd.storage) * 8
	for i := start; i < end; i++ {
		for ch := range c {
			var qi int
			tell := rd.tell()
			switch {
			case budget-tell >= 15:
				pi := 2 * min(i, 20)
				qi = rd.laplace(uint32(prob[pi])<<7, int(prob[pi+1])<<6)
			case budget-tell >= 2:
				qi = rd.icdf(smallEnergyICDF, 2)
				qi = (qi >> 1) ^ -(qi & 1)
			case budget-tell >= 1:
				qi = -b2i(rd.bitLogp(1))
			default:
				qi = -1
			}
			q := float32(qi)
			e := &old[i+ch*nbEBands]
			*e = fmax(-9, *e)
			*e = float32(float32(coef**e)+prev[ch]) + q
			prev[ch] = float32(prev[ch]+q) - float32(beta*q)
		}
	}
}

// unquantFine is unquant_fine_energy.
func unquantFine(start, end int, old *[2 * nbEBands]float32, fineQuant *[nbEBands]int, rd *rangeDecoder, c int) {
	for i := start; i < end; i++ {
		if fineQuant[i] <= 0 {
			continue
		}
		for ch := range c {
			q2 := rd.bits(uint(fineQuant[i]))
			offset := float32(float32(float32(float32(q2)+.5)*float32(int(1)<<(14-fineQuant[i])))*(1.0/16384)) - .5
			old[i+ch*nbEBands] += offset
		}
	}
}

// unquantFinalise is unquant_energy_finalise.
func unquantFinalise(start, end int, old *[2 * nbEBands]float32, fineQuant, finePriority *[nbEBands]int, bitsLeft int, rd *rangeDecoder, c int) {
	for prio := range 2 {
		for i := start; i < end && bitsLeft >= c; i++ {
			if fineQuant[i] >= maxFineBits || finePriority[i] != prio {
				continue
			}
			for ch := range c {
				q2 := rd.bits(1)
				offset := float32(float32(float32(float32(q2)-.5)*float32(int(1)<<(14-fineQuant[i]-1))) * (1.0 / 16384))
				old[i+ch*nbEBands] += offset
				bitsLeft--
			}
		}
	}
}
