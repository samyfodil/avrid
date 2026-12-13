//go:build !unix && !windows

package font

import "os"

// mapFile reads file name where the system has no mapping avrid uses.
func mapFile(name string) ([]byte, error) { return os.ReadFile(name) }
