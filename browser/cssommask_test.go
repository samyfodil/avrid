package browser

import (
	"net/http/httptest"
	"testing"
)

// TestCSSOMMaskChrome checks the mask shorthand and the background and
// mask positions in declaration blocks against Chrome 143
// (zz_loc/cssommask/want.mjs): mask kept as its longhands, positions as
// their x and y, each written back as Chrome writes it, and the
// computed values of the masks and positions set so, the x and y
// longhands too, each list cycling over the layers on its own.
func TestCSSOMMaskChrome(t *testing.T) {
	result := make(chan string, 1)
	srv := httptest.NewServer(pageServer(t, "cssommask", result))
	defer srv.Close()
	compareLines(t, "cssommask", pageResult(t, srv.URL+"/", result))
}
