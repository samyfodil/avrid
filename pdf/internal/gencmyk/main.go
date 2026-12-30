// gencmyk writes cmyk.bin, PDFium's table of the sRGB colors of a 9×9×9×9
// grid of CMYK colors (kCMYK in core/fxge/dib/cfx_cmyk_to_srgb.cpp), three
// bytes each, from that file:
//
//	go run ./internal/gencmyk -src $PDFIUM/core/fxge/dib/cfx_cmyk_to_srgb.cpp
package main

import (
	"flag"
	"log"
	"os"
	"regexp"
	"strconv"
	"strings"
)

func main() {
	src := flag.String("src", "", "PDFium's cfx_cmyk_to_srgb.cpp")
	flag.Parse()
	b, err := os.ReadFile(*src)
	if err != nil {
		log.Fatal(err)
	}
	s := string(b)
	i := strings.Index(s, "kCMYK = {{")
	j := strings.Index(s[i:], "}};")
	if i < 0 || j < 0 {
		log.Fatal("no kCMYK table")
	}
	var out []byte
	for _, n := range regexp.MustCompile(`\d+`).FindAllString(s[i+len("kCMYK = {{"):i+j], -1) {
		v, err := strconv.Atoi(n)
		if err != nil || v > 255 {
			log.Fatalf("bad value %q", n)
		}
		out = append(out, byte(v))
	}
	if len(out) != 9*9*9*9*3 {
		log.Fatalf("%d values, want %d", len(out), 9*9*9*9*3)
	}
	if err := os.WriteFile("cmyk.bin", out, 0o644); err != nil {
		log.Fatal(err)
	}
}
