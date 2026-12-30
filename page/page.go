// Package page renders one HTML document: parse, style, layout and paint,
// all into the page's own linear memory.
package page

import (
	"cmp"
	"errors"
	"fmt"
	"image"
	"slices"
	"sync"
	"time"
	"unsafe"

	"github.com/samyfodil/avrid/charset"
	"github.com/samyfodil/avrid/compose"
	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/html"
	"github.com/samyfodil/avrid/internal/mono"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/paint"
	"github.com/samyfodil/avrid/scan"
	"github.com/samyfodil/avrid/style"
	"github.com/samyfodil/avrid/video"
)

// defaultMaxHeight is the canvas height cap of Options.MaxHeight 0.
const defaultMaxHeight = 32768

type Options struct {
	Width     int // viewport width, px (default 800)
	Height    int // viewport height, px, for vh units and media queries (default 600)
	MinHeight int // canvas height floor, px: a shorter page is extended with its canvas background
	MaxHeight int // canvas height cap, px (default 32768)
	MaxMemory int // page memory limit, bytes (default 512 MiB)
	Workers   int // paint goroutines (0: GOMAXPROCS)
	// Scrolled shows a page from Open through its viewport, Height tall,
	// as a browser window does: see DrawViewport.
	Scrolled bool
	// Frame is layout.FrameLight or FrameDark for a document shown live in
	// a frame whose element's color scheme is light or dark (see
	// SetFrame): its canvas is then transparent unless its own color
	// scheme is not its element's. 0 is a page of its own.
	Frame int
	// GrayText draws text grayscale antialiased, as Chrome does when LCD
	// text is turned off, as for web platform tests, rather than LCD
	// antialiased as it does on an opaque page.
	GrayText bool
	// Dark has the page's media queries and matchMedia see a system in
	// dark mode, as Chrome does on one, rather than light.
	Dark bool
	// HWVideo is when the page's videos decode on hardware, where a host
	// set a video.Accelerator.
	HWVideo video.HWMode
	// MuteAudio plays the page's audio to nothing, as Chrome's
	// --mute-audio does: it runs as it would on the output device a host
	// set with audio.SetDevice, which is never opened.
	MuteAudio bool
	// Screen is the screen and window the page is shown in, which the
	// device-width and device-height media features and scripts' screen,
	// outerWidth and screenX see.
	Screen Screen
	// Resources fetches a subresource by its URL, resolved against BaseURL
	// and the document's <base href>, for what kind says it is. The url
	// string is page memory: it is valid only during the call, so copy it
	// to keep it. Nil loads nothing.
	Resources func(url string, kind Kind) ([]byte, error)
	// OpenFile, if set, reads the file at path, which a file input had
	// when its document's session history entry kept its state, for
	// RestoreFormState to give it back named name, as Chrome reads it from
	// the disk again; false if it cannot.
	OpenFile func(path, name string) (File, bool)
	// Referred, if set, is Resources for what a style sheet from another
	// URL than the document asks for, its imports, fonts and images,
	// which has that URL, referrer, as its referrer.
	Referred func(url string, kind Kind, referrer string) ([]byte, error)
	// ReferrerPolicy is the document's referrer policy, as its
	// Referrer-Policy header gives it, "" for the default one, until a
	// <meta name=referrer> sets another.
	ReferrerPolicy string
	// ReferrerPolicyError is the error a Referrer-Policy header that sets
	// no policy logs to the console (HeaderReferrerPolicyError), which
	// Open logs before the document is parsed.
	ReferrerPolicyError string
	// Timing, if set, is how the resource Resources last answered for
	// url and kind, or failed to, was fetched, which a live page notes for
	// its scripts (TakeTimed).
	Timing  func(url string, kind Kind) (Timing, bool)
	BaseURL string
	// DocumentURL is the document's URL when BaseURL is not it, as
	// about:srcdoc is not the URL a srcdoc document's relative URLs
	// resolve against or its origin comes from.
	DocumentURL string
	// Charset is the encoding label the document came with, as an HTTP
	// Content-Type charset, if any. It overrides a <meta charset>.
	Charset string
	// CJKFonts are Noto Sans CJK regular and bold, .ttc, .otc or .otf,
	// which Chrome on Linux draws Chinese, Japanese and Korean text in:
	// of a collection, the Japanese face, its first. Without them such
	// text keeps its space blank; without the bold one bold text is the
	// regular emboldened.
	CJKFonts [2][]byte
	// EmojiFont is the colour emoji font, .ttf or .otf, emoji fall back to
	// when the page's fonts lack them. Without it they fall back to the
	// system's, as Chrome does: Noto Color Emoji on Linux, Apple Color
	// Emoji on macOS and Segoe UI Emoji on Windows.
	EmojiFont []byte
	// Scripting parses the document as a browser that runs scripts does:
	// the content of a noscript element is text.
	Scripting bool
	// Script, for a page Open opens, is called with each script element
	// as the parser closes it, where a browser runs it; the document holds
	// what is parsed so far. write puts text into the input after the
	// element, as document.write does, and parses it before it returns;
	// it is good until Script returns.
	Script func(s Node, write func(string))
	// Started, for a page Open opens, is called with the page before its
	// document is parsed, the document empty, as a browser makes the
	// document's window.
	Started func(*Page)
	// PDFFile, if set, is the PDF the document shows: src is then
	// PDFDocument's, of type application/pdf.
	PDFFile []byte
	// PDFView, if set, is the PDF the document, Chrome's PDF viewer's
	// (PDFViewer), shows.
	PDFView []byte
	// PDF, if set, is offered each PDF the page or one of its frames
	// shows, with its URL, before avrid's viewer shows it, on the page's
	// goroutine, once a URL: it reports whether it takes it, to show
	// it its own way, and the viewer's frame then stays empty.
	PDF func(url string, body []byte) bool
	// pdfOffers are the PDFs offered to PDF, by URL, and whether it took
	// each, shared by the page and its frames.
	pdfOffers map[string]bool

	frame *frameCtx // set for a frame's document
	cache *resCache // set for a live page
	// bases are the base URLs the document's elements resolve what they
	// loaded against that are not its own (see Page.rebase).
	bases map[heldKey]string
	// sheetRefs is the URL of the style sheet each url() of one from
	// another URL than the document was read from, its referrer.
	sheetRefs map[string]string
	// hrefFrom is the URL its base element's href resolves against while
	// its BaseVersion is hrefAt (see baseFrom).
	hrefFrom string
	hrefAt   uint64
	// blobs, if set, is the body of the blob a blob: URL stands for.
	blobs func(url string) ([]byte, bool)
	// preloads are the resources link preloads fetched, set once one did.
	preloads *preloads
	// sheetLoads is the load of its URL each style sheet link's is, and
	// sheetGens how many loads past the first each URL had (see sheetGen);
	// loadDone is set once the document's load event fired.
	sheetLoads map[sheetKey]sheetLoad
	sheetGens  map[string]uint32
	loadDone   bool
}

type Stats struct {
	Parse, Style, Images, Layout, Paint time.Duration
	Nodes, Styles, Commands             int
	PageBytes                           uint64 // committed page memory
	// Moved is set when the render moved the layers of transformed boxes,
	// or the boxes fixed and sticky in the viewport, in the last layout
	// rather than laying out again.
	Moved bool
	// Ahead is how long PaintAhead has painted, which renders leave as it
	// is.
	Ahead time.Duration
	// Renders counts the renders, Laid those that laid the page out again
	// and Forced those a script forced between frames, and Rendering is
	// the time they took, all of which renders add to.
	Renders, Laid, Forced int
	Rendering             time.Duration
}

// DocumentTitle is the document's title as it is now, as document.title
// gives it, where Title is the one it had when last rendered.
func (p *Page) DocumentTitle() string { return html.Title(p.doc) }

