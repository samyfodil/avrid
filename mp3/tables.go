package mp3

import "math"

const (
	fracBits = 23
	fracOne  = 1 << fracBits
	sbLimit  = 32
	mdctBuf  = 40 // MDCT_BUF_SIZE

	modeJStereo  = 1
	modeMono     = 3
	modeExtMS    = 2
	modeExtI     = 1
	table43Size  = (8191 + 16) * 4
	imdctScalar  = 1.759
	backstepSize = 512
	extraBytes   = 24
	lastBufSize  = 2*backstepSize + extraBytes
)

var bitrateTab = [2][3][15]int{
	{{0, 32, 64, 96, 128, 160, 192, 224, 256, 288, 320, 352, 384, 416, 448},
		{0, 32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384},
		{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320}},
	{{0, 32, 48, 56, 64, 80, 96, 112, 128, 144, 160, 176, 192, 224, 256},
		{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160},
		{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160}},
}

var freqTab = [3]int{44100, 48000, 32000}

var sblimitTable = [5]int{27, 30, 8, 12, 30}

var quantSteps = [17]int{3, 5, 7, 9, 15, 31, 63, 127, 255, 511, 1023, 2047, 4095, 8191, 16383, 32767, 65535}

// quantBits is negative for grouped samples.
var quantBits = [17]int{-5, -7, 3, -10, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}

var allocTables = [5][]uint8{allocTable1[:], allocTable1[:], allocTable3[:], allocTable3[:], allocTable4[:]}

var slenTable = [2][16]uint8{
	{0, 0, 0, 0, 3, 1, 1, 1, 2, 2, 2, 3, 3, 3, 4, 4},
	{0, 1, 2, 3, 0, 1, 2, 3, 1, 2, 3, 1, 2, 3, 2, 3},
}

var lsfNsfTable = [6][3][4]uint8{
	{{6, 5, 5, 5}, {9, 9, 9, 9}, {6, 9, 9, 9}},
	{{6, 5, 7, 3}, {9, 9, 12, 6}, {6, 9, 12, 6}},
	{{11, 10, 0, 0}, {18, 18, 0, 0}, {15, 18, 0, 0}},
	{{7, 7, 7, 0}, {12, 12, 12, 0}, {6, 15, 12, 0}},
	{{6, 6, 6, 3}, {12, 9, 9, 6}, {6, 12, 9, 6}},
	{{8, 8, 5, 0}, {15, 12, 9, 0}, {6, 18, 9, 0}},
}

var huffSizesMinusOne = [15]int{3, 8, 8, 15, 15, 35, 35, 35, 63, 63, 63, 255, 255, 255, 255}

// huffData is each table_select's VLC table and linbits.
var huffData = [32][2]uint8{
	{0, 0}, {1, 0}, {2, 0}, {3, 0}, {0, 0}, {4, 0}, {5, 0}, {6, 0},
	{7, 0}, {8, 0}, {9, 0}, {10, 0}, {11, 0}, {12, 0}, {0, 0}, {13, 0},
	{14, 1}, {14, 2}, {14, 3}, {14, 4}, {14, 6}, {14, 8}, {14, 10}, {14, 13},
	{15, 4}, {15, 5}, {15, 6}, {15, 7}, {15, 8}, {15, 9}, {15, 11}, {15, 13},
}

var quadCodes = [2][16]uint8{
	{1, 5, 4, 5, 6, 5, 4, 4, 7, 3, 6, 0, 7, 2, 3, 1},
	{15, 14, 13, 12, 11, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1, 0},
}

var quadBits = [2][16]uint8{
	{1, 4, 4, 5, 4, 6, 5, 6, 4, 5, 5, 6, 5, 6, 6, 6},
	{4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4},
}

