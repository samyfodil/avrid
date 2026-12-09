package css

import (
	"slices"

	"github.com/samyfodil/avrid/pagemem"
)

// Finish ranks the cascade layers and builds the rule index: rules bucketed
// by their subject compound's id, else a class, else an attribute name,
// else the tag, else each tag of an :is() or :where() listing only tagged
// selectors, else universal. Each bucket lists its rules in source order.
// A sheet given more sources after is indexed again by the next Finish.
func (s *Sheet) Finish() {
	if s.finished {
		return
	}
	s.finished = true
	s.init()
	s.buckets.Free()
	s.lists.Free()
	s.univ.Free()
	// Built, the sheet is read: its vectors give back the room their
	// growth left, as Blink's RuleSet shrinks its vectors to fit.
	s.Rules.Fit()
	s.Decls.Fit()
	s.Sels.Fit()
	s.rankLayers()
	rules := s.Rules.Slice()
	sels := s.Sels.Slice()
	var buf [maxTagAlts]uint32
	entries := 0
	for i := range rules {
		r := &rules[i]
		r.Key, r.Hash = subjectKey(sels, r.Sel)
		if r.Key == KeyUniversal && len(tagAlts(sels, r.Sel, &buf)) > 0 {
			r.Key = keyTags
		}
		entries += len(ruleHashes(sels, r, &buf))
		r.Anc = ancestorHashes(sels, r.Sel)
		if r.Anc[0] != 0 {
			s.AncRules++
		}
		for j := r.Decls; j < r.Decls+r.NDecls; j++ {
			if d := s.Decls.At(int(j)); d.Prop == PropCustom || d.Var != 0 {
				r.Vars = 1
			}
		}
	}
	n := 16
	for n < 2*entries {
		n *= 2
	}
	s.buckets = pagemem.MakeVecAlone[bucket](s.arena, n)
	s.univ = pagemem.NewVec[Entry](s.arena, 16)
	s.univ.GrowAlone()
	for i := range rules {
		r := &rules[i]
		if r.Key == KeyUniversal {
			s.univ.Push(Entry{Rule: uint32(i), Anc: r.Anc})
			continue
		}
		for _, h := range ruleHashes(sels, r, &buf) {
			s.find(r.bucketKey(), h).Count++
		}
	}
	bs := s.buckets.Slice()
	total := uint32(0)
	for i := range bs {
		bs[i].First = total
		total += bs[i].Count
		bs[i].Count = 0
	}
	s.lists = pagemem.MakeVecAlone[Entry](s.arena, int(total))
	lists := s.lists.Slice()
	for i := range rules {
		r := &rules[i]
		if r.Key == KeyUniversal {
			continue
		}
		for _, h := range ruleHashes(sels, r, &buf) {
			b := s.find(r.bucketKey(), h)
			lists[b.First+b.Count] = Entry{Rule: uint32(i), Anc: r.Anc}
			b.Count++
		}
	}
	// Found now, a sheet shared between pages is only read after.
	s.feats()
}

// keyTags marks a rule indexed under each tag of an :is() or :where() in its
// subject compound (see tagAlts).
const keyTags = KeyAttr + 1

func (r *Rule) bucketKey() uint8 {
	if r.Key == keyTags {
		return KeyTag
	}
	return r.Key
}

// ruleHashes lists the names r is indexed under, using buf.
func ruleHashes(sels []Sel, r *Rule, buf *[maxTagAlts]uint32) []uint32 {
	switch r.Key {
	case KeyUniversal:
		return nil
	case keyTags:
		return tagAlts(sels, r.Sel, buf)
	}
	buf[0] = r.Hash
	return buf[:1]
}

// maxTagAlts bounds the tags a rule is indexed under; longer lists stay
// universal.
const maxTagAlts = 8

// tagAlts returns the distinct tags of the first :is() or :where() in the
// subject compound starting at sels[i] whose every item has a type selector
// in its own subject compound. An element has one tag, so it meets a rule
// indexed under each of them in at most one bucket.
func tagAlts(sels []Sel, i uint32, buf *[maxTagAlts]uint32) []uint32 {
	for ; sels[i].Kind != SelEnd && sels[i].Kind != SelComb; i++ {
		s := &sels[i]
		if s.Kind != SelPseudo || (s.Op != PseudoIs && s.Op != PseudoWhere) {
			continue
		}
		if tags := listTags(sels, s.Sub, buf); len(tags) > 0 {
			return tags
		}
	}
	return nil
}