// Page is a loaded, rendered document. It owns its linear memory until Close.
type Page struct {
	Title string
	Stats Stats
	mem   *pagemem.Memory
	// pdfView is the state of the viewer the page is, of Options.PDFView.
	pdfView *PDFView
	// objPDFs are what the page's objects and embeds loaded, by element,
	// as ProbeObject found it.
	objPDFs map[dom.Ref]objectPDF
	img     image.RGBA
	// closed is whether Close has given mem back, which it does once.
	closed bool
	// One arena per data lifetime; scratch holds a stage's working state and
	// is reset after each stage.
	docArena, styleArena, frameArena, scratch pagemem.Arena
	// names are the element names LocalName gave.
	names map[string]string
	// paths and listening hold the paths of the events being dispatched
	// and the listeners each calls, innermost last.
	paths     []Node
	listening []*listener
	// supportSheet is the sheet supports checks a declaration with, and
	// supported the answers it gave.
	supportSheet css.Sheet
	supported    map[[2]string]bool
	// sheetArena holds the author style sheet, kept from render to render
	// while sheetKey, the hash of what it was read from, is unchanged;
	// sheetMark is where it ends there.
	sheetArena pagemem.Arena
	sheet      css.Sheet
	sheetKey   uint64
	// queries are the selector lists scripts queried, parsed into
	// queryArena, by their text (see query).
	queries    map[string]*css.Query
	queryArena pagemem.Arena
	// sheetsArrived is set when a style sheet file pending arrived, for
	// the sheets a load of which was pending to be read again.
	sheetsArrived bool
	// families and faces are the web fonts read from the sheet as it was
	// at sheetKey fontsKey, since read again, and loaded through a live
	// page's resource cache.
	fontsKey uint64
	families []style.Family
	faces    *layout.WebFonts
	// sheetReads counts the reads of the style sheets.
	sheetReads uint64
	// fonts is the document's font faces, as its FontFaceSet has them.
	fonts     fontFaces
	sheetMark pagemem.Mark
	// sheetHash is sheetsKey as it was for sheetFrom, sheetHead and
	// sheetEls what it read; sheetsRead are the elements the sheet was
	// read from, readHead their sheetHead, and readPages the pages the
	// sheet took when all were read at once.
	sheetHash  uint64
	sheetFrom  sheetInputs
	sheetHead  uint64
	sheetEls   []sheetEl
	sheetsRead []sheetEl
	readHead   uint64
	readPages  uint32
	// cssom is what the CSSOM made of the sheets of style sheet elements,
	// cssomVersion numbers its changes, sheetEpochs counts the times an
	// element left the document with its sheet changed, and adopted is the
	// constructed sheets each document or shadow root adopts, by their
	// numbers in constructed.
	cssom        map[dom.Ref]*cssom
	cssomVersion uint64
	sheetEpochs  map[dom.Ref]uint32
	adopted      map[dom.Ref][]uint32
	constructed  map[uint32]*constructedSheet
	containers   containerSizes
	content      contentVis
	svgs         svgImages
	palettes     style.Palettes // the @font-palette-values rules, read per layout
	styler       style.Computer
	// svgStyler styles the SVG images, apart from the document, whose
	// animations' clocks styler keeps from one render to the next.
	svgStyler style.Computer
	// touched are the elements whose style attributes changed since the
	// document was last styled at styledAt, unless touchedAll says more
	// changed.
	touched    []dom.Ref
	touchedAll bool
	// before are the styles elements had when the document was last
	// styled, for the transitions its changes start.
	before   []style.Before
	styledAt time.Duration

	fc  *font.Cache
	doc *dom.Document
	opt Options
	enc charset.Encoding
	// list is the last render's display list, in frameArena.
	list *layout.List
	// live is set for a page Open keeps: it renders again, with what it
	// fetched cached in cache, and the images of a render in renderArena.
	live, rendered bool
	// unpainted says the page is laid out but its image not painted yet,
	// and repaint that a canvas was drawn on since, which only needs it
	// painted again.
	unpainted, repaint bool
	// forced says its scripts had it laid out between frames, the change
	// they made not shown until its next frame.
	forced bool
	// hiddenArena holds, for a live page, what the elements inside one
	// with display: none, which have no style in the tree, are styled
	// from as getComputedStyle asks.
	hiddenArena pagemem.Arena
	// generated is set while the tree is as styling left it.
	generated   bool
	shadowsDue  bool // the parser closed a template declaring a shadow root
	cache       resCache
	renderArena pagemem.Arena
	// lastBase is the document's base URL as rebase last noted it, when
	// its BaseVersion was baseAt, and fresh the first of the nodes put in
	// the document by the call it notes the changes of and the node after
	// them (see inserted). pending are the images whose URLs are not
	// resolved yet (see ImagePending).
	lastBase string
	baseAt   uint64
	fresh    [2]dom.Ref
	pending  map[dom.Ref]struct{}
	// dirty is set when the document changed since the last render, and
	// failed once a render ran out of page memory.
	dirty  bool
	failed error
	events events
	// handles hold the nodes Go holds Nodes of. Collect copies the
	// document into docSpare, then swaps it with docArena; collected is
	// how many pages the document took after it last did, and
	// collectedNodes how many nodes it had then, or once parsed.
	handles        handles
	docSpare       pagemem.Arena
	collected      uint32
	collectedNodes int

	// useClones are the copies of their targets the page gave <use>
	// elements, by element, as of document version usesAt, in useArena.
	useClones pagemem.Vec[useClone]
	usesAt    uint64
	useArena  pagemem.Arena
	useCopies pagemem.Vec[style.Copy] // the elements of the copies and those they copy, sorted
	usesIn    bool                    // the copies are in the tree
	onCollect func(dead []uint32)
	// onNavigate takes the URL a link the user follows, or a form that
	// gets, goes to, the target it names and the link or submitter.
	onNavigate func(from Node, url, target string)
	// onConsole takes what the page logs to the console, and logged
	// holds what it logged before there was onConsole to take it.
	onConsole func(level, msg string)
	logged    [][2]string
	// liveFrames are the pages shown live in frame elements, by element.
	liveFrames map[dom.Ref]*Page
	// onPost takes where a form that posts goes, its target and
	// submitter, and what it sends.
	onPost func(from Node, url, target, typ string, body []byte)
	// onFormData fires the formdata event of a form submitting.
	onFormData func(form Node, entries []FormEntry, user bool) []FormEntry
	// effects are the keyframe effects of scripts.
	effects effects
	// constructing holds the forms making their entry lists.
	constructing map[dom.Ref]bool
	// faceValues are the submission values of form-associated custom
	// elements, and onFaceReset runs the formResetCallback of one.
	faceValues  map[dom.Ref]*faceValue
	onFaceReset func(n Node)
	// internalsAria are the role and ARIA attributes elements' internals
	// give them.
	internalsAria map[dom.Ref]map[string]string
	internalsRefs map[dom.Ref]map[string][]Node
	// faceStates are the states of form-associated custom elements a
	// session history entry keeps, savedForm the states of the entry
	// loaded, and onFaceRestore restores the state of one.
	faceStates    map[dom.Ref][]string
	savedForm     formState
	onFaceRestore func(n Node, st []string)
	// busy counts the listeners and parser scripts running, which page
	// code waits on holding Refs Collect would move.
	busy int
	// gone are the nodes that may have left the document since
	// Disconnected was last called, recorded once it was.
	gone     []dom.Ref
	tracking bool
	// cacheArena holds what cache fetched and decoded.
	cacheArena pagemem.Arena
	// rasters keeps a live page's coverage masks from layout to layout.
	rasters layout.Rasters
	// keptLayers keeps a live page's transformed layers from paint to
	// paint.
	keptLayers paint.Layers
	// matches keeps, for a live page, the rules its elements matched from
	// render to render, in matchArena.
	matches    style.MatchCache
	matchArena pagemem.Arena
	// flatArena keeps what flattening the shadow trees moved, while the
	// tree is flat.
	flatArena pagemem.Arena
	// boxes are the CmdBox records of list by node, made, with boxesOK
	// set, as they are first asked for.
	boxes   []int32
	boxesOK bool
	// scrollerAt is where each box that scrolls its overflow is in the
	// list's Scrollers, made as it is first asked for.
	scrollerAt map[dom.Ref]int32
	// hitSpaces and hitOrder are the hit test's working state, kept
	// between tests.
	hitSpaces []hitSpace
	hitOrder  [2][]int32
	// placer places boxes as the list, scrolled to placerAt, has them,
	// for as long as both stay the same.
	placer *hitter
	// shaping shapes the page's words again to find their carets.
	shaping textShaping
	// docSel is the document's selection, to paint.
	docSel docSel
	// focus finds the focused element.
	focus    css.FocusCache
	lcp      lcpState
	shift    shiftState
	placerAt [2]int
	// sels are the selections of the text fields.
	sels []fieldSel
	// forms is the elements of the form a script last asked for them.
	forms formCache
	opts  optionsCache
	// canvases are the bitmaps of the canvas elements scripts drew on.
	canvases canvases
	// videos are what video elements show, by the Handle of the element.
	videos   map[uint32]*videoPic
	videoVer uint32
	// now is the document timeline's time, which animations run on, and
	// animating is set when the last render styled one still running.
	now       time.Duration
	animating bool
	// reclaimed is when the pages the arenas gave back were last
	// returned to the system.
	reclaimed time.Duration
	// between is set while the page is styled for a script between
	// frames.
	between bool
	// activatedAt is when the user last pressed a button or a key, if
	// activated; picking is set while files are being picked for an
	// input, and files are those picked, by input.
	activatedAt time.Duration
	activated   bool
	picking     bool
	files       map[dom.Ref]pickedFiles
	onPickFiles func(in Node, accept string, multiple bool) bool
	// onEdit edits content a contenteditable attribute makes editable.
	onEdit func(n Node, op, data string) bool
	// onFullscreenRemoved exits fullscreen as the fullscreen element
	// leaves the document.
	onFullscreenRemoved func()
	// onLeaving is told of each subtree about to leave its parent.
	onLeaving func(n Node)
	// onTask and onTimerTask take the tasks the page queues; toggles are
	// the toggle events queued, by element, and namedDetails is set once
	// a details element with a name was seen.
	onTask       func(task func())
	onTimerTask  func(task func())
	toggles      map[dom.Ref]*toggleTask
	namedDetails bool
	// selChanges are the documents and text fields a selectionchange
	// event is queued for, each by the task that fires it.
	selChanges map[dom.Ref]*selChange
	// toplayer is the state of the dialogs and popovers.
	toplayer topLayer
	// unchanged is the text control the user edited since it last fired
	// change, and its value before, which decide whether it fires change
	// when it loses focus.
	unchanged editStart
	// undos and redos are the history of edits: the steps to undo, the
	// last last, and those undone that can be redone.
	undos, redos []undoStep
	// dropping is the step a drag and drop makes, while it does, of
	// the steps of its edits, and dropID the id the scripts keep its
	// selection as.
	dropping *dropStep
	dropID   int
	// frameDocs are the documents of frames' windows, NewFrameDocument
	// made, the event targets of their windows and their iframes.
	frameDocs map[dom.Ref]frameDoc
	// closedDocs are the documents of frames' windows that closed, true,
	// and the event targets of those windows, false: no event reaches the
	// listeners of their trees, as Chrome runs none of a document whose
	// browsing context is gone, and one dispatched at a node of such a
	// document reports itself canceled, as Chrome's does.
	closedDocs map[dom.Ref]bool
	// frameViews are the views of the frameDocs their iframes show, by
	// iframe (see layOutFrameDocs); view is set for such a view, and host
	// is its page, whose views and live frames paint its frames.
	frameViews map[dom.Ref]*Page
	view       bool
	host       *Page
	// root and mode are a view's document and its mode.
	root dom.Ref
	mode dom.Mode
	// viewsStale is set by a paint that found a frame's view missing or
	// laid out at another size: the page renders again. viewsDue is set
	// by a layout a script forced, which left the views to the next.
	viewsStale, viewsDue bool
	// designDocs are the documents, the page's or frames', in design
	// mode.
	designDocs map[dom.Ref]bool
	// focusFrame is the document of the frame whose window has focus
	// while no element of it does, 0 for the page's own.
	focusFrame dom.Ref
	// visible are the rows of a live page's image SetVisible asks for.
	visible [2]int
	// ahead is how many rows above and below the viewport ViewportLayers
	// has painted, for a compositor to scroll to.
	ahead int
	// A live page keeps its canvas from render to render in fbArena: fb,
	// fbW×fbH, with hashes, those (see paint.Hashes) of the bands of the
	// list last painted into it, and valid, the bands that hold what it
	// draws.
	fbArena       pagemem.Arena
	fb            []byte
	fbRef         pagemem.Ref
	fbW, fbH      int
	hashes, valid []uint64
	// kept are the bands of fb that may hold memory: those far from the
	// viewport are given back (see canvas).
	kept []uint64
	// painted counts the times each band was painted.
	painted []uint64
	// layers are the viewport's, which DrawViewport draws.
	layers []compose.Layer
	// It paints the boxes fixed or sticky in its viewport that its list
	// draws apart (see layout.List.Fixed) on planes, transparent canvases
	// in fixArena, for DrawViewport to draw over the page. A layout that
	// cannot keep them apart turns that off for the next unlayered
	// layouts, more after each of layerMisses in a row.
	fixArena    pagemem.Arena
	planes      []plane
	unlayered   int
	layerMisses int
	// flat are the boxes sticky in the viewport laid out with the rest, as
	// they are painted under it (see layout.Resources.Flat).
	flat map[dom.Ref]bool
	// faders are the planes, in fadeArena, of the boxes the list draws
	// apart for their opacity (see layout.List.Planes), rows of fadeW
	// pixels.
	fadeArena pagemem.Arena
	faders    []fader
	fadeW     int
	// paintingAhead is set while PaintAhead paints, which is part of the
	// frame shown last, for the layers kept from paint to paint; bandCost
	// is about how long it takes to paint a band, and scrolledUp says the
	// viewport last scrolled up, which it paints ahead of first.
	paintingAhead, scrolledUp bool
	bandCost                  time.Duration
	// aheadRows is how far PaintAhead last painted from the viewport.
	aheadRows int
	// full renders every frame from scratch, keeping nothing from the
	// last render, as the tests checking incremental rendering compare it
	// with.
	full bool
	// stylePages is how many pages styleArena held after the first render
	// since it was last reset: a live page keeps the styles it made from
	// render to render until it holds many more.
	stylePages uint32
	// A live page keeps the boxes of its last layout in flow, with the
	// nodes and styles it laid out in tree, in treeArena, at
	// treeVersion of the document, and its size and selection: a render
	// that changes only the parameters of transforms moves their layers
	// in it rather than laying out again, while relayout, set by a
	// change the document does not list, is not.
	flow        layout.Flow
	tree        pagemem.Vec[kept]
	treeArena   pagemem.Arena
	treeVersion uint64
	treeSize    [2]int
	treeSel     layout.Selection
	treeSelAt   dom.Ref
	treeDocSel  docSel
	relayout    bool
	moves       []move
	fades       []fade
	paints      []repaint
	// resvgs are the inline SVG roots whose elements changed only how
	// they are drawn.
	resvgs []dom.Ref
	// drawn are the moves the list draws, and redraw says that a layout
	// a script forced moved only its boxes, leaving what else changed in
	// how they look to the next render.
	drawn  []move
	redraw bool
	// placed maps the style records of the boxes whose background moved
	// to those they have now.
	placed map[pagemem.Ref]pagemem.Ref
	// inked are the text nodes whose color alone changed; strays are the
	// colors of the glyphs the layout kept drew in styles no node has,
	// which strayed says were found, inkless that some of those drew
	// more than glyphs.
	inked            []inked
	inkKeys          map[pagemem.Ref]bool
	strays           []uint32
	strayed, inkless bool
	// scroll and scrollX are how far down and across the viewport is
	// scrolled, scrolled whether it scrolled since Scrolled was called,
	// and vbar its scroll bars, drawn in barArena. originX is where
	// scrollX is at window.scrollX 0 (see ScrollOrigin).
	scroll, scrollX, originX int
	scrolled                 bool
	// restoring is where RestoreScroll has the viewport go, until it has.
	restoring *[2]float64
	vbar      barState
	barArena  pagemem.Arena
	// transparent is SetTransparent's.
	transparent bool
	// pinScroll is set when the viewport, or a box that scrolls its
	// overflow, scrolled since the boxes were placed.
	pinScroll bool
	// scrolls are where the boxes scrolled from their start are, as
	// their scrollLeft and scrollTop are, and boxScrolled those that
	// scrolled since ScrolledBoxes was called.
	scrolls     map[dom.Ref][2]int32
	boxScrolled []dom.Ref
	// wheelAnims are the scrolls the wheel animates, latch what the turn
	// of the wheel under way scrolls, and scrollTick the time of the
	// frame they last moved at, scrollClock the clock of the page's
	// scripts then, once scrollTicked.
	wheelAnims   []wheelAnim
	latch        wheelLatch
	scrollTick   time.Duration
	scrollClock  float64
	scrollTicked bool
	// scrollEnds are the scrolls whose scrollend events are due as this
	// frame renders, endsNext as the next one does.
	scrollEnds, endsNext []scrollTarget
	// scrollOrder are the targets scroll events are due for, in the
	// order they came due.
	scrollOrder []scrollTarget
	// smoothing is what the scrolls of the Scrolling call running moved.
	smoothing *smoothing
	// lists are the states of the list boxes the user or a script
	// selected in, and showOpts the option each list box is to scroll to
	// show at the next layout.
	lists    map[dom.Ref]*listBox
	showOpts map[dom.Ref]dom.Ref
	// listHeld is the list box a press of the main button selected in,
	// which fires input and change at its release.
	listHeld Node
	// bars are the boxes whose overflow auto shows scroll bars, as
	// style.Env's Bars are.
	bars map[dom.Ref]uint8
}

