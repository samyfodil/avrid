package style

import (
	"unsafe"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/pagemem"
)

// TrackKind is the kind of a grid track's minimum or maximum sizing
// function.
type TrackKind uint8

const (
	TrackLength     TrackKind = iota // px plus a percentage of the grid's content box
	TrackAuto                        // auto
	TrackMinContent                  // min-content
	TrackMaxContent                  // max-content
	TrackFr                          // a flexible length, the factor in px (maximum only)
	TrackFit                         // fit-content() of the length (maximum only)
)

// GridTrack is a grid track's size: its minimum and maximum sizing
// functions, each a kind with px and percentage parts.
type GridTrack struct {
	MinPx, MinPct, MaxPx, MaxPct float32
	MinKind, MaxKind             TrackKind
	// Cont marks a track after the first of a repeat() of a count,
	// which Blink sizes with it as one set.
	Cont bool
	_    uint8
}

// GridName names line Line of a track list (0 is the first): Hash is the
// name's GridHash, and the name is Len bytes at Off in the list's Text.
type GridName struct {
	Line, Hash uint32
	Off, Len   uint16
}

// Grid track lists are in page memory: a gridListHead, the tracks, the
// line names, then their text. Rep is the first track of the
// auto-repeated ones, RepN of them (0: no auto repeat); names after it
// are of unexpanded lines. Sub is set for subgrid.
type gridListHead struct {
	N, Rep, RepN, Fit, Names, Sub, Text uint32
}

// GridList is a track list read from page memory.
type GridList struct {
	Tracks    []GridTrack
	Names     []GridName
	Text      []byte
	Rep, RepN int  // the auto-repeated tracks, RepN of them from Rep
	Fit       bool // auto-fit rather than auto-fill
	Subgrid   bool // subgrid, whose line name list is Names
}

// Name is the text of line name nm.
func (l *GridList) Name(nm GridName) []byte { return l.Text[nm.Off : nm.Off+nm.Len] }

// GridTracks reads the track list at ref (0: none).
func GridTracks(m *pagemem.Memory, ref pagemem.Ref) GridList {
	if ref == 0 {
		return GridList{}
	}
	h := (*gridListHead)(m.Ptr(ref))
	at := ref + pagemem.Ref(unsafe.Sizeof(gridListHead{}))
	tracks := unsafe.Slice((*GridTrack)(m.Ptr(at)), h.N)
	at += pagemem.Ref(h.N) * pagemem.Ref(unsafe.Sizeof(GridTrack{}))
	names := unsafe.Slice((*GridName)(m.Ptr(at)), h.Names)
	at += pagemem.Ref(h.Names) * pagemem.Ref(unsafe.Sizeof(GridName{}))
	return GridList{Tracks: tracks, Names: names, Text: m.Slice(at, h.Text),
		Rep: int(h.Rep), RepN: int(h.RepN), Fit: h.Fit != 0, Subgrid: h.Sub != 0}
}

// GridArea is a named area of grid-template-areas: lines C0 to C1 and R0 to
// R1, numbered from 1.
type GridArea struct {
	Hash           uint32
	C0, C1, R0, R1 int32
}

// GridAreas reads grid-template-areas at ref: its rows and columns and its
// named areas.
func GridAreas(m *pagemem.Memory, ref pagemem.Ref) (rows, cols int, areas []GridArea) {
	if ref == 0 {
		return 0, 0, nil
	}
	n := m.U32(ref + 8)
	return int(m.U32(ref)), int(m.U32(ref + 4)), unsafe.Slice((*GridArea)(m.Ptr(ref+16)), n)
}

// GridAreasText is grid-template-areas at ref as Chrome serializes it: each
// row a quoted string of its cells' names, a period for each unnamed one.
func GridAreasText(m *pagemem.Memory, ref pagemem.Ref) []byte {
	if ref == 0 {
		return nil
	}
	return Text(m, m.U32(ref+12))
}

