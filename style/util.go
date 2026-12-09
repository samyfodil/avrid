package style

import "github.com/samyfodil/avrid/dom"

// InputType is the lower-cased type of an input element, "text" when missing
// or unknown.
func InputType(d *dom.Document, n dom.Ref) string { return inputType(d, n) }

var inputTypes = [...]string{"text", "password", "checkbox", "radio", "submit", "reset", "button",
	"hidden", "number", "email", "search", "url", "tel", "image", "file", "color", "range", "date",
	"time", "datetime-local", "month", "week"}

func inputType(d *dom.Document, n dom.Ref) string {
	v, ok := d.Attr(n, "type")
	if !ok {
		return "text"
	}
	for _, t := range inputTypes {
		if equalFold(v, t) {
			return t
		}
	}
	return "text"
}

// equalFold compares ASCII case-insensitively.
func equalFold(b []byte, s string) bool {
	if len(b) != len(s) {
		return false
	}
	for i := range b {
		c := b[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != s[i] {
			return false
		}
	}
	return true
}
