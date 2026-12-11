package browser

import (
	"net/http/httptest"
	"testing"
)

// TestCSSOMBlocksChrome checks declaration blocks against Chrome 143
// (zz_loc/cssomblock/want.mjs): inline styles and rules keep a shorthand
// as its longhands, give shorthands back in their text and values where
// their longhands allow, and take changes, as Chrome does.
func TestCSSOMBlocksChrome(t *testing.T) {
	result := make(chan string, 1)
	srv := httptest.NewServer(pageServer(t, "cssomblock", result))
	defer srv.Close()
	compareLines(t, "cssomblock", pageResult(t, srv.URL+"/", result))
}
