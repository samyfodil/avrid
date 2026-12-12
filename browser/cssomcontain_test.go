package browser

import (
	"net/http/httptest"
	"testing"
)

// TestCSSOMContainChrome checks contain and will-change, as declared and
// as computed, against Chrome 143 (zz_loc/cssomcontain/want.mjs).
func TestCSSOMContainChrome(t *testing.T) {
	result := make(chan string, 1)
	srv := httptest.NewServer(pageServer(t, "cssomcontain", result))
	defer srv.Close()
	compareLines(t, "cssomcontain", pageResult(t, srv.URL+"/", result))
}
