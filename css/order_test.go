package css

import "testing"

// TestUnordered checks which added sources may come before those a sheet
// had: none naming a cascade layer, nor a font family, keyframes, custom
// property or counter style named before.
func TestUnordered(t *testing.T) {
	const had = `@font-face{font-family:"Roboto";src:url(r.woff)} @keyframes spin{to{opacity:0}}
@property --w{syntax:"*";inherits:false} @counter-style dots{system:cyclic;symbols:"."} p{color:red}`
	for _, c := range []struct {
		src  string
		want bool
	}{
		{`p{color:blue} .x{width:1px}`, true},
		{`@font-face{font-family:Sans;src:url(s.woff)} @keyframes fade{to{opacity:1}}`, true},
		{`@property --h{syntax:"*";inherits:false} @counter-style bars{system:cyclic;symbols:"|"}`, true},
		{`@font-face{font-family:roboto;src:url(r2.woff)}`, false},
		{`@keyframes spin{to{opacity:1}}`, false},
		{`@property --w{syntax:"*";inherits:true}`, false},
		{`@counter-style dots{system:cyclic;symbols:"o"}`, false},
		{`@layer a{p{color:blue}}`, false},
		{`@layer a;`, false},
		{`@import url(x.css) layer(b);`, false},
	} {
		a := newArena(t)
		s := NewSheet(a, Media{Width: 800, Height: 600}, testProps)
		s.Add([]byte(had), "")
		s.Finish()
		shape := s.Shape()
		s.Add([]byte(c.src), "")
		if got := s.Unordered(shape); got != c.want {
			t.Errorf("%s: Unordered %v, want %v", c.src, got, c.want)
		}
	}
}

// TestTypeReach checks that a change to an element's type reaches its own
// state pseudo-classes, and every element only when a sheet reads which
// button is its form's default.
func TestTypeReach(t *testing.T) {
	for _, c := range []struct {
		src        string
		attr, kids Reach
	}{
		{`p{color:red} [type=x]{color:blue}`, ReachSelf, 0},
		{`input:checked{color:red}`, ReachSelf, 0},
		{`form :checked + span{color:red}`, ReachSelf | ReachSiblings, ReachSelf},
		{`button:default{color:red}`, ReachSelf | ReachAll, ReachAll},
	} {
		s := NewSheet(newArena(t), Media{Width: 800, Height: 600}, testProps)
		s.Add([]byte(c.src), "")
		s.Finish()
		kids, _ := s.ChildrenReach()
		if r := s.AttrReach([]byte("type")); r != c.attr || kids != c.kids {
			t.Errorf("%s: type reach %b, children reach %b; want %b, %b", c.src, r, kids, c.attr, c.kids)
		}
	}
}