// GridLine is one of grid-column-start, -end, grid-row-start and -end.
type GridLine struct {
	N    int32  // the line number, counting back from the end if negative, or the span
	Name uint32 // the GridHash of a name, 0 if none
	// Text is the name (see Text), and Num set if N was given with it.
	Text pagemem.Ref
	Kind GridLineKind
	Num  bool
	_    [2]uint8
}

// GridLineKind says how a GridLine places an item.
type GridLineKind uint8

const (
	GridAuto GridLineKind = iota
	GridAt                // the Nth line, or the Nth line named Name
	GridSpan              // span N lines, or to the Nth line named Name
)

// grid-auto-flow bits.
const (
	GridFlowColumn = 1 << iota
	GridFlowDense
)

// MaxGridTracks bounds the tracks in each axis of a grid and the line
// numbers items name.
const MaxGridTracks = 1000

// GridHash is the hash names of grid lines and areas are compared by.
func GridHash(b []byte) uint32 { return GridHashMore(2166136261, b) }

// GridHashMore continues hash h with b, so the hash of "a-start" is
// GridHashMore(GridHash("a"), "-start").
func GridHashMore(h uint32, b []byte) uint32 {
	for _, c := range b {
		h = (h ^ uint32(c)) * 16777619
	}
	return h
}

// gridIdent reads a <custom-ident> usable as a grid line name.
func gridIdent(r *reader) ([]byte, bool) {
	save := r.i
	w, ok := r.ident()
	if !ok {
		return nil, false
	}
	for _, k := range [...]string{"span", "auto", "inherit", "initial", "unset", "default", "revert", "revert-layer"} {
		if equalFold(w, k) {
			r.i = save
			return nil, false
		}
	}
	return w, true
}

// gridBuilder collects a track list before it is stored.
type gridBuilder struct {
	tracks    [256]GridTrack
	names     [64]GridName
	text      [1024]byte
	nText     int
	n, nNames int
	rep, repN int
	fit       bool
	sub       bool
}

// lineNames reads a [name ...] block, if next, naming line b.n.
func (b *gridBuilder) lineNames(r *reader) bool {
	t := r.peek()
	if t == nil || t.Kind != css.LBracket {
		return true
	}
	end := matching(r.t, r.i)
	if end >= len(r.t) || r.t[end].Kind != css.RBracket {
		return false
	}
	in := reader{mem: r.mem, t: r.t[r.i+1 : end]}
	r.i = end + 1
	for !in.done() {
		w, ok := gridIdent(&in)
		if !ok {
			return false
		}
		if b.nNames < len(b.names) && b.nText+len(w) <= len(b.text) {
			b.names[b.nNames] = GridName{Line: uint32(b.n), Hash: GridHash(w), Off: uint16(b.nText), Len: uint16(len(w))}
			b.nNames++
			b.nText += copy(b.text[b.nText:], w)
		}
	}
	return true
}

func (b *gridBuilder) push(t GridTrack) {
	if b.n < len(b.tracks) {
		b.tracks[b.n] = t
		b.n++
	}
}

// trackList reads a track list: line names, track sizes and repeat()s,
// with at most one auto repeat if auto allows it.
func (a *applier) trackList(r *reader, b *gridBuilder, auto bool) bool {
	l := a.lengths(a.emSize())
	b.rep = -1
	any := false
	for {
		if !b.lineNames(r) {
			return false
		}
		if r.done() || r.peek().Kind == css.Delim {
			break
		}
		if t := r.peek(); t.Kind == css.Function && equalFold(r.text(t), "repeat") {
			_, args, _ := r.function()
			if !a.repeat(&args, b, auto, &l) {
				return false
			}
			any = true
			continue
		}
		t, ok := trackSize(r, &l)
		if !ok {
			return false
		}
		b.push(t)
		any = true
	}
	if b.rep < 0 {
		b.rep = b.n
	}
	return any
}

