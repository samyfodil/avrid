package js

import (
	wjs "github.com/samyfodil/warp/js"

	"github.com/samyfodil/avrid/page"
)

// edited has the prelude make edit op, with data, in editing host n, as
// page.OnEdit has it, reporting whether it changed the content.
func (r *Runtime) edited(n page.Node, op, data string) bool {
	defer r.guard()
	v, err := r.edit.Call(wjs.Value{}, r.val(r.give(n)), r.val(op), r.val(data))
	if err != nil {
		r.report(err)
		return false
	}
	return v.ToBoolean()
}
