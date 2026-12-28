package aac

import (
	"math"

	"github.com/samyfodil/avrid/kern"
)

// The PS tables ps_tableinit computes (aacps_tablegen.h) with glibc's
// float and double functions.
var (
	pdReSmooth, pdImSmooth [512]float32
	psHA, psHB             [46][8][4]float32
	psF2008                [8][8][2]float32
	psF34012               [12][8][2]float32
	psF3418                [8][8][2]float32
	psF3424                [4][8][2]float32
	psQFractAllpass        [2][50][3][2]float32
	psPhiFract             [2][50][2]float32
)

// cosSinSigned is glibc's cos and sin at any x of the tables: cos is even
// and sin odd there.
func cosSinSigned(x float64) (float64, float64) {
	if x == 0 {
		return 1, x
	}
	c, s := cosSin(math.Abs(x))
	if x < 0 {
		s = -s
	}
	return c, s
}

func makeFilters(filter [][8][2]float32, proto *[7]float32) {
	bands := len(filter)
	for q := range filter {
		for n := 0; n < 7; n++ {
			theta := 2 * math.Pi * (float64(q) + 0.5) * float64(n-6) / float64(bands)
			c, s := cosSinSigned(theta)
			filter[q][n][0] = float32(float64(proto[n]) * c)
			filter[q][n][1] = float32(float64(proto[n]) * -s)
		}
	}
}