// repeat reads the arguments of repeat() into b.
func (a *applier) repeat(r *reader, b *gridBuilder, auto bool, l *lengths) bool {
	count, fill, fit := 0, false, false
	v, calc, isInt := l.integer(r)
	switch {
	case isInt:
		if v < 1 && !calc {
			return false
		}
		count = int(max(1, min(v, MaxGridTracks)))
	case auto && b.rep < 0 && r.keyword("auto-fill"):
		fill = true
	case auto && b.rep < 0 && r.keyword("auto-fit"):
		fill, fit = true, true
	default:
		return false
	}
	if !r.comma() {
		return false
	}
	start, startNames := b.n, b.nNames
	for {
		if !b.lineNames(r) {
			return false
		}
		if r.done() {
			break
		}
		t, ok := trackSize(r, l)
		if !ok || fill && !fixedTrack(t) {
			return false
		}
		b.push(t)
	}
	n := b.n - start
	if n == 0 {
		return false
	}
	if fill {
		b.rep, b.repN, b.fit = start, n, fit
		return true
	}
	// A name after the last track of one repetition names the first line
	// of the next, merging with its names.
	names := b.nNames - startNames
	for k := 1; k < count && b.n+n <= len(b.tracks); k++ {
		copy(b.tracks[b.n:], b.tracks[start:start+n])
		for j := range names {
			if b.nNames < len(b.names) {
				nm := b.names[startNames+j]
				nm.Line += uint32(k * n)
				b.names[b.nNames] = nm
				b.nNames++
			}
		}
		b.n += n
	}
	for i := start + 1; i < b.n; i++ {
		b.tracks[i].Cont = true
	}
	return true
}

// fixedTrack reports whether t is a <fixed-size>: a length as one of its
// sizing functions.
func fixedTrack(t GridTrack) bool {
	return t.MinKind == TrackLength || t.MaxKind == TrackLength
}

// trackSize reads a <track-size>.
func trackSize(r *reader, l *lengths) (GridTrack, bool) {
	if t := r.peek(); t != nil && t.Kind == css.Function {
		switch name := r.text(t); {
		case equalFold(name, "minmax"):
			_, args, _ := r.function()
			mn, ok := breadth(&args, l)
			if !ok || mn.MaxKind == TrackFr || !args.comma() {
				return GridTrack{}, false
			}
			mx, ok := breadth(&args, l)
			if !ok || !args.done() {
				return GridTrack{}, false
			}
			return GridTrack{MinPx: mn.MaxPx, MinPct: mn.MaxPct, MinKind: mn.MaxKind,
				MaxPx: mx.MaxPx, MaxPct: mx.MaxPct, MaxKind: mx.MaxKind}, true
		case equalFold(name, "fit-content"):
			save := r.i
			_, args, _ := r.function()
			v, ok := l.lengthPct(&args, false)
			if !ok || !args.done() || v.px < 0 || v.pct < 0 {
				r.i = save
				return GridTrack{}, false
			}
			return GridTrack{MinKind: TrackAuto, MaxKind: TrackFit, MaxPx: v.px, MaxPct: v.pct}, true
		}
	}
	b, ok := breadth(r, l)
	if !ok {
		return GridTrack{}, false
	}
	b.MinKind, b.MinPx, b.MinPct = b.MaxKind, b.MaxPx, b.MaxPct
	if b.MaxKind == TrackFr {
		b.MinKind, b.MinPx = TrackAuto, 0
	}
	return b, true
}

// breadth reads a <track-breadth> into the maximum of a GridTrack.
func breadth(r *reader, l *lengths) (GridTrack, bool) {
	t := r.peek()
	if t == nil {
		return GridTrack{}, false
	}
	switch {
	case t.Kind == css.Dimension && equalFold(r.text(t), "fr"):
		if t.Num < 0 {
			return GridTrack{}, false
		}
		r.i++
		return GridTrack{MaxKind: TrackFr, MaxPx: float32(min(t.Num, 1e6))}, true
	case r.keyword("auto"):
		return GridTrack{MaxKind: TrackAuto}, true
	case r.keyword("min-content"):
		return GridTrack{MaxKind: TrackMinContent}, true
	case r.keyword("max-content"):
		return GridTrack{MaxKind: TrackMaxContent}, true
	}
	v, ok := l.lengthPct(r, false)
	if !ok || v.px < 0 && !v.has || v.pct < 0 {
		return GridTrack{}, false
	}
	return GridTrack{MaxKind: TrackLength, MaxPx: v.px, MaxPct: v.pct}, true
}

