package aac

import (
	"math"
	"sync"

	"github.com/samyfodil/avrid/kern"
)

// The tables FFmpeg's float aac decoder computes at init, computed the
// same way: windows, the 4/3 powers and the scalefactor gains.
var (
	tablesOnce sync.Once

	sine1024, sine128, sine960, sine120, sine512 []float32
	kbd1024, kbd128, kbd960, kbd120              []float32

	// cbrtTab is ff_cbrt_tab: n^(4/3) for the escape values.
	cbrtTab [1 << 13]float32
	// pow2SF is ff_aac_pow2sf_tab: 2^((i-200)/4).
	pow2SF [428]float32
)

func initTables() {
	tablesOnce.Do(func() {
		initVLC()
		sine1024, sine128 = sineWindow(1024), sineWindow(128)
		sine960, sine120, sine512 = sineWindow(960), sineWindow(120), sineWindow(512)
		kbd1024, kbd128 = kbdWindow(4, 1024), kbdWindow(6, 128)
		kbd960, kbd120 = kbdWindow(4, 960), kbdWindow(6, 120)
		initCbrt()
		initPow2SF()
	})
}

// sineWindow is ff_sine_window_init: sinf of a double argument rounded
// to float.
func sineWindow(n int) []float32 {
	w := make([]float32, n)
	for i := range w {
		w[i] = kern.Sinf(float32((float64(i) + 0.5) * (math.Pi / (2.0 * float64(n)))))
	}
	return w
}

// kbdWindow is ff_kbd_window_init.
func kbdWindow(alpha float64, n int) []float32 {
	w := make([]float32, n)
	temp := make([]float64, n/2+1)
	a := alpha * math.Pi / float64(n)
	alpha2 := 4 * a * a
	scale := 0.0
	for i := 0; i <= n/2; i++ {
		temp[i] = besselI0(math.Sqrt(float64(i*(n-i)) * alpha2))
		f := 1.0
		if i != 0 && i < n/2 {
			f = 2
		}
		scale += float64(temp[i] * f)
	}
	scale = 1.0 / (scale + 1)
	sum := 0.0
	i := 0
	for ; i <= n/2; i++ {
		sum += temp[i]
		w[i] = float32(math.Sqrt(sum * scale))
	}
	for ; i < n; i++ {
		sum += temp[n-i]
		w[i] = float32(math.Sqrt(sum * scale))
	}
	return w
}

var (
	besselP1 = [...]float64{-2.2335582639474375249e+15, -5.5050369673018427753e+14, -3.2940087627407749166e+13,
		-8.4925101247114157499e+11, -1.1912746104985237192e+10, -1.0313066708737980747e+08,
		-5.9545626019847898221e+05, -2.4125195876041896775e+03, -7.0935347449210549190e+00,
		-1.5453977791786851041e-02, -2.5172644670688975051e-05, -3.0517226450451067446e-08,
		-2.6843448573468483278e-11, -1.5982226675653184646e-14, -5.2487866627945699800e-18}
	besselQ1 = [...]float64{-2.2335582639474375245e+15, 7.8858692566751002988e+12, -1.2207067397808979846e+10,
		1.0377081058062166144e+07, -4.8527560179962773045e+03, 1.0}
	besselP2 = [...]float64{-2.2210262233306573296e-04, 1.3067392038106924055e-02, -4.4700805721174453923e-01,
		5.5674518371240761397e+00, -2.3517945679239481621e+01, 3.1611322818701131207e+01,
		-9.6090021968656180000e+00}
	besselQ2 = [...]float64{-5.5194330231005480228e-04, 3.2547697594819615062e-02, -1.1151759188741312645e+00,
		1.3982595353892851542e+01, -6.0228002066743340583e+01, 8.5539563258012929600e+01,
		-3.1446690275135491500e+01, 1.0}
)

func evalPoly(c []float64, x float64) float64 {
	s := c[len(c)-1]
	for i := len(c) - 2; i >= 0; i-- {
		s = float64(s*x) + c[i]
	}
	return s
}

// besselI0 is av_bessel_i0, Blair and Edwards' rational approximations.
func besselI0(x float64) float64 {
	if x == 0 {
		return 1
	}
	x = math.Abs(x)
	if x <= 15 {
		y := x * x
		return evalPoly(besselP1[:], y) / evalPoly(besselQ1[:], y)
	}
	y := 1/x - 1.0/15
	r := evalPoly(besselP2[:], y) / evalPoly(besselQ2[:], y)
	return math.Exp(x) / math.Sqrt(x) * r
}

// initCbrt is ff_cbrt_tableinit: n*cbrt(n) built up from its prime
// factors' in double.
func initCbrt() {
	var d [1 << 13]float64
	for i := 1; i < len(d); i++ {
		d[i] = 1
	}
	for i := 2; i < 90; i++ {
		if d[i] == 1 {
			v := float64(i) * math.Cbrt(float64(i))
			for k := i; k < len(d); k *= i {
				for j := k; j < len(d); j += k {
					d[j] *= v
				}
			}
		}
	}
	for i := 91; i <= 8191; i += 2 {
		if d[i] == 1 {
			v := float64(i) * math.Cbrt(float64(i))
			for j := i; j < len(d); j += i {
				d[j] *= v
			}
		}
	}
	for i := range d {
		cbrtTab[i] = float32(d[i])
	}
}

// initPow2SF is aac_tableinit's ff_aac_pow2sf_tab.
func initPow2SF() {
	lut := [16]float32{1.00000000000000000000, 1.04427378242741384032, 1.09050773266525765921, 1.13878863475669165370,
		1.18920711500272106672, 1.24185781207348404859, 1.29683955465100966593, 1.35425554693689272830,
		1.41421356237309504880, 1.47682614593949931139, 1.54221082540794082361, 1.61049033194925430818,
		1.68179283050742908606, 1.75625216037329948311, 1.83400808640934246349, 1.91520656139714729387}
	t1 := float32(8.8817841970012523233890533447265625e-16)
	prev := 0
	for i := range pow2SF {
		cur := 4 * (i % 4)
		if cur < prev {
			t1 *= 2
		}
		pow2SF[i] = t1 * lut[cur]
		prev = cur
	}
}
