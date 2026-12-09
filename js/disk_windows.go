package js

import "golang.org/x/sys/windows"

// diskSize is the size of the disk that holds path, bytes, 0 if unknown.
func diskSize(path string) uint64 {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0
	}
	var free, total, totalFree uint64
	if windows.GetDiskFreeSpaceEx(p, &free, &total, &totalFree) != nil {
		return 0
	}
	return total
}
