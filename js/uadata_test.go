package js

import (
	"strings"
	"testing"

	"github.com/samyfodil/avrid/page"
)

// TestUserAgentData checks navigator.userAgentData against Chrome 143's: its
// brands, platform and mobility, the high-entropy values asked for, in
// order, toJSON, its argument checks, and that only a secure context has
// it.
func TestUserAgentData(t *testing.T) {
	src := `<script>
const u = navigator.userAgentData;
console.log(isSecureContext, 'userAgentData' in navigator, typeof NavigatorUAData);
if (u) {
	console.log(String(u), JSON.stringify(u.brands), Object.isFrozen(u.brands), Object.isFrozen(u.brands[0]), u.brands === u.brands, u.mobile, u.platform);
	console.log(JSON.stringify(u), Object.keys(u).length, Object.getOwnPropertyDescriptor(Navigator.prototype, 'userAgentData').enumerable);
	u.getHighEntropyValues(['wow64', 'uaFullVersion', 'platformVersion', 'model', 'fullVersionList', 'formFactors', 'bitness', 'architecture', 'foo'])
		.then(v => console.log(JSON.stringify(v)));
	u.getHighEntropyValues([]).then(v => console.log(JSON.stringify(v)));
	u.getHighEntropyValues().catch(e => console.log(e.name + ': ' + e.message));
}
</script>`
	_, version := PlatformVersion()
	brands := `[{"brand":"Google Chrome","version":"143"},{"brand":"Chromium","version":"143"},{"brand":"Not A(Brand","version":"24"}]`
	low := `"brands":` + brands + `,"mobile":false,"platform":"` + UAPlatform() + `"`
	for _, c := range []struct{ url, want string }{
		{"https://x.test/", strings.Join([]string{
			"log: true true function",
			"log: [object NavigatorUAData] " + brands + " true false true false " + UAPlatform(),
			"log: {" + low + "} 0 true",
			`log: {"architecture":"` + Arch() + `","bitness":"` + Bitness() + `",` + `"brands":` + brands + `,"formFactors":["Desktop"],` +
				`"fullVersionList":[{"brand":"Google Chrome","version":"143.0.7499.169"},{"brand":"Chromium","version":"143.0.7499.169"},{"brand":"Not A(Brand","version":"24.0.0.0"}],` +
				`"mobile":false,"model":"","platform":"` + UAPlatform() + `","platformVersion":"` + version + `","uaFullVersion":"143.0.7499.169","wow64":false}`,
			"log: {" + low + "}",
			"log: TypeError: Failed to execute 'getHighEntropyValues' on 'NavigatorUAData': 1 argument required, but only 0 present.",
		}, "|")},
		{"http://127.0.0.1:8000/", ""},
		{"http://x.test/", "log: false false undefined"},
	} {
		l := &logger{t: t}
		r, err := Open([]byte(src), page.Options{Width: 320, Height: 200, BaseURL: c.url}, l.opt())
		if err != nil {
			t.Fatal(err)
		}
		for range 3 {
			r.Advance(0)
		}
		r.Close()
		got := strings.Join(l.out, "|")
		if c.want == "" {
			if !strings.HasPrefix(got, "log: true true function") {
				t.Errorf("%s: %s, want a secure context", c.url, got)
			}
		} else if got != c.want {
			t.Errorf("%s:\n%s\nwant\n%s", c.url, got, c.want)
		}
	}
	// Chrome 143's brands, Edge 133's with Chrome in its place, and the
	// GREASE brand of Chromium 141.
	if got, want := BrandList(brandsOf("143", "143", "")), `"Google Chrome";v="143", "Chromium";v="143", "Not A(Brand";v="24"`; got != want {
		t.Errorf("brands of 143: %s, want %s", got, want)
	}
	if got, want := BrandList(brandsOf("133", "133", ".0.0.0")), `"Not(A:Brand";v="99.0.0.0", "Google Chrome";v="133", "Chromium";v="133"`; got != want {
		t.Errorf("brands of 133: %s, want %s", got, want)
	}
	if got := brandsOf("141", "141", ""); !strings.Contains(BrandList(got), `"Not?A_Brand";v="8"`) {
		t.Errorf("brands of 141: %s, want Not?A_Brand 8 among them", BrandList(got))
	}
}
