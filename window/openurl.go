package window

import (
	"fmt"
	"net/url"
)

// OpenURL has the system open u, an http or https URL, as the person's
// default browser does, and returns once the system took it. Other
// schemes are refused, so that a page cannot have the system run a
// program for a file: or custom URL.
func OpenURL(u string) error {
	p, err := url.Parse(u)
	if err != nil {
		return fmt.Errorf("window: open %q: %w", u, err)
	}
	if p.Scheme != "http" && p.Scheme != "https" || p.Host == "" {
		return fmt.Errorf("window: open %q: only http and https URLs are opened", u)
	}
	return openURL(p.String())
}
