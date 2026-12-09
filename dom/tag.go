package dom

import "unsafe"

// Tag is an element's name, interned: every element of the HTML standard
// (current and obsolete) and the SVG and MathML names the parser treats
// specially. Other names are TagUnknown and keep their bytes in the node.
// A Tag says nothing about namespace: an SVG <title> is TagTitle in NSSVG.
type Tag uint8

const (
	TagNone Tag = iota
	TagUnknown
	TagA
	TagAbbr
	TagAcronym
	TagAddress
	TagAnnotationXML
	TagApplet
	TagArea
	TagArticle
	TagAside
	TagAudio
	TagB
	TagBase
	TagBasefont
	TagBdi
	TagBdo
	TagBgsound
	TagBig
	TagBlink
	TagBlockquote
	TagBody
	TagBr
	TagButton
	TagCanvas
	TagCaption
	TagCenter
	TagCite
	TagCode
	TagCol
	TagColgroup
	TagData
	TagDatalist
	TagDd
	TagDel
	TagDesc
	TagDetails
	TagDfn
	TagDialog
	TagDir
	TagDiv
	TagDl
	TagDt
	TagEm
	TagEmbed
	TagFieldset
	TagFigcaption
	TagFigure
	TagFont
	TagFooter
	TagForeignObject
	TagForm
	TagFrame
	TagFrameset
	TagH1
	TagH2
	TagH3
	TagH4
	TagH5
	TagH6
	TagHead
	TagHeader
	TagHgroup
	TagHr
	TagHTML
	TagI
	TagIframe
	TagImage
	TagImg
	TagInput
	TagIns
	TagIsindex
	TagKbd
	TagKeygen
	TagLabel
	TagLegend
	TagLi
	TagLink
	TagListing
	TagMain
	TagMalignmark
	TagMap
	TagMark
	TagMarquee
	TagMath
	TagMenu
	TagMenuitem
	TagMeta
	TagMeter
	TagMglyph
	TagMi
	TagMn
	TagMo
	TagMs
	TagMtext
	TagMulticol
	TagNav
	TagNextid
	TagNobr
	TagNoembed
	TagNoframes
	TagNoscript
	TagObject
	TagOl
	TagOptgroup
	TagOption
	TagOutput
	TagP
	TagParam
	TagPicture
	TagPlaintext
	TagPre
	TagProgress
	TagQ
	TagRb
	TagRp
	TagRt
	TagRtc
	TagRuby
	TagS
	TagSamp
	TagScript
	TagSearch
	TagSection
	TagSelect
	TagSelectedcontent
	TagSlot
	TagSmall
	TagSource
	TagSpacer
	TagSpan
	TagStrike
	TagStrong
	TagStyle
	TagSub
	TagSummary
	TagSup
	TagSvg
	TagTable
	TagTbody
	TagTd
	TagTemplate
	TagTextarea
	TagTfoot
	TagTh
	TagThead
	TagTime
	TagTitle
	TagTr
	TagTrack
	TagTt
	TagU
	TagUl
	TagVar
	TagVideo
	TagWbr
	TagXmp
	tagCount
)

