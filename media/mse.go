package media

import (
	"strconv"
	"strings"
)

// mseCodec is a codec a Media Source stream parser takes, by the pattern
// of its codec strings (StreamParserFactory's CodecInfo); "" for a type
// that takes no codecs parameter.
type mseCodec struct {
	pattern string
	valid   func(string) bool
}

// validAAC is ValidateMP4ACodecID: an mp4a.40 codec of an object type
// Chrome's AAC parser reads.
func validAAC(id string) bool {
	t := strings.Split(id, ".")
	if len(t) != 3 || t[0] != "mp4a" || t[1] != "40" {
		return false
	}
	n, err := strconv.Atoi(t[2])
	return err == nil && (n == 2 || n == 5 || n == 29 || n == 42)
}

var (
	mseH264 = []mseCodec{{"avc1.*", nil}, {"avc3.*", nil}}
	mseAAC  = []mseCodec{{"mp4a.40.*", validAAC}, {"mp4a.67", nil}}
	mseOpus = []mseCodec{{"opus", nil}, {"Opus", nil}}
	mseFLAC = []mseCodec{{"flac", nil}, {"fLaC", nil}}
)

func cat(lists ...[]mseCodec) []mseCodec {
	var out []mseCodec
	for _, l := range lists {
		out = append(out, l...)
	}
	return out
}

// mseTypes are the types Chrome on Linux has Media Source stream parsers
// for (kSupportedTypeInfo), with the codecs each takes.
var mseTypes = map[string][]mseCodec{
	"video/webm": {{"vp8", nil}, {"vp9", nil}, {"vp09.*", nil}, {"av01.*", nil}, {"vorbis", nil}, {"opus", nil}, {"Opus", nil}},
	"audio/webm": {{"vorbis", nil}, {"opus", nil}, {"Opus", nil}},
	"audio/mpeg": {{"", nil}},
	"video/mp4":  cat(mseFLAC, mseOpus, []mseCodec{{"vp09.*", nil}}, mseH264, mseAAC, []mseCodec{{"hev1.*", nil}, {"hvc1.*", nil}, {"av01.*", nil}}),
	"audio/mp4":  cat(mseFLAC, mseOpus, mseAAC),
	"audio/aac":  {{"", nil}},
	"video/mp2t": cat(mseH264, []mseCodec{{"mp4a.69", nil}, {"mp4a.6B", nil}}, mseAAC),
}

// IsTypeSupported is MediaSource.isTypeSupported(t), as
// MediaSource::IsTypeSupportedInternal has it: a type the element may play
// whose codecs, all named, Chrome has a stream parser for.
func IsTypeSupported(t string) bool { return IsTypeSupportedOn(t, nil) }

// IsTypeSupportedOn is IsTypeSupported on a machine whose hardware
// decodes what hw says.
func IsTypeSupportedOn(t string, hw Platform) bool {
	typ, codecs := contentType(t)
	if t == "" || typ == "" {
		return false
	}
	ids := SplitCodecs(codecs)
	if typ == "video/mp2t" {
		for _, id := range ids {
			if !mp2tCodec(id) {
				return false
			}
		}
		return true
	}
	if CanPlayTypeOn(t, hw) == No {
		return false
	}
	return parserTakes(typ, ids)
}

// ParserCreatable is whether StreamParserFactory::Create makes a parser
// for a SourceBuffer of type t, which isTypeSupported allowed.
func ParserCreatable(t string) bool {
	typ, codecs := contentType(t)
	return parserTakes(typ, SplitCodecs(codecs))
}

// parserTakes is CheckTypeAndCodecs: whether a stream parser of the type
// takes the codecs, all named, or a type without them none.
func parserTakes(typ string, ids []string) bool {
	list, ok := mseTypes[strings.ToLower(typ)]
	if !ok {
		return false
	}
	if len(ids) == 0 {
		return list[0].pattern == ""
	}
	for _, id := range ids {
		found := false
		for _, c := range list {
			if c.pattern == "" {
				break
			}
			if match(c.pattern, id) && (c.valid == nil || c.valid(id)) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// match is base::MatchPattern for the patterns of mseTypes: exact, or a
// prefix and *.
func match(pattern, id string) bool {
	if p, ok := strings.CutSuffix(pattern, "*"); ok {
		return strings.HasPrefix(id, p)
	}
	return id == pattern
}

// mp2tCodec is IsMp2tCodecSupported: H.264, AAC or MP3, which Chrome's
// MPEG-2 TS parser reads.
func mp2tCodec(id string) bool {
	if c, ok := parseCodec("", id); ok {
		switch c.codec {
		case H264, MPEG4AAC, MPEG2AAC, MP3:
			return !c.ambiguous || c.codec != H264
		}
	}
	return false
}
