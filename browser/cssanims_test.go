package browser

import (
	"net/http/httptest"
	"testing"
)

// TestCSSAnimationsChrome lists CSS animations and transitions with
// getAnimations and plays, pauses, seeks, finishes and cancels them, as
// Chrome 143 does (zz_loc/cssanims/want.mjs).
func TestCSSAnimationsChrome(t *testing.T) {
	result := make(chan string, 1)
	srv := httptest.NewServer(pageServer(t, "cssanims", result))
	defer srv.Close()
	compareLines(t, "cssanims", pageResult(t, srv.URL+"/", result))
}
