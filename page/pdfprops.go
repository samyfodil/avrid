package page

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Properties are the document's properties, file name the name it is
// saved under, as Chrome's viewer's properties dialog lists them
// (viewer-properties-dialog, with the values pdf/ui/document_properties.cc
// formats): labels and values, "-" for one the file does not give.
func (v *PDFView) Properties(name string) [][2]string {
	info := map[string]string{}
	version, linear := "", false
	if v.doc != nil {
		info = v.doc.Info()
		version, linear = v.doc.Version(), v.doc.Linearized()
	}
	or := func(s string) string {
		if s = strings.TrimSpace(s); s == "" {
			return "-"
		}
		return s
	}
	date := func(s string) string {
		t, ok := pdfDate(s)
		if !ok {
			return "-"
		}
		return t.Local().Format("1/2/06, 3:04:05\u202fPM")
	}
	fast := "No"
	if linear {
		fast = "Yes"
	}
	return [][2]string{
		{"File name:", or(name)},
		{"File size:", formatBytes(len(v.p.opt.PDFView))},
		{"Title:", or(info["Title"])},
		{"Author:", or(info["Author"])},
		{"Subject:", or(info["Subject"])},
		{"Keywords:", or(info["Keywords"])},
		{"Created:", date(info["CreationDate"])},
		{"Modified:", date(info["ModDate"])},
		{"Application:", or(info["Creator"])},
		{"PDF producer:", or(info["Producer"])},
		{"PDF version:", or(version)},
		{"Page count:", strconv.Itoa(len(v.pt))},
		{"Page size:", v.pageSizeText()},
		{"Fast web view:", fast},
	}
}

// pageSizeText is the size of the document's pages, in inches, as
// FormatPageSize gives it, or "Varies" if they differ.
func (v *PDFView) pageSizeText() string {
	if len(v.pt) == 0 {
		return "-"
	}
	w, h := v.pt[0][0], v.pt[0][1]
	for _, p := range v.pt[1:] {
		if math.Round(p[0]) != math.Round(w) || math.Round(p[1]) != math.Round(h) {
			return "Varies"
		}
	}
	o := "square"
	switch {
	case h > w:
		o = "portrait"
	case w > h:
		o = "landscape"
	}
	return fmt.Sprintf("%.2f × %.2f in (%s)", w/72, h/72, o)
}

// formatBytes is n bytes as ui::FormatBytes gives them: in the largest
// unit of which there are at least 3, with a decimal below 100.
func formatBytes(n int) string {
	units := [...]string{"B", "KB", "MB", "GB", "TB"}
	f, u := float64(n), 0
	for u+1 < len(units) && f >= 3*1024 {
		f /= 1024
		u++
	}
	if u == 0 {
		return group(strconv.Itoa(n)) + " B"
	}
	if f < 100 {
		return strconv.FormatFloat(f, 'f', 1, 64) + " " + units[u]
	}
	return group(strconv.FormatFloat(math.Round(f), 'f', 0, 64)) + " " + units[u]
}

// group puts commas between the thousands of digits s.
func group(s string) string {
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return b.String()
}

// pdfDate reads a date (§7.9.4), "D:YYYYMMDDHHmmSSOHH'mm'", each part
// after the year optional, as PDFium's and Chrome's ParsePdfDate do.
func pdfDate(s string) (time.Time, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "D:")
	digits := func(n int, lo, hi, def int) int {
		if len(s) < n {
			return def
		}
		v, err := strconv.Atoi(s[:n])
		if err != nil || v < lo || v > hi {
			return def
		}
		s = s[n:]
		return v
	}
	if len(s) < 4 {
		return time.Time{}, false
	}
	y := digits(4, 0, 9999, -1)
	if y < 0 {
		return time.Time{}, false
	}
	mo := digits(2, 1, 12, 1)
	d := digits(2, 1, 31, 1)
	hh := digits(2, 0, 23, 0)
	mm := digits(2, 0, 59, 0)
	ss := digits(2, 0, 59, 0)
	loc := time.UTC
	if len(s) > 0 && (s[0] == '+' || s[0] == '-') {
		sign := 1
		if s[0] == '-' {
			sign = -1
		}
		s = s[1:]
		oh := digits(2, 0, 23, 0)
		s = strings.TrimPrefix(s, "'")
		om := digits(2, 0, 59, 0)
		loc = time.FixedZone("", sign*(oh*3600+om*60))
	}
	return time.Date(y, time.Month(mo), d, hh, mm, ss, 0, loc), true
}
