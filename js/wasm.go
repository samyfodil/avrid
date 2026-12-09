package js

import (
	"context"
	"errors"
	"math"
	"math/big"
	"strconv"
	"strings"

	wjs "github.com/samyfodil/warp/js"
	"github.com/samyfodil/wazy"
	wa "github.com/samyfodil/wazy/api"
	"github.com/samyfodil/wazy/binary"
	"github.com/samyfodil/wazy/experimental"
)

// wasmFeatures are the proposals Chrome's V8 runs that wazy has.
const wasmFeatures = (wa.CoreFeaturesV3 &^ wa.CoreFeatureMemory64) | experimental.CoreFeaturesThreads

// wasmState is a page's WebAssembly engine.
type wasmState struct {
	rt  wazy.Runtime
	ctx context.Context
	seq int
}

func (r *Runtime) wasm() *wasmState {
	if r.wasmEngine == nil {
		ctx := context.Background()
		cfg := wazy.NewRuntimeConfigInterpreter().WithCoreFeatures(wasmFeatures)
		r.wasmEngine = &wasmState{rt: wazy.NewRuntimeWithConfig(ctx, cfg), ctx: ctx}
	}
	return r.wasmEngine
}

func (w *wasmState) name(kind string) string {
	w.seq++
	return kind + "#" + strconv.Itoa(w.seq)
}

// wasmModule is a compiled WebAssembly.Module.
type wasmModule struct {
	compiled wazy.CompiledModule
	decoded  *binary.Module
}

// wasmSource is where an export lives: the instance registered as module,
// its export name.
type wasmSource struct{ module, name string }

type wasmFunc struct {
	fn  wa.Function
	src wasmSource
	sig string
}

type wasmMemory struct {
	mem wa.Memory
	src wasmSource
}

type wasmGlobal struct {
	g   wa.Global
	src wasmSource
	typ wa.ValueType
	mut bool
}

type wasmTable struct {
	t   wa.Table
	src wasmSource
	typ wa.ValueType
}

// wasmThrow carries a JS exception through wasm.
type wasmThrow struct{ err error }

func (t *wasmThrow) Error() string { return t.err.Error() }

const (
	externFunc   = 0
	externTable  = 1
	externMemory = 2
	externGlobal = 3
	externTag    = 4
)

const valueTypeFuncref wa.ValueType = 0x70

func kinds(ts []binary.ValueType) []wa.ValueType {
	out := make([]wa.ValueType, len(ts))
	for i, t := range ts {
		out[i] = t.Kind()
	}
	return out
}

var externNames = [...]string{"function", "table", "memory", "global", "tag"}

func typeChar(t wa.ValueType) byte {
	switch t {
	case wa.ValueTypeI32:
		return 'i'
	case wa.ValueTypeI64:
		return 'I'
	case wa.ValueTypeF32:
		return 'f'
	case wa.ValueTypeF64:
		return 'F'
	case wa.ValueTypeExternref:
		return 'e'
	case valueTypeFuncref:
		return 'r'
	}
	return 'v'
}

func sigOf(ft *binary.FunctionType) string {
	var b strings.Builder
	for _, p := range ft.Params {
		b.WriteByte(typeChar(p.Kind()))
	}
	b.WriteByte(':')
	for _, p := range ft.Results {
		b.WriteByte(typeChar(p.Kind()))
	}
	return b.String()
}

