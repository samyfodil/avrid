package html

import (
	"unsafe"

	"github.com/samyfodil/avrid/dom"
)

func sbytes(s string) []byte { return unsafe.Slice(unsafe.StringData(s), len(s)) }

// equalLower reports whether a, lower-cased, equals b.
func equalLower(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if byte(lower(int(a[i]))) != b[i] {
			return false
		}
	}
	return true
}

const (
	fSpecial = 1 << iota
	fScope
	fImpliedEnd
	fImpliedEndAll
)

var tagFlags = [256]uint8{
	dom.TagAddress: fSpecial, dom.TagApplet: fSpecial | fScope, dom.TagArea: fSpecial,
	dom.TagArticle: fSpecial, dom.TagAside: fSpecial, dom.TagBase: fSpecial, dom.TagBasefont: fSpecial,
	dom.TagBgsound: fSpecial, dom.TagBlockquote: fSpecial, dom.TagBody: fSpecial, dom.TagBr: fSpecial,
	dom.TagButton: fSpecial, dom.TagCaption: fSpecial | fScope | fImpliedEndAll, dom.TagCenter: fSpecial,
	dom.TagCol: fSpecial, dom.TagColgroup: fSpecial | fImpliedEndAll, dom.TagDd: fSpecial | fImpliedEnd,
	dom.TagDetails: fSpecial, dom.TagDir: fSpecial, dom.TagDiv: fSpecial, dom.TagDl: fSpecial,
	dom.TagDt: fSpecial | fImpliedEnd, dom.TagEmbed: fSpecial, dom.TagFieldset: fSpecial,
	dom.TagFigcaption: fSpecial, dom.TagFigure: fSpecial, dom.TagFooter: fSpecial, dom.TagForm: fSpecial,
	dom.TagFrame: fSpecial, dom.TagFrameset: fSpecial, dom.TagH1: fSpecial, dom.TagH2: fSpecial,
	dom.TagH3: fSpecial, dom.TagH4: fSpecial, dom.TagH5: fSpecial, dom.TagH6: fSpecial,
	dom.TagHead: fSpecial, dom.TagHeader: fSpecial, dom.TagHgroup: fSpecial, dom.TagHr: fSpecial,
	dom.TagHTML: fSpecial | fScope, dom.TagIframe: fSpecial, dom.TagImg: fSpecial, dom.TagInput: fSpecial,
	dom.TagKeygen: fSpecial, dom.TagLi: fSpecial | fImpliedEnd, dom.TagLink: fSpecial,
	dom.TagListing: fSpecial, dom.TagMain: fSpecial, dom.TagMarquee: fSpecial | fScope,
	dom.TagMenu: fSpecial, dom.TagMeta: fSpecial, dom.TagNav: fSpecial, dom.TagNoembed: fSpecial,
	dom.TagNoframes: fSpecial, dom.TagNoscript: fSpecial, dom.TagObject: fSpecial | fScope,
	dom.TagOl: fSpecial, dom.TagOptgroup: fImpliedEnd, dom.TagOption: fImpliedEnd,
	dom.TagP: fSpecial | fImpliedEnd, dom.TagParam: fSpecial, dom.TagPlaintext: fSpecial,
	dom.TagPre: fSpecial, dom.TagRb: fImpliedEnd, dom.TagRp: fImpliedEnd, dom.TagRt: fImpliedEnd,
	dom.TagRtc: fImpliedEnd, dom.TagScript: fSpecial, dom.TagSearch: fSpecial, dom.TagSection: fSpecial,
	dom.TagSelect: fSpecial | fScope, dom.TagSource: fSpecial, dom.TagStyle: fSpecial,
	dom.TagSummary: fSpecial, dom.TagTable: fSpecial | fScope, dom.TagTbody: fSpecial | fImpliedEndAll,
	dom.TagTd: fSpecial | fScope | fImpliedEndAll, dom.TagTemplate: fSpecial | fScope,
	dom.TagTextarea: fSpecial, dom.TagTfoot: fSpecial | fImpliedEndAll,
	dom.TagTh: fSpecial | fScope | fImpliedEndAll, dom.TagThead: fSpecial | fImpliedEndAll,
	dom.TagTitle: fSpecial, dom.TagTr: fSpecial | fImpliedEndAll, dom.TagTrack: fSpecial,
	dom.TagUl: fSpecial, dom.TagWbr: fSpecial, dom.TagXmp: fSpecial,
}

