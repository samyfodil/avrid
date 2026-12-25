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
	n := 0
	for _, d := range ds {
		n += len(d.Name) + len(d.Value) + len(d.Sub) + 4
	}
	b.Grow(n)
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
	ds := make([]cssom.Decl, 0, (strings.Count(s, "\x00")+1)/4)
	for {
		var f [4]string
		for i := range f {
			f[i], s, _ = strings.Cut(s, "\x00")
		}
		ds = append(ds, cssom.Decl{Name: f[0], Value: f[1], Important: f[2] != "", Sub: f[3]})
		if s == "" {
			return ds
		}
	}
}