// tagNames are the lower-case names the tokenizer produces; the camel-case
// SVG spelling of foreignObject is stored in the node.
var tagNames = [tagCount]string{
	TagA: "a", TagAbbr: "abbr", TagAcronym: "acronym", TagAddress: "address",
	TagAnnotationXML: "annotation-xml", TagApplet: "applet", TagArea: "area", TagArticle: "article",
	TagAside: "aside", TagAudio: "audio", TagB: "b", TagBase: "base", TagBasefont: "basefont",
	TagBdi: "bdi", TagBdo: "bdo", TagBgsound: "bgsound", TagBig: "big", TagBlink: "blink",
	TagBlockquote: "blockquote", TagBody: "body", TagBr: "br", TagButton: "button",
	TagCanvas: "canvas", TagCaption: "caption", TagCenter: "center", TagCite: "cite",
	TagCode: "code", TagCol: "col", TagColgroup: "colgroup", TagData: "data",
	TagDatalist: "datalist", TagDd: "dd", TagDel: "del", TagDesc: "desc", TagDetails: "details",
	TagDfn: "dfn", TagDialog: "dialog", TagDir: "dir", TagDiv: "div", TagDl: "dl", TagDt: "dt",
	TagEm: "em", TagEmbed: "embed", TagFieldset: "fieldset", TagFigcaption: "figcaption",
	TagFigure: "figure", TagFont: "font", TagFooter: "footer", TagForeignObject: "foreignobject",
	TagForm: "form", TagFrame: "frame", TagFrameset: "frameset", TagH1: "h1", TagH2: "h2",
	TagH3: "h3", TagH4: "h4", TagH5: "h5", TagH6: "h6", TagHead: "head", TagHeader: "header",
	TagHgroup: "hgroup", TagHr: "hr", TagHTML: "html", TagI: "i", TagIframe: "iframe",
	TagImage: "image", TagImg: "img", TagInput: "input", TagIns: "ins", TagIsindex: "isindex",
	TagKbd: "kbd", TagKeygen: "keygen", TagLabel: "label", TagLegend: "legend", TagLi: "li",
	TagLink: "link", TagListing: "listing", TagMain: "main", TagMalignmark: "malignmark",
	TagMap: "map", TagMark: "mark", TagMarquee: "marquee", TagMath: "math", TagMenu: "menu",
	TagMenuitem: "menuitem", TagMeta: "meta", TagMeter: "meter", TagMglyph: "mglyph",
	TagMi: "mi", TagMn: "mn", TagMo: "mo", TagMs: "ms", TagMtext: "mtext",
	TagMulticol: "multicol", TagNav: "nav", TagNextid: "nextid", TagNobr: "nobr",
	TagNoembed: "noembed", TagNoframes: "noframes", TagNoscript: "noscript", TagObject: "object",
	TagOl: "ol", TagOptgroup: "optgroup", TagOption: "option", TagOutput: "output", TagP: "p",
	TagParam: "param", TagPicture: "picture", TagPlaintext: "plaintext", TagPre: "pre",
	TagProgress: "progress", TagQ: "q", TagRb: "rb", TagRp: "rp", TagRt: "rt", TagRtc: "rtc",
	TagRuby: "ruby", TagS: "s", TagSamp: "samp", TagScript: "script", TagSearch: "search",
	TagSection: "section", TagSelect: "select", TagSelectedcontent: "selectedcontent",
	TagSlot: "slot", TagSmall: "small", TagSource: "source", TagSpacer: "spacer", TagSpan: "span",
	TagStrike: "strike", TagStrong: "strong", TagStyle: "style", TagSub: "sub",
	TagSummary: "summary", TagSup: "sup", TagSvg: "svg", TagTable: "table", TagTbody: "tbody",
	TagTd: "td", TagTemplate: "template", TagTextarea: "textarea", TagTfoot: "tfoot", TagTh: "th",
	TagThead: "thead", TagTime: "time", TagTitle: "title", TagTr: "tr", TagTrack: "track",
	TagTt: "tt", TagU: "u", TagUl: "ul", TagVar: "var", TagVideo: "video", TagWbr: "wbr",
	TagXmp: "xmp",
}

// tagKeys is an open-addressing hash table of the tag names of up to 8
// bytes, keyed by TagKey; longTags holds the rest.
var tagKeys, longTags = func() (tab [512]struct {
	key uint64
	tag Tag
}, long []Tag) {
	for t := TagA; t < tagCount; t++ {
		name := tagNames[t]
		if len(name) > 8 {
			long = append(long, t)
			continue
		}
		k := TagKey([]byte(name))
		h := tagSlot(k)
		for tab[h].key != 0 {
			h = (h + 1) & 511
		}
		tab[h].key, tab[h].tag = k, t
	}
	return tab, long
}()

// TagKey packs a name of up to 8 bytes into an integer, first byte lowest.
func TagKey(name []byte) uint64 {
	var k uint64
	for i := len(name) - 1; i >= 0; i-- {
		k = k<<8 | uint64(name[i])
	}
	return k
}

func tagSlot(k uint64) uint32 { return uint32((k * 0x9e3779b97f4a7c15) >> 55) }

// LookupTagKey interns the lower-case name of 1 to 8 bytes whose TagKey is k.
func LookupTagKey(k uint64) Tag {
	for h := tagSlot(k); ; h = (h + 1) & 511 {
		e := &tagKeys[h]
		if e.key == k {
			return e.tag
		}
		if e.key == 0 {
			return TagUnknown
		}
	}
}

func (t Tag) String() string {
	if t < tagCount && tagNames[t] != "" {
		return tagNames[t]
	}
	return "?"
}

// Name is the tag's lower-case name as bytes of a static string.
func (t Tag) Name() []byte {
	if t >= tagCount || tagNames[t] == "" {
		return nil
	}
	s := tagNames[t]
	return unsafe.Slice(unsafe.StringData(s), len(s))
}

// LookupTag interns a lower-case tag name.
func LookupTag(name []byte) Tag {
	switch {
	case len(name) == 0:
		return TagUnknown
	case len(name) <= 8:
		return LookupTagKey(TagKey(name))
	}
	for _, t := range longTags {
		if tagNames[t] == string(name) {
			return t
		}
	}
	return TagUnknown
}