func listTags(sels []Sel, h uint32, buf *[maxTagAlts]uint32) []uint32 {
	tags := buf[:0]
	for k := uint32(1); k <= sels[h].NameLen; k++ {
		t, ok := subjectTag(sels, sels[h+k].Sub)
		if !ok {
			return nil
		}
		if !slices.Contains(tags, t) {
			if len(tags) == len(buf) {
				return nil
			}
			tags = append(tags, t)
		}
	}
	return tags
}

func subjectTag(sels []Sel, i uint32) (uint32, bool) {
	for ; sels[i].Kind != SelEnd && sels[i].Kind != SelComb; i++ {
		if sels[i].Kind == SelType {
			return sels[i].Hash, true
		}
	}
	return 0, false
}

// find returns the bucket for (key, hash), claiming an empty slot if new.
func (s *Sheet) find(key uint8, h uint32) *bucket {
	bs := s.buckets.Slice()
	mask := uint32(len(bs) - 1)
	for i := (h ^ uint32(key)*0x9e3779b9) & mask; ; i = (i + 1) & mask {
		b := &bs[i]
		if b.Key == 0 {
			b.Key, b.Hash = key, h
			return b
		}
		if b.Key == key && b.Hash == h {
			return b
		}
	}
}

// Bucket lists the rules indexed under (key, hash).
func (s *Sheet) Bucket(key uint8, h uint32) []Entry {
	if s.buckets.Len() == 0 {
		return nil
	}
	bs := s.buckets.Slice()
	mask := uint32(len(bs) - 1)
	for i := (h ^ uint32(key)*0x9e3779b9) & mask; ; i = (i + 1) & mask {
		b := &bs[i]
		if b.Key == 0 {
			return nil
		}
		if b.Key == key && b.Hash == h {
			if b.Count == 0 {
				return nil
			}
			return s.lists.Slice()[b.First : b.First+b.Count]
		}
	}
}

// Universal lists the rules not indexed by name.
func (s *Sheet) Universal() []Entry { return s.univ.Slice() }

// RootOnly reports whether rule i's subject compound has :root, which only
// the document element matches.
func (s *Sheet) RootOnly(i int) bool {
	sels := s.Sels.Slice()
	for j := s.Rules.At(i).Sel; sels[j].Kind != SelEnd && sels[j].Kind != SelComb; j++ {
		if sels[j].Kind == SelPseudo && sels[j].Op == PseudoRoot {
			return true
		}
	}
	return false
}

// Entry is a rule in the index, with its ancestor hashes copied from the
// rule so that filtering a bucket reads it in order.
type Entry struct {
	Rule uint32
	Anc  [4]uint32
}

func subjectKey(sels []Sel, i uint32) (uint8, uint32) {
	key, h := uint8(KeyUniversal), uint32(0)
	for ; sels[i].Kind != SelEnd && sels[i].Kind != SelComb; i++ {
		s := &sels[i]
		switch {
		case s.Kind == SelID:
			return KeyID, s.Hash
		case s.Kind == SelClass && key != KeyClass:
			key, h = KeyClass, s.Hash
		case s.Kind == SelAttr && (key == KeyUniversal || key == KeyTag):
			key, h = KeyAttr, s.Hash
		case s.Kind == SelType && key == KeyUniversal:
			key, h = KeyTag, s.Hash
		}
	}
	return key, h
}

// ancestorHashes collects up to four salted hashes of ids, classes and tags
// that the subject's ancestors must carry.
func ancestorHashes(sels []Sel, i uint32) (out [4]uint32) {
	n := 0
	for sels[i].Kind != SelEnd && sels[i].Kind != SelComb {
		i++
	}
	for sels[i].Kind == SelComb && n < len(out) {
		ancestor := sels[i].Op == Child || sels[i].Op == Descendant
		for i++; sels[i].Kind != SelEnd && sels[i].Kind != SelComb; i++ {
			s := &sels[i]
			if !ancestor || n == len(out) {
				continue
			}
			switch s.Kind {
			case SelID:
				out[n] = s.Hash ^ SaltID
				n++
			case SelClass:
				out[n] = s.Hash ^ SaltClass
				n++
			case SelType:
				out[n] = s.Hash ^ SaltTag
				n++
			}
		}
	}
	return out
}

// rankLayers orders layers: a layer's sublayers in order of first
// declaration come before the layer's own rules, and siblings rank in
// order of first declaration. Rules outside any layer rank last, so win.
func (s *Sheet) rankLayers() {
	ls := s.Layers.Slice()
	rank := uint32(1)
	var visit func(p uint32)
	visit = func(p uint32) {
		for i := 1; i < len(ls); i++ {
			if ls[i].Parent == p && i != int(p) {
				visit(uint32(i))
			}
		}
		if p != 0 {
			ls[p].Rank = rank
			rank++
		}
	}
	visit(0)
	ls[0].Rank = rank
}