var bandSizeLong = [9][22]uint8{
	{4, 4, 4, 4, 4, 4, 6, 6, 8, 8, 10, 12, 16, 20, 24, 28, 34, 42, 50, 54, 76, 158},
	{4, 4, 4, 4, 4, 4, 6, 6, 6, 8, 10, 12, 16, 18, 22, 28, 34, 40, 46, 54, 54, 192},
	{4, 4, 4, 4, 4, 4, 6, 6, 8, 10, 12, 16, 20, 24, 30, 38, 46, 56, 68, 84, 102, 26},
	{6, 6, 6, 6, 6, 6, 8, 10, 12, 14, 16, 20, 24, 28, 32, 38, 46, 52, 60, 68, 58, 54},
	{6, 6, 6, 6, 6, 6, 8, 10, 12, 14, 16, 18, 22, 26, 32, 38, 46, 54, 62, 70, 76, 36},
	{6, 6, 6, 6, 6, 6, 8, 10, 12, 14, 16, 20, 24, 28, 32, 38, 46, 52, 60, 68, 58, 54},
	{6, 6, 6, 6, 6, 6, 8, 10, 12, 14, 16, 20, 24, 28, 32, 38, 46, 52, 60, 68, 58, 54},
	{6, 6, 6, 6, 6, 6, 8, 10, 12, 14, 16, 20, 24, 28, 32, 38, 46, 52, 60, 68, 58, 54},
	{12, 12, 12, 12, 12, 12, 16, 20, 24, 28, 32, 40, 48, 56, 64, 76, 90, 2, 2, 2, 2, 2},
}

var bandSizeShort = [9][13]uint8{
	{4, 4, 4, 4, 6, 8, 10, 12, 14, 18, 22, 30, 56},
	{4, 4, 4, 4, 6, 6, 10, 12, 14, 16, 20, 26, 66},
	{4, 4, 4, 4, 6, 8, 12, 16, 20, 26, 34, 42, 12},
	{4, 4, 4, 6, 6, 8, 10, 14, 18, 26, 32, 42, 18},
	{4, 4, 4, 6, 8, 10, 12, 14, 18, 24, 32, 44, 12},
	{4, 4, 4, 6, 8, 10, 12, 14, 18, 24, 30, 40, 18},
	{4, 4, 4, 6, 8, 10, 12, 14, 18, 24, 30, 40, 18},
	{4, 4, 4, 6, 8, 10, 12, 14, 18, 24, 30, 40, 18},
	{8, 8, 8, 12, 16, 20, 24, 28, 36, 2, 2, 2, 26},
}

var pretab = [2][22]uint8{
	{},
	{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 3, 3, 3, 2, 0},
}

// isTable and csaTable are mpegaudiodec_fixed.c's.
var isTable = [2][16]int32{
	{0x000000, 0x1B0CB1, 0x2ED9EC, 0x400000, 0x512614, 0x64F34F, 0x800000},
	{0x800000, 0x64F34F, 0x512614, 0x400000, 0x2ED9EC, 0x1B0CB1, 0x000000},
}

var csaTable = [8][4]uint32{
	{0x36E129F8, 0xDF128056, 0x15F3AA4E, 0xA831565E},
	{0x386E75F2, 0xE1CF24A5, 0x1A3D9A97, 0xA960AEB3},
	{0x3CC6B73A, 0xEBF19FA6, 0x28B856E0, 0xAF2AE86C},
	{0x3EEEA054, 0xF45B88BC, 0x334A2910, 0xB56CE868},
	{0x3FB6905C, 0xF9F27F18, 0x39A90F74, 0xBA3BEEBC},
	{0x3FF23F20, 0xFD60D1E4, 0x3D531104, 0xBD6E92C4},
	{0x3FFE5932, 0xFF175EE4, 0x3F15B816, 0xBF1905B2},
	{0x3FFFE34A, 0xFFC3612F, 0x3FC34479, 0xBFC37DE5},
}