// wasmHost adds the host functions wasm.js's WebAssembly calls.
func (r *Runtime) wasmHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	undef := wjs.Value{}
	null := func() wjs.Value { return r.val(nil) }
	handle := func(d any) (wjs.Value, error) { return r.vm.NewHostObject(null(), d) }
	data := func(c wjs.FunctionCall, i int) any {
		d, _ := r.vm.HostData(c.Argument(i))
		return d
	}
	fail := func(kind string, err error) error {
		var t *wasmThrow
		if errors.As(err, &t) {
			return t.err
		}
		msg := err.Error()
		if i := strings.Index(msg, "wasm error: "); i >= 0 {
			kind, msg = "RuntimeError", msg[i+len("wasm error: "):]
			if j := strings.IndexByte(msg, '\n'); j >= 0 {
				msg = msg[:j]
			}
			if msg == "stack overflow" {
				return r.throw("RangeError", "Maximum call stack size exceeded")
			}
			if m, ok := trapMessages[msg]; ok {
				msg = m
			}
		}
		return r.throw("Error", kind+": "+msg)
	}
	num := func(c wjs.FunctionCall, i int) float64 {
		f, _ := c.Argument(i).ToNumber()
		return f
	}

	set("wasmValidate", func(c wjs.FunctionCall) (wjs.Value, error) {
		b, _ := r.vm.Bytes(c.Argument(0))
		w := r.wasm()
		m, err := w.rt.CompileModule(w.ctx, append([]byte(nil), b...))
		if err != nil {
			return r.val(false), nil
		}
		m.Close(w.ctx)
		return r.val(true), nil
	})
	set("wasmCompile", func(c wjs.FunctionCall) (wjs.Value, error) {
		b, _ := r.vm.Bytes(c.Argument(0))
		b = append([]byte(nil), b...)
		w := r.wasm()
		d, err := binary.Decode(b, wasmFeatures)
		if err != nil {
			return undef, fail("CompileError", err)
		}
		cm, err := w.rt.CompileModule(w.ctx, b)
		if err != nil {
			return undef, fail("CompileError", err)
		}
		m := &wasmModule{compiled: cm, decoded: d}
		h, err := handle(m)
		if err != nil {
			return undef, err
		}
		var imps, exps []wjs.Value
		for _, imp := range d.ImportSection {
			info := ""
			switch imp.Type {
			case externFunc:
				info = sigOf(&d.TypeSection[imp.DescFunc])
			case externGlobal:
				info = string(typeChar(imp.DescGlobal.ValType.Kind()))
				if imp.DescGlobal.Mutable {
					info += "m"
				}
			}
			imps = append(imps, r.val([]string{imp.Module, imp.Name, externNames[imp.Type], info}))
		}
		for _, e := range d.ExportSection {
			exps = append(exps, r.val([]string{e.Name, externNames[e.Type]}))
		}
		a, _ := r.vm.NewArray(imps...)
		x, _ := r.vm.NewArray(exps...)
		return r.vm.NewArray(h, a, x)
	})
	set("wasmCustom", func(c wjs.FunctionCall) (wjs.Value, error) {
		m, _ := data(c, 0).(*wasmModule)
		name := c.Argument(1).String()
		var out []wjs.Value
		for _, s := range m.decoded.CustomSections {
			if s.Name == name {
				b, err := r.vm.NewArrayBuffer(append([]byte(nil), s.Data...))
				if err != nil {
					return undef, err
				}
				out = append(out, b)
			}
		}
		return r.vm.NewArray(out...)
	})
	set("wasmInstantiate", func(c wjs.FunctionCall) (wjs.Value, error) {
		m, _ := data(c, 0).(*wasmModule)
		vals, err := r.vm.Iterate(c.Argument(1))
		if err != nil {
			return undef, err
		}
		inst, err := r.wasmLink(m, vals)
		if err != nil {
			return undef, fail("LinkError", err)
		}
		var exps []wjs.Value
		for _, e := range m.decoded.ExportSection {
			src := wasmSource{inst.Name(), e.Name}
			var d any
			switch e.Type {
			case externFunc:
				f := inst.ExportedFunction(e.Name)
				d = &wasmFunc{fn: f, src: src, sig: funcSig(f.Definition())}
			case externMemory:
				d = &wasmMemory{mem: inst.ExportedMemory(e.Name), src: src}
			case externGlobal:
				gt := exportedGlobalType(m.decoded, e.Index)
				d = &wasmGlobal{g: inst.ExportedGlobal(e.Name), src: src, typ: gt.ValType.Kind(), mut: gt.Mutable}
			case externTable:
				d = &wasmTable{t: inst.ExportedTable(e.Name), src: src, typ: exportedTableType(m.decoded, e.Index)}
			default:
				continue
			}
			h, err := handle(d)
			if err != nil {
				return undef, err
			}
			info := ""
			switch d := d.(type) {
			case *wasmFunc:
				info = d.sig
			case *wasmGlobal:
				info = string(typeChar(d.typ))
				if d.mut {
					info += "m"
				}
			case *wasmTable:
				info = string(typeChar(d.typ))
			}
			key := ""
			if f, ok := d.(*wasmFunc); ok {
				key = funcKey(f.fn)
			}
			exps = append(exps, r.val([]any{e.Name, externNames[e.Type], h, info, e.Index, inst.Name() + "#" + strconv.Itoa(int(e.Index)), key}))
		}
		return r.vm.NewArray(exps...)
	})
	set("wasmCall", func(c wjs.FunctionCall) (wjs.Value, error) {
		f, _ := data(c, 0).(*wasmFunc)
		args, err := r.vm.Iterate(c.Argument(1))
		if err != nil {
			return undef, err
		}
		def := f.fn.Definition()
		params := make([]uint64, len(def.ParamTypes()))
		for i, t := range def.ParamTypes() {
			v := wjs.Value{}
			if i < len(args) {
				v = args[i]
			}
			if params[i], err = r.toWasm(t, v); err != nil {
				return undef, err
			}
		}
		w := r.wasm()
		res, err := f.fn.Call(w.ctx, params...)
		if err != nil {
			return undef, fail("RuntimeError", err)
		}
		out := make([]wjs.Value, len(res))
		for i, t := range def.ResultTypes() {
			if out[i], err = r.fromWasm(t, res[i]); err != nil {
				return undef, err
			}
		}
		return r.vm.NewArray(out...)
	})
	set("wasmMemoryNew", func(c wjs.FunctionCall) (wjs.Value, error) {
		lo, hi, shared := uint64(num(c, 0)), num(c, 1), c.Argument(2).ToBoolean()
		var max *uint64
		if hi >= 0 {
			m := uint64(hi)
			max = &m
		}
		w := r.wasm()
		name := w.name("memory")
		mod, err := w.rt.InstantiateWithConfig(w.ctx, memoryModule(lo, max, shared), wazy.NewModuleConfig().WithName(name).WithStartFunctions())
		if err != nil {
			return undef, r.throw("RangeError", "WebAssembly.Memory(): could not allocate memory")
		}
		return handle(&wasmMemory{mem: mod.ExportedMemory("m"), src: wasmSource{name, "m"}})
	})
	set("wasmMemoryBuffer", func(c wjs.FunctionCall) (wjs.Value, error) {
		m, _ := data(c, 0).(*wasmMemory)
		b, _ := m.mem.Read(0, m.mem.Size())
		return r.vm.NewExternalArrayBuffer(b[:len(b):len(b)])
	})
	set("wasmMemorySize", func(c wjs.FunctionCall) (wjs.Value, error) {
		m, _ := data(c, 0).(*wasmMemory)
		return r.val(m.mem.Size()), nil
	})
	set("wasmMemoryGrow", func(c wjs.FunctionCall) (wjs.Value, error) {
		m, _ := data(c, 0).(*wasmMemory)
		delta := uint32(num(c, 1))
		if max, ok := m.mem.Definition().Max(); ok && uint64(m.mem.Size()/65536)+uint64(delta) > uint64(max) {
			return undef, r.throw("RangeError", "WebAssembly.Memory.grow(): Maximum memory size exceeded")
		}
		prev, ok := m.mem.Grow(delta)
		if !ok {
			return undef, r.throw("RangeError", "WebAssembly.Memory.grow(): Unable to grow instance memory")
		}
		return r.val(prev), nil
	})
	set("wasmDetach", func(c wjs.FunctionCall) (wjs.Value, error) {
		return undef, r.vm.DetachExternalArrayBuffer(c.Argument(0))
	})
	set("wasmGlobalNew", func(c wjs.FunctionCall) (wjs.Value, error) {
		t := charType(c.Argument(0).String()[0])
		mut := c.Argument(1).ToBoolean()
		v, err := r.toWasm(t, c.Argument(2))
		if err != nil {
			return undef, err
		}
		w := r.wasm()
		name := w.name("global")
		bin, err := globalModule(t, mut, v)
		if err != nil {
			return undef, r.throw("TypeError", "WebAssembly.Global(): "+err.Error())
		}
		mod, err := w.rt.InstantiateWithConfig(w.ctx, bin, wazy.NewModuleConfig().WithName(name).WithStartFunctions())
		if err != nil {
			return undef, fail("RuntimeError", err)
		}
		return handle(&wasmGlobal{g: mod.ExportedGlobal("g"), src: wasmSource{name, "g"}, typ: t, mut: mut})
	})
	set("wasmGlobalGet", func(c wjs.FunctionCall) (wjs.Value, error) {
		g, _ := data(c, 0).(*wasmGlobal)
		return r.fromWasm(g.typ, g.g.Get())
	})
	set("wasmGlobalSet", func(c wjs.FunctionCall) (wjs.Value, error) {
		g, _ := data(c, 0).(*wasmGlobal)
		mg, ok := g.g.(wa.MutableGlobal)
		if !ok {
			return undef, r.throw("TypeError", "set WebAssembly.Global.value): Can't set the value of an immutable global.")
		}
		v, err := r.toWasm(g.typ, c.Argument(1))
		if err != nil {
			return undef, err
		}
		mg.Set(v)
		return undef, nil
	})
	set("wasmTableNew", func(c wjs.FunctionCall) (wjs.Value, error) {
		t := charType(c.Argument(0).String()[0])
		lo, hi := uint64(num(c, 1)), num(c, 2)
		var max *uint64
		if hi >= 0 {
			m := uint64(hi)
			max = &m
		}
		w := r.wasm()
		name := w.name("table")
		mod, err := w.rt.InstantiateWithConfig(w.ctx, tableModule(t, lo, max), wazy.NewModuleConfig().WithName(name).WithStartFunctions())
		if err != nil {
			return undef, r.throw("RangeError", "WebAssembly.Table(): could not allocate table")
		}
		return handle(&wasmTable{t: mod.ExportedTable("t"), src: wasmSource{name, "t"}, typ: t})
	})
	set("wasmTableSize", func(c wjs.FunctionCall) (wjs.Value, error) {
		t, _ := data(c, 0).(*wasmTable)
		return r.val(t.t.Size()), nil
	})
	set("wasmTableGrow", func(c wjs.FunctionCall) (wjs.Value, error) {
		t, _ := data(c, 0).(*wasmTable)
		prev, ok := t.t.Grow(uint32(num(c, 1)), 0)
		if !ok {
			return undef, r.throw("RangeError", "WebAssembly.Table.grow(): failed to grow table")
		}
		return r.val(prev), nil
	})
	set("wasmTableGet", func(c wjs.FunctionCall) (wjs.Value, error) {
		t, _ := data(c, 0).(*wasmTable)
		i := uint32(num(c, 1))
		if i >= t.t.Size() {
			return undef, r.throw("RangeError", "WebAssembly.Table.get(): invalid address")
		}
		if t.typ != valueTypeFuncref {
			v, _ := t.t.Get(i)
			return r.fromWasm(t.typ, v)
		}
		f := t.t.Function(i)
		if f == nil {
			return null(), nil
		}
		sig := funcSig(f.Definition())
		h, err := handle(&wasmFunc{fn: f, sig: sig})
		if err != nil {
			return undef, err
		}
		return r.vm.NewArray(h, r.val(sig), r.val(funcKey(f)), r.val(f.Definition().Index()))
	})
	set("wasmTableSet", func(c wjs.FunctionCall) (wjs.Value, error) {
		t, _ := data(c, 0).(*wasmTable)
		i := uint32(num(c, 1))
		if i >= t.t.Size() {
			return undef, r.throw("RangeError", "WebAssembly.Table.set(): invalid address")
		}
		var v uint64
		if t.typ == valueTypeFuncref {
			if !c.Argument(2).IsNull() {
				hd, _ := r.vm.HostData(c.Argument(2))
				f, ok := hd.(*wasmFunc)
				if !ok {
					return undef, r.throw("TypeError", "WebAssembly.Table.set(): Argument 1 is invalid for table: function-typed object must be null (if nullable) or a Wasm function object")
				}
				return undef, r.tableSet(t, i, f)
			}
		} else {
			var err error
			if v, err = r.toWasm(t.typ, c.Argument(2)); err != nil {
				return undef, err
			}
		}
		t.t.Set(i, v)
		return undef, nil
	})
}

