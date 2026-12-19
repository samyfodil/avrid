package gpu

import "github.com/gogpu/naga/ir"

// coerceLayouts makes m's stores, calls and returns of uniform structs
// type-check. naga's GLSL frontend gives a struct in the default uniform
// block a copy of its type laid out as std140, so `S s = uniformS;` stores
// a value of one type in a variable of another: Vulkan draws it, but Metal
// and DX12 refuse the module. Such values are rebuilt member by member as
// the type wanted.
func coerceLayouts(m *ir.Module) {
	for i := range m.Functions {
		coerceFunction(m, &m.Functions[i])
	}
	for i := range m.EntryPoints {
		coerceFunction(m, &m.EntryPoints[i].Function)
	}
}

type coercer struct {
	m *ir.Module
	f *ir.Function
}

func coerceFunction(m *ir.Module, f *ir.Function) {
	c := coercer{m, f}
	f.Body = c.block(f.Body)
}

func (c coercer) block(b ir.Block) ir.Block {
	var out ir.Block
	for _, st := range b {
		start := ir.ExpressionHandle(len(c.f.Expressions))
		switch k := st.Kind.(type) {
		case ir.StmtStore:
			if t, ok := c.typeOf(k.Pointer); ok {
				k.Value = c.coerce(k.Value, t)
			}
			st.Kind = k
		case ir.StmtCall:
			args := append([]ir.ExpressionHandle(nil), k.Arguments...)
			for i, a := range args {
				if int(k.Function) < len(c.m.Functions) && i < len(c.m.Functions[k.Function].Arguments) {
					args[i] = c.coerce(a, c.m.Functions[k.Function].Arguments[i].Type)
				}
			}
			k.Arguments = args
			st.Kind = k
		case ir.StmtReturn:
			if k.Value != nil && c.f.Result != nil {
				v := c.coerce(*k.Value, c.f.Result.Type)
				k.Value = &v
			}
			st.Kind = k
		case ir.StmtBlock:
			k.Block = c.block(k.Block)
			st.Kind = k
		case ir.StmtIf:
			k.Accept, k.Reject = c.block(k.Accept), c.block(k.Reject)
			st.Kind = k
		case ir.StmtLoop:
			k.Body, k.Continuing = c.block(k.Body), c.block(k.Continuing)
			st.Kind = k
		case ir.StmtSwitch:
			cases := append([]ir.SwitchCase(nil), k.Cases...)
			for i := range cases {
				cases[i].Body = c.block(cases[i].Body)
			}
			k.Cases = cases
			st.Kind = k
		}
		switch st.Kind.(type) {
		case ir.StmtBlock, ir.StmtIf, ir.StmtLoop, ir.StmtSwitch:
			out = append(out, st)
			continue
		}
		if end := ir.ExpressionHandle(len(c.f.Expressions)); end > start {
			out = append(out, ir.Statement{Kind: ir.StmtEmit{Range: ir.Range{Start: start, End: end}}})
		}
		out = append(out, st)
	}
	return out
}

// typeOf is the type of the value h is, or points to.
func (c coercer) typeOf(h ir.ExpressionHandle) (ir.TypeHandle, bool) {
	if int(h) >= len(c.f.Expressions) {
		return 0, false
	}
	switch e := c.f.Expressions[h].Kind.(type) {
	case ir.ExprGlobalVariable:
		return c.m.GlobalVariables[e.Variable].Type, true
	case ir.ExprLocalVariable:
		return c.f.LocalVars[e.Variable].Type, true
	case ir.ExprFunctionArgument:
		return c.f.Arguments[e.Index].Type, true
	case ir.ExprLoad:
		return c.typeOf(e.Pointer)
	case ir.ExprCompose:
		return e.Type, true
	case ir.ExprAccessIndex:
		t, ok := c.typeOf(e.Base)
		if !ok {
			return 0, false
		}
		switch in := c.m.Types[t].Inner.(type) {
		case ir.StructType:
			if int(e.Index) < len(in.Members) {
				return in.Members[e.Index].Type, true
			}
		case ir.ArrayType:
			return in.Base, true
		}
	case ir.ExprAccess:
		t, ok := c.typeOf(e.Base)
		if !ok {
			return 0, false
		}
		if in, ok := c.m.Types[t].Inner.(ir.ArrayType); ok {
			return in.Base, true
		}
	}
	return 0, false
}

// compatible is whether a value of type have can be rebuilt as one of
// want: the same struct, or array of them, laid out another way.
func (c coercer) compatible(have, want ir.TypeHandle) bool {
	if have == want {
		return true
	}
	switch h := c.m.Types[have].Inner.(type) {
	case ir.StructType:
		w, ok := c.m.Types[want].Inner.(ir.StructType)
		if !ok || c.m.Types[have].Name != c.m.Types[want].Name || len(h.Members) != len(w.Members) {
			return false
		}
		for i := range h.Members {
			if !c.compatible(h.Members[i].Type, w.Members[i].Type) {
				return false
			}
		}
		return true
	case ir.ArrayType:
		w, ok := c.m.Types[want].Inner.(ir.ArrayType)
		return ok && h.Size.Constant != nil && w.Size.Constant != nil && *h.Size.Constant == *w.Size.Constant &&
			c.compatible(h.Base, w.Base)
	}
	return false
}

// coerce is v as a value of type want.
func (c coercer) coerce(v ir.ExpressionHandle, want ir.TypeHandle) ir.ExpressionHandle {
	have, ok := c.typeOf(v)
	if !ok || have == want || !c.compatible(have, want) {
		return v
	}
	return c.rebuild(v, have, want)
}

func (c coercer) rebuild(v ir.ExpressionHandle, have, want ir.TypeHandle) ir.ExpressionHandle {
	if have == want {
		return v
	}
	add := func(k ir.ExpressionKind) ir.ExpressionHandle {
		c.f.Expressions = append(c.f.Expressions, ir.Expression{Kind: k})
		return ir.ExpressionHandle(len(c.f.Expressions) - 1)
	}
	var parts []ir.ExpressionHandle
	switch h := c.m.Types[have].Inner.(type) {
	case ir.StructType:
		w := c.m.Types[want].Inner.(ir.StructType)
		for i := range h.Members {
			parts = append(parts, c.rebuild(add(ir.ExprAccessIndex{Base: v, Index: uint32(i)}), h.Members[i].Type, w.Members[i].Type))
		}
	case ir.ArrayType:
		w := c.m.Types[want].Inner.(ir.ArrayType)
		for i := range *h.Size.Constant {
			parts = append(parts, c.rebuild(add(ir.ExprAccessIndex{Base: v, Index: i}), h.Base, w.Base))
		}
	}
	return add(ir.ExprCompose{Type: want, Components: parts})
}
