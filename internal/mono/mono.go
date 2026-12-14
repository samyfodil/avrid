// Package mono reads the time pages are timed by. On Windows, Go's
// monotonic clock moves only at the system timer's ticks, 1 to 15.6 ms
// apart, while Chrome times pages by the performance counter: there Now
// reads it.
package mono

import "time"

// Since is the time from t to Now.
func Since(t time.Time) time.Duration { return Now().Sub(t) }