// FIXHR and FIXR of the DCT and IMDCT constants, as the C compiler folds
// them in double.
const (
	cos0_0  = 1075036753
	cos0_1  = 1085490621
	cos0_2  = 1106914669
	cos0_3  = 1140405281
	cos0_4  = 1187781572
	cos0_5  = 1251843312
	cos0_6  = 1336817425
	cos0_7  = 1449139879
	cos0_8  = 1598879467
	cos0_9  = 1802489638
	cos0_10 = 2088574387
	cos0_11 = 1255676567
	cos0_12 = 1593609622
	cos0_13 = 1104762768
	cos0_14 = 1829445839
	cos0_15 = 1367679739
	cos1_0  = 1078937202
	cos1_1  = 1122057232
	cos1_2  = 1217503044
	cos1_3  = 1389039203
	cos1_4  = 1692549166
	cos1_5  = 1138893993
	cos1_6  = 1849463489
	cos1_7  = 1369329156
	cos2_0  = 1094777670
	cos2_1  = 1291378312
	cos2_2  = 1932684223
	cos2_3  = 1375954754
	cos3_0  = 1162209775
	cos3_1  = 1402911301
	cos4_0  = 1518500250

	c1 = 2114858546
	c2 = 2017974537
	c3 = 1859775393
	c4 = 1645067915
	c5 = 1380375881
	c7 = 734482665
	c8 = 372906622

	i12c3 = 1859775393
	i12c4 = 1518500250
	i12c5 = 1111619334
	i12c6 = 2074309917

	isqrt2 = 5931642
)

var icos36 = [9]int32{4210326, 4342263, 4627902, 5120300, 5931642, 7312546, 9924569, 16205546, 48124241}

var icos36h = [8]int32{1077843343, 1111619334, 1184743019, 1310796734, 1518500250, 1872011742, 1270344802, 2074309917}

// Tables decode_init_static, mpadsp_init_tabs, mpa_synth_init and the
// table generators compute.
var (
	scaleFactorModshift [64]uint16
	divisionTabs        [4][]int16
	bandIndexLong       [9][23]uint16
	table43Value        [table43Size]uint32
	table43Exp          [table43Size]int8
	expvalTable         [512][16]uint32
	expTable            [512]uint32
	mdctWin             [8][mdctBuf]int32
	synthWindow         [512]int32
	isTableLSF          [2][2][16]int32
	scaleFactorMult     [15][3]int32
	scaleFactorMult2    [3][3]int32
	huffVLC             [16][]vlcElem
	quadVLC             [2][]vlcElem
)

func fixr(a float64) int32 { return int32(a*fracOne + 0.5) }

func init() {
	for i := range scaleFactorModshift {
		scaleFactorModshift[i] = uint16(i%3 | i/3<<2)
	}
	sym, lens := huffSyms[:], huffLens[:]
	for i := range huffSizesMinusOne {
		n := huffSizesMinusOne[i] + 1
		s := make([]int16, n)
		for j := range s {
			high, low := uint16(sym[j]&0xf0), uint16(sym[j]&0xf)
			v := high<<1 | low
			if high != 0 && low != 0 {
				v |= 16
			}
			s[j] = int16(v)
		}
		huffVLC[i+1] = vlcFromLengths(7, lens[:n], s)
		sym, lens = sym[n:], lens[n:]
	}
	for i := range quadVLC {
		bits := 6 - 2*i
		codes := make([]vlcCode, 16)
		for j := range codes {
			n := int(quadBits[i][j])
			codes[j] = vlcCode{bits: n, code: uint32(quadCodes[i][j]) << (32 - n), sym: int16(j)}
		}
		var t []vlcElem
		buildTable(&t, bits, codes)
		quadVLC[i] = t
	}
	for i := range bandIndexLong {
		k := 0
		for j := 0; j < 22; j++ {
			bandIndexLong[i][j] = uint16(k)
			k += int(bandSizeLong[i][j]) >> 1
		}
		bandIndexLong[i][22] = uint16(k)
	}
	for i := 0; i < 4; i++ {
		if quantBits[i] >= 0 {
			continue
		}
		t := make([]int16, 1<<(-quantBits[i]+1))
		steps := quantSteps[i]
		for j := range t {
			v := j
			v1 := v % steps
			v /= steps
			t[j] = int16(v1 + v%steps<<4 + v/steps<<8)
		}
		divisionTabs[i] = t
	}
	initTable43()
	initExpval()
	initMDCTWin()
	initSynthWindow()
	for i := 0; i < 16; i++ {
		for j := 0; j < 2; j++ {
			e := -(j + 1) * ((i + 1) >> 1)
			f := math.Exp2(float64(e) / 4)
			k := i & 1
			isTableLSF[j][k^1][i] = fixr(f)
			isTableLSF[j][k][i] = fixr(1)
		}
	}
	for i := 0; i < 15; i++ {
		n := uint(i + 2)
		norm := int32((int64(1) << n * fracOne) / (1<<n - 1))
		for k, c := range [3]float64{1.0 * 2.0, 0.7937005259 * 2.0, 0.6299605249 * 2.0} {
			scaleFactorMult[i][k] = mull(norm, fixr(c), fracBits)
		}
	}
	for i, v := range [3]float64{4.0 / 3.0, 4.0 / 5.0, 4.0 / 9.0} {
		scaleFactorMult2[i] = [3]int32{fixr(1.0 * v), fixr(float64(0.7937005259) * v), fixr(float64(0.6299605249) * v)}
	}
}