// breaksOut reports whether a start tag t leaves foreign content.
func breaksOut(t dom.Tag) bool {
	switch t {
	case dom.TagB, dom.TagBig, dom.TagBlockquote, dom.TagBody, dom.TagBr, dom.TagCenter, dom.TagCode,
		dom.TagDd, dom.TagDiv, dom.TagDl, dom.TagDt, dom.TagEm, dom.TagEmbed, dom.TagH1, dom.TagH2,
		dom.TagH3, dom.TagH4, dom.TagH5, dom.TagH6, dom.TagHead, dom.TagHr, dom.TagI, dom.TagImg,
		dom.TagLi, dom.TagListing, dom.TagMenu, dom.TagMeta, dom.TagNobr, dom.TagOl, dom.TagP,
		dom.TagPre, dom.TagRuby, dom.TagS, dom.TagSmall, dom.TagSpan, dom.TagStrong, dom.TagStrike,
		dom.TagSub, dom.TagSup, dom.TagTable, dom.TagTt, dom.TagU, dom.TagUl, dom.TagVar:
		return true
	}
	return false
}

// svgTagName is the SVG element name for a lower-case tag name that has
// upper-case letters, or "".
func svgTagName(name []byte) string {
	switch string(name) {
	case "altglyph":
		return "altGlyph"
	case "altglyphdef":
		return "altGlyphDef"
	case "altglyphitem":
		return "altGlyphItem"
	case "animatecolor":
		return "animateColor"
	case "animatemotion":
		return "animateMotion"
	case "animatetransform":
		return "animateTransform"
	case "clippath":
		return "clipPath"
	case "feblend":
		return "feBlend"
	case "fecolormatrix":
		return "feColorMatrix"
	case "fecomponenttransfer":
		return "feComponentTransfer"
	case "fecomposite":
		return "feComposite"
	case "feconvolvematrix":
		return "feConvolveMatrix"
	case "fediffuselighting":
		return "feDiffuseLighting"
	case "fedisplacementmap":
		return "feDisplacementMap"
	case "fedistantlight":
		return "feDistantLight"
	case "fedropshadow":
		return "feDropShadow"
	case "feflood":
		return "feFlood"
	case "fefunca":
		return "feFuncA"
	case "fefuncb":
		return "feFuncB"
	case "fefuncg":
		return "feFuncG"
	case "fefuncr":
		return "feFuncR"
	case "fegaussianblur":
		return "feGaussianBlur"
	case "feimage":
		return "feImage"
	case "femerge":
		return "feMerge"
	case "femergenode":
		return "feMergeNode"
	case "femorphology":
		return "feMorphology"
	case "feoffset":
		return "feOffset"
	case "fepointlight":
		return "fePointLight"
	case "fespecularlighting":
		return "feSpecularLighting"
	case "fespotlight":
		return "feSpotLight"
	case "fetile":
		return "feTile"
	case "feturbulence":
		return "feTurbulence"
	case "foreignobject":
		return "foreignObject"
	case "glyphref":
		return "glyphRef"
	case "lineargradient":
		return "linearGradient"
	case "radialgradient":
		return "radialGradient"
	case "textpath":
		return "textPath"
	}
	return ""
}

