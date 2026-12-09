package js

import (
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var zoneForWindows = windows.NewLazySystemDLL("icu.dll").NewProc("ucal_getTimeZoneIDForWindowsID")

// systemZone is the IANA name of the zone Windows is set to, its time
// zone key's.
func systemZone() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\TimeZoneInformation`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	name, _, err := k.GetStringValue("TimeZoneKeyName")
	if err != nil {
		return ""
	}
	return ianaZone(name)
}

// ianaZone is the IANA name of the Windows time zone named name, "" if
// the system's ICU has none.
func ianaZone(name string) string {
	if name == "" || zoneForWindows.Find() != nil {
		return ""
	}
	win, err := windows.UTF16FromString(name)
	if err != nil {
		return ""
	}
	region := []byte("001\x00")
	var id [64]uint16
	var status int32
	n, _, _ := zoneForWindows.Call(uintptr(unsafe.Pointer(&win[0])), uintptr(len(win)-1), uintptr(unsafe.Pointer(&region[0])),
		uintptr(unsafe.Pointer(&id[0])), uintptr(len(id)), uintptr(unsafe.Pointer(&status)))
	if status > 0 || int32(n) <= 0 || int(int32(n)) > len(id) {
		return ""
	}
	return windows.UTF16ToString(id[:n])
}
