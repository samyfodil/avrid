package kern

// withInflateBMI2 runs f with inflateCodesBMI2 on or off, if the CPU has
// BMI2.
func withInflateBMI2(on bool, f func()) {
	saved := inflateBMI2
	inflateBMI2 = on && saved
	defer func() { inflateBMI2 = saved }()
	f()
}
