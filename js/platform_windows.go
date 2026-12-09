package js

import "golang.org/x/sys/windows"

// PlatformVersion is the platform's version as Sec-CH-UA-Platform-Version
// gives it, and getHighEntropyValues: on Windows, the version of the
// Windows.Foundation.UniversalApiContract the build has, as Chrome finds
// it, and 0.0.0 before Windows 10.
func PlatformVersion() (header, script string) {
	v := windows.RtlGetVersion()
	contract := "0.0.0"
	if v.MajorVersion >= 10 {
		// The contract versions of Windows 10 and 11 releases, by the
		// first build of each.
		for _, c := range [...]struct {
			build uint32
			v     string
		}{{26100, "19.0.0"}, {22621, "15.0.0"}, {22000, "14.0.0"}, {19041, "10.0.0"}, {18362, "8.0.0"}, {17763, "7.0.0"},
			{17134, "6.0.0"}, {16299, "5.0.0"}, {15063, "4.0.0"}, {14393, "3.0.0"}, {10586, "2.0.0"}, {0, "1.0.0"}} {
			if v.BuildNumber >= c.build {
				contract = c.v
				break
			}
		}
	}
	return contract, contract
}
