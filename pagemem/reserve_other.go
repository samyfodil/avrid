//go:build !unix && !windows

package pagemem

// Without mmap the reservation is one Go byte slice. A large allocation is
// zeroed memory the OS commits lazily, so untouched pages still cost little;
// it just cannot be given back before Close.

var sysPageSize = 4096

func reserve(n int) ([]byte, error) { return make([]byte, n), nil }

func commit(b []byte) error  { return nil }
func release(b []byte) error { return nil }

func discard(b []byte) error {
	clear(b)
	return nil
}

func drop([]byte) {}