// move is a transformed element whose transform changed, from ext0, to
// ext of style record style.
type move struct {
	n         dom.Ref
	ext0, ext *style.Ext
	style     pagemem.Ref
}

// repaint is element n whose corner radii or background color, as ch
// says, changed to those of style record style.
type repaint struct {
	n     dom.Ref
	ch    style.Change
	style pagemem.Ref
}

// fade is element n's opacity o, which the layout kept fades its layers
// to.
type fade struct {
	n dom.Ref
	o float32
}

// styleSlack is how many pages more than twice those of a first render the
// styles retained may take before they are dropped.
const styleSlack = 16

// retainStyles reports whether p keeps its styles from render to render.
func (p *Page) retainStyles() bool { return p.live && !p.full }

// forgetStyles drops the styles kept.
func (p *Page) forgetStyles() {
	p.flow.Forget()
	p.styleArena.Reset()
	p.styler.Forget()
	p.stylePages = 0
}

var (
	cacheOnce sync.Once
	cache     *font.Cache
	cacheErr  error
)

// Fonts is the process-wide glyph cache.
func Fonts() (*font.Cache, error) {
	cacheOnce.Do(func() {
		cache, cacheErr = font.NewBuiltinCache(1 << 30)
	})
	return cache, cacheErr
}

// cjkFaces adds opt's CJK fonts to fc, each the first time it is given,
// and returns their faces as layout.Resources.CJK has them; fc notes them
// for the PDF fonts it draws (font.Cache.SetCJK).
func cjkFaces(fc *font.Cache, opt *Options) (faces [2]int) {
	for i, b := range opt.CJKFonts {
		if faces[i] = fallbackFace(fc, b); faces[i] != 0 {
			fc.SetCJK(i*font.CJKBold, faces[i])
		}
	}
	return faces
}

// emojiFace adds opt's emoji font to fc the first time it is given and
// returns its face as layout.Resources.Emoji has it.
func emojiFace(fc *font.Cache, opt *Options) int { return fallbackFace(fc, opt.EmojiFont) }

// fallbackFace adds the fallback font b to fc the first time it is given
// and returns its face plus one, or 0 for no font or one fc refuses.
func fallbackFace(fc *font.Cache, b []byte) int {
	if len(b) == 0 {
		return 0
	}
	fallbackMu.Lock()
	k, ok := fallbackSeen[fallbackKey{&b[0], len(b)}]
	fallbackMu.Unlock()
	if ok {
		return k
	}
	f, err := fc.AddFace(b, 0)
	if err != nil {
		return 0
	}
	fallbackMu.Lock()
	fallbackSeen[fallbackKey{&b[0], len(b)}] = int(f) + 1
	fallbackMu.Unlock()
	return int(f) + 1
}

// The fallback fonts added, by their bytes, so a page does not hash them
// again.
type fallbackKey struct {
	p *byte
	n int
}

var (
	fallbackMu   sync.Mutex
	fallbackSeen = map[fallbackKey]int{}
)

// Load parses and renders src. Running out of page memory fails the page with
// pagemem.ErrOutOfMemory rather than the process.
func Load(src []byte, opt Options) (p *Page, err error) { return open(src, opt, false) }

