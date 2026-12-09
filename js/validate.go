package js

import wjs "github.com/samyfodil/warp/js"

// matchPattern matches value against pattern attribute pattern as Chrome
// does, with the prelude's function: compiled with the v flag, anchored at
// both ends. An invalid pattern matches nothing and is reported invalid.
func (r *Runtime) matchPattern(pattern, value []byte) (match, valid bool) {
	p, err := r.vm.ToValue(string(pattern))
	if err != nil {
		return true, false
	}
	v, err := r.vm.ToValue(string(value))
	if err != nil {
		return true, false
	}
	res, err := r.pattern.Call(wjs.Value{}, p, v)
	if err != nil {
		return true, false
	}
	k, err := res.ToNumber()
	if err != nil || k == 2 {
		return true, false
	}
	return k == 0, true
}