// svgAttrName is the SVG attribute name for a lower-case attribute name that
// has upper-case letters, or "".
func svgAttrName(name []byte) string {
	switch string(name) {
	case "attributename":
		return "attributeName"
	case "attributetype":
		return "attributeType"
	case "basefrequency":
		return "baseFrequency"
	case "baseprofile":
		return "baseProfile"
	case "calcmode":
		return "calcMode"
	case "clippathunits":
		return "clipPathUnits"
	case "diffuseconstant":
		return "diffuseConstant"
	case "edgemode":
		return "edgeMode"
	case "filterunits":
		return "filterUnits"
	case "glyphref":
		return "glyphRef"
	case "gradienttransform":
		return "gradientTransform"
	case "gradientunits":
		return "gradientUnits"
	case "kernelmatrix":
		return "kernelMatrix"
	case "kernelunitlength":
		return "kernelUnitLength"
	case "keypoints":
		return "keyPoints"
	case "keysplines":
		return "keySplines"
	case "keytimes":
		return "keyTimes"
	case "lengthadjust":
		return "lengthAdjust"
	case "limitingconeangle":
		return "limitingConeAngle"
	case "markerheight":
		return "markerHeight"
	case "markerunits":
		return "markerUnits"
	case "markerwidth":
		return "markerWidth"
	case "maskcontentunits":
		return "maskContentUnits"
	case "maskunits":
		return "maskUnits"
	case "numoctaves":
		return "numOctaves"
	case "pathlength":
		return "pathLength"
	case "patterncontentunits":
		return "patternContentUnits"
	case "patterntransform":
		return "patternTransform"
	case "patternunits":
		return "patternUnits"
	case "pointsatx":
		return "pointsAtX"
	case "pointsaty":
		return "pointsAtY"
	case "pointsatz":
		return "pointsAtZ"
	case "preservealpha":
		return "preserveAlpha"
	case "preserveaspectratio":
		return "preserveAspectRatio"
	case "primitiveunits":
		return "primitiveUnits"
	case "refx":
		return "refX"
	case "refy":
		return "refY"
	case "repeatcount":
		return "repeatCount"
	case "repeatdur":
		return "repeatDur"
	case "requiredextensions":
		return "requiredExtensions"
	case "requiredfeatures":
		return "requiredFeatures"
	case "specularconstant":
		return "specularConstant"
	case "specularexponent":
		return "specularExponent"
	case "spreadmethod":
		return "spreadMethod"
	case "startoffset":
		return "startOffset"
	case "stddeviation":
		return "stdDeviation"
	case "stitchtiles":
		return "stitchTiles"
	case "surfacescale":
		return "surfaceScale"
	case "systemlanguage":
		return "systemLanguage"
	case "tablevalues":
		return "tableValues"
	case "targetx":
		return "targetX"
	case "targety":
		return "targetY"
	case "textlength":
		return "textLength"
	case "viewbox":
		return "viewBox"
	case "viewtarget":
		return "viewTarget"
	case "xchannelselector":
		return "xChannelSelector"
	case "ychannelselector":
		return "yChannelSelector"
	case "zoomandpan":
		return "zoomAndPan"
	}
	return ""
}

// foreignAttr adjusts a namespaced attribute name on a foreign element into
// its local name and namespace.
func foreignAttr(name []byte) ([]byte, dom.Namespace) {
	switch string(name) {
	case "xlink:actuate", "xlink:arcrole", "xlink:href", "xlink:role", "xlink:show", "xlink:title", "xlink:type":
		return name[6:], dom.NSXLink
	case "xml:lang", "xml:space":
		return name[4:], dom.NSXML
	case "xmlns":
		return name, dom.NSXMLNS
	case "xmlns:xlink":
		return name[6:], dom.NSXMLNS
	}
	return name, dom.NSNone
}

// doctypeMode is the quirks mode the current DOCTYPE token selects.
func (p *parser) doctypeMode() dom.Mode {
	t := &p.t
	pub, sys := t.public.Slice(), t.system.Slice()
	if t.forceQuirks || string(t.name.Slice()) != "html" {
		return dom.Quirks
	}
	if t.hasSystem && asciiEqualFold(sys, "http://www.ibm.com/data/dtd/v11/ibmxhtml1-transitional.dtd") {
		return dom.Quirks
	}
	if !t.hasPublic {
		return dom.NoQuirks
	}
	for _, s := range quirksPublicIDs {
		if len(pub) == len(s) && hasPrefixFold(pub, s) {
			return dom.Quirks
		}
	}
	for _, s := range quirksPublicPrefixes {
		if hasPrefixFold(pub, s) {
			return dom.Quirks
		}
	}
	html401 := hasPrefixFold(pub, "-//W3C//DTD HTML 4.01 Frameset//") || hasPrefixFold(pub, "-//W3C//DTD HTML 4.01 Transitional//")
	if html401 && !t.hasSystem {
		return dom.Quirks
	}
	if html401 || hasPrefixFold(pub, "-//W3C//DTD XHTML 1.0 Frameset//") || hasPrefixFold(pub, "-//W3C//DTD XHTML 1.0 Transitional//") {
		return dom.LimitedQuirks
	}
	return dom.NoQuirks
}

