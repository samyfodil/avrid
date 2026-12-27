package av1

import (
	"fmt"
	"math/rand/v2"
	"testing"
)

// refUpscale is a literal transcription of the upscaling process (7.16) for
// one plane of frame.
func refUpscale(frame [][]int, frameWidth, upscaledWidth, frameHeight, miCols, subX, subY, bitDepth int) [][]int {
	const (
		scaleBits = 14
		scaleMask = 1<<14 - 1
		extraBits = 8
		taps      = 8
		offset    = 3
		filterBit = 7
	)
	downscaledPlaneW := refRound2(frameWidth, subX)
	upscaledPlaneW := refRound2(upscaledWidth, subX)
	planeH := refRound2(frameHeight, subY)
	stepX := ((downscaledPlaneW << scaleBits) + (upscaledPlaneW / 2)) / upscaledPlaneW
	err := (upscaledPlaneW * stepX) - (downscaledPlaneW << scaleBits)
	initialSubpelX := (-((upscaledPlaneW-downscaledPlaneW)<<(scaleBits-1))+upscaledPlaneW/2)/upscaledPlaneW +
		(1 << (extraBits - 1)) - err/2
	initialSubpelX &= scaleMask
	miW := miCols >> subX
	minX := 0
	maxX := miW*4 - 1
	out := newRef(upscaledPlaneW, planeH)
	for y := 0; y < planeH; y++ {
		for x := 0; x < upscaledPlaneW; x++ {
			srcX := -(1 << scaleBits) + initialSubpelX + x*stepX
			srcXPx := srcX >> scaleBits
			srcXSubpel := (srcX & scaleMask) >> extraBits
			sum := 0
			for k := 0; k < taps; k++ {
				sampleX := refClip3(minX, maxX, srcXPx+(k-offset))
				px := frame[y][sampleX]
				sum += px * int(upscaleFilter[srcXSubpel][k])
			}
			out[y][x] = refClip3(0, 1<<bitDepth-1, refRound2(sum, filterBit))
		}
	}
	return out
}

func testSuperres[T pixel](t *testing.T, seed uint64, bd int) {
	rng := rand.New(rand.NewPCG(seed, uint64(bd)))
	pmax := 1<<bd - 1
	widths := []int{16, 17, 23, 31, 33, 64, 65, 99, 127, 255, 333, 640}
	for _, upW := range widths {
		for denom := superresDenMin; denom <= 16; denom++ {
			for _, subX := range []int{0, 1} {
				subY := subX & rng.IntN(2)
				frameW := max((upW*superresNum+denom/2)/denom, min(16, upW))
				frameH := 1 + rng.IntN(20)
				miCols := 2 * ((frameW + 7) >> 3)
				miRows := 2 * ((frameH + 7) >> 3)
				src := newRef((miCols*4)>>subX, (miRows*4)>>subY)
				fillPattern(rng, src, pmax)
				want := refUpscale(src, frameW, upW, frameH, miCols, subX, subY, bd)

				ss := len(src[0]) + rng.IntN(5)
				pix := toPix[T](rng, src, ss, pmax)
				ds := len(want[0]) + rng.IntN(5)
				dst := make([]T, len(want)*ds)
				superresPlane(dst, ds, pix, ss, frameW, upW, len(want), subX, bd)
				if !comparePlane(t, fmt.Sprintf("%d-bit %d->%d denom %d subX %d", bd, frameW, upW, denom, subX), dst, ds, want) {
					return
				}
			}
		}
	}
}

func TestSuperres8(t *testing.T)  { testSuperres[uint8](t, 1, 8) }
func TestSuperres10(t *testing.T) { testSuperres[uint16](t, 2, 10) }
func TestSuperres12(t *testing.T) { testSuperres[uint16](t, 3, 12) }
