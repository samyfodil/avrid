package gpu

import (
	"github.com/gogpu/gputypes"
	"github.com/gogpu/naga/ir"
	"github.com/gogpu/wgpu"
)

// coverageThresholds are the alphas from which alpha to coverage covers
// sample 0, 1, 2 and 3 of a pixel of 4, as SwiftShader's are, the same
// for every pixel.
var coverageThresholds = [4]float32{0.2, 0.4, 0.6, 0.8}

// alphaToCoverage makes fragment module m write a sample mask covering as
// many samples as the alpha of its output 0 reaches coverageThresholds.
// gogpu's Metal backend does not turn on a pipeline's alpha to coverage,
// and others dither it each their own way, so every backend has it done
// here. With perSample, m instead runs for each sample and discards those
// the mask leaves out: Metal and Direct3D 12 take modules through SPIR-V,
// whose sample mask is an array naga's SPIR-V reader keeps one, and no
// shader compiler of theirs takes that. It reports whether m has an output
// 0 to take the alpha from.
func alphaToCoverage(m *ir.Module, perSample bool) bool {
	if len(m.EntryPoints) == 0 {
		return false
	}
	f := &m.EntryPoints[0].Function
	if f.Result == nil || len(f.Body) == 0 {
		return false
	}
	ret, ok := f.Body[len(f.Body)-1].Kind.(ir.StmtReturn)
	if !ok || ret.Value == nil {
		return false
	}
	st, ok := m.Types[f.Result.Type].Inner.(ir.StructType)
	if !ok {
		return false
	}
	comp, ok := f.Expressions[*ret.Value].Kind.(ir.ExprCompose)
	if !ok || len(comp.Components) != len(st.Members) {
		return false
	}
	out := -1
	for i, mem := range st.Members {
		if mem.Binding == nil {
			continue
		}
		if l, ok := (*mem.Binding).(ir.LocationBinding); ok && l.Location == 0 && (l.BlendSrc == nil || *l.BlendSrc == 0) {
			if v, ok := m.Types[mem.Type].Inner.(ir.VectorType); ok && v.Size == ir.Vec4 && v.Scalar.Kind == ir.ScalarFloat {
				out = i
			}
		}
	}
	if out < 0 {
		return false
	}
	u32 := typeHandle(m, ir.ScalarType{Kind: ir.ScalarUint, Width: 4})
	add := func(k ir.ExpressionKind) ir.ExpressionHandle {
		f.Expressions = append(f.Expressions, ir.Expression{Kind: k})
		return ir.ExpressionHandle(len(f.Expressions) - 1)
	}
	var lits [4][2]ir.ExpressionHandle
	for i, t := range coverageThresholds {
		lits[i] = [2]ir.ExpressionHandle{add(ir.Literal{Value: ir.LiteralF32(t)}), add(ir.Literal{Value: ir.LiteralU32(1 << i)})}
	}
	zero, one := add(ir.Literal{Value: ir.LiteralU32(0)}), add(ir.Literal{Value: ir.LiteralU32(1)})
	var sample ir.ExpressionHandle
	if perSample {
		var b ir.Binding = ir.BuiltinBinding{Builtin: ir.BuiltinSampleIndex}
		f.Arguments = append(f.Arguments, ir.FunctionArgument{Name: "gs_sample", Type: u32, Binding: &b})
		sample = add(ir.ExprFunctionArgument{Index: uint32(len(f.Arguments) - 1)})
	}
	start := ir.ExpressionHandle(len(f.Expressions))
	alpha := add(ir.ExprAccessIndex{Base: comp.Components[out], Index: 3})
	mask := zero
	for _, l := range lits {
		bit := add(ir.ExprSelect{Condition: add(ir.ExprBinary{Op: ir.BinaryGreaterEqual, Left: alpha, Right: l[0]}), Accept: l[1], Reject: zero})
		mask = add(ir.ExprBinary{Op: ir.BinaryInclusiveOr, Left: mask, Right: bit})
	}
	body := f.Body[: len(f.Body)-1 : len(f.Body)-1]
	if perSample {
		bit := add(ir.ExprBinary{Op: ir.BinaryAnd, Left: add(ir.ExprBinary{Op: ir.BinaryShiftRight, Left: mask, Right: sample}), Right: one})
		off := add(ir.ExprBinary{Op: ir.BinaryEqual, Left: bit, Right: zero})
		f.Body = append(body,
			ir.Statement{Kind: ir.StmtEmit{Range: ir.Range{Start: start, End: off + 1}}},
			ir.Statement{Kind: ir.StmtIf{Condition: off, Accept: ir.Block{{Kind: ir.StmtKill{}}}}},
			ir.Statement{Kind: ir.StmtReturn{Value: ret.Value}})
		return true
	}
	var b ir.Binding = ir.BuiltinBinding{Builtin: ir.BuiltinSampleMask}
	members := append(append([]ir.StructMember(nil), st.Members...), ir.StructMember{Name: "gs_mask", Type: u32, Binding: &b, Offset: st.Span})
	m.Types = append(m.Types, ir.Type{Inner: ir.StructType{Members: members, Span: st.Span + 4}})
	f.Result = &ir.FunctionResult{Type: ir.TypeHandle(len(m.Types) - 1)}
	v := add(ir.ExprCompose{Type: f.Result.Type, Components: append(append([]ir.ExpressionHandle(nil), comp.Components...), mask)})
	f.Body = append(body,
		ir.Statement{Kind: ir.StmtEmit{Range: ir.Range{Start: start, End: v + 1}}},
		ir.Statement{Kind: ir.StmtReturn{Value: &v}})
	return true
}

// typeHandle is the handle of m's type t, added if m has none.
func typeHandle(m *ir.Module, t ir.TypeInner) ir.TypeHandle {
	for i, have := range m.Types {
		if have.Name == "" && have.Inner == t {
			return ir.TypeHandle(i)
		}
	}
	m.Types = append(m.Types, ir.Type{Inner: t})
	return ir.TypeHandle(len(m.Types) - 1)
}

// coverageModule is l's fragment shader for variant mask with alpha to
// coverage done by alphaToCoverage, or nil where l has no output 0.
func (g *GL) coverageModule(l *linked, mask uint64) (*wgpu.ShaderModule, error) {
	if m, ok := l.a2cMods[mask]; ok {
		return m, nil
	}
	m, _, err := parseStage(l.program, 1, l.bindings, group1(l, mask))
	if err != nil {
		return nil, err
	}
	var mod *wgpu.ShaderModule
	if alphaToCoverage(m, webGLDevice.backend != gputypes.BackendVulkan) {
		if mod, err = g.module(m); err != nil {
			return nil, err
		}
	}
	if l.a2cMods == nil {
		l.a2cMods = map[uint64]*wgpu.ShaderModule{}
	}
	l.a2cMods[mask] = mod
	return mod, nil
}