// storeTracks puts b in page memory.
func (a *applier) storeTracks(b *gridBuilder) pagemem.Ref {
	if a.arena == nil {
		return 0
	}
	hs := uint32(unsafe.Sizeof(gridListHead{}))
	ts := uint32(unsafe.Sizeof(GridTrack{}))
	ns := uint32(unsafe.Sizeof(GridName{}))
	size := hs + uint32(b.n)*ts + uint32(b.nNames)*ns + uint32(b.nText)
	ref := a.alloc(size)
	m := a.arena.Memory()
	fit, sub := uint32(0), uint32(0)
	if b.fit {
		fit = 1
	}
	if b.sub {
		sub = 1
	}
	*(*gridListHead)(m.Ptr(ref)) = gridListHead{N: uint32(b.n), Rep: uint32(b.rep), RepN: uint32(b.repN), Fit: fit, Names: uint32(b.nNames), Sub: sub,
		Text: uint32(b.nText)}
	copy(unsafe.Slice((*GridTrack)(m.Ptr(ref+hs)), b.n), b.tracks[:b.n])
	copy(unsafe.Slice((*GridName)(m.Ptr(ref+hs+uint32(b.n)*ts)), b.nNames), b.names[:b.nNames])
	copy(m.Slice(ref+hs+uint32(b.n)*ts+uint32(b.nNames)*ns, uint32(b.nText)), b.text[:b.nText])
	return a.kept(ref, size)
}

// gridTemplate reads grid-template-columns or -rows: none or a track
// list.
func (a *applier) gridTemplate(r *reader) (pagemem.Ref, bool) {
	if r.keyword("none") {
		return 0, r.done()
	}
	var b gridBuilder
	if !a.templateList(r, &b) || !r.done() {
		return 0, false
	}
	return a.storeTracks(&b), true
}

// templateList reads a track list or subgrid and its line name list.
func (a *applier) templateList(r *reader, b *gridBuilder) bool {
	if r.keyword("subgrid") {
		return b.subgrid(r)
	}
	return a.trackList(r, b, true)
}

// subgrid reads the line name list after subgrid: [names] blocks, each
// naming the next line, and repeat()s of them.
func (b *gridBuilder) subgrid(r *reader) bool {
	b.rep = 0
	for !r.done() && r.peek().Kind != css.Delim {
		if t := r.peek(); t.Kind == css.Function && equalFold(r.text(t), "repeat") {
			_, args, _ := r.function()
			count := 1
			switch t := args.peek(); {
			case t == nil:
				return false
			case t.Kind == css.Number && t.Flag&css.FlagInteger != 0 && t.Num >= 1:
				count = int(min(t.Num, MaxGridTracks))
				args.i++
			case args.keyword("auto-fill"):
			default:
				return false
			}
			if !args.comma() {
				return false
			}
			start := args.i
			for range count {
				args.i = start
				if args.done() {
					return false
				}
				for !args.done() {
					if t := args.peek(); t.Kind != css.LBracket || !b.lineNames(&args) {
						return false
					}
					b.n++
				}
				if b.n > MaxGridTracks {
					return false
				}
			}
			continue
		}
		if t := r.peek(); t.Kind != css.LBracket || !b.lineNames(r) {
			return false
		}
		b.n++
	}
	b.sub, b.n = true, 0
	return true
}

