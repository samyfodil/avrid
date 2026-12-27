// Package media reads the audio and video files pages play: what types
// Chrome plays, the containers that hold the streams, and the decoders.
package media

import (
	"strconv"
	"strings"
)

// Support is how sure Chrome is that it plays a type: canPlayType's "",
// "maybe" and "probably".
type Support uint8

const (
	No Support = iota
	Maybe
	Probably
)

func (s Support) String() string {
	return [...]string{"", "maybe", "probably"}[s]
}

// Codec is a codec as Chrome's MimeUtil names them.
type Codec uint8

const (
	invalidCodec Codec = iota
	PCM
	MP3
	AC3
	EAC3
	MPEG2AAC
	MPEG4AAC
	MPEG4XHEAAC
	Vorbis
	Opus
	FLAC
	H264
	HEVC
	VP8
	VP9
	Theora
	DolbyVision
	AV1
	DTS
	DTSE
	DTSXP2
	AC4
)

// codecNames are the codec strings that name one codec unambiguously, as
// MimeUtil's kStringToCodecMap has them.
var codecNames = map[string]Codec{
	"1": PCM, "mp3": MP3,
	"mp4a.66": MPEG2AAC, "mp4a.67": MPEG2AAC, "mp4a.68": MPEG2AAC, "mp4a.69": MP3, "mp4a.6B": MP3,
	"mp4a.40.2": MPEG4AAC, "mp4a.40.02": MPEG4AAC, "mp4a.40.5": MPEG4AAC, "mp4a.40.05": MPEG4AAC, "mp4a.40.29": MPEG4AAC,
	"mp4a.40.42": MPEG4XHEAAC, "ac-3": AC3, "mp4a.a5": AC3, "mp4a.A5": AC3, "ec-3": EAC3, "mp4a.a6": EAC3, "mp4a.A6": EAC3,
	"vorbis": Vorbis, "opus": Opus, "Opus": Opus, "flac": FLAC, "fLaC": FLAC, "vp8": VP8, "vp8.0": VP8, "theora": Theora,
	"dtsc": DTS, "mp4a.a9": DTS, "mp4a.A9": DTS, "dtse": DTSE, "mp4a.ac": DTSE, "mp4a.AC": DTSE,
	"dtsx": DTSXP2, "mp4a.b2": DTSXP2, "mp4a.B2": DTSXP2, "ac-4": AC4, "mp4a.ae": AC4, "mp4a.AE": AC4,
}

type codecSet uint32

func setOf(cs ...Codec) codecSet {
	var s codecSet
	for _, c := range cs {
		s |= 1 << c
	}
	return s
}

func (s codecSet) has(c Codec) bool { return s&(1<<c) != 0 }

// formats are the media types Chrome on Linux plays and the codecs each may
// hold, as MimeUtil::AddSupportedMediaFormats adds them for a build with
// the proprietary codecs, the AV1 decoder, HEVC and the HLS player. An
// empty set is a type that implies its codec and takes no codecs.
var formats = func() map[string]codecSet {
	aac := setOf(MPEG2AAC, MPEG4AAC, MPEG4XHEAAC)
	oggAudio := setOf(FLAC, Opus, Vorbis)
	ogg := oggAudio | setOf(VP8)
	webmAudio := setOf(Opus, Vorbis)
	webm := webmAudio | setOf(VP8, VP9, AV1)
	mp4Audio := setOf(FLAC, MP3, Opus) | aac
	mp4 := mp4Audio | setOf(VP9, H264, HEVC, AV1)
	hls := setOf(H264, MP3, MPEG4AAC)
	return map[string]codecSet{
		"audio/wav": setOf(PCM), "audio/x-wav": setOf(PCM),
		"audio/webm": webmAudio, "video/webm": webm,
		"audio/ogg": oggAudio, "video/ogg": ogg, "application/ogg": ogg,
		"audio/flac": 0, "audio/mpeg": setOf(MP3), "audio/mp3": 0, "audio/x-mp3": 0,
		"audio/mp4": mp4Audio, "video/mp4": mp4,
		"audio/aac": 0, "audio/x-m4a": aac, "video/x-m4v": aac | setOf(H264), "video/3gpp": aac | setOf(H264),
		"application/x-mpegurl": hls, "application/vnd.apple.mpegurl": hls, "audio/mpegurl": hls, "audio/x-mpegurl": hls,
	}
}()

