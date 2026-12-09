package js

import (
	"os"
	"strings"
	"sync"
	"time"
)

// zones are the zones hostZone has loaded, by name.
var zones sync.Map

// hostZone is the system's time zone, under its IANA name, which scripts'
// local time and Intl's default time zone are, as in Chrome: the one TZ
// names, else the one the system is set to, else time.Local.
func hostZone() *time.Location {
	id := strings.TrimPrefix(os.Getenv("TZ"), ":")
	if i := strings.LastIndex(id, "zoneinfo/"); i >= 0 {
		id = id[i+len("zoneinfo/"):]
	}
	if id == "" {
		id = systemZone()
	}
	if id == "" {
		return time.Local
	}
	if loc, ok := zones.Load(id); ok {
		return loc.(*time.Location)
	}
	loc, err := time.LoadLocation(id)
	if err != nil {
		return time.Local
	}
	zones.Store(id, loc)
	return loc
}

func (entropy) LocalZone() (*time.Location, error) { return hostZone(), nil }

func (entropy) LoadZone(name string) (*time.Location, error) { return time.LoadLocation(name) }