func open(src []byte, opt Options, live bool) (p *Page, err error) {
	if opt.Width <= 0 {
		opt.Width = 800
	}
	if opt.Height <= 0 {
		opt.Height = 600
	}
	if opt.MaxHeight <= 0 {
		opt.MaxHeight = defaultMaxHeight
	}
	if opt.MaxMemory <= 0 {
		opt.MaxMemory = 512 << 20
	}
	if opt.PDF != nil && opt.pdfOffers == nil {
		opt.pdfOffers = map[string]bool{}
	}
	fc, err := Fonts()
	if err != nil {
		return nil, err
	}
	mem, err := takeMemory(opt.MaxMemory)
	if err != nil {
		return nil, err
	}
	p = &Page{mem: mem, fc: fc, live: live}
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(error)
			if !ok || !errors.Is(e, pagemem.ErrOutOfMemory) {
				panic(r)
			}
			err = e
		}
		if err != nil {
			putMemory(mem)
			p = nil
		}
	}()

	for _, a := range []*pagemem.Arena{&p.docArena, &p.styleArena, &p.frameArena, &p.scratch, &p.sheetArena, &p.renderArena, &p.docSpare, &p.cacheArena, &p.fbArena, &p.matchArena, &p.flatArena, &p.treeArena, &p.barArena, &p.fixArena, &p.fadeArena, &p.hiddenArena, &p.useArena, &p.shaping.arena} {
		a.Init(mem)
	}
	p.matches.Init(&p.matchArena)
	p.rasters.Init(mem)
	scratch := &p.scratch
	t := mono.Now()
	p.doc = dom.New(&p.docArena)
	doc := p.doc
	// A parser that runs scripts has its own arena: they use scratch.
	hopt, pa := html.Options{Scripting: opt.Scripting, Meta: p.referrerMeta}, scratch
	if live && opt.Script != nil {
		hopt.Script = p.parserScript
		hopt.Template = func(n dom.Ref) {
			if _, ok := doc.Attr(n, "shadowrootmode"); ok {
				p.shadowsDue = true
			}
		}
		pa = new(pagemem.Arena)
		pa.Init(mem)
	}
	enc, src := html.DetectEncoding(src, opt.Charset, pa)
	p.opt, p.enc = opt, enc
	p.opt.bases, p.opt.hrefFrom, p.lastBase, p.baseAt = nil, "", baseFor(doc, 0, opt.BaseURL).String(), doc.BaseVersion()
	// Chrome logs it as it commits the navigation, before the document's
	// scripts run.
	if opt.ReferrerPolicyError != "" {
		p.Console("error", opt.ReferrerPolicyError)
		p.opt.ReferrerPolicyError = ""
	}
	if live {
		p.cache.init(&p.cacheArena)
		p.opt.cache = &p.cache
	}
	if live && opt.Started != nil {
		opt.Started(p)
	}
	html.ParseWith(doc, decodeText(pa, enc, src), pa, hopt)
	p.syncBase(true)
	pa.Reset()
	scratch.Reset()
	doc.AttachShadows()
	scratch.Reset()
	p.Stats.Parse, p.Stats.Nodes = mono.Since(t), doc.Nodes
	p.collectedNodes = doc.Nodes
	if err := p.render(); err != nil {
		return nil, err
	}
	return p, nil
}

// render styles, lays out and paints the document as it is, again if it
// was before: what the last render left in the tree, the styles and the
// display list go first.
func (p *Page) render() error {
	t := mono.Now()
	p.refreshUses(&p.scratch)
	err := p.layOut(p.restyle(false))
	for range 2 {
		if err != nil || !p.unitsStale() {
			break
		}
		// Fonts came while the document was laid out, lengths resolved in
		// the units of the fonts standing in for them: it is styled and
		// laid out again in theirs.
		p.fontsKey, p.relayout, p.touchedAll = 0, true, true
		err = p.layOut(p.restyle(false))
	}
	st := &p.Stats
	st.Renders++
	if !st.Moved {
		st.Laid++
	}
	if p.between {
		st.Forced++
	} else {
		p.animateImages()
	}
	st.Rendering += mono.Since(t)
	return err
}

// readSheets reads the document's style sheets again if they changed
// since they were last read, reporting whether it did.
func (p *Page) readSheets(scratch *pagemem.Arena) bool {
	opt, doc := &p.opt, p.doc
	key := p.sheetsKey()
	if key == p.sheetKey && key != 0 && !p.sheetsArrived {
		return false
	}
	if !p.addSheets(scratch, p.sheetsArrived) {
		p.matches.Reset()
		p.sheetArena.Reset()
		p.sheet = css.Sheet{}
		p.sheet.Init(&p.sheetArena, opt.media(), style.Props)
		for i := range p.sheetEls {
			p.sheetEls[i].from = unread
		}
		loadSheets(doc, p.sheetEls, &p.sheet, scratch, opt, p.enc, p.cssomOf, p.loadAdopted)
		p.sheet.Finish()
		p.readPages = p.sheetArena.Pages()
	}
	if p.sheetsRead == nil {
		p.sheetsRead = make([]sheetEl, 0, 16)
	}
	p.sheetsRead, p.readHead = append(p.sheetsRead[:0], p.sheetEls...), p.sheetHead
	p.sheetKey, p.sheetMark, p.fontsKey, p.sheetsArrived = key, p.sheetArena.Mark(), 0, false
	p.sheetReads++
	p.containers.reset()
	p.forgetStyles()
	return true
}

// styled is what styling the document leaves for laying it out.
type styled struct {
	env                   style.Env
	faces                 *layout.WebFonts
	sel                   layout.Selection
	selAt                 dom.Ref
	docSel                *layout.DocSelection
	moving, kept, queries bool
	// repin says the viewport or a box scrolled since the last render.
	repin bool
}

// restyle styles the document as render does before laying it out. If
// only, it does only if the layout kept may then be moved rather than
// laid out again, and else returns nil, having done nothing.
func (p *Page) restyle(only bool) *styled {
	opt, doc, fc, scratch := &p.opt, p.doc, p.fc, &p.scratch
	styleArena := &p.styleArena
	moving := p.rendered && p.mayMove()
	var sel layout.Selection
	var selAt dom.Ref
	if p.live && opt.frame == nil {
		sel, selAt = p.selection(), p.Focused().ref()
	}
	if only && (!moving || sel != p.treeSel || selAt != p.treeSelAt || p.docSel != p.treeDocSel || !p.retainStyles() ||
		styleArena.Pages() > 2*p.stylePages+styleSlack || p.sheetKey == 0 || p.sheetsArrived || p.sheetsKey() != p.sheetKey) {
		return nil
	}
	repin := p.pinScroll
	p.pinScroll = false
	if p.rendered {
		p.ungenerate()
		p.before = p.before[:0]
		p.eachNode(func(n dom.Ref) {
			if r := doc.Aux(n); r != 0 {
				if doc.Kind(n) == dom.KindElement {
					p.before = append(p.before, style.Before{Node: n, Style: pagemem.Ref(r)})
				}
				doc.SetAux(n, 0)
			}
		})
		scratch.Reset()
		if len(p.frameDocs) > 0 || p.frameViews != nil {
			// A layout a script forces between frames paints nothing: the
			// views wait for the next that does.
			if p.between {
				p.viewsDue = true
			} else {
				p.layOutFrameDocs()
				p.viewsDue = false
			}
		}
		if !p.retainStyles() || styleArena.Pages() > 2*p.stylePages+styleSlack {
			p.forgetStyles()
		}
		if moving = moving && p.flow.Kept(); !moving {
			p.unlayout()
		}
	}
	p.relayout = false
	p.rendered, p.repaint = true, false
	st := &p.Stats
	if moving && (sel != p.treeSel || selAt != p.treeSelAt || p.docSel != p.treeDocSel) {
		moving = false
		p.unlayout()
	}
	// The document's selection is found in the tree as scripts see it,
	// before it is flattened.
	var docSel *layout.DocSelection
	if p.live || p.view {
		docSel = p.docSelection()
	}
	p.attachUses(true)
	doc.Flatten(&p.flatArena)
	p.generated = true

	t := mono.Now()
	if !p.readSheets(scratch) {
		p.sheetArena.Release(p.sheetMark)
	}
	env := styleEnv(&p.sheet, opt)
	env.Copies = p.useCopies.Slice()
	if p.fontsKey != p.sheetKey || opt.cache == nil {
		p.families, p.faces = p.webFonts(scratch)
		p.fontsKey = p.sheetKey
	}
	env.Families = p.families
	faces := p.faces
	env.Builtin = builtinUnits(fc)
	if p.live {
		env.Hidden = &p.hiddenArena
		if !p.full {
			env.Matches = &p.matches
		}
		env.Retain = p.retainStyles()
	}
	env.Time, env.Between, env.Events = p.now.Seconds(), p.between, p.events.anim
	env.Effects = p.effectsEnv()
	env.Before = p.before
	env.Bars = p.bars
	kept := p.live && !p.full && p.containers.keep(doc, p.sheetKey)
	if kept {
		env.ContainerSize, env.Containers = p.containers.size, p.containers.id()
	}
	st.Styles, st.Nodes = p.styler.Compute(doc, styleArena, scratch, env), doc.Nodes
	p.touched, p.touchedAll, p.styledAt = p.touched[:0], false, p.now
	p.animating = p.styler.Animating()
	p.generated = true
	queries := p.sheet.Containers.Len() > 1 || p.styler.ContainerUnits()
	scratch.Reset()
	st.Style = mono.Since(t)
	if p.stylePages == 0 {
		p.stylePages = styleArena.Pages()
	}
	return &styled{env: env, faces: faces, sel: sel, selAt: selAt, docSel: docSel, moving: moving, kept: kept, queries: queries, repin: repin}
}