// defaultCodec is the codec media type mime implies, as
// MimeUtil::GetDefaultCodec has them.
func defaultCodec(mime string) Codec {
	switch mime {
	case "audio/mpeg", "audio/mp3", "audio/x-mp3":
		return MP3
	case "audio/aac":
		return MPEG4AAC
	case "audio/flac":
		return FLAC
	}
	return invalidCodec
}

// video codec profiles, as far as support depends on them.
const (
	profileUnknown = iota
	h264Baseline
	h264Main
	h264Extended
	h264High
	h264Other
	h264High10
	vp9Profile0
	vp9Profile1
	vp9Profile2
	vp9Profile3
	av1Main
	av1High
	av1Pro
)

// parsedCodec is a codec string parsed, as MimeUtil::ParsedCodecResult.
type parsedCodec struct {
	codec     Codec
	ambiguous bool
	profile   int
	idc       int // HEVC's general_profile_idc
	level     int
	color     bool // whether the color space is one decoders support
}

// Platform reports whether the machine's hardware decodes codec c in
// profile, a codec string's profile_idc, as Chrome's supported profiles
// cache has the GPU's decoders (GetSupplementalDecoderVideoProfileCache).
// Nil is a machine with none, which Chrome on Linux without VA-API is.
type Platform func(c Codec, profile int) bool

// CanPlayType is HTMLMediaElement.canPlayType(t), as
// HTMLMediaElement::GetSupportsType has it.
func CanPlayType(t string) Support { return CanPlayTypeOn(t, nil) }

// CanPlayTypeOn is CanPlayType on a machine whose hardware decodes what
// hw says.
func CanPlayTypeOn(t string, hw Platform) Support {
	typ, codecs := contentType(t)
	typ = strings.ToLower(typ)
	if typ == "" || typ == "application/octet-stream" {
		return No
	}
	return formatOn(typ, SplitCodecs(codecs), hw)
}

// contentType splits t into its type and its codecs parameter, as Blink's
// ContentType does: loosely, for the codec strings sites write.
func contentType(t string) (typ, codecs string) {
	t = trimSpace(t)
	typ = t
	if i := strings.IndexByte(t, ';'); i >= 0 {
		typ = trimSpace(t[:i])
	}
	start, quote := 0, false
	param := func(p string) bool {
		p = trimSpace(p)
		eq := strings.IndexByte(p, '=')
		if eq < 0 || !strings.EqualFold(trimSpace(p[:eq]), "codecs") {
			return false
		}
		codecs = strings.ReplaceAll(trimSpace(p[eq+1:]), `"`, "")
		return true
	}
	for i := 0; i < len(t); i++ {
		switch {
		case !quote && t[i] == ';':
			if i != start && param(t[start:i]) {
				return
			}
			start = i + 1
		case t[i] == '"':
			quote = !quote
		}
	}
	if start != len(t) {
		param(t[start:])
	}
	return
}

// trimSpace strips what WTF's StripWhiteSpace does: ASCII spaces, tabs,
// line breaks and form feeds.
func trimSpace(s string) string {
	return strings.Trim(s, " \t\n\r\f\v")
}

// SplitCodecs splits a codecs parameter as MimeUtil::SplitCodecs does.
func SplitCodecs(s string) []string {
	s = strings.Trim(s, `"`)
	parts := strings.Split(s, ",")
	for i, p := range parts {
		parts[i] = strings.Trim(p, " \t\n\r\f\v")
	}
	if len(parts) == 1 && parts[0] == "" {
		return nil
	}
	return parts
}

// Format is how sure Chrome is that it plays media type mime, lower
// case, holding codecs, as MimeUtil::IsSupportedMediaFormat has it.
func Format(mime string, codecs []string) Support { return formatOn(mime, codecs, nil) }

func formatOn(mime string, codecs []string, hw Platform) Support {
	parsed, ok := parseCodecs(mime, codecs)
	if !ok {
		return No
	}
	if len(codecs) == 0 && len(parsed) == 1 && parsed[0].codec == invalidCodec {
		return Maybe
	}
	out := Probably
	for _, p := range parsed {
		if p.ambiguous {
			switch p.codec {
			case H264:
				if p.profile == profileUnknown {
					p.profile = h264Baseline
				}
			case VP9:
				if p.profile == profileUnknown {
					p.profile = vp9Profile0
				}
			}
		}
		s := codecSupport(p, hw)
		if s == No {
			return No
		}
		if s == Maybe || p.ambiguous && p.codec != VP9 {
			out = Maybe
		}
	}
	return out
}

