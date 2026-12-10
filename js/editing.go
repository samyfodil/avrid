package js

import (
	wjs "github.com/samyfodil/warp/js"

	"github.com/samyfodil/avrid/page"
)

// edited has the prelude of the window whose document holds n make edit
// op, with data, in editing host n, as page.OnEdit has it, reporting
// whether it changed the content.
func (r *Runtime) edited(n page.Node, op, data string) bool {
	defer r.guard()
	fn := r.edit
	if b := r.blankIn(n); b != nil {
		fn = b.edit
	}
	v, err := fn.Call(wjs.Value{}, r.val(r.give(n)), r.val(op), r.val(data))
	if err != nil {
		r.report(err)
		return false
	}
	return v.ToBoolean()
}
