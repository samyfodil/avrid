package browser

import (
	"net/http/httptest"
	"testing"
)

// TestComputedShorthandsChrome checks getComputedStyle against Chrome 143
// (zz_loc/computedshort/want.mjs): the shorthands made of their
// longhands' computed values, the animation and transition lists as
// declared, the element's own text decoration, the insets of an element
// that is not positioned, and tables laid out with different spacing
// between columns and between rows. Named grid lines and container names
// are left out, as the style keeps only their hashes, and so is the
// background of a range input, which Chrome computes as Field but does
// not paint.
func TestComputedShorthandsChrome(t *testing.T) {
	result := make(chan string, 1)
	srv := httptest.NewServer(pageServer(t, "computedshort", result))
	defer srv.Close()
	compareLines(t, "computedshort", pageResult(t, srv.URL+"/", result))
}
