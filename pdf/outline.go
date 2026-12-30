package pdf

import "math"

// A Bookmark is an item of a document's outline (§12.3.3): its title,
// where it goes as a Link does (Page -1 for nowhere; X and Y only for an
// XYZ destination, which Chrome's viewer alone scrolls to a point of),
// the zoom an XYZ destination gives (NaN for none), and the items under
// it.
type Bookmark struct {
	Title    string
	Page     int
	X, Y     float64
	Zoom     float64
	Children []Bookmark
}

// maxBookmarks bounds the items an outline gives, and maxOutlineDepth
// how deep they nest.
const (
	maxBookmarks    = 1 << 14
	maxOutlineDepth = 32
)

// Outline is the document's outline, as PDFium's FPDFBookmark functions
// give it to Chrome's viewer (PDFiumEngine::GetBookmarks): each item's
// title and destination, its own or its GoTo action's.
func (d *Document) Outline() (out []Bookmark) {
	defer func() {
		if recover() != nil {
			out = nil
		}
	}()
	root, _ := d.resolve(d.catalog()["Outlines"]).(Dict)
	if root == nil {
		return nil
	}
	n := 0
	seen := map[Ref]bool{}
	var walk func(first Object, depth int) []Bookmark
	walk = func(first Object, depth int) []Bookmark {
		var items []Bookmark
		for o := first; o != nil && n < maxBookmarks && depth < maxOutlineDepth; {
			r, ok := o.(Ref)
			if ok {
				if seen[r] {
					break
				}
				seen[r] = true
			}
			it, _ := d.resolve(o).(Dict)
			if it == nil {
				break
			}
			n++
			title, _ := d.resolve(it["Title"]).(String)
			b := Bookmark{Title: TextString(title), Page: -1, X: math.NaN(), Y: math.NaN(), Zoom: math.NaN()}
			dest := it["Dest"]
			if dest == nil {
				if a, _ := d.resolve(it["A"]).(Dict); a != nil {
					if s, _ := d.resolve(a["S"]).(Name); s == "GoTo" {
						dest = a["D"]
					}
				}
			}
			if dest != nil {
				x, y := math.NaN(), math.NaN()
				b.Page, x, y = d.destination(dest, 0)
				if arr := d.destArray(dest, 0); len(arr) > 1 {
					if kind, _ := d.resolve(arr[1]).(Name); kind == "XYZ" {
						b.X, b.Y = x, y
						if len(arr) > 4 {
							if z, ok := num(d.resolve(arr[4])); ok && z > 0 {
								b.Zoom = z
							}
						}
					}
				}
			}
			b.Children = walk(it["First"], depth+1)
			items = append(items, b)
			o = it["Next"]
		}
		return items
	}
	return walk(root["First"], 0)
}

// destArray is the explicit destination o is, or names.
func (d *Document) destArray(o Object, depth int) Array {
	if depth > 8 {
		return nil
	}
	switch v := d.resolve(o).(type) {
	case Name:
		if dests, ok := d.resolve(d.catalog()["Dests"]).(Dict); ok {
			if t, ok := dests[v]; ok {
				return d.destArray(t, depth+1)
			}
		}
		return d.destArray(d.named(string(v)), depth+1)
	case String:
		return d.destArray(d.named(string(v)), depth+1)
	case Dict:
		return d.destArray(v["D"], depth+1)
	case Array:
		return v
	}
	return nil
}
