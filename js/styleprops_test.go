package js

import (
	"strings"
	"testing"
)

// TestStyleHasProperty checks which names are in a style declaration and
// a computed style against Chrome: each property in camel case, as
// written, and in the WebkitX form of a webkit-prefixed one, cssFloat and
// float, but no custom property, nor names in other case, nor Safari's
// -webkit-backdrop-filter, which Chrome does not support.
func TestStyleHasProperty(t *testing.T) {
	_, l := open(t, `<div id=d></div><script>
const st = document.getElementById('d').style, cs = getComputedStyle(document.body);
const ks = ['fontVariationSettings', 'font-variation-settings', 'fontSize', 'font-size', 'webkitLineClamp', 'WebkitLineClamp', '-webkit-line-clamp',
	'cssFloat', 'float', 'transform', 'webkitTransform', 'WebkitTransform', 'MozTransform', 'msTransform', 'foo', 'FontSize', 'FONT-SIZE', 'fontsize',
	'--x', 'setProperty', 'cssText', 'length', 'textWrapMode', 'lineClamp', 'backdropFilter', 'webkitBackdropFilter', 'contentVisibility'];
console.log(ks.map(k => k + '=' + (k in st ? 1 : 0) + (k in cs ? 1 : 0)).join(' '), CSS.supports('-webkit-backdrop-filter', 'blur(1px)'));
</script>`)
	const chrome = "log: fontVariationSettings=11 font-variation-settings=11 fontSize=11 font-size=11 webkitLineClamp=11 WebkitLineClamp=11 -webkit-line-clamp=11 " +
		"cssFloat=11 float=11 transform=11 webkitTransform=11 WebkitTransform=11 MozTransform=00 msTransform=00 foo=00 FontSize=00 FONT-SIZE=00 fontsize=00 " +
		"--x=00 setProperty=11 cssText=11 length=11 textWrapMode=11 lineClamp=00 backdropFilter=11 webkitBackdropFilter=00 contentVisibility=11 false"
	if got := strings.Join(l.out, "\n"); got != chrome {
		t.Errorf("got\n%s\nChrome\n%s", got, chrome)
	}
}
