package js

import (
	"time"

	wjs "github.com/samyfodil/warp/js"

	"github.com/samyfodil/avrid/page"
)

// formEntriesValue is entries as scripts get them: each [name, value], a
// file of an input [name, input, index], so that its File is the one the
// input's files hold, and an input's lack of files [name].
func (r *Runtime) formEntriesValue(es []page.FormEntry) (wjs.Value, error) {
	vs := make([]wjs.Value, len(es))
	for i, e := range es {
		var err error
		switch {
		case e.File == nil:
			vs[i], err = r.vm.NewArray(r.val(e.Name), r.val(e.Value))
		case e.Control.IsZero():
			data, aerr := r.vm.NewArrayBuffer(e.File.Data)
			if aerr != nil {
				return wjs.Value{}, aerr
			}
			vs[i], err = r.vm.NewArray(r.val(e.Name), r.val(e.File.Name), r.val(e.File.Type), data, r.val(e.File.Modified.UnixMilli()), r.val(e.File.RelativePath))
		default:
			fs, _ := e.Control.Files()
			if e.Control.FormAssociated() {
				fs = e.Control.FaceFiles()
			}
			at := -1
			for k := range fs {
				if &fs[k] == e.File {
					at = k
				}
			}
			if at < 0 {
				vs[i], err = r.vm.NewArray(r.val(e.Name))
			} else {
				vs[i], err = r.vm.NewArray(r.val(e.Name), r.val(r.give(e.Control)), r.val(at))
			}
		}
		if err != nil {
			return wjs.Value{}, err
		}
	}
	return r.vm.NewArray(vs...)
}

// formEntriesOf is the entries of v, as formdata gives them back: each
// [name, value], or a file's [name, file name, type, bytes, modified,
// relative path].
func (r *Runtime) formEntriesOf(v wjs.Value) []page.FormEntry {
	n, err := v.Length()
	if err != nil {
		return nil
	}
	es := make([]page.FormEntry, 0, n)
	for i := range n {
		e, err := v.GetIndex(i)
		if err != nil {
			continue
		}
		at := func(k int64) wjs.Value {
			x, _ := e.GetIndex(k)
			return x
		}
		if l, _ := e.Length(); l < 5 {
			es = append(es, page.FormEntry{Name: at(0).String(), Value: at(1).String()})
			continue
		}
		data, _ := r.vm.Bytes(at(3))
		ms, _ := at(4).ToNumber()
		f := &page.File{Name: at(1).String(), Type: at(2).String(), Data: append([]byte(nil), data...), Modified: time.UnixMilli(int64(ms))}
		if rel := at(5); rel.IsString() {
			f.RelativePath = rel.String()
		}
		es = append(es, page.FormEntry{Name: at(0).String(), Value: f.Name, File: f})
	}
	return es
}

// firedFormData fires the formdata event of form f as it submits, with
// entries es, giving back the entries its listeners leave.
func (r *Runtime) firedFormData(f page.Node, es []page.FormEntry, user bool) []page.FormEntry {
	defer r.guard()
	v, err := r.formEntriesValue(es)
	if err != nil {
		r.report(err)
		return es
	}
	out, err := r.formdata.Call(wjs.Value{}, r.val(r.give(f)), v, r.val(user))
	if err != nil {
		r.report(err)
		return es
	}
	return r.formEntriesOf(out)
}

// strings is the strings of array v, none if it is not one.
func (r *Runtime) strings(v wjs.Value) []string {
	n, err := v.Length()
	if err != nil || v.IsUndefined() || v.IsNull() {
		return nil
	}
	ss := make([]string, n)
	for i := range ss {
		x, err := v.GetIndex(int64(i))
		if err != nil {
			return nil
		}
		ss[i] = x.String()
	}
	return ss
}