var exp2LUT = [4]float64{1.00000000000000000000, 1.18920711500272106672, math.Sqrt2, 1.68179283050742908606}

// initTable43 is mpegaudiodec_common_tableinit.
func initTable43() {
	var pow43 float64
	for i := 1; i < table43Size; i++ {
		value := float64(i / 4)
		if i&3 == 0 {
			pow43 = float64(value/imdctScalar) * cbrt(value)
		}
		f := pow43 * exp2LUT[i&3]
		fm, e := math.Frexp(f)
		m := math.RoundToEven(fm * (1 << 31))
		e += fracBits - 31 + 5 - 100
		table43Value[i] = uint32(int64(m))
		table43Exp[i] = int8(-e)
	}
}

// initExpval is mpegaudio_tableinit's fixed tables.
func initExpval() {
	var pow43LUT [16]float64
	for i := range pow43LUT {
		pow43LUT[i] = float64(i) * cbrt(float64(i))
	}
	exp2Base := 2.11758236813575084767080625169910490512847900390625e-22
	for e := 0; e < 512; e++ {
		if e != 0 && e&3 == 0 {
			exp2Base *= 2
		}
		v := float64(exp2Base*exp2LUT[e&3]) / imdctScalar
		for value := 0; value < 16; value++ {
			f := pow43LUT[value] * v
			if f < 0xffffffff {
				expvalTable[e][value] = uint32(math.RoundToEven(f))
			} else {
				expvalTable[e][value] = 0xffffffff
			}
		}
		expTable[e] = expvalTable[e][1]
	}
}

// initMDCTWin is mpadsp_init_tabs's fixed windows.
func initMDCTWin() {
	for i := 0; i < 36; i++ {
		for j := 0; j < 4; j++ {
			if j == 2 && i%3 != 1 {
				continue
			}
			d := math.Sin(math.Pi * (float64(i) + 0.5) / 36)
			switch {
			case j == 1 && i >= 30:
				d = 0
			case j == 1 && i >= 24:
				d = math.Sin(math.Pi * (float64(i-18) + 0.5) / 12)
			case j == 1 && i >= 18:
				d = 1
			case j == 3 && i < 6:
				d = 0
			case j == 3 && i < 12:
				d = math.Sin(math.Pi * (float64(i-6) + 0.5) / 12)
			case j == 3 && i < 18:
				d = 1
			}
			d *= 0.5 * imdctScalar / math.Cos(math.Pi*float64(2*i+19)/72)
			v := int32(d/(1<<5)*(1<<32) + 0.5)
			switch {
			case j == 2:
				mdctWin[j][i/3] = v
			case i < 18:
				mdctWin[j][i] = v
			default:
				mdctWin[j][i+mdctBuf/2-18] = v
			}
		}
	}
	for j := 0; j < 4; j++ {
		for i := 0; i < mdctBuf; i += 2 {
			mdctWin[j+4][i] = mdctWin[j][i]
			mdctWin[j+4][i+1] = -mdctWin[j][i+1]
		}
	}
}

// initSynthWindow is mpa_synth_init, less the copies only SIMD reads.
func initSynthWindow() {
	for i := 0; i < 257; i++ {
		v := enwindow[i]
		synthWindow[i] = v
		if i&63 != 0 {
			v = -v
		}
		if i != 0 {
			synthWindow[512-i] = v
		}
	}
}

func cbrt(x float64) float64 { return math.Cbrt(x) }
