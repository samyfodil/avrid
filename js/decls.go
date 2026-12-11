package js

import (
	"strings"

	"github.com/samyfodil/avrid/cssom"
)

// Declarations cross to the page's scripts as one string: name, value,
// "1" if important or "", and the shorthand that is waiting for a
// substitution, of each declaration in turn, all separated by NULs,
// which no CSS text keeps.

func declsText(ds []cssom.Decl) string {
	var b strings.Builder
	for i, d := range ds {
		if i > 0 {
			b.WriteByte(0)
		}
		b.WriteString(d.Name)
		b.WriteByte(0)
		b.WriteString(d.Value)
		b.WriteByte(0)
		if d.Important {
			b.WriteByte('1')
		}
		b.WriteByte(0)
		b.WriteString(d.Sub)
	}
	return b.String()
}

func declsOf(s string) []cssom.Decl {
	if s == "" {
		return nil
	}
	f := strings.Split(s, "\x00")
	ds := make([]cssom.Decl, 0, len(f)/4)
	for i := 0; i+3 < len(f); i += 4 {
		ds = append(ds, cssom.Decl{Name: f[i], Value: f[i+1], Important: f[i+2] != "", Sub: f[i+3]})
	}
	return ds
}