// trapMessages are V8's words for the traps wazy names.
var trapMessages = map[string]string{
	"out of bounds memory access":   "memory access out of bounds",
	"invalid table access":          "table index is out of bounds",
	"indirect call type mismatch":   "null function or function signature mismatch",
	"integer divide by zero":        "divide by zero",
	"integer overflow":              "divide result unrepresentable",
	"invalid conversion to integer": "float unrepresentable in integer range",
	"out of bounds array access":    "array element access out of bounds",
	"cast failure":                  "illegal cast",
	"null reference":                "dereferencing a null pointer",
	"unaligned atomic":              "operation does not support unaligned accesses",
}

// funcKey names where a wasm function is defined: the same for the
// function each time a table gives it, though not unique between two
// instances of one module.
func funcKey(f wa.Function) string {
	d := f.Definition()
	return d.ModuleName() + "#" + strconv.FormatUint(uint64(d.Index()), 10)
}

// tableSet stores f at index i of t, which only wasm can do: a glue
// module imports both and runs table.set.
func (r *Runtime) tableSet(t *wasmTable, i uint32, f *wasmFunc) error {
	w := r.wasm()
	def := f.fn.Definition()
	src := f.src
	if src.module == "" {
		name := w.name("host")
		fn := f.fn
		b := w.rt.NewHostModuleBuilder(name)
		b.NewFunctionBuilder().WithGoModuleFunction(wa.GoModuleFunc(func(ctx context.Context, _ wa.Module, stack []uint64) {
			if err := fn.CallWithStack(ctx, stack); err != nil {
				panic(err)
			}
		}), def.ParamTypes(), def.ResultTypes()).Export("f")
		if _, err := b.Instantiate(w.ctx); err != nil {
			return err
		}
		src = wasmSource{name, "f"}
	}
	bin := tableSetModule(src, def.ParamTypes(), def.ResultTypes(), t.src)
	mod, err := w.rt.InstantiateWithConfig(w.ctx, bin, wazy.NewModuleConfig().WithName(w.name("glue")).WithStartFunctions())
	if err != nil {
		return err
	}
	_, err = mod.ExportedFunction("s").Call(w.ctx, uint64(i))
	return err
}