// layOut lays out the document styled as sd says, moving the layers of
// the layout kept if it can, and paints it unless it is live.
func (p *Page) layOut(sd *styled) error {
	opt, doc, st := &p.opt, p.doc, &p.Stats
	env, faces, sel, selAt, moving, kept, queries := sd.env, sd.faces, sd.sel, sd.selAt, sd.moving, sd.kept, sd.queries
	same := false
	if moving {
		ok := !queries || kept
		if ok {
			// A layout a script forces between frames only places boxes.
			ok, same = p.moveLayers(p.between && !sd.repin)
		}
		if !ok {
			moving = false
			p.unlayout()
		}
	}
	var list *layout.List
	st.Moved = moving
	if moving {
		t := mono.Now()
		list = p.list
		if !same {
			list = p.flow.Order()
		}
		st.Layout, st.Commands = mono.Since(t), list.Len()
	}
	if moving && list.Unlayered {
		p.layerless()
		moving = false
		st.Moved = false
		p.unlayout()
	}
	if !moving {
		list = p.layout(env, faces, sel, sd.docSel, queries, kept)
		p.moves, p.fades, p.paints, p.resvgs, p.drawn, p.redraw = p.moves[:0], p.fades[:0], p.paints[:0], p.resvgs[:0], p.drawn[:0], false
		clear(p.placed)
		p.inked = p.inked[:0]
		if p.flow.Kept() {
			p.keepTree()
		}
	}
	if p.live && doc.Version() != p.treeVersion {
		doc.Title = html.Title(doc)
	}
	p.treeVersion, p.treeSize, p.treeSel, p.treeSelAt, p.treeDocSel = doc.Version(), [2]int{opt.Width, opt.Height}, sel, selAt, p.docSel
	doc.ForgetChanges(min(p.treeVersion, p.matches.Seen()))
	p.Title = doc.Title
	if !same {
		p.setList(list)
	}
	p.keepScroll()
	p.restoreScroll(false)
	p.keepBoxScrolls()
	if !moving {
		p.keepListScrolls()
	}
	if sel.On {
		s := p.selOf(p.node(selAt))
		s.scroll, s.reveal = list.Scroll, false
		// A text area the layout scrolled to show the caret stays there.
		if k := p.scrollerOf(selAt); k != nil && sel.Reveal && [2]int32{k.Left, k.Top} != p.scrolls[selAt] {
			if p.scrolls == nil {
				p.scrolls = map[dom.Ref][2]int32{}
			}
			p.scrolls[selAt] = [2]int32{k.Left, k.Top}
			p.boxMoved(selAt)
		}
	}
	p.img = image.RGBA{}
	if p.view {
		return nil
	}
	if p.live && opt.frame == nil {
		// A live page's pixels are painted when they are first asked
		// for: layouts its scripts force in between paint nothing.
		p.unpainted = true
		return nil
	}
	return p.paint()
}

// layout lays the styled document out, with the resources it shows.
func (p *Page) layout(env style.Env, faces *layout.WebFonts, sel layout.Selection, docSel *layout.DocSelection, queries, kept bool) *layout.List {
	opt, doc, fc, scratch, st := &p.opt, p.doc, p.fc, &p.scratch, &p.Stats
	styleArena, frameArena := &p.styleArena, &p.frameArena
	t := mono.Now()
	p.svgs = svgImages{env: env, styler: &p.svgStyler}
	images := &p.docArena
	if p.live {
		images = &p.renderArena
	}
	res := loadImages(doc, images, scratch, opt, &p.svgs)
	cjk, emoji := cjkFaces(fc, opt), emojiFace(fc, opt)
	if res == nil && (cjk != [2]int{} || emoji != 0 || opt.frame != nil || p.live || p.view || p.content.shown != nil) {
		res = &layout.Resources{}
	}
	if res != nil {
		res.Fonts, res.CJK, res.Emoji, res.Boxes = faces, cjk, emoji, p.live || p.view
		res.Palettes = nil
		if p.palettes.Read(env.Author, env.Families) {
			res.Palettes = &p.palettes
		}
		p.shaping.res.Fonts, p.shaping.res.CJK, p.shaping.res.Emoji = faces, cjk, emoji
		if p.live {
			res.Keep = &p.cacheArena
		}
		if p.live && !p.full {
			res.Rasters = &p.rasters
		}
		if opt.frame != nil {
			res.Frame = opt.frame.kind
		} else if opt.Frame != 0 {
			res.Frame = uint8(opt.Frame)
		}
		res.Transparent = p.transparent && opt.frame == nil
		res.Sel = sel
		res.DocSel = p.selectable(docSel)
		res.Scrolled = (p.live || p.view) && opt.Scrolled
		if res.Scrolled && !p.vbar.bodied && bodyRef(doc, doc.Root) != 0 {
			// Chrome's first layout of a document with a body has the
			// viewport's scroll bar; the layouts after it take the bar
			// away only if the content fits beside it. Page.Body would
			// take out the anonymous boxes the styles just put in.
			p.vbar.on, p.vbar.bodied = true, true
		}
		res.Bar, res.HBar = p.vbar.on, p.vbar.hon
		if res.Scrolled {
			res.ScrollX, res.ScrollY, res.OriginX = p.scrollX, p.scroll, p.originX
			res.MaxCanvas = int(uint64(opt.MaxMemory) / 2 / 4)
			res.Layers = opt.frame == nil && p.unlayered == 0 && !p.view
			p.unlayered = max(p.unlayered-1, 0)
			res.Flat = p.flat
		}
		res.Scrolls, res.ShowOption, res.Look = p.scrolls, p.showOpts, p.vbar.boxLook()
		res.RingOption = 0
		if b := p.lists[p.doc.Focus]; b != nil && p.doc.Focused {
			res.RingOption = b.ring.ref()
		}
		res.Spin = layout.SpinPress{Box: p.events.spinning.ref(), Down: p.events.spinDown}
		res.Part = p.partLook()
		res.Shown, res.Remembered = p.content.shown, p.content.sizes
		if p.live && !p.full && opt.frame == nil {
			res.Flow = &p.flow
		}
	}
	p.canvasFonts(&env, faces, cjk, emoji)
	p.canvasImages(res, images)
	p.videoImages(res, images)
	scratch.Reset()
	st.Images = mono.Since(t)

	t = mono.Now()
	list := layout.Layout(doc, fc, frameArena, scratch, opt.Width, opt.Height, res)
	scratch.Reset()
	if queries {
		// Container queries see the sizes the last layout gave their
		// containers: style and lay out again until they settle. A live
		// page starts from those of its last render, which the first
		// layout gave again if it needs no other pass.
		if !kept {
			p.containers.reset()
		}
		env.ContainerSize = p.containers.size
		for range maxContainerPasses {
			if !p.containers.update(doc, p.sheetKey, list.Containers.Slice()) {
				break
			}
			if p.live && !p.full {
				env.Containers = p.containers.id()
			}
			style.Ungenerate(doc)
			st.Styles = p.styler.Compute(doc, styleArena, scratch, env)
			scratch.Reset()
			frameArena.Reset()
			list = layout.Layout(doc, fc, frameArena, scratch, opt.Width, opt.Height, res)
			scratch.Reset()
		}
	} else {
		p.containers.reset()
	}
	for i := 0; list.Autos.Len() > 0; i++ {
		if res == nil {
			res = &layout.Resources{Fonts: faces, CJK: cjk, Emoji: emoji}
		}
		if !p.showContent(list, res, p.scroll) {
			break
		}
		if i == maxContentPasses {
			// Those still coming near, inside the boxes shown last, are
			// laid out in the next frame.
			if p.live {
				p.dirty, p.relayout = true, true
			}
			break
		}
		frameArena.Reset()
		list = layout.Layout(doc, fc, frameArena, scratch, opt.Width, opt.Height, res)
		scratch.Reset()
	}
	// Boxes whose overflow auto overflows show scroll bars, whose room
	// lays them out again.
	for i := 0; i < maxBarPasses && p.wantBars(list); i++ {
		env.Bars = p.bars
		style.Ungenerate(doc)
		st.Styles = p.styler.Compute(doc, styleArena, scratch, env)
		scratch.Reset()
		frameArena.Reset()
		list = layout.Layout(doc, fc, frameArena, scratch, opt.Width, opt.Height, res)
		scratch.Reset()
	}
	if res != nil && res.Scrolled {
		// Room for the viewport's scroll bars narrows and shortens it: lay
		// out again, once, if that changes which it shows, as Blink lays
		// out again with them frozen.
		if v, h := p.viewBars(list); v != p.vbar.on || h != p.vbar.hon {
			p.vbar.on, p.vbar.hon, res.Bar, res.HBar = v, h, v, h
			frameArena.Reset()
			list = layout.Layout(doc, fc, frameArena, scratch, opt.Width, opt.Height, res)
			scratch.Reset()
		}
	}
	for range maxFlatten {
		if res == nil || !res.Layers || !list.Unlayered || !p.flatten(list) {
			break
		}
		res.Flat = p.flat
		frameArena.Reset()
		list = layout.Layout(doc, fc, frameArena, scratch, opt.Width, opt.Height, res)
		scratch.Reset()
	}
	if res != nil && res.Layers && list.Unlayered {
		p.layerless()
		res.Layers = false
		frameArena.Reset()
		list = layout.Layout(doc, fc, frameArena, scratch, opt.Width, opt.Height, res)
		scratch.Reset()
	} else if list.FixedLayers.Len() > 0 {
		p.layerMisses = 0
	}
	if res != nil && res.Scrolled && res.OriginX != p.originX {
		p.originX, p.scrollX = res.OriginX, res.ScrollX
	}
	st.Layout, st.Commands = mono.Since(t), list.Len()
	return list
}

// maxFlatten is how many times a render lays the page out again for the
// sticky boxes it places with the rest rather than apart.
const maxFlatten = 4