// gridAutoTracks reads grid-auto-columns or -rows: track sizes.
func (a *applier) gridAutoTracks(r *reader) (pagemem.Ref, bool) {
	l := a.lengths(a.emSize())
	var b gridBuilder
	for !r.done() {
		t, ok := trackSize(r, &l)
		if !ok {
			return 0, false
		}
		b.push(t)
	}
	if b.n == 1 && b.tracks[0] == (GridTrack{MinKind: TrackAuto, MaxKind: TrackAuto}) {
		return 0, true
	}
	b.rep = b.n
	return a.storeTracks(&b), true
}

// gridAutoFlow reads grid-auto-flow.
func gridAutoFlow(r *reader) (uint8, bool) {
	var flow uint8
	axis, dense := false, false
	for !r.done() {
		switch {
		case !axis && r.keyword("row"):
			axis = true
		case !axis && r.keyword("column"):
			axis, flow = true, flow|GridFlowColumn
		case !dense && r.keyword("dense"):
			dense, flow = true, flow|GridFlowDense
		default:
			return 0, false
		}
	}
	return flow, axis || dense
}

// gridAreas reads the strings of grid-template-areas (or of the
// grid-template shorthand, the strings in rows) into page memory.
func (a *applier) gridAreas(rows [][]byte) (pagemem.Ref, bool) {
	var cells [256]uint32
	var areas [64]GridArea
	var buf [512]byte
	text := buf[:0]
	nAreas, cols := 0, -1
	for ri, row := range rows {
		if ri > 0 {
			text = append(text, ' ')
		}
		text = append(text, '"')
		c := 0
		for i := 0; i < len(row); {
			switch ch := row[i]; {
			case ch == ' ' || ch == '\t' || ch == '\n' || ch == '\f' || ch == '\r':
				i++
				continue
			case ch == '.':
				for i < len(row) && row[i] == '.' {
					i++
				}
				if c < len(cells) {
					cells[c] = 0
				}
				text = appendCell(text, c, []byte{'.'})
			case nameCode(ch):
				j := i
				for j < len(row) && nameCode(row[j]) {
					j++
				}
				if c < len(cells) {
					cells[c] = GridHash(row[i:j])
				}
				text = appendCell(text, c, row[i:j])
				i = j
			default:
				return 0, false
			}
			c++
		}
		if c == 0 || cols >= 0 && c != cols || c > len(cells) {
			return 0, false
		}
		text = append(text, '"')
		cols = c
		for ci := 0; ci < cols; {
			h := cells[ci]
			end := ci + 1
			for end < cols && cells[end] == h {
				end++
			}
			if h != 0 {
				k := 0
				for k < nAreas && areas[k].Hash != h {
					k++
				}
				switch {
				case k == nAreas && nAreas < len(areas):
					areas[k] = GridArea{Hash: h, C0: int32(ci + 1), C1: int32(end + 1), R0: int32(ri + 1), R1: int32(ri + 2)}
					nAreas++
				case k == nAreas:
				case areas[k].C0 != int32(ci+1) || areas[k].C1 != int32(end+1) || areas[k].R1 != int32(ri+1):
					return 0, false // not a rectangle
				default:
					areas[k].R1 = int32(ri + 2)
				}
			}
			ci = end
		}
	}
	if a.arena == nil {
		return 0, true
	}
	t := a.text(text)
	size := uint32(unsafe.Sizeof(GridArea{}))
	ref := a.alloc(16 + uint32(nAreas)*size)
	m := a.arena.Memory()
	m.SetU32(ref, uint32(len(rows)))
	m.SetU32(ref+4, uint32(cols))
	m.SetU32(ref+8, uint32(nAreas))
	m.SetU32(ref+12, t)
	copy(unsafe.Slice((*GridArea)(m.Ptr(ref+16)), nAreas), areas[:nAreas])
	return a.kept(ref, 16+uint32(nAreas)*size), true
}

// appendCell appends cell c of a grid-template-areas row, name, to text.
func appendCell(text []byte, c int, name []byte) []byte {
	if c > 0 {
		text = append(text, ' ')
	}
	return append(text, name...)
}

