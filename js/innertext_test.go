package js

import (
	"strings"
	"testing"
)

// TestInnerTextSetter checks what setting innerText puts in an element
// against Chrome: its lines as text nodes with a br between each two,
// whichever line breaks split them, and nothing for null; and that a
// detached element's innerText is its textContent.
func TestInnerTextSetter(t *testing.T) {
	_, l := open(t, `<body><script>
const d = document.createElement('div'), o = [];
document.body.append(d);
d.innerText = 'a\n\nb\r\nc\rd'; o.push(d.innerHTML, d.childNodes.length);
d.innerText = null; o.push(JSON.stringify(d.innerHTML));
d.innerText = '\n'; o.push(d.innerHTML);
d.innerText = 'x  y'; o.push(d.innerHTML, d.innerText, d.outerText === d.innerText);
d.remove(); o.push(JSON.stringify(d.innerText));
console.log(o.join(' | '));
</script>`)
	const chrome = `log: a<br><br>b<br>c<br>d | 8 | "" | <br> | x  y | x y | true | "x  y"`
	if got := strings.Join(l.out, "\n"); got != chrome {
		t.Errorf("got\n%s\nChrome\n%s", got, chrome)
	}
}