// codecSupport is MimeUtil::IsCodecSupported for Chrome on Linux, HEVC
// as IsDecoderHevcProfileSupported has it: where the hardware decodes the
// profile.
func codecSupport(p parsedCodec, hw Platform) Support {
	switch p.codec {
	case HEVC:
		if hw != nil && hw(HEVC, p.idc) {
			return Probably
		}
		return No
	case PCM, MP3, MPEG2AAC, MPEG4AAC, Vorbis, Opus, FLAC:
		return Probably
	case H264:
		switch p.profile {
		case h264Baseline, h264Main, h264High, h264High10:
			return Probably
		}
		return Maybe
	case VP8:
		return Probably
	case VP9, AV1:
		if !p.color {
			return No
		}
		return Probably
	}
	return No
}

// parseCodecs is MimeUtil::ParseCodecStrings.
func parseCodecs(mime string, codecs []string) ([]parsedCodec, bool) {
	if mime == "" && len(codecs) == 0 {
		return nil, false
	}
	var valid codecSet
	if mime != "" {
		set, ok := formats[mime]
		if !ok {
			return nil, false
		}
		valid = set
		if set == 0 {
			if len(codecs) > 0 {
				return nil, false
			}
			return []parsedCodec{{codec: defaultCodec(mime)}}, true
		}
		if len(codecs) == 0 {
			c := defaultCodec(mime)
			return []parsedCodec{{codec: c, ambiguous: c == invalidCodec}}, true
		}
	}
	out := make([]parsedCodec, 0, len(codecs))
	for _, s := range codecs {
		p, ok := parseCodec(mime, s)
		if !ok || mime != "" && !valid.has(p.codec) {
			return nil, false
		}
		out = append(out, p)
	}
	return out, true
}

// parseCodec is MimeUtil::ParseCodecHelper.
func parseCodec(mime, id string) (parsedCodec, bool) {
	if c, ok := codecNames[id]; ok {
		return parsedCodec{codec: c, color: true}, true
	}
	switch id {
	case "avc1", "avc3":
		return parsedCodec{codec: H264, ambiguous: true, color: true}, true
	case "mp4a.40":
		return parsedCodec{codec: MPEG4AAC, ambiguous: true}, true
	}
	if p, ok := parseVP9(id); ok {
		return p, true
	}
	if mime == "video/webm" && (id == "vp9" || id == "vp9.0") {
		return parsedCodec{codec: VP9, ambiguous: true, color: true}, true
	}
	if p, ok := parseAV1(id); ok {
		return p, true
	}
	if p, ok := parseAVC(id); ok {
		return p, true
	}
	if idc, ok := parseHEVC(id); ok {
		return parsedCodec{codec: HEVC, idc: idc, color: true}, true
	}
	if parseDolbyVision(id) {
		return parsedCodec{codec: DolbyVision}, true
	}
	return parsedCodec{}, false
}

// atoi is base::StringToInt: an optional sign and decimal digits, nothing
// else.
func atoi(s string) (int, bool) {
	v, err := strconv.ParseInt(s, 10, 32)
	return int(v), err == nil
}

// colorOK reports whether primaries, transfer and matrix codes, as the
// VideoColorSpace's GetPrimaryID, GetTransferID and GetMatrixID take
// them, are ones decoders support (IsDecoderColorSpaceSupported).
func colorOK(primaries, transfer, matrix int) bool {
	if primaries < 1 || primaries > 22 || primaries == 3 || primaries > 12 && primaries < 22 {
		return false
	}
	if transfer < 1 || transfer > 18 || transfer == 3 {
		return false
	}
	return matrix >= 0 && matrix <= 11 && matrix != 3
}