// nameCode reports whether c can be part of a name in a grid-template-areas
// string.
func nameCode(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c >= 0x80
}

// gridAreaStrings reads grid-template-areas: none or strings.
func (a *applier) gridAreaStrings(r *reader) (pagemem.Ref, bool) {
	if r.keyword("none") {
		return 0, r.done()
	}
	var rows [64][]byte
	n := 0
	for !r.done() {
		t := r.peek()
		if t.Kind != css.String || n == len(rows) {
			return 0, false
		}
		rows[n] = r.text(t)
		n++
		r.i++
	}
	return a.gridAreas(rows[:n])
}

// gridLine reads a grid-*-start or -end value.
func (a *applier) gridLine(r *reader) (GridLine, bool) {
	if r.keyword("auto") {
		return GridLine{}, true
	}
	var g GridLine
	span, num := false, false
	for i := 0; i < 3 && !r.end(); i++ {
		t := r.peek()
		if t == nil {
			break
		}
		switch {
		case !span && r.keyword("span"):
			span = true
		case !num && (t.Kind == css.Number || t.Kind == css.Function):
			l := a.lengths(a.emSize())
			v, _, ok := l.integer(r)
			if !ok || v == 0 {
				return GridLine{}, false
			}
			g.N, num = int32(max(min(v, MaxGridTracks), -MaxGridTracks)), true
		case g.Name == 0 && t.Kind == css.Ident:
			w, ok := gridIdent(r)
			if !ok {
				return GridLine{}, false
			}
			g.Name, g.Text = GridHash(w), a.text(w)
		default:
			return GridLine{}, false
		}
	}
	switch {
	case span && (g.N < 0 || !num && g.Name == 0):
		return GridLine{}, false
	case span:
		g.Kind = GridSpan
		if !num {
			g.N = 1
		}
	case !num && g.Name == 0:
		return GridLine{}, false
	default:
		g.Kind = GridAt
		if !num {
			g.N = 1
		}
	}
	g.Num = num
	return g, true
}

// gridPlacement reads grid-row, grid-column (two lines) or grid-area
// (four: row start, column start, row end, column end) into lines.
func (a *applier) gridPlacement(r *reader, lines []GridLine) bool {
	n := 0
	for {
		if n == len(lines) {
			return false
		}
		// A line ends at a slash.
		end := r.i
		for end < len(r.t) && r.t[end].Kind != css.EOF && !(r.t[end].Kind == css.Delim && rune(r.t[end].Ref) == '/') {
			end++
		}
		part := reader{mem: r.mem, t: r.t[r.i:end]}
		g, ok := a.gridLine(&part)
		if !ok || !part.done() {
			return false
		}
		lines[n] = g
		n++
		r.i = end
		if !r.delim('/') {
			break
		}
	}
	if !r.done() {
		return false
	}
	// A missing line repeats a lone name in the line it pairs with, else
	// is auto: grid-area's column start the row start, each end its start.
	for i := n; i < len(lines); i++ {
		from := 0
		if len(lines) == 4 && i == 3 {
			from = 1
		}
		if lines[from].Kind == GridAt && lines[from].Name != 0 && !lines[from].Num {
			lines[i] = lines[from]
		} else {
			lines[i] = GridLine{}
		}
	}
	return true
}

