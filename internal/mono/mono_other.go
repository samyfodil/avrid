//go:build !windows

package mono

import "time"

// Now is time.Now.
func Now() time.Time { return time.Now() }
