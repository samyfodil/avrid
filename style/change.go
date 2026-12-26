package style

import "github.com/samyfodil/avrid/pagemem"

// Change is how one computed style differs from another: Same, or the
// set of the ways it does.
type Change uint8

const Same Change = 0

const (
	// Moved styles differ in the parameters of 2D transforms, not which
	// of them apply: transform's matrix, translate, rotate and scale.
	Moved Change = 1 << iota
	// Placed styles differ in the position of a single background layer.
	Placed
	// Faded styles differ in opacity, both between 0 and 1.
	Faded
	// Rounded styles differ in their corner radii.
	Rounded
	// Recolored styles differ in their background color, of the same
	// alpha, not 0.
	Recolored
	// Inked styles differ in their color, of the same alpha, not 0.
	Inked
	// Other is any other difference.
	Other
)

// Changed is how style record b, in m, differs from record a.
func Changed(m *pagemem.Memory, a, b pagemem.Ref) Change {
	if a == b {
		return Same
	}
	if a == 0 || b == 0 {
		return Other
	}
	sa, sb := *(*Style)(m.Ptr(a)), *(*Style)(m.Ptr(b))
	xa, xb := sa.Ext, sb.Ext
	sa.Ext, sb.Ext = 0, 0
	ch := Same
	if sa.Opacity != sb.Opacity && sa.Opacity > 0 && sa.Opacity < 1 && sb.Opacity > 0 && sb.Opacity < 1 {
		ch, sa.Opacity = Faded, sb.Opacity
	}
	if sa.Background != sb.Background && sa.Background>>24 == sb.Background>>24 && sa.Background>>24 != 0 {
		ch, sa.Background = ch|Recolored, sb.Background
	}
	if sa.Color != sb.Color && sa.Color>>24 == sb.Color>>24 && sa.Color>>24 != 0 {
		ch, sa.Color = ch|Inked, sb.Color
	}
	if sa.Decos != sb.Decos && recolored(m, sa.Decos, sb.Decos) {
		ch, sa.Decos = ch|Inked, sb.Decos
	}
	if sa != sb {
		return Other
	}
	if xa == xb {
		return ch
	}
	if xa == 0 || xb == 0 {
		return Other
	}
	ea, eb := *(*Ext)(m.Ptr(xa)), *(*Ext)(m.Ptr(xb))
	if ea.BgPos != eb.BgPos || ea.BgPosPct != eb.BgPosPct {
		if ea.BgLists[0] != 0 {
			return Other
		}
		ch |= Placed
		ea.BgPos, ea.BgPosPct = eb.BgPos, eb.BgPosPct
	}
	if ea.Radius != eb.Radius || ea.RadiusPct != eb.RadiusPct {
		ch |= Rounded
		ea.Radius, ea.RadiusPct = eb.Radius, eb.RadiusPct
	}
	if ea == eb {
		return ch
	}
	if ea.Is3D() || eb.Is3D() {
		return Other
	}
	ea.unmove()
	eb.unmove()
	if ea != eb {
		return Other
	}
	return ch | Moved
}

// recolored reports whether decoration lists a and b differ only in their
// colors, of the same alphas, not 0.
func recolored(m *pagemem.Memory, a, b pagemem.Ref) bool {
	da, db := Decorations(m, a), Decorations(m, b)
	if a == 0 || b == 0 || len(da) != len(db) {
		return false
	}
	for i := range da {
		x, y := da[i], db[i]
		if x.Color>>24 != y.Color>>24 || x.Color>>24 == 0 {
			return false
		}
		x.Color = y.Color
		if x != y {
			return false
		}
	}
	return true
}

// unmove clears the parameters of x's 2D transforms.
func (x *Ext) unmove() {
	x.Linear, x.TE, x.TF, x.ListProg, x.TList = [4]float64{}, [3]float32{}, [3]float32{}, [2]ProgTerm{}, 0
	x.Move, x.MovePct, x.MoveProg, x.Rotate, x.Scale = [2]float32{}, [2]float32{}, [2]pagemem.Ref{}, 0, [2]float32{}
}