// gridTemplateShorthand reads grid-template into x's template fields.
func (a *applier) gridTemplateShorthand(r *reader, x *Ext) bool {
	if r.keyword("none") {
		if !r.done() {
			return false
		}
		x.GridTemplate, x.GridAreas = [2]pagemem.Ref{}, 0
		return true
	}
	save := r.i
	// rows / columns
	var rows gridBuilder
	if a.templateList(r, &rows) && r.delim('/') {
		var cols gridBuilder
		if !a.templateList(r, &cols) || !r.done() {
			return false
		}
		x.GridTemplate = [2]pagemem.Ref{a.storeTracks(&cols), a.storeTracks(&rows)}
		x.GridAreas = 0
		return true
	}
	r.i = save
	// [ names? "string" size? names? ]+ [ / columns ]?
	l := a.lengths(a.emSize())
	var strs [64][]byte
	ns := 0
	rows = gridBuilder{rep: -1}
	for {
		if !rows.lineNames(r) {
			return false
		}
		t := r.peek()
		if t == nil || t.Kind != css.String {
			break
		}
		if ns == len(strs) {
			return false
		}
		strs[ns] = r.text(t)
		ns++
		r.i++
		size := GridTrack{MinKind: TrackAuto, MaxKind: TrackAuto}
		if t := r.peek(); t != nil && t.Kind != css.String && t.Kind != css.LBracket && t.Kind != css.Delim {
			var ok bool
			if size, ok = trackSize(r, &l); !ok {
				return false
			}
		}
		rows.push(size)
		if !rows.lineNames(r) {
			return false
		}
		// Names after a row and before the next merge onto one line.
	}
	if ns == 0 {
		return false
	}
	rows.rep = rows.n
	var colsRef pagemem.Ref
	if r.delim('/') {
		var cols gridBuilder
		if !a.trackList(r, &cols, false) {
			return false
		}
		colsRef = a.storeTracks(&cols)
	}
	if !r.done() {
		return false
	}
	areas, ok := a.gridAreas(strs[:ns])
	if !ok {
		return false
	}
	x.GridTemplate = [2]pagemem.Ref{colsRef, a.storeTracks(&rows)}
	x.GridAreas = areas
	return true
}

// gridShorthand reads grid into x.
func (a *applier) gridShorthand(r *reader, x *Ext) bool {
	save := r.i
	var t Ext
	if a.gridTemplateShorthand(r, &t) {
		x.GridTemplate, x.GridAreas = t.GridTemplate, t.GridAreas
		x.GridAuto, x.GridFlow = [2]pagemem.Ref{}, 0
		return true
	}
	r.i = save
	autoFlow := func() (uint8, bool) {
		flow, seen := uint8(0), false
		for {
			switch {
			case !seen && r.keyword("auto-flow"):
				seen = true
			case flow&GridFlowDense == 0 && r.keyword("dense"):
				flow |= GridFlowDense
			default:
				return flow, seen
			}
		}
	}
	save = r.i
	if flow, ok := autoFlow(); ok {
		// auto-flow rows? / columns
		var b gridBuilder
		l := a.lengths(a.emSize())
		for t := r.peek(); t != nil && !(t.Kind == css.Delim && rune(t.Ref) == '/'); t = r.peek() {
			tr, ok := trackSize(r, &l)
			if !ok {
				return false
			}
			b.push(tr)
		}
		b.rep = b.n
		if !r.delim('/') {
			return false
		}
		var cols gridBuilder
		if !a.trackList(r, &cols, true) || !r.done() {
			return false
		}
		x.GridTemplate = [2]pagemem.Ref{a.storeTracks(&cols), 0}
		x.GridAreas, x.GridFlow = 0, flow
		x.GridAuto = [2]pagemem.Ref{0, 0}
		if b.n > 0 {
			x.GridAuto[1] = a.storeTracks(&b)
		}
		return true
	}
	// rows / auto-flow columns?
	r.i = save
	var rows gridBuilder
	if !a.trackList(r, &rows, true) || !r.delim('/') {
		return false
	}
	flow, ok := autoFlow()
	if !ok {
		return false
	}
	var b gridBuilder
	l := a.lengths(a.emSize())
	for !r.done() {
		tr, ok := trackSize(r, &l)
		if !ok {
			return false
		}
		b.push(tr)
	}
	b.rep = b.n
	x.GridTemplate = [2]pagemem.Ref{0, a.storeTracks(&rows)}
	x.GridAreas, x.GridFlow = 0, flow|GridFlowColumn
	x.GridAuto = [2]pagemem.Ref{0, 0}
	if b.n > 0 {
		x.GridAuto[0] = a.storeTracks(&b)
	}
	return true
}
