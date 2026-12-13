//go:build unix

package font

import (
	"errors"
	"os"
	"syscall"
)

// mapFile maps file name into memory read-only for the life of the
// process, so a system font as large as Apple Color Emoji costs only the
// pages its glyphs touch.
func mapFile(name string) ([]byte, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if st.Size() <= 0 || st.Size() > maxMapped {
		return nil, errors.New("font: file size out of range")
	}
	return syscall.Mmap(int(f.Fd()), 0, int(st.Size()), syscall.PROT_READ, syscall.MAP_SHARED)
}
