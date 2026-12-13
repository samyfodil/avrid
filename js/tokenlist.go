package js

import (
	"slices"
	"strconv"
	"strings"

	"github.com/samyfodil/avrid/page"
	wjs "github.com/samyfodil/warp/js"
)

// tokenIndexed is the indexed properties of a DOMTokenList: the tokens of
// attribute attr of el, each once, in order, as Chrome reads them, with no
// indexed setter.
type tokenIndexed struct {
	r    *Runtime
	el   page.Node
	attr string
}

func (t tokenIndexed) tokens() []string {
	v, _ := t.el.Attr(t.attr)
	var out []string
	for f := range strings.FieldsFuncSeq(v, asciiSpace) {
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

func asciiSpace(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\f' || r == '\r' }

func (t tokenIndexed) token(key wjs.Value) (string, bool) {
	i, ts := index(key), t.tokens()
	if i < 0 || i >= len(ts) {
		return "", false
	}
	return ts[i], true
}

func (t tokenIndexed) Get(_, key wjs.Value) (wjs.Value, bool, error) {
	s, ok := t.token(key)
	if !ok {
		return wjs.Value{}, false, nil
	}
	return t.r.val(s), true, nil
}

// Set refuses a store to any index, silently one past the tokens, as
// formIndexed's does.
func (t tokenIndexed) Set(_, key, _ wjs.Value, _, throw bool) (bool, error) {
	if throw {
		return true, t.r.vm.ThrowTypeError("Failed to set an indexed property [%s] on 'DOMTokenList': Indexed property setter is not supported.", key.String())
	}
	_, ok := t.token(key)
	return !ok, nil
}

func (t tokenIndexed) Query(_, key wjs.Value) (wjs.PropertyFlags, bool, error) {
	_, ok := t.token(key)
	return wjs.Enumerable | wjs.Configurable, ok, nil
}

func (t tokenIndexed) Delete(_, key wjs.Value) (bool, bool, error) {
	_, ok := t.token(key)
	return false, ok, nil
}

func (t tokenIndexed) Define(_, key, _ wjs.Value) (bool, error) {
	return true, t.r.vm.ThrowTypeError("Failed to set an indexed property [%s] on 'DOMTokenList': Index property setter is not supported.", key.String())
}

func (tokenIndexed) Descriptor(_, _ wjs.Value) (wjs.Value, bool, error) {
	return wjs.Value{}, false, nil
}

func (t tokenIndexed) Keys(wjs.Value) ([]wjs.Value, error) {
	ts := t.tokens()
	keys := make([]wjs.Value, len(ts))
	for i := range keys {
		keys[i] = t.r.val(strconv.Itoa(i))
	}
	return keys, nil
}