func initPSTables() {
	sqrt2, sqrt1_2d := math.Sqrt2, math.Sqrt2/2
	sqrt1_2 := float32(sqrt1_2d)
	ipdSin := [8]float32{0, sqrt1_2, 1, sqrt1_2, 0, -sqrt1_2, -1, -sqrt1_2}
	ipdCos := [8]float32{1, sqrt1_2, 0, -sqrt1_2, -1, -sqrt1_2, 0, sqrt1_2}
	for p0 := 0; p0 < 8; p0++ {
		for p1 := 0; p1 < 8; p1++ {
			for p2 := 0; p2 < 8; p2++ {
				re := float32(0.25*ipdCos[p0]) + float32(0.5*ipdCos[p1]) + ipdCos[p2]
				im := float32(0.25*ipdSin[p0]) + float32(0.5*ipdSin[p1]) + ipdSin[p2]
				mag := float32(1 / math.Sqrt(float64(float64(im)*float64(im))+float64(float64(re)*float64(re))))
				i := p0*64 + p1*8 + p2
				pdReSmooth[i] = re * mag
				pdImSmooth[i] = im * mag
			}
		}
	}
	iidDequant := [46]float64{
		0.05623413251903, 0.12589254117942, 0.19952623149689, 0.31622776601684,
		0.44668359215096, 0.63095734448019, 0.79432823472428, 1,
		1.25892541179417, 1.58489319246111, 2.23872113856834, 3.16227766016838,
		5.01187233627272, 7.94328234724282, 17.7827941003892,
		0.00316227766017, 0.00562341325190, 0.01, 0.01778279410039,
		0.03162277660168, 0.05623413251903, 0.07943282347243, 0.11220184543020,
		0.15848931924611, 0.22387211385683, 0.31622776601684, 0.39810717055350,
		0.50118723362727, 0.63095734448019, 0.79432823472428, 1,
		1.25892541179417, 1.58489319246111, 1.99526231496888, 2.51188643150958,
		3.16227766016838, 4.46683592150963, 6.30957344480193, 8.91250938133745,
		12.5892541179417, 17.7827941003892, 31.6227766016838, 56.2341325190349,
		100, 177.827941003892, 316.227766016837,
	}
	iccInvq := [8]float64{1, 0.937, 0.84118, 0.60092, 0.36764, 0, -0.589, -1}
	acosIccInvq := [8]float64{0, 0.35685527, 0.57133466, 0.92614472, 1.1943263, math.Pi / 2, 2.2006171, math.Pi}
	for iid := range psHA {
		c := float32(iidDequant[iid])
		c1 := float32(sqrt2) / sqrtf(1+float32(c*c))
		c2 := float32(c * c1)
		for icc := 0; icc < 8; icc++ {
			alpha := float32(0.5 * float32(acosIccInvq[icc]))
			beta := float32(float32(alpha*(c1-c2)) * sqrt1_2)
			psHA[iid][icc] = [4]float32{
				c2 * kern.Cosf(beta+alpha), c1 * kern.Cosf(beta-alpha),
				c2 * kern.Sinf(beta+alpha), c1 * kern.Sinf(beta-alpha),
			}
			rho := float32(iccInvq[icc])
			if !(rho > 0.05) {
				rho = 0.05
			}
			a := float32(0.5 * kern.Atan2f(float32(2*c)*rho, float32(c*c)-1))
			mu := c + 1/c
			mu = sqrtf(1 + (float32(float32(4*rho)*rho)-4)/float32(mu*mu))
			gamma := kern.Atan2f(sqrtf((1-mu)/(1+mu)), 1)
			if a < 0 {
				a = float32(float64(a) + math.Pi/2)
			}
			ac, as := float64(kern.Cosf(a)), float64(kern.Sinf(a))
			gc, gs := float64(kern.Cosf(gamma)), float64(kern.Sinf(gamma))
			psHB[iid][icc] = [4]float32{
				float32(math.Sqrt2 * ac * gc), float32(math.Sqrt2 * as * gc),
				float32(-math.Sqrt2 * as * gs), float32(math.Sqrt2 * ac * gs),
			}
		}
	}
	fCenter20 := [10]int8{-3, -1, 1, 3, 5, 7, 10, 14, 18, 22}
	fCenter34 := [32]int8{
		2, 6, 10, 14, 18, 22, 26, 30,
		34, -10, -6, -2, 51, 57, 15, 21,
		27, 33, 39, 45, 54, 66, 78, 42,
		102, 66, 78, 90, 102, 114, 126, 90,
	}
	links := [3]float32{0.43, 0.75, 0.347}
	gain := float32(0.39)
	for is34 := 0; is34 < 2; is34++ {
		for k := 0; k < psNrAllpass[is34]; k++ {
			var fc float64
			switch {
			case is34 == 0 && k < len(fCenter20):
				fc = float64(fCenter20[k]) * 0.125
			case is34 == 0:
				fc = float64(float32(k) - 6.5)
			case k < len(fCenter34):
				fc = float64(fCenter34[k]) / 24.0
			default:
				fc = float64(float32(k) - 26.5)
			}
			for m := 0; m < 3; m++ {
				c, s := cosSinSigned(float64(-math.Pi*float64(links[m])) * fc)
				psQFractAllpass[is34][k][m] = [2]float32{float32(c), float32(s)}
			}
			c, s := cosSinSigned(float64(-math.Pi*float64(gain)) * fc)
			psPhiFract[is34][k] = [2]float32{float32(c), float32(s)}
		}
	}
	g0Q8 := [7]float32{0.00746082949812, 0.02270420949825, 0.04546865930473, 0.07266113929591, 0.09885108575264, 0.11793710567217, 0.125}
	g0Q12 := [7]float32{0.04081179924692, 0.03812810994926, 0.05144908135699, 0.06399831151592, 0.07428313801106, 0.08100347892914, 0.08333333333333}
	g1Q8 := [7]float32{0.01565675600122, 0.03752716391991, 0.05417891378782, 0.08417044116767, 0.10307344158036, 0.12222452249753, 0.125}
	g2Q4 := [7]float32{-0.05908211155639, -0.04871498374946, 0.0, 0.07778723915851, 0.16486303567403, 0.23279856662996, 0.25}
	makeFilters(psF2008[:], &g0Q8)
	makeFilters(psF34012[:], &g0Q12)
	makeFilters(psF3418[:], &g1Q8)
	makeFilters(psF3424[:], &g2Q4)
}
