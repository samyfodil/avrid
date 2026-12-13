package kern

// fits reports whether n runs, step bytes apart and width bytes each, lie
// within length bytes, without overflowing on the way.
func fits(n, step, width, length int) bool {
	if n <= 0 {
		return true
	}
	if step < 0 || width < 0 || width > length {
		return false
	}
	return step == 0 || n-1 <= (length-width)/step
}
