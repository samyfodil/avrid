package imgdec

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestJPEGCorpus decodes every corpus JPEG and compares it with libjpeg-turbo's
// decode (the .ref.png files, written by Pillow) and with image/jpeg.
func TestJPEGCorpus(t *testing.T) {
	files, _ := filepath.Glob("../testdata/images/jpeg/*.jpg")
	if len(files) == 0 {
		t.Fatal("no corpus")
	}
	worstRef, worstStd := 0, 0
	for _, f := range files {
		name := filepath.Base(f)
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ours(t, src, true)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		rf, err := os.ReadFile(strings.TrimSuffix(f, ".jpg") + ".ref.png")
		if err != nil {
			t.Fatal(err)
		}
		ref, err := png.Decode(bytes.NewReader(rf))
		if err != nil {
			t.Fatal(err)
		}
		dRef, atRef := maxDiff(got, oracle(ref))
		std, _, err := image.Decode(bytes.NewReader(src))
		dStd := -1
		if err == nil {
			dStd, _ = maxDiff(got, oracle(std))
		}
		t.Logf("%-28s libjpeg-turbo ±%d  image/jpeg ±%d", name, dRef, dStd)
		limit := 0
		if strings.Contains(name, "cmyk") || strings.Contains(name, "ycck") {
			limit = 2 // Pillow's own CMYK to RGB conversion
		}
		if dRef > limit {
			t.Errorf("%s: differs from libjpeg-turbo by %d: %s", name, dRef, atRef)
		}
		worstRef = max(worstRef, dRef)
		worstStd = max(worstStd, dStd)
	}
	t.Logf("max difference: libjpeg-turbo %d, image/jpeg %d", worstRef, worstStd)
}
