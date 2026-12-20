package dom

// Edits counts the changes made to the main document's nodes, those in
// its tree and those outside any, and to their attributes and text, as
// Blink's Document::DomTreeVersion does: an XPath iterator is invalid
// once it moved. Changes to nodes of other documents, styling's own and
// those made quietly count none.
func (d *Document) Edits() uint64 { return d.edits }

// Quiet stops on, and resumes on false, counting edits, for a change
// Blink makes without one, as CSSOM's to a style attribute. Quiets nest.
func (d *Document) Quiet(on bool) {
	if on {
		d.quiet++
	} else {
		d.quiet--
	}
}

// Edited counts an edit of node n, one of the main document's unless
// its tree is another document's, as setting an attribute to the value
// it has is in Blink.
func (d *Document) Edited(n Ref) {
	if d.quiet != 0 {
		return
	}
	r := n
	for r != 0 && r != d.Root {
		p := d.Parent(r)
		if p == 0 {
			break
		}
		r = p
	}
	if r != 0 && r != d.Root && d.Kind(r) == KindDocument {
		return
	}
	d.edits++
}