// flatten has the next layouts place the sticky boxes the list asks to
// with the rest, reporting whether it adds any.
func (p *Page) flatten(l *layout.List) bool {
	added := false
	for _, n := range l.Flatten.Slice() {
		if !p.flat[n] {
			if p.flat == nil {
				p.flat = map[dom.Ref]bool{}
			}
			p.flat[n], added = true, true
		}
	}
	return added
}

// layerless lays the page out without keeping its fixed boxes apart for
// the next layouts, as something paints over or among them.
func (p *Page) layerless() {
	p.layerMisses = min(p.layerMisses+1, 6)
	p.unlayered = 1<<p.layerMisses - 1
}

// canvasHeight is the height of the canvas the laid out page is painted
// on: the page's, at least MinHeight, at most MaxHeight.
func (p *Page) canvasHeight() int {
	return min(max(p.list.Height, p.opt.MinHeight, 1), p.opt.MaxHeight)
}

// canvasWidth is how wide the page's canvas is: the viewport's, or as
// wide as what it scrolls across where that is wider, as Chrome's layer
// of the page is, up to half the memory the page may take; what is past
// that scrolls into view blank.
func (p *Page) canvasWidth() int {
	if p.list == nil || !(p.live || p.view) || !p.opt.Scrolled {
		return p.opt.Width
	}
	if p.list.RTL {
		// It holds what a right-to-left viewport scrolls across, which
		// layout keeps within that memory.
		return p.list.OriginX + p.opt.Width
	}
	most := int(uint64(p.opt.MaxMemory) / 2 / (4 * uint64(p.canvasHeight())))
	return max(p.opt.Width, min(p.list.ScrollW, most))
}

// paint paints the laid out page into its image.
func (p *Page) paint() error {
	opt, doc, fc, scratch, list, st := &p.opt, p.doc, p.fc, &p.scratch, p.list, &p.Stats
	fresh := p.unpainted
	p.unpainted = false
	t := mono.Now()
	w, h := p.canvasWidth(), p.canvasHeight()
	size := uint64(w) * uint64(h) * 4
	if size > uint64(opt.MaxMemory) {
		return fmt.Errorf("page: %dx%d canvas exceeds the memory limit", w, h)
	}
	list.GrayText = list.GrayText || opt.GrayText
	whole := list
	if list.Planes.Len()+list.FixedLayers.Len() > 0 {
		under := list.Without(scratch)
		list = &under
	}
	popt := paint.Options{Workers: opt.Workers, Tile: list.Tile}
	var fb []byte
	if p.live && opt.frame == nil {
		if !p.paintingAhead {
			p.keptLayers.Frame()
		}
		if !p.full {
			popt.Layers = &p.keptLayers
		}
		fb = p.canvas(list, w, h, fresh, &popt)
	} else {
		fb = p.mem.Slice(p.frameArena.AllocUninit(uint32(size), 64), uint32(size))
	}
	if c := opt.frame; c != nil {
		frameCanvas(c, list, fb, w, h)
		popt.Over = true
		if c.same {
			popt.LCD, popt.Shift = c.lcd && !list.GrayText, [2]int{int(c.x), int(c.y)}
		} else {
			popt.LCD = !list.GrayText && list.Background>>24 == 0xff
		}
	}
	if list.Frames.Len() > 0 {
		fp := &framePainter{doc: doc, list: list, mem: p.mem, opt: opt, live: p.liveFrames, views: p.frameViews, page: p}
		fp.tmp.Init(p.mem)
		if opt.frame != nil {
			fp.ctx = *opt.frame
		} else {
			fp.ctx.origin = []byte(opt.BaseURL)
			fp.ctx.urls[0] = fnv(withoutFragment(fp.ctx.origin))
		}
		popt.Frame = fp.paint
	}
	paint.Paint(list, fc, p.mem, fb, w, h, scratch, popt)
	for i, b := range popt.Bands {
		p.valid[i] |= b
	}
	if p.viewsStale {
		p.viewsStale = false
		p.changed()
	}
	scratch.Reset()
	p.img = image.RGBA{Pix: fb, Stride: 4 * w, Rect: image.Rect(0, 0, w, h)}
	if p.live && opt.frame == nil {
		p.paintFaders(whole, w, h, fresh)
		scratch.Reset()
		if fresh && whole.FixedLayers.Len() > 0 {
			p.paintFixed(whole)
			scratch.Reset()
		}
	}
	st.Paint = mono.Since(t)
	st.PageBytes = p.mem.Size()
	return nil
}

// ungenerate gives the tree back as the document has it, undoing what
// styling changed in it, before the document is read or changed.
func (p *Page) ungenerate() {
	if p.generated {
		style.Ungenerate(p.doc)
		p.doc.Unflatten()
		p.detachUses()
		p.flatArena.Reset()
		p.generated = false
	}
}

// Image is the rendered page. Its pixels are page memory: valid until Close,
// or for a page from Open, until the next Render that renders again. A
// page with Scrolled may draw the boxes fixed in its viewport apart, over
// its image, as only DrawViewport shows them.
func (p *Page) Image() *image.RGBA {
	if (p.redraw || p.viewsDue) && p.live {
		p.renderAgain(false)
	}
	if (p.unpainted || !p.paintedVisible()) && p.list != nil && p.failed == nil {
		if err := p.paintSafe(); err != nil {
			p.img = image.RGBA{}
		}
	}
	return &p.img
}

// paintedVisible reports whether the rows SetVisible asks for are painted.
func (p *Page) paintedVisible() bool {
	if len(p.img.Pix) == 0 || !p.live || p.valid == nil {
		return true
	}
	b0, b1 := p.visibleBands(p.img.Rect.Dy())
	for b := b0; b < b1; b++ {
		if p.valid[b>>6]&(1<<(b&63)) == 0 {
			return false
		}
	}
	return p.fadersPainted()
}

// visibleBands are the bands of an h pixel tall canvas SetVisible asks
// for, all if it asks for none.
func (p *Page) visibleBands(h int) (b0, b1 int) {
	nb := paint.Bands(h)
	v := p.visible
	if v[1] <= v[0] {
		return 0, nb
	}
	return min(max(v[0], 0)/paint.BandRows, nb), min((max(v[1], 0)+paint.BandRows-1)/paint.BandRows, nb)
}

// canvas is a live page's w×h canvas, kept from paint to paint, with
// popt.Bands the bands of it SetVisible asks for that do not hold what
// the list draws: if fresh, the list was not painted into it yet, and
// the bands it draws otherwise than the one before are painted again.
func (p *Page) canvas(list *layout.List, w, h int, fresh bool, popt *paint.Options) []byte {
	nb := paint.Bands(h)
	words := (nb + 63) / 64
	if p.fb == nil || p.fbW != w || p.fbH != h {
		p.fbArena.Reset()
		size := uint32(w * h * 4)
		p.fbRef = p.fbArena.AllocUninit(size, 64)
		p.fb = p.mem.Slice(p.fbRef, size)
		p.hashes = u64s(p.mem, p.fbArena.Alloc(uint32(8*nb), 8), nb)
		p.painted = u64s(p.mem, p.fbArena.Alloc(uint32(8*nb), 8), nb)
		p.valid = u64s(p.mem, p.fbArena.Alloc(uint32(8*words), 8), words)
		p.kept = u64s(p.mem, p.fbArena.AllocUninit(uint32(8*words), 8), words)
		for i := range p.kept {
			p.kept[i] = ^uint64(0)
		}
		p.fbW, p.fbH, fresh = w, h, true
	}
	if fresh {
		hs := u64s(p.mem, p.scratch.AllocUninit(uint32(8*nb), 8), nb)
		paint.Hashes(list, p.mem, w, h, hs)
		for b, v := range hs {
			if v != p.hashes[b] {
				p.valid[b>>6] &^= 1 << (b & 63)
			}
		}
		copy(p.hashes, hs)
		if p.full {
			clear(p.valid)
		}
	}
	set := u64s(p.mem, p.scratch.Alloc(uint32(8*words), 8), words)
	b0, b1 := p.visibleBands(h)
	for b := b0; b < b1; b++ {
		if p.valid[b>>6]&(1<<(b&63)) == 0 {
			set[b>>6] |= 1 << (b & 63)
		}
	}
	paint.Widen(list, p.mem, set, w, h)
	for b := range nb {
		if p.full || set[b>>6]&(1<<(b&63)) != 0 {
			p.painted[b]++
			p.kept[b>>6] |= 1 << (b & 63)
		}
	}
	if !p.full && !p.paintingAhead {
		p.discardFar(b0, b1, w, h)
	}
	popt.Bands = set
	if p.full {
		popt.Bands = nil
	}
	return p.fb
}

// interestPadding is how far from the viewport Chrome keeps the tiles of a
// layer (cc's tiling_interest_area_padding), in px.
const interestPadding = 3000

// discardFar gives back the memory of the canvas's bands farther from bands
// [b0, b1) than interestPadding and the rows painted ahead, as Chrome drops
// the tiles out of its interest area, so that a long page holds the canvas
// about its viewport rather than all of it. They no longer hold what they
// draw, and are painted again when they are shown.
func (p *Page) discardFar(b0, b1, w, h int) {
	nb := paint.Bands(h)
	if b0 == 0 && b1 == nb {
		return
	}
	m := (max(interestPadding, p.ahead, p.aheadRows) + paint.BandRows - 1) / paint.BandRows
	lo, hi := max(b0-m, 0), min(b1+m, nb)
	row := w * 4 * paint.BandRows
	drop := func(from, to int) {
		for b := from; b < to; b++ {
			if p.kept[b>>6]&(1<<(b&63)) == 0 {
				continue
			}
			e := b
			for e < to && p.kept[e>>6]&(1<<(e&63)) != 0 {
				p.kept[e>>6] &^= 1 << (e & 63)
				p.valid[e>>6] &^= 1 << (e & 63)
				e++
			}
			p.mem.Discard(p.fbRef+pagemem.Ref(b*row), uint32(min(e*row, len(p.fb))-b*row))
			b = e
		}
	}
	drop(0, lo)
	drop(hi, nb)
}