// parseVP9 is ParseNewStyleVp9CodecID: vp09.PP.LL.DD with up to five
// more fields.
func parseVP9(id string) (parsedCodec, bool) {
	f := strings.Split(id, ".")
	if len(f) < 4 || len(f) > 9 || f[0] != "vp09" {
		return parsedCodec{}, false
	}
	v := make([]int, len(f))
	for i := 1; i < len(f); i++ {
		n, ok := atoi(f[i])
		if !ok || n < 0 {
			return parsedCodec{}, false
		}
		v[i] = n
	}
	p := parsedCodec{codec: VP9, level: v[2], color: true}
	switch v[1] {
	case 0:
		p.profile = vp9Profile0
	case 1:
		p.profile = vp9Profile1
	case 2:
		p.profile = vp9Profile2
	case 3:
		p.profile = vp9Profile3
	default:
		return parsedCodec{}, false
	}
	switch v[2] {
	case 10, 11, 20, 21, 30, 31, 40, 41, 50, 51, 52, 60, 61, 62:
	default:
		return parsedCodec{}, false
	}
	if d := v[3]; d != 8 && d != 10 && d != 12 {
		return parsedCodec{}, false
	}
	if len(f) > 4 && v[4] > 3 {
		return parsedCodec{}, false
	}
	primaries, transfer, matrix := 1, 1, 1
	if len(f) > 5 {
		primaries = v[5]
		if !colorOK(primaries, 1, 1) {
			return parsedCodec{}, false
		}
	}
	if len(f) > 6 {
		transfer = v[6]
		if !colorOK(1, transfer, 1) {
			return parsedCodec{}, false
		}
	}
	if len(f) > 7 {
		matrix = v[7]
		if !colorOK(1, 1, matrix) {
			return parsedCodec{}, false
		}
	}
	if len(f) > 8 && v[8] > 1 {
		return parsedCodec{}, false
	}
	p.color = colorOK(primaries, transfer, matrix)
	return p, true
}

// parseAV1 is ParseAv1CodecId: av01.P.LLT.DD with up to six more fields.
func parseAV1(id string) (parsedCodec, bool) {
	f := strings.Split(id, ".")
	if len(f) < 4 || len(f) > 10 || f[0] != "av01" {
		return parsedCodec{}, false
	}
	if len(f[2]) != 3 || f[2][2] != 'M' && f[2][2] != 'H' {
		return parsedCodec{}, false
	}
	f[2] = f[2][:2]
	v := make([]int, len(f))
	for i := 1; i < len(f); i++ {
		n, ok := atoi(f[i])
		if f[i] == "" || !ok || n < 0 {
			return parsedCodec{}, false
		}
		v[i] = n
	}
	p := parsedCodec{codec: AV1, color: true}
	profile := -1
	if len(f[1]) == 1 {
		profile = v[1]
	}
	switch profile {
	case 0:
		p.profile = av1Main
	case 1:
		p.profile = av1High
	case 2:
		p.profile = av1Pro
	default:
		return parsedCodec{}, false
	}
	if p.level = v[2]; p.level > 31 {
		return parsedCodec{}, false
	}
	if d := v[3]; len(f[3]) != 2 || d != 8 && d != 10 && d != 12 {
		return parsedCodec{}, false
	}
	if len(f) <= 4 {
		return p, true
	}
	if len(f[4]) != 1 || v[4] > 1 || v[4] == 1 && p.profile == av1High {
		return parsedCodec{}, false
	}
	if len(f) <= 5 {
		return p, true
	}
	s := f[5]
	if len(s) != 3 || s[0] < '0' || s[0] > '1' || s[1] < '0' || s[1] > '1' || s[2] < '0' || s[2] > '3' ||
		(s[0] == '0' || s[1] == '0') && s[2] != '0' {
		return parsedCodec{}, false
	}
	if len(f) <= 6 {
		return p, true
	}
	if len(f[6]) != 2 || !colorOK(v[6], 1, 1) {
		return parsedCodec{}, false
	}
	if len(f) <= 7 {
		return p, true
	}
	if len(f[7]) != 2 || !colorOK(1, v[7], 1) {
		return parsedCodec{}, false
	}
	if len(f) <= 8 {
		return p, true
	}
	if len(f[8]) != 2 || !colorOK(1, 1, v[8]) {
		return parsedCodec{}, false
	}
	if len(f) <= 9 {
		return p, true
	}
	if len(f[9]) != 1 || v[9] > 1 {
		return parsedCodec{}, false
	}
	return p, true
}