func tableSetModule(f wasmSource, params, results []wa.ValueType, t wasmSource) []byte {
	b := wasmHeader()
	var types wasmBuf
	types.u32(2)
	types.byte(0x60)
	types.u32(uint64(len(params)))
	types = append(types, params...)
	types.u32(uint64(len(results)))
	types = append(types, results...)
	types = append(types, 0x60, 1, wa.ValueTypeI32, 0)
	b.section(1, types)
	var imps wasmBuf
	imps.u32(2)
	imps.name(f.module)
	imps.name(f.name)
	imps.byte(externFunc)
	imps.u32(0)
	imps.name(t.module)
	imps.name(t.name)
	imps.byte(externTable)
	imps.byte(valueTypeFuncref)
	imps.limits(0, nil, false)
	b.section(2, imps)
	b.section(3, wasmBuf{1, 1})
	var exps wasmBuf
	exps.u32(2)
	exps.name("s")
	exps.byte(externFunc)
	exps.u32(1)
	exps.name("f")
	exps.byte(externFunc)
	exps.u32(0)
	b.section(7, exps)
	body := wasmBuf{0, 0x20, 0, 0xd2, 0, 0x26, 0, 0x0b}
	var code wasmBuf
	code.u32(1)
	code.u32(uint64(len(body)))
	code = append(code, body...)
	b.section(10, code)
	return b
}

