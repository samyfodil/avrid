package style

import (
	_ "embed"
	"strings"
)

// unmodeled lists, a line each, the names Chrome 143 has a CSS property
// for that the style system does not model, as will-change may name them.
//
//go:embed unmodeled.txt
var unmodeled string

// chromeProperty reports whether lower case name is a CSS property
// Chrome knows: one the style system models or one it does not.
func chromeProperty(name string) bool {
	if _, ok := propNames[name]; ok {
		return true
	}
	i := strings.Index(unmodeled, name+"\n")
	return i == 0 || i > 0 && unmodeled[i-1] == '\n'
}