// plane is a transparent canvas, w×h, DrawViewport draws over the page:
// fixed layers [lo, hi) of the list, boxes fixed in the viewport, on one
// the viewport's size, or a box sticky in it, Stickies[sticky], on one
// its own. hashes are those of its bands (see paint.Hashes), and bd the
// backdrop it starts with, if it does.
type plane struct {
	lo, hi, sticky int
	w, h           int
	// reach is set for a plane painted as far as what it draws reaches
	// past the viewport, for a draw of the whole document; its first
	// pixel is then (-ox, -oy) in the viewport.
	reach  bool
	ox, oy int
	pix    []byte
	hashes []uint64
	bd     *compose.Backdrop
}

// fader is the plane a box Chrome composites for its opacity, or the
// content it composites over a fixed layer, is drawn on, plane i of the
// list: rows top.. of the page's canvas, rows of them, its width. hashes
// are those of its bands, the canvas's from band top/BandRows on, valid
// the bands that hold what they draw, and bd the backdrop it starts
// with, if it does.
type fader struct {
	top, rows int
	pix       []byte
	hashes    []uint64
	valid     []uint64
	bd        *compose.Backdrop
}

// paintFaders paints the planes of l, the boxes it draws apart for their
// opacity and the content composited over its fixed layers, on a w×h
// canvas: in the bands SetVisible asks for that do not hold what they
// draw, those that hash otherwise if fresh, the list not painted yet.
func (p *Page) paintFaders(l *layout.List, w, h int, fresh bool) {
	qs := l.Planes.Slice()
	if len(qs) == 0 && len(p.faders) == 0 {
		return
	}
	fs := make([]fader, len(qs))
	realloc := p.full || w != p.fadeW || len(fs) != len(p.faders)
	for i, q := range qs {
		top := max(int(q.Rect[1]), 0) / paint.BandRows * paint.BandRows
		end := min((int(q.Rect[3])+paint.BandRows-1)/paint.BandRows*paint.BandRows, h)
		fs[i] = fader{top: top, rows: max(end-top, 0)}
		realloc = realloc || fs[i].top != p.faders[i].top || fs[i].rows != p.faders[i].rows
	}
	if realloc {
		p.fadeArena.Reset()
		p.fadeW = w
		for i := range fs {
			f := &fs[i]
			size := uint32(4 * w * f.rows)
			f.pix = p.mem.Slice(p.fadeArena.AllocUninit(size, 64), size)
			nb := paint.Bands(f.rows)
			f.hashes = u64s(p.mem, p.fadeArena.Alloc(uint32(8*nb), 8), nb)
			f.valid = u64s(p.mem, p.fadeArena.Alloc(uint32(8*((nb+63)/64)), 8), (nb+63)/64)
		}
		fresh = true
	} else {
		for i := range fs {
			fs[i].pix, fs[i].hashes, fs[i].valid, fs[i].bd = p.faders[i].pix, p.faders[i].hashes, p.faders[i].valid, p.faders[i].bd
		}
	}
	p.faders = fs
	nb := paint.Bands(h)
	words := (nb + 63) / 64
	v0, v1 := p.visibleBands(h)
	for i := range fs {
		f := &fs[i]
		if f.rows == 0 {
			continue
		}
		sub := l.PlaneList(i)
		b0 := f.top / paint.BandRows
		if fresh {
			f.bd = nil
			if c := l.BackdropAt(qs[i].Lo); c != nil {
				f.bd = paint.ComposedBackdrop(l, p.mem, c, w, f.rows, f.top)
			}
			hs := u64s(p.mem, p.scratch.AllocUninit(uint32(8*nb), 8), nb)
			paint.Hashes(&sub, p.mem, w, h, hs)
			for k := range f.hashes {
				v := hs[b0+k]
				if v == 0 {
					v = 1
				}
				if v != f.hashes[k] || p.full {
					f.valid[k>>6] &^= 1 << (k & 63)
					f.hashes[k] = v
				}
			}
		}
		set := u64s(p.mem, p.scratch.Alloc(uint32(8*words), 8), words)
		some := false
		for k := max(v0-b0, 0); k < min(v1-b0, len(f.hashes)); k++ {
			if f.valid[k>>6]&(1<<(k&63)) == 0 {
				b := b0 + k
				set[b>>6] |= 1 << (b & 63)
				some = true
			}
		}
		if !some {
			continue
		}
		// The bands painted with them are cleared and hold what they
		// draw too.
		paint.Widen(&sub, p.mem, set, w, h)
		for k := range f.hashes {
			if b := b0 + k; set[b>>6]&(1<<(b&63)) != 0 {
				f.valid[k>>6] |= 1 << (k & 63)
				clear(f.pix[4*w*k*paint.BandRows : 4*w*min((k+1)*paint.BandRows, f.rows)])
			}
		}
		popt := paint.Options{Workers: p.opt.Workers, Over: true, LCD: !l.GrayText, Bands: set, Top: f.top, Tile: l.Tile}
		if q := &qs[i]; q.Content {
			// In the tiles of its own layer, from its corner.
			org := [2]int{-int(q.Org[0]), -int(q.Org[1])}
			size := [2]int{int(q.Rect[2] - q.Org[0]), int(q.Rect[3] - q.Org[1])}
			popt.Org, popt.Shift, popt.Tile, popt.Size = org, org, scan.TileSize(size[0], size[1]), size
		}
		paint.Paint(&sub, p.fc, p.mem, f.pix, w, h, &p.scratch, popt)
	}
}

// fadersPainted reports whether the planes of the list hold what they
// draw in the bands SetVisible asks for.
func (p *Page) fadersPainted() bool {
	v0, v1 := p.visibleBands(p.img.Rect.Dy())
	for i := range p.faders {
		f := &p.faders[i]
		b0 := f.top / paint.BandRows
		for k := max(v0-b0, 0); k < min(v1-b0, len(f.hashes)); k++ {
			if f.valid[k>>6]&(1<<(k&63)) == 0 {
				return false
			}
		}
	}
	return true
}

// faderVersions are the versions of fader f's bands, as compose.Layer
// has them: its hashes where they hold what they draw.
func (p *Page) faderVersions(f *fader) []uint64 {
	vs := u64s(p.mem, p.barArena.AllocUninit(uint32(8*len(f.hashes)), 8), len(f.hashes))
	for k, v := range f.hashes {
		if f.valid[k>>6]&(1<<(k&63)) == 0 || p.full {
			v = 0
		}
		vs[k] = v
	}
	return vs
}

// planesOf are the planes the fixed layers of l are drawn on, the
// viewport w×h, in the order they are drawn, without their canvases:
// the boxes fixed in the viewport that Order paints one after the other
// share one, but for one that starts with a backdrop.
func planesOf(l *layout.List, w, h int) []plane {
	var ps []plane
	fs := l.FixedLayers.Slice()
	for i := 0; i < len(fs); {
		if k := int(fs[i].Sticky); k >= 0 {
			ps = append(ps, plane{lo: i, hi: i + 1, sticky: k, w: max(int(fs[i].Rect[2]), 1), h: max(int(fs[i].Rect[3]), 1)})
			i++
			continue
		}
		j := i + 1
		for j < len(fs) && fs[j].Sticky < 0 && fs[j].Lo == fs[j-1].Hi && l.BackdropAt(fs[j].Lo) == nil {
			j++
		}
		ps = append(ps, plane{lo: i, hi: j, sticky: -1, w: w, h: h})
		i = j
	}
	return ps
}

// paintFixed paints the boxes l draws apart on their planes, again in
// the bands that hash otherwise.
func (p *Page) paintFixed(l *layout.List) {
	over := *l
	over.Background, over.Backdrops, over.Frames = 0, 0, pagemem.Vec[layout.Frame]{}
	ps := planesOf(l, p.opt.Width, p.opt.Height)
	fresh := p.full || len(ps) != len(p.planes)
	for i := range ps {
		if fresh {
			break
		}
		q := &p.planes[i]
		fresh = ps[i].sticky != q.sticky || ps[i].w != q.w || ps[i].h != q.h || ps[i].hi-ps[i].lo != q.hi-q.lo
	}
	if fresh {
		p.fixArena.Reset()
		for i := range ps {
			q := &ps[i]
			size := uint32(q.w * q.h * 4)
			q.pix = p.mem.Slice(p.fixArena.Alloc(size, 64), size)
			nb := paint.Bands(q.h)
			q.hashes = u64s(p.mem, p.fixArena.Alloc(uint32(8*nb), 8), nb)
		}
	} else {
		for i := range ps {
			ps[i].pix, ps[i].hashes = p.planes[i].pix, p.planes[i].hashes
		}
	}
	p.planes = ps
	for i := range ps {
		q := &ps[i]
		lo, hi := l.FixedLayers.At(q.lo), l.FixedLayers.At(q.hi-1)
		if c := l.BackdropAt(lo.Lo); c != nil {
			q.bd = paint.ComposedBackdrop(l, p.mem, c, q.w, q.h, 0)
		}
		sub := over
		sub.Order = l.Order.From(int(lo.Lo))
		sub.Order.Truncate(int(hi.Hi - lo.Lo))
		nb := paint.Bands(q.h)
		words := (nb + 63) / 64
		hs := u64s(p.mem, p.scratch.AllocUninit(uint32(8*nb), 8), nb)
		paint.Hashes(&sub, p.mem, q.w, q.h, hs)
		set := u64s(p.mem, p.scratch.Alloc(uint32(8*words), 8), words)
		some := false
		for b, v := range hs {
			if fresh || v != q.hashes[b] {
				set[b>>6] |= 1 << (b & 63)
				clear(q.pix[4*q.w*b*paint.BandRows : 4*q.w*min((b+1)*paint.BandRows, q.h)])
				some = true
			}
		}
		copy(q.hashes, hs)
		if !some {
			continue
		}
		p.paintPlane(l, q, set, &p.keptLayers)
	}
}