func charType(c byte) wa.ValueType {
	switch c {
	case 'i':
		return wa.ValueTypeI32
	case 'I':
		return wa.ValueTypeI64
	case 'f':
		return wa.ValueTypeF32
	case 'F':
		return wa.ValueTypeF64
	case 'e':
		return wa.ValueTypeExternref
	case 'r':
		return valueTypeFuncref
	}
	return 0x7b
}

func funcSig(d wa.FunctionDefinition) string {
	var b strings.Builder
	for _, p := range d.ParamTypes() {
		b.WriteByte(typeChar(p))
	}
	b.WriteByte(':')
	for _, p := range d.ResultTypes() {
		b.WriteByte(typeChar(p))
	}
	return b.String()
}

// toWasm is v, already converted by wasm.js to t's JS type, as wasm's.
func (r *Runtime) toWasm(t wa.ValueType, v wjs.Value) (uint64, error) {
	switch t {
	case wa.ValueTypeI32:
		f, err := v.ToNumber()
		return wa.EncodeI32(int32(uint32(int64(f)))), err
	case wa.ValueTypeI64:
		n, ok := new(big.Int).SetString(v.String(), 10)
		if !ok {
			return 0, r.throw("TypeError", "Cannot convert "+v.String()+" to a BigInt")
		}
		return uint64(n.Int64()), nil
	case wa.ValueTypeF32:
		f, err := v.ToNumber()
		return wa.EncodeF32(float32(f)), err
	case wa.ValueTypeF64:
		f, err := v.ToNumber()
		return wa.EncodeF64(f), err
	case wa.ValueTypeExternref, valueTypeFuncref:
		if v.IsNull() || v.IsUndefined() {
			return 0, nil
		}
		return 0, r.throw("TypeError", "type incompatibility when transforming from/to JS")
	}
	return 0, r.throw("TypeError", "type incompatibility when transforming from/to JS")
}