// parseAVC is ParseAVCCodecId: avc1.PPCCLL or avc3.PPCCLL in hex.
func parseAVC(id string) (parsedCodec, bool) {
	if !strings.HasPrefix(id, "avc1.") && !strings.HasPrefix(id, "avc3.") || len(id) != 11 {
		return parsedCodec{}, false
	}
	hex := id[5:]
	if len(hex) > 2 && hex[0] == '0' && (hex[1] == 'x' || hex[1] == 'X') {
		hex = hex[2:]
	}
	if hex == "" || hex[0] == '+' || hex[0] == '-' {
		return parsedCodec{}, false
	}
	e, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return parsedCodec{}, false
	}
	level, constraints, idc := int(e&0xff), int(e>>8&0xff), int(e>>16&0xff)
	if constraints&3 != 0 {
		return parsedCodec{}, false
	}
	// The profiles in the order of VideoCodecProfile, which the constraint
	// flags lower them in.
	const (
		baseline = iota
		main
		extended
		high
		high10
		high422
		high444
		scalableBaseline
		scalableHigh
		stereoHigh
		multiviewHigh
	)
	var profile int
	switch idc {
	case 66:
		profile = baseline
	case 77:
		profile = main
	case 83:
		profile = scalableBaseline
	case 86:
		profile = scalableHigh
	case 88:
		profile = extended
	case 100:
		profile = high
	case 110:
		profile = high10
	case 118:
		profile = multiviewHigh
	case 122:
		profile = high422
	case 128:
		profile = stereoHigh
	case 244:
		profile = high444
	default:
		return parsedCodec{}, false
	}
	if constraints>>5&1 != 0 && profile > extended {
		profile = extended
	}
	if constraints>>6&1 != 0 && profile > main {
		profile = main
	}
	if constraints>>7&1 != 0 && profile > baseline {
		profile = baseline
	}
	p := parsedCodec{codec: H264, level: level, color: true, ambiguous: !validH264Level(level)}
	switch profile {
	case baseline:
		p.profile = h264Baseline
	case main:
		p.profile = h264Main
	case extended:
		p.profile = h264Extended
	case high:
		p.profile = h264High
	case high10:
		p.profile = h264High10
	default:
		p.profile = h264Other
	}
	return p, true
}

// validH264Level is IsValidH264Level, the levels of Table A-1 of ISO/IEC
// 14496-10.
func validH264Level(l int) bool {
	return l >= 10 && l <= 13 || l >= 20 && l <= 22 || l >= 30 && l <= 32 || l >= 40 && l <= 42 || l >= 50 && l <= 52 || l >= 60 && l <= 62
}

// parseHEVC parses an HEVC codec string as ParseHEVCCodecId does
// (ISO/IEC 14496-15 E.3), giving its general_profile_idc:
// hev1 or hvc1, the profile space and idc, the compatibility flags in
// hex, the tier and level, and up to six constraint bytes in hex.
func parseHEVC(id string) (int, bool) {
	f := strings.Split(id, ".")
	if len(f) < 4 || len(f) > 10 || f[0] != "hev1" && f[0] != "hvc1" {
		return 0, false
	}
	p := f[1]
	if p != "" && p[0] >= 'A' && p[0] <= 'C' {
		p = p[1:]
	}
	idc, err := strconv.ParseUint(p, 10, 32)
	if err != nil || idc < 1 || idc > 11 {
		return 0, false
	}
	if _, err := strconv.ParseUint(f[2], 16, 32); err != nil {
		return 0, false
	}
	if t := f[3]; t == "" || t[0] != 'L' && t[0] != 'H' {
		return 0, false
	} else if _, err := strconv.ParseUint(t[1:], 10, 8); err != nil {
		return 0, false
	}
	for _, c := range f[4:] {
		if _, err := strconv.ParseUint(c, 16, 8); err != nil {
			return 0, false
		}
	}
	return int(idc), true
}

// parseDolbyVision reports whether id is a Dolby Vision codec string,
// which Chrome on Linux does not play.
func parseDolbyVision(id string) bool {
	for _, p := range []string{"dva1.", "dvav.", "dvh1.", "dvhe.", "dav1."} {
		if strings.HasPrefix(id, p) {
			return true
		}
	}
	return false
}
