package browser

import wjs "github.com/samyfodil/warp/js"

// The tests check each Value a host function is lent, so one that keeps
// such a Value past its call, rather than Keep it, fails them instead of
// reading what the collector may have reclaimed.
func init() { wjs.ZZStrictLocals = true }