func (r *Runtime) fromWasm(t wa.ValueType, v uint64) (wjs.Value, error) {
	switch t {
	case wa.ValueTypeI32:
		return r.val(float64(int32(v))), nil
	case wa.ValueTypeI64:
		return r.val(strconv.FormatInt(int64(v), 10)), nil
	case wa.ValueTypeF32:
		return r.val(float64(math.Float32frombits(uint32(v)))), nil
	case wa.ValueTypeF64:
		return r.val(math.Float64frombits(v)), nil
	case wa.ValueTypeExternref, valueTypeFuncref:
		return r.val(nil), nil
	}
	return wjs.Value{}, r.throw("TypeError", "type incompatibility when transforming from/to JS")
}

func exportedGlobalType(d *binary.Module, index uint32) binary.GlobalType {
	n := uint32(0)
	for _, imp := range d.ImportSection {
		if imp.Type == externGlobal {
			if n == index {
				return imp.DescGlobal
			}
			n++
		}
	}
	return d.GlobalSection[index-n].Type
}

func exportedTableType(d *binary.Module, index uint32) wa.ValueType {
	n := uint32(0)
	for _, imp := range d.ImportSection {
		if imp.Type == externTable {
			if n == index {
				return imp.DescTable.Type.Kind()
			}
			n++
		}
	}
	return d.TableSection[index-n].Type.Kind()
}

// wasmLink instantiates m with vals, for each of its imports a JS
// function or a handle wasm.js passed.
func (r *Runtime) wasmLink(m *wasmModule, vals []wjs.Value) (wa.Module, error) {
	w := r.wasm()
	d := m.decoded
	type item struct {
		imp  *binary.Import
		ft   *binary.FunctionType
		fn   wjs.Value
		wfn  wa.Function
		src  wasmSource
		host bool
	}
	byNS := map[string][]*item{}
	var order []string
	for i := range d.ImportSection {
		imp := &d.ImportSection[i]
		if i >= len(vals) {
			return nil, errors.New("missing import")
		}
		v := vals[i]
		it := &item{imp: imp}
		hd, _ := r.vm.HostData(v)
		switch imp.Type {
		case externFunc:
			it.ft = &d.TypeSection[imp.DescFunc]
			if f, ok := hd.(*wasmFunc); ok {
				if sigOf(it.ft) != f.sig {
					return nil, errors.New("Import #" + strconv.Itoa(i) + " \"" + imp.Module + "\" \"" + imp.Name + "\": imported function does not match the expected type")
				}
				if f.src.module != "" {
					it.src = f.src
				} else {
					it.wfn, it.host = f.fn, true
				}
			} else {
				it.fn, it.host = v.Keep(), true
			}
		case externMemory:
			mo, ok := hd.(*wasmMemory)
			if !ok {
				return nil, errors.New("memory import must be a WebAssembly.Memory object")
			}
			it.src = mo.src
		case externGlobal:
			g, ok := hd.(*wasmGlobal)
			if !ok {
				return nil, errors.New("global import must be a number, valid Wasm reference, or WebAssembly.Global object")
			}
			it.src = g.src
		case externTable:
			t, ok := hd.(*wasmTable)
			if !ok {
				return nil, errors.New("table import requires a WebAssembly.Table")
			}
			it.src = t.src
		default:
			return nil, errors.New("tag import requires a WebAssembly.Tag")
		}
		if _, seen := byNS[imp.Module]; !seen {
			order = append(order, imp.Module)
		}
		byNS[imp.Module] = append(byNS[imp.Module], it)
	}
	resolved := map[string]wa.Module{}
	for _, ns := range order {
		items := byNS[ns]
		var host []*item
		for _, it := range items {
			if it.host {
				host = append(host, it)
			}
		}
		hostName := ""
		var hostMod wa.Module
		if len(host) > 0 {
			hostName = w.name("host")
			b := w.rt.NewHostModuleBuilder(hostName)
			seen := map[string]bool{}
			for _, it := range host {
				if seen[it.imp.Name] {
					continue
				}
				seen[it.imp.Name] = true
				if it.wfn != nil {
					f := it.wfn
					b.NewFunctionBuilder().WithGoModuleFunction(wa.GoModuleFunc(func(ctx context.Context, _ wa.Module, stack []uint64) {
						if err := f.CallWithStack(ctx, stack); err != nil {
							panic(err)
						}
					}), kinds(it.ft.Params), kinds(it.ft.Results)).Export(it.imp.Name)
					continue
				}
				g, err := r.vm.NewGlobal(it.fn)
				if err != nil {
					return nil, errors.New("function import requires a callable")
				}
				b.NewFunctionBuilder().WithGoModuleFunction(r.wasmImport(g, it.ft), kinds(it.ft.Params), kinds(it.ft.Results)).Export(it.imp.Name)
			}
			mod, err := b.Instantiate(w.ctx)
			if err != nil {
				return nil, err
			}
			hostMod = mod
			if len(host) == len(items) {
				resolved[ns] = hostMod
				continue
			}
		}
		var glue []glueItem
		for _, it := range items {
			src := it.src
			if it.host {
				src = wasmSource{hostName, it.imp.Name}
			}
			glue = append(glue, glueItem{src: src, as: it.imp.Name, imp: it.imp, ft: it.ft})
		}
		bin, err := glueModule(glue)
		if err != nil {
			return nil, err
		}
		mod, err := w.rt.InstantiateWithConfig(w.ctx, bin, wazy.NewModuleConfig().WithName(w.name("glue")).WithStartFunctions())
		if err != nil {
			return nil, err
		}
		resolved[ns] = mod
	}
	ctx := wa.WithImportResolver(w.ctx, func(name string) wa.Module { return resolved[name] })
	return w.rt.InstantiateModule(ctx, m.compiled, wazy.NewModuleConfig().WithName(w.name("instance")))
}

