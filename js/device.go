package js

import (
	"hash/fnv"
	"math"
	"math/bits"
	"math/rand/v2"
	"time"
)

// DeviceMemory is the device's memory in GiB as navigator.deviceMemory and
// Sec-CH-Device-Memory give it, as Chrome reckons it: the physical memory
// rounded to the nearer of the powers of two either side of it, at most 8.
func DeviceMemory() float64 { return deviceMemory(physicalMemory() >> 20) }

// deviceMemory is DeviceMemory on a device with mb MiB of memory.
func deviceMemory(mb uint64) float64 {
	if mb == 0 {
		return 8
	}
	lower := uint64(1) << (bits.Len64(mb) - 1)
	gb := float64(lower) / 1024
	if mb-lower > 2*lower-mb {
		gb *= 2
	}
	return min(gb, 8)
}

// networkRTT and networkKbps are what the browser takes the network's
// round trip time and downlink to be: the defaults Chrome's estimator
// starts from on a connection of a type it does not know.
const (
	networkRTT  = 115 * time.Millisecond
	networkKbps = 1961
)

// noiseSalt is the device's own part of the noise network quality gets,
// which a page cannot take out, as Chrome draws one per browser.
var noiseSalt = rand.Uint32N(20) + 1

// NetworkQuality is the network's quality as Chrome tells the page at host,
// through navigator.connection and the ECT, RTT and Downlink client hints:
// its effective connection type, its round trip time in ms, rounded to 50
// and at most 3000, and its downlink in Mbps, rounded to 0.05 and at most
// 10, both with up to 10% of noise of the host's.
func NetworkQuality(host string) (ect string, rtt int, downlink float64) {
	f := fnv.New32a()
	f.Write([]byte(host))
	noise := 0.9 + float64(float64((f.Sum32()+noiseSalt)%21)*0.01)
	ms := min(float64(networkRTT.Milliseconds())*noise, 3000)
	rtt = int(math.Round(ms/50) * 50)
	kbps := min(networkKbps*noise, 10000)
	downlink = math.Round(kbps/50) * 50 / 1000
	switch d := networkRTT; {
	case d >= 2010*time.Millisecond:
		ect = "slow-2g"
	case d >= 1420*time.Millisecond:
		ect = "2g"
	case d >= 272*time.Millisecond:
		ect = "3g"
	default:
		ect = "4g"
	}
	return ect, rtt, downlink
}

// memoryBuckets are the sizes Chrome gives the heap's in, so that a page
// cannot tell what one thing it does takes: 100 of them, from 10 MB to 4 GB
// at a constant ratio, each to 3 significant digits.
var memoryBuckets = func() [100]int {
	var b [100]int
	next := float32(10e6)
	ratio := float32(math.Exp(math.Log(float64(float32(4e9)/next)) / 100))
	pow, grain := 100_000_000, 100_000
	for i := range b {
		n := int(next)
		b[i] = n - n%grain
		if next *= ratio; next >= float32(pow) {
			pow, grain = pow*10, grain*10
		}
	}
	return b
}()

// quantizeMemory is the least of memoryBuckets size fits in, or the last.
func quantizeMemory(size int) int {
	for _, b := range memoryBuckets {
		if size <= b {
			return b
		}
	}
	return memoryBuckets[len(memoryBuckets)-1]
}
