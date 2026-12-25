package js

import (
	"testing"

	wjs "github.com/samyfodil/warp/js"
)

// The tests check each Value a host function is lent, so one that keeps
// such a Value past its call, rather than Keep it, fails them instead of
// reading what the collector may have reclaimed.
func init() { wjs.ZZStrictLocals = true }

// asShipped has a benchmark measure host calls as a program built with
// the package makes them, without the tests' check of each lent Value.
func asShipped(b *testing.B) {
	wjs.ZZStrictLocals = false
	b.Cleanup(func() { wjs.ZZStrictLocals = true })
}