// wasmImport is the host function a JS function g imported as type ft
// is.
func (r *Runtime) wasmImport(g wjs.Global, ft *binary.FunctionType) wa.GoModuleFunction {
	return wa.GoModuleFunc(func(ctx context.Context, _ wa.Module, stack []uint64) {
		fn, ok := g.Value()
		if !ok {
			panic(&wasmThrow{errors.New("import collected")})
		}
		args := make([]wjs.Value, len(ft.Params))
		for i, t := range kinds(ft.Params) {
			v, err := r.fromWasm(t, stack[i])
			if err != nil {
				panic(&wasmThrow{err})
			}
			if t == wa.ValueTypeI64 {
				if v, err = r.bigInt(v.String()); err != nil {
					panic(&wasmThrow{err})
				}
			}
			args[i] = v
		}
		res, err := r.vm.Call(fn, wjs.Value{}, args...)
		if err != nil {
			panic(&wasmThrow{err})
		}
		results := []wjs.Value{res}
		if len(ft.Results) > 1 {
			if results, err = r.vm.Iterate(res); err != nil {
				panic(&wasmThrow{err})
			}
			if len(results) != len(ft.Results) {
				panic(&wasmThrow{r.throw("TypeError", "multi-return length mismatch")})
			}
		}
		for i, t := range kinds(ft.Results) {
			v := results[i]
			if t == wa.ValueTypeI64 {
				if !v.IsBigInt() {
					panic(&wasmThrow{r.throw("TypeError", "Cannot convert "+v.String()+" to a BigInt")})
				}
			}
			n, err := r.toWasm(t, v)
			if err != nil {
				panic(&wasmThrow{err})
			}
			stack[i] = n
		}
	})
}

func (r *Runtime) bigInt(s string) (wjs.Value, error) {
	n, _ := new(big.Int).SetString(s, 10)
	return r.vm.NewBigInt(n)
}

// The wasm encoder, for the modules linking needs.

type wasmBuf []byte

func (b *wasmBuf) byte(x byte) { *b = append(*b, x) }

func (b *wasmBuf) u32(x uint64) {
	for {
		c := byte(x & 0x7f)
		x >>= 7
		if x != 0 {
			c |= 0x80
		}
		*b = append(*b, c)
		if x == 0 {
			return
		}
	}
}

func (b *wasmBuf) s64(x int64) {
	for {
		c := byte(x & 0x7f)
		x >>= 7
		if x == 0 && c&0x40 == 0 || x == -1 && c&0x40 != 0 {
			*b = append(*b, c)
			return
		}
		*b = append(*b, c|0x80)
	}
}

func (b *wasmBuf) name(s string) {
	b.u32(uint64(len(s)))
	*b = append(*b, s...)
}

func (b *wasmBuf) limits(min uint64, max *uint64, shared bool) {
	flag := byte(0)
	if max != nil {
		flag |= 1
	}
	if shared {
		flag |= 2
	}
	b.byte(flag)
	b.u32(min)
	if max != nil {
		b.u32(*max)
	}
}