// paintPlane paints the fixed layers of l that plane q holds on it, in
// the bands set has, all if nil, each in the tiles of its own layer, from
// its corner, keeping transformed groups' layers in kept if not nil.
func (p *Page) paintPlane(l *layout.List, q *plane, set []uint64, kept *paint.Layers) {
	for j := q.lo; j < q.hi; j++ {
		one := l.Layer(j)
		f := l.FixedLayers.At(j)
		org := [2]int{-int(f.Org[0]) - q.ox, -int(f.Org[1]) - q.oy}
		size := [2]int{int(f.Rect[2] - f.Org[0]), int(f.Rect[3] - f.Org[1])}
		paint.Paint(&one, p.fc, p.mem, q.pix, q.w, q.h, &p.scratch, paint.Options{Workers: p.opt.Workers, Over: true, LCD: !l.GrayText, Bands: set, Org: org, Shift: org,
			Tile: scan.TileSize(size[0], size[1]), Size: size, Layers: kept})
	}
}

// reachingPlanes are the planes of the boxes fixed in the viewport,
// painted again in scratch memory as far as what they draw reaches past
// it, which a draw of the whole document shows, as Chrome shows it in a
// screenshot beyond the viewport: above and left of it as far as the page
// is scrolled; nil if nothing reaches past it.
func (p *Page) reachingPlanes() []plane {
	l := p.list
	if l == nil || l.FixedLayers.Len() == 0 || len(p.planes) == 0 || p.planes[len(p.planes)-1].hi > l.FixedLayers.Len() {
		return nil
	}
	var ps []plane
	for i, q := range p.planes {
		if q.sticky >= 0 || q.w != p.opt.Width || q.h != p.opt.Height {
			continue
		}
		x0, y0, x1, y1 := 0, 0, q.w, q.h
		for j := q.lo; j < q.hi; j++ {
			r := l.FixedLayers.At(j).Rect
			x0, y0, x1, y1 = min(x0, int(r[0])), min(y0, int(r[1])), max(x1, int(r[2])), max(y1, int(r[3]))
		}
		x0, y0 = max(x0, -p.scrollX), max(y0, -p.scroll)
		bd := l.BackdropAt(l.FixedLayers.At(q.lo).Lo)
		ox, oy := -x0, -y0
		if (ox != 0 || oy != 0) && (bd != nil || !l.MoveLayers(q.lo, q.hi, int32(ox), int32(oy))) {
			ox, oy = 0, 0
		}
		if ox == 0 && oy == 0 && x1 == q.w && y1 == q.h {
			continue
		}
		if ps == nil {
			ps = slices.Clone(p.planes)
		}
		w, h := x1+ox, y1+oy
		size := uint32(w * h * 4)
		r := &ps[i]
		r.w, r.h, r.reach, r.ox, r.oy = w, h, true, ox, oy
		r.pix = p.mem.Slice(p.scratch.Alloc(size, 64), size)
		r.hashes = nil
		if bd != nil {
			r.bd = paint.ComposedBackdrop(l, p.mem, bd, w, h, 0)
		}
		p.paintPlane(l, r, nil, nil)
		if ox != 0 || oy != 0 {
			l.MoveLayers(q.lo, q.hi, int32(-ox), int32(-oy))
		}
	}
	return ps
}

// setList makes l the page's display list.
func (p *Page) setList(l *layout.List) {
	p.list, p.placer = l, nil
	p.boxes, p.boxesOK, p.scrollerAt = p.boxes[:0], false, nil
	p.lcp.list++
}

// boxesOf are the indices of the CmdBox records of node n in the list.
func (p *Page) boxesOf(n dom.Ref) []int32 {
	cmds := p.list.Cmds.Slice()
	if !p.boxesOK {
		p.boxesOK = true
		for i := range cmds {
			if cmds[i].Kind == layout.CmdBox {
				p.boxes = append(p.boxes, int32(i))
			}
		}
		slices.SortStableFunc(p.boxes, func(a, b int32) int { return cmp.Compare(cmds[a].Mask, cmds[b].Mask) })
	}
	at := pagemem.Ref(n)
	i, _ := slices.BinarySearchFunc(p.boxes, at, func(j int32, at pagemem.Ref) int { return cmp.Compare(cmds[j].Mask, at) })
	j := i
	for j < len(p.boxes) && cmds[p.boxes[j]].Mask == at {
		j++
	}
	return p.boxes[i:j]
}

func u64s(m *pagemem.Memory, ref pagemem.Ref, n int) []uint64 {
	return unsafe.Slice((*uint64)(m.Ptr(ref)), n)
}

// paintSafe is paint, a page out of memory failing it.
func (p *Page) paintSafe() (err error) {
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(error)
			if !ok || !errors.Is(e, pagemem.ErrOutOfMemory) {
				panic(r)
			}
			p.failed, err = e, e
		}
	}()
	return p.paint()
}

// Close releases the page's memory. Closing it again does nothing.
func (p *Page) Close() error {
	if p.closed {
		return nil
	}
	p.closed = true
	p.img = image.RGBA{}
	if p.pdfView != nil {
		p.pdfView.Close()
		p.pdfView = nil
	}
	// It lets go of what its embedder gave it, which the node objects of a
	// script engine, holding their nodes and so the page as long as they
	// live, would keep: its listeners, hooks and callbacks.
	p.events = events{}
	p.onCollect, p.onNavigate, p.onConsole, p.onPost, p.onFormData = nil, nil, nil, nil, nil
	p.onFaceReset, p.onFaceRestore, p.onPickFiles, p.onEdit = nil, nil, nil, nil
	p.onFullscreenRemoved, p.onLeaving, p.onTask, p.onTimerTask = nil, nil, nil, nil
	p.opt.Resources, p.opt.OpenFile, p.opt.Referred, p.opt.Timing = nil, nil, nil, nil
	p.opt.Script, p.opt.Started, p.opt.blobs = nil, nil, nil
	p.liveFrames, p.frameViews = nil, nil
	p.toplayer.watchers.fire = nil
	if d := p.doc; d != nil {
		d.FrameOwner, d.FrameNames, d.Designing, d.Pattern, d.AbsoluteURL = nil, nil, nil, nil, nil
		d.WatchDocumentNames(nil)
	}
	return putMemory(p.mem)
}

// Page memories are recycled through a small pool instead of being unmapped:
// a fresh mapping costs a page fault, and the kernel zeroing a page, on the
// first touch of every page, which is most of the cost of rendering a small
// page.
const (
	pooled       = 4
	keepResident = 32 << 20
)

var memPool = make(chan *pagemem.Memory, pooled)

func takeMemory(max int) (*pagemem.Memory, error) {
	want := (uint64(max) + pagemem.PageSize - 1) / pagemem.PageSize * pagemem.PageSize
	for {
		select {
		case m := <-memPool:
			if m.Max() == want {
				return m, nil
			}
			m.Close()
		default:
			return pagemem.New(max)
		}
	}
}

func putMemory(m *pagemem.Memory) error {
	if err := m.Recycle(keepResident); err != nil {
		return errors.Join(err, m.Close())
	}
	select {
	case memPool <- m:
		return nil
	default:
		return m.Close()
	}
}

// styleOf is element n's style ref, 0 if it has none.
func (p *Page) styleOf(n dom.Ref) pagemem.Ref {
	return p.doc.Aux(n)
}

// hiddenStyle styles element n, inside one with display: none, which
// has no style in the tree, as the last render styled the others: 0 if
// it is in none that render saw.
func (p *Page) hiddenStyle(n dom.Ref) (r pagemem.Ref) {
	p.styleAgain(func() { r = p.styler.Hidden(p.doc, n, &p.scratch) })
	return r
}

// customStyle is the computed value of custom property name on element n,
// as the last render styled it.
func (p *Page) customStyle(n dom.Ref, name string) (v string) {
	p.styleAgain(func() { v = p.styler.Custom(p.doc, n, name, &p.scratch) })
	return v
}

// styleAgain runs f, which styles elements again as the last render did,
// in p.scratch, unless the page is not live and rendered.
func (p *Page) styleAgain(f func()) {
	if !p.live || !p.rendered || p.failed != nil {
		return
	}
	var err error
	defer p.failOutOfMemory(&err)
	defer p.scratch.Reset()
	if p.doc.Shadows() > 0 && !p.generated {
		// Elements are styled from what they are in the flat tree.
		p.doc.Flatten(&p.flatArena)
		p.generated = true
		defer p.ungenerate()
	}
	f()
}

// parserScript gives Options.Script script n, which the parser has just
// closed.
func (p *Page) parserScript(n dom.Ref, in *html.Input) {
	if p.shadowsDue {
		// Chrome has attached the declarative shadow roots before.
		p.shadowsDue = false
		p.doc.AttachShadows()
	}
	p.syncBase(true)
	p.dirty, p.relayout, p.touchedAll = true, true, true
	p.busy++
	defer func() { p.busy-- }()
	p.opt.Script(p.node(n), func(s string) {
		p.ungenerate()
		in.Write([]byte(s))
		p.dirty, p.relayout, p.touchedAll = true, true, true
	})
	p.ungenerate()
}