func hasPrefixFold(b []byte, prefix string) bool {
	if len(b) < len(prefix) {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		if lower(int(b[i])) != lower(int(prefix[i])) {
			return false
		}
	}
	return true
}

// The DOCTYPE public identifiers that select quirks mode.
var quirksPublicIDs = [...]string{
	"-//W3O//DTD W3 HTML Strict 3.0//EN//",
	"-/W3C/DTD HTML 4.0 Transitional/EN",
	"HTML",
}
var quirksPublicPrefixes = [...]string{
	"+//Silmaril//dtd html Pro v0r11 19970101//",
	"-//AS//DTD HTML 3.0 asWedit + extensions//",
	"-//AdvaSoft Ltd//DTD HTML 3.0 asWedit + extensions//",
	"-//IETF//DTD HTML 2.0 Level 1//",
	"-//IETF//DTD HTML 2.0 Level 2//",
	"-//IETF//DTD HTML 2.0 Strict Level 1//",
	"-//IETF//DTD HTML 2.0 Strict Level 2//",
	"-//IETF//DTD HTML 2.0 Strict//",
	"-//IETF//DTD HTML 2.0//",
	"-//IETF//DTD HTML 2.1E//",
	"-//IETF//DTD HTML 3.0//",
	"-//IETF//DTD HTML 3.2 Final//",
	"-//IETF//DTD HTML 3.2//",
	"-//IETF//DTD HTML 3//",
	"-//IETF//DTD HTML Level 0//",
	"-//IETF//DTD HTML Level 1//",
	"-//IETF//DTD HTML Level 2//",
	"-//IETF//DTD HTML Level 3//",
	"-//IETF//DTD HTML Strict Level 0//",
	"-//IETF//DTD HTML Strict Level 1//",
	"-//IETF//DTD HTML Strict Level 2//",
	"-//IETF//DTD HTML Strict Level 3//",
	"-//IETF//DTD HTML Strict//",
	"-//IETF//DTD HTML//",
	"-//Metrius//DTD Metrius Presentational//",
	"-//Microsoft//DTD Internet Explorer 2.0 HTML Strict//",
	"-//Microsoft//DTD Internet Explorer 2.0 HTML//",
	"-//Microsoft//DTD Internet Explorer 2.0 Tables//",
	"-//Microsoft//DTD Internet Explorer 3.0 HTML Strict//",
	"-//Microsoft//DTD Internet Explorer 3.0 HTML//",
	"-//Microsoft//DTD Internet Explorer 3.0 Tables//",
	"-//Netscape Comm. Corp.//DTD HTML//",
	"-//Netscape Comm. Corp.//DTD Strict HTML//",
	"-//O'Reilly and Associates//DTD HTML 2.0//",
	"-//O'Reilly and Associates//DTD HTML Extended 1.0//",
	"-//O'Reilly and Associates//DTD HTML Extended Relaxed 1.0//",
	"-//SQ//DTD HTML 2.0 HoTMetaL + extensions//",
	"-//SoftQuad Software//DTD HoTMetaL PRO 6.0::19990601::extensions to HTML 4.0//",
	"-//SoftQuad//DTD HoTMetaL PRO 4.0::19971010::extensions to HTML 4.0//",
	"-//Spyglass//DTD HTML 2.0 Extended//",
	"-//Sun Microsystems Corp.//DTD HotJava HTML//",
	"-//Sun Microsystems Corp.//DTD HotJava Strict HTML//",
	"-//W3C//DTD HTML 3 1995-03-24//",
	"-//W3C//DTD HTML 3.2 Draft//",
	"-//W3C//DTD HTML 3.2 Final//",
	"-//W3C//DTD HTML 3.2//",
	"-//W3C//DTD HTML 3.2S Draft//",
	"-//W3C//DTD HTML 4.0 Frameset//",
	"-//W3C//DTD HTML 4.0 Transitional//",
	"-//W3C//DTD HTML Experimental 19960712//",
	"-//W3C//DTD HTML Experimental 970421//",
	"-//W3C//DTD W3 HTML//",
	"-//W3O//DTD W3 HTML 3.0//",
	"-//WebTechs//DTD Mozilla HTML 2.0//",
	"-//WebTechs//DTD Mozilla HTML//",
}
