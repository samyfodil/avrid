package vorbis

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math"
	"testing"
)

// TestWindows checks the windows against the SHA-256 of vorbis_data.c's
// vwin64 to vwin8192, the floats they hold one after the other.
func TestWindows(t *testing.T) {
	h := sha256.New()
	for bits := 6; bits <= 13; bits++ {
		for _, v := range window(bits) {
			h.Write(binary.LittleEndian.AppendUint32(nil, math.Float32bits(v)))
		}
	}
	const want = "bfdfd413db4ed898e9180933cd54880a206146c5a8dea46f8b6070c71e1b0daa"
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		t.Errorf("windows hash %s, want %s", got, want)
	}
}
