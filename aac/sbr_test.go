package aac

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math"
	"testing"

	"github.com/samyfodil/avrid/kern"
)

// TestSBRTables holds the SBR and PS tables to FFmpeg's: the static ones
// from its sources and the ones ps_tableinit computes, here by glibc's
// float and double functions.
func TestSBRTables(t *testing.T) {
	initSBRTables()
	var b []byte
	f32 := func(v ...float32) {
		for _, f := range v {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(f))
		}
	}
	for _, r := range sbrOffset {
		for _, v := range r {
			b = append(b, byte(v))
		}
	}
	f32(sbrQMFWindowDS[:]...)
	f32(sbrQMFWindowUS[:]...)
	for _, p := range sbrNoiseTable {
		f32(p[:]...)
	}
	for _, p := range sbrHuffman {
		b = append(b, p[:]...)
	}
	for _, p := range psHuffman {
		b = append(b, p[:]...)
	}
	for _, v := range psKToI20 {
		b = append(b, byte(v))
	}
	for _, v := range psKToI34 {
		b = append(b, byte(v))
	}
	f32(limGain[:]...)
	f32(hSmooth[:]...)
	f32(psG1Q2[:]...)
	f32(psAllpassA[:]...)
	f32(pdReSmooth[:]...)
	f32(pdImSmooth[:]...)
	for _, h := range []*[46][8][4]float32{&psHA, &psHB} {
		for i := range h {
			for j := range h[i] {
				f32(h[i][j][:]...)
			}
		}
	}
	for _, f := range [][][8][2]float32{psF2008[:], psF34012[:], psF3418[:], psF3424[:]} {
		for i := range f {
			for j := range f[i] {
				f32(f[i][j][:]...)
			}
		}
	}
	for i := range psQFractAllpass {
		for k := range psQFractAllpass[i] {
			for m := range psQFractAllpass[i][k] {
				f32(psQFractAllpass[i][k][m][:]...)
			}
		}
	}
	for i := range psPhiFract {
		for k := range psPhiFract[i] {
			f32(psPhiFract[i][k][:]...)
		}
	}
	h := sha256.Sum256(b)
	if got := hex.EncodeToString(h[:]); got != "a962cc227aff1f61661bd2aa2ef64d69758ef751fbaa097f2be55e004bda017c" {
		t.Errorf("tables hash %s", got)
	}
}

// TestSBRLibm holds kern's powf and log2f to glibc's on the arguments
// make_bands, sbr_make_f_master and sbr_make_f_derived pass them.
func TestSBRLibm(t *testing.T) {
	var b []byte
	for start := 1; start <= 64; start++ {
		for stop := 1; stop <= 64; stop++ {
			x := float32(stop) / float32(start)
			for num := 1; num <= 100; num++ {
				b = binary.LittleEndian.AppendUint32(b, math.Float32bits(kern.Powf(x, 1/float32(num))))
			}
		}
	}
	for x := 1; x <= 64; x++ {
		for y := 1; y <= 64; y++ {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(kern.Log2f(float32(x)/float32(y))))
		}
	}
	h := sha256.Sum256(b)
	if got := hex.EncodeToString(h[:]); got != "085463f6f27968c6f6f338ac0453fbad749f4282ed1089a6d6952413161fc1b8" {
		t.Errorf("libm hash %s", got)
	}
}
