package font

import (
	"strings"
	"testing"
)

func TestGraphemes(t *testing.T) {
	// Clusters split by '|'.
	for _, c := range []string{
		"a|b|c",
		"é|x",
		"\U0001f468‍\U0001f469‍\U0001f467|\U0001f600",
		"\U0001f1eb\U0001f1f7|\U0001f1e9\U0001f1ea|\U0001f1e9",
		"1️⃣|#️⃣",
		"\U0001f44d\U0001f3fd|❤️|a",
		"\U0001f3f4\U000e0067\U000e0062\U000e0073\U000e0063\U000e0074\U000e007f|z",
		"\r\n|\n|é",
		"a‍|\U0001f525",
	} {
		s := strings.ReplaceAll(c, "|", "")
		var want []int
		for i, p := range strings.Split(c, "|") {
			if i == 0 {
				want = append(want, len(p))
			} else {
				want = append(want, want[i-1]+len(p))
			}
		}
		var got []int
		for i := 0; i < len(s); {
			i = GraphemeAfter(s, i)
			got = append(got, i)
		}
		if !equalInts(got, want) {
			t.Errorf("%+q: after %v, want %v", c, got, want)
		}
		got = got[:0]
		for i := len(s); i > 0; {
			got = append([]int{i}, got...)
			i = GraphemeBefore(s, i)
		}
		if !equalInts(got, want) {
			t.Errorf("%+q: before %v, want %v", c, got, want)
		}
	}
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestBackspace(t *testing.T) {
	for _, c := range []struct{ s, left string }{
		{"aé", "ae"},
		{"a\U0001f468‍\U0001f469‍\U0001f467", "a"},
		{"a\U0001f1eb\U0001f1f7\U0001f1e9\U0001f1ea", "a\U0001f1eb\U0001f1f7"},
		{"a\U0001f1eb\U0001f1f7\U0001f1e9", "a\U0001f1eb\U0001f1f7"},
		{"a1️⃣", "a"},
		{"a❤️", "a"},
		{"a\U0001f44d\U0001f3fd", "a"},
		{"a\U0001f3f4\U000e0067\U000e0062\U000e0073\U000e0063\U000e0074\U000e007f", "a"},
		{"a\U0001f469\U0001f3fd‍\U0001f4bb", "a"},
		{"x‍", "x"},
	} {
		if got := c.s[:BackspaceBefore(c.s, len(c.s))]; got != c.left {
			t.Errorf("%+q: %+q left, want %+q", c.s, got, c.left)
		}
	}
}