func (b *wasmBuf) section(id byte, body wasmBuf) {
	b.byte(id)
	b.u32(uint64(len(body)))
	*b = append(*b, body...)
}

func wasmHeader() wasmBuf { return wasmBuf{0, 'a', 's', 'm', 1, 0, 0, 0} }

func memoryModule(min uint64, max *uint64, shared bool) []byte {
	b := wasmHeader()
	var mem wasmBuf
	mem.u32(1)
	mem.limits(min, max, shared)
	b.section(5, mem)
	var exp wasmBuf
	exp.u32(1)
	exp.name("m")
	exp.byte(externMemory)
	exp.u32(0)
	b.section(7, exp)
	return b
}

func tableModule(t wa.ValueType, min uint64, max *uint64) []byte {
	b := wasmHeader()
	var tab wasmBuf
	tab.u32(1)
	tab.byte(t)
	tab.limits(min, max, false)
	b.section(4, tab)
	var exp wasmBuf
	exp.u32(1)
	exp.name("t")
	exp.byte(externTable)
	exp.u32(0)
	b.section(7, exp)
	return b
}

func globalModule(t wa.ValueType, mut bool, v uint64) ([]byte, error) {
	b := wasmHeader()
	var g wasmBuf
	g.u32(1)
	g.byte(t)
	if mut {
		g.byte(1)
	} else {
		g.byte(0)
	}
	switch t {
	case wa.ValueTypeI32:
		g.byte(0x41)
		g.s64(int64(int32(v)))
	case wa.ValueTypeI64:
		g.byte(0x42)
		g.s64(int64(v))
	case wa.ValueTypeF32:
		g.byte(0x43)
		g = append(g, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
	case wa.ValueTypeF64:
		g.byte(0x44)
		for i := range 8 {
			g = append(g, byte(v>>(8*i)))
		}
	case wa.ValueTypeExternref, valueTypeFuncref:
		g.byte(0xd0)
		g.byte(t)
	default:
		return nil, errors.New("unsupported type")
	}
	g.byte(0x0b)
	b.section(6, g)
	var exp wasmBuf
	exp.u32(1)
	exp.name("g")
	exp.byte(externGlobal)
	exp.u32(0)
	b.section(7, exp)
	return b, nil
}

type glueItem struct {
	src wasmSource
	as  string
	imp *binary.Import
	ft  *binary.FunctionType
}

// glueModule imports each item from where it lives and exports it under
// the name the importer asks for.
func glueModule(items []glueItem) ([]byte, error) {
	b := wasmHeader()
	var types wasmBuf
	nt := 0
	for _, it := range items {
		if it.imp.Type == externFunc {
			nt++
		}
	}
	types.u32(uint64(nt))
	for _, it := range items {
		if it.imp.Type != externFunc {
			continue
		}
		types.byte(0x60)
		types.u32(uint64(len(it.ft.Params)))
		types = append(types, kinds(it.ft.Params)...)
		types.u32(uint64(len(it.ft.Results)))
		types = append(types, kinds(it.ft.Results)...)
	}
	b.section(1, types)
	var imps wasmBuf
	imps.u32(uint64(len(items)))
	ti := 0
	for _, it := range items {
		imps.name(it.src.module)
		imps.name(it.src.name)
		imps.byte(byte(it.imp.Type))
		switch it.imp.Type {
		case externFunc:
			imps.u32(uint64(ti))
			ti++
		case externTable:
			t := it.imp.DescTable
			imps.byte(t.Type.Kind())
			var max *uint64
			if t.Max != nil {
				m := uint64(*t.Max)
				max = &m
			}
			imps.limits(uint64(t.Min), max, false)
		case externMemory:
			m := it.imp.DescMem
			var max *uint64
			if m.IsMaxEncoded {
				x := uint64(m.Max)
				max = &x
			}
			imps.limits(uint64(m.Min), max, m.IsShared)
		case externGlobal:
			imps.byte(it.imp.DescGlobal.ValType.Kind())
			if it.imp.DescGlobal.Mutable {
				imps.byte(1)
			} else {
				imps.byte(0)
			}
		default:
			return nil, errors.New("unsupported import")
		}
	}
	b.section(2, imps)
	var exps wasmBuf
	exps.u32(uint64(len(items)))
	idx := [5]uint64{}
	for _, it := range items {
		exps.name(it.as)
		exps.byte(byte(it.imp.Type))
		exps.u32(idx[it.imp.Type])
		idx[it.imp.Type]++
	}
	b.section(7, exps)
	return b, nil
}
