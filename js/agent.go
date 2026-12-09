package js

import (
	"net/netip"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
)

// ChromeVersion is the major version of Chrome whose user agent string
// avrid sends, the one it is checked against.
const ChromeVersion = "143"

// ChromeFullVersion is the full version of the Chrome build avrid takes
// itself for, which the client hints that ask for it give.
const ChromeFullVersion = "143.0.7499.169"

// Brand is a brand and its version, as user agent client hints list them.
type Brand struct{ Brand, Version string }

// Brands are the brands Chrome names itself with: Google Chrome, Chromium
// and a GREASE brand, in the order and with the GREASE brand that its major
// version picks, as Chromium's GenerateBrandVersionList does, with their
// full versions if full.
func Brands(full bool) []Brand {
	if full {
		return brandsOf(ChromeVersion, ChromeFullVersion, ".0.0.0")
	}
	return brandsOf(ChromeVersion, ChromeVersion, "")
}

// brandsOf is Brands for Chrome of major version major: Chrome and
// Chromium at version, and the GREASE brand's version with suffix.
func brandsOf(major, version, suffix string) []Brand {
	seed, _ := strconv.Atoi(major)
	chars := [...]string{" ", "(", ":", "-", ".", "/", ")", ";", "=", "?", "_"}
	versions := [...]string{"8", "99", "24"}
	orders := [...][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}}
	grease := Brand{"Not" + chars[seed%len(chars)] + "A" + chars[(seed+1)%len(chars)] + "Brand", versions[seed%len(versions)] + suffix}
	var out [3]Brand
	o := orders[seed%len(orders)]
	out[o[0]], out[o[1]], out[o[2]] = grease, Brand{"Chromium", version}, Brand{"Google Chrome", version}
	return out[:]
}

// BrandList is brands as a structured header list, as Sec-CH-UA and
// Sec-CH-UA-Full-Version-List give them.
func BrandList(brands []Brand) string {
	var b strings.Builder
	for i, br := range brands {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(strconv.Quote(br.Brand) + ";v=" + strconv.Quote(br.Version))
	}
	return b.String()
}

// Trustworthy reports whether u is potentially trustworthy, as Secure
// Contexts defines it: https or wss, a file, or http or ws to the local
// host.
func Trustworthy(u *url.URL) bool {
	switch u.Scheme {
	case "https", "wss", "file":
		return true
	case "http", "ws":
		h := u.Hostname()
		if h == "localhost" || strings.HasSuffix(h, ".localhost") {
			return true
		}
		a, err := netip.ParseAddr(h)
		return err == nil && a.IsLoopback()
	}
	return false
}

// UAPlatform is the platform user agent client hints name.
func UAPlatform() string {
	switch runtime.GOOS {
	case "windows":
		return "Windows"
	case "darwin":
		return "macOS"
	}
	return "Linux"
}

// Arch is the CPU architecture user agent client hints name, "x86" or
// "arm".
func Arch() string {
	if strings.HasPrefix(runtime.GOARCH, "arm") {
		return "arm"
	}
	return "x86"
}

// Bitness is the CPU's word size, as user agent client hints give it.
func Bitness() string {
	if strings.HasSuffix(runtime.GOARCH, "64") {
		return "64"
	}
	return "32"
}

// UserAgent is the user agent string avrid identifies itself with on
// this platform: Chrome's, reduced as Chrome sends it, so that sites give
// it the pages they give Chrome, which it draws as Chrome does. The
// platform part is the one Chrome sends on the same system.
var UserAgent = "Mozilla/5.0 (" + uaPlatform() + ") AppleWebKit/537.36 (KHTML, like Gecko) Chrome/" + ChromeVersion + ".0.0.0 Safari/537.36"

func uaPlatform() string {
	switch runtime.GOOS {
	case "windows":
		return "Windows NT 10.0; Win64; x64"
	case "darwin":
		return "Macintosh; Intel Mac OS X 10_15_7"
	}
	return "X11; Linux x86_64"
}

// Platform is navigator.platform on this system, as Chrome has it.
func Platform() string {
	switch runtime.GOOS {
	case "windows":
		return "Win32"
	case "darwin":
		return "MacIntel"
	}
	if runtime.GOARCH == "arm64" {
		return "Linux aarch64"
	}
	return "Linux x86_64"
}

// Languages are the user's languages, most preferred first, from the
// locale the environment names (LANGUAGE, LC_ALL, LC_MESSAGES, LANG), as
// language tags with each one's language alone after it; English if it
// names none.
func Languages() []string {
	var out []string
	add := func(tag string) {
		for _, t := range out {
			if strings.EqualFold(t, tag) {
				return
			}
		}
		out = append(out, tag)
	}
	for _, name := range []string{"LANGUAGE", "LC_ALL", "LC_MESSAGES", "LANG"} {
		v := os.Getenv(name)
		if v == "" {
			continue
		}
		for _, loc := range strings.Split(v, ":") {
			if tag := localeTag(loc); tag != "" {
				add(tag)
				if i := strings.IndexByte(tag, '-'); i > 0 {
					add(tag[:i])
				}
			}
		}
		if len(out) > 0 {
			break
		}
	}
	if len(out) == 0 {
		return []string{"en-US", "en"}
	}
	return out
}

// localeTag is POSIX locale loc, such as fr_FR.UTF-8, as a language tag,
// fr-FR; empty for C and POSIX.
func localeTag(loc string) string {
	if i := strings.IndexAny(loc, ".@"); i >= 0 {
		loc = loc[:i]
	}
	if loc == "" || loc == "C" || loc == "POSIX" {
		return ""
	}
	lang, region, _ := strings.Cut(loc, "_")
	for _, r := range lang + region {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return ""
		}
	}
	if region == "" {
		return strings.ToLower(lang)
	}
	return strings.ToLower(lang) + "-" + strings.ToUpper(region)
}

// AcceptLanguage is an Accept-Language header for languages, each after
// the first a tenth less preferred, as Chrome sends it.
func AcceptLanguage(languages []string) string {
	var b strings.Builder
	for i, l := range languages {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(l)
		if i > 0 {
			b.WriteString(";q=0." + strconv.Itoa(max(10-i, 1)))
		}
	}
	return b.String()
}
