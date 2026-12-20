// Package webvtt parses WebVTT files and cue text as Chrome does: the file
// as VTTParser has it, without regions, which Chrome does not enable, and
// cue text into the tree VTTCue::getCueAsHTML makes of it.
package webvtt

import (
	"math"
	"strconv"
	"strings"

	"github.com/samyfodil/avrid/charset"
)

// Cue is a cue of a file, with its settings.
type Cue struct {
	ID, Text   string
	Start, End float64
	// Vertical is "", "rl" or "lr".
	Vertical string
	// Line and Position are NaN when auto.
	Line, Position float64
	SnapToLines    bool
	Size           float64
	// Align is start, center, end, left or right.
	Align string
}

// NewCue is a cue with the default settings, as VTTCue's constructor
// makes it.
func NewCue(start, end float64, text string) Cue {
	return Cue{Start: start, End: end, Text: text, Line: math.NaN(), Position: math.NaN(), SnapToLines: true, Size: 100, Align: "center"}
}

type state uint8

const (
	sInitial state = iota
	sHeader
	sStyle
	sID
	sTimings
	sCueText
	sBadCue
)

type parser struct {
	state    state
	previous string
	cue      Cue
	settings string
	content  strings.Builder
	cues     []Cue
}

// Parse parses src, the bytes of a file: its cues, or false if it is not
// a WebVTT file.
func Parse(src []byte) ([]Cue, bool) {
	enc := charset.UTF8
	if e, n := charset.BOM(src); n > 0 {
		enc, src = e, src[n:]
	}
	text := string(charset.Decode(nil, enc, src))
	p := &parser{}
	p.reset()
	for len(text) > 0 {
		var line string
		i := strings.IndexAny(text, "\r\n")
		if i < 0 {
			line, text = text, ""
		} else {
			line = text[:i]
			if text[i] == '\r' && i+1 < len(text) && text[i+1] == '\n' {
				i++
			}
			text = text[i+1:]
		}
		line = strings.ReplaceAll(line, "\x00", "�")
		if !p.line(line) {
			return nil, false
		}
	}
	if p.state == sInitial {
		return nil, false
	}
	if p.state == sCueText {
		p.newCue()
	}
	return p.cues, true
}

func (p *parser) line(line string) bool {
	switch p.state {
	case sInitial:
		if !strings.HasPrefix(line, "WEBVTT") || len(line) > 6 && line[6] != ' ' && line[6] != '\t' {
			return false
		}
		p.state = sHeader
	case sHeader:
		p.state = p.block(line)
	case sStyle:
		if line == "" || strings.Contains(line, "-->") {
			p.state = p.recover(line)
		}
	case sID:
		if line == "" {
			break
		}
		p.reset()
		if strings.Contains(line, "-->") {
			p.state = p.timings(line)
		} else {
			p.cue.ID = line
			p.state = sTimings
		}
	case sTimings:
		if line == "" {
			p.state = sID
			break
		}
		p.state = p.timings(line)
	case sCueText:
		switch {
		case line == "":
			p.newCue()
			p.state = sID
		case strings.Contains(line, "-->"):
			p.newCue()
			p.reset()
			p.state = p.timings(line)
		default:
			if p.content.Len() > 0 {
				p.content.WriteByte('\n')
			}
			p.content.WriteString(line)
		}
	case sBadCue:
		if line == "" {
			p.state = sID
		} else if strings.Contains(line, "-->") {
			p.reset()
			p.state = p.timings(line)
		}
	}
	return true
}

// block is VTTParser::CollectWebVTTBlock, which takes the line before a
// cue's timings in the header as its id, as Chrome's previous_line_ has
// it: every other line of a run of lines.
func (p *parser) block(line string) state {
	if !strings.Contains(p.previous, "-->") && strings.HasPrefix(line, "STYLE") && strings.Trim(line[5:], " \t\n\f\r") == "" {
		return sStyle
	}
	s := p.recover(line)
	if s != sHeader {
		if p.previous != "" && !strings.Contains(p.previous, "-->") {
			p.cue.ID = p.previous
		}
		return s
	}
	if p.previous == "" {
		p.previous = line
	} else {
		p.previous = ""
	}
	return s
}

func (p *parser) recover(line string) state {
	if strings.Contains(line, "-->") {
		p.reset()
		if s := p.timings(line); s != sBadCue {
			return s
		}
	}
	return sHeader
}

func (p *parser) reset() {
	p.cue = NewCue(0, 0, "")
	p.settings = ""
	p.content.Reset()
}

func (p *parser) timings(line string) state {
	s := scanner(line)
	s.skipSpace()
	var ok bool
	if p.cue.Start, ok = s.timestamp(); !ok {
		return sBadCue
	}
	s.skipSpace()
	if !s.scan("-->") {
		return sBadCue
	}
	s.skipSpace()
	if p.cue.End, ok = s.timestamp(); !ok {
		return sBadCue
	}
	s.skipSpace()
	p.settings = string(s)
	return sCueText
}

func (p *parser) newCue() {
	c := p.cue
	c.Text = p.content.String()
	c.parseSettings(p.settings)
	p.cues = append(p.cues, c)
}

// parseSettings is VTTCue::ParseSettings.
func (c *Cue) parseSettings(in string) {
	for _, f := range strings.FieldsFunc(in, func(r rune) bool { return r == ' ' || r == '\t' }) {
		name, v, ok := strings.Cut(f, ":")
		if !ok {
			continue
		}
		switch name {
		case "vertical":
			if v == "rl" || v == "lr" {
				c.Vertical = v
			}
		case "line":
			s := scanner(v)
			n, pct := s.percentage()
			if pct {
				if n < 0 || n > 100 {
					break
				}
			} else {
				neg := s.scan("-")
				var ok bool
				if n, ok = s.double(); !ok {
					break
				}
				if neg && n != 0 {
					n = -n
				}
			}
			if len(s) == 0 {
				c.Line, c.SnapToLines = n, !pct
			}
		case "position", "size":
			s := scanner(v)
			n, ok := s.percentage()
			if !ok || n < 0 || n > 100 || len(s) != 0 {
				break
			}
			if name == "size" {
				c.Size = n
			} else {
				c.Position = n
			}
		case "align":
			switch v {
			case "start", "center", "end", "left", "right":
				c.Align = v
			}
		}
	}
}

// scanner is VTTScanner: what is left of the input it reads.
type scanner string

func (s *scanner) scan(p string) bool {
	if !strings.HasPrefix(string(*s), p) {
		return false
	}
	*s = (*s)[len(p):]
	return true
}

func (s *scanner) skipSpace() {
	*s = scanner(strings.TrimLeft(string(*s), " \t\n\f\r"))
}

func (s *scanner) digits() (uint64, int) {
	n := 0
	for n < len(*s) && (*s)[n] >= '0' && (*s)[n] <= '9' {
		n++
	}
	v, err := strconv.ParseUint(string((*s)[:n]), 10, 32)
	if err != nil && n > 0 {
		v = math.MaxUint32
	}
	*s = (*s)[n:]
	return v, n
}

func (s *scanner) double() (float64, bool) {
	t := *s
	n := 0
	for n < len(t) && t[n] >= '0' && t[n] <= '9' {
		n++
	}
	ints, frac := n, 0
	if n < len(t) && t[n] == '.' {
		n++
		for n < len(t) && t[n] >= '0' && t[n] <= '9' {
			n++
			frac++
		}
	}
	if ints == 0 && frac == 0 {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.TrimSuffix(string(t[:n]), "."), 64)
	if math.IsInf(v, 1) {
		return 0, false
	}
	if err != nil {
		v = math.MaxFloat64
	}
	*s = t[n:]
	return v, true
}

func (s *scanner) percentage() (float64, bool) {
	t := *s
	v, ok := s.double()
	if ok && s.scan("%") {
		return v, true
	}
	*s = t
	return 0, false
}

// timestamp is VTTParser::CollectTimeStamp.
func (s *scanner) timestamp() (float64, bool) {
	v1, n := s.digits()
	if n == 0 {
		return 0, false
	}
	hours := n != 2 || v1 > 59
	v2, n := uint64(0), 0
	if s.scan(":") {
		v2, n = s.digits()
	}
	if n != 2 {
		return 0, false
	}
	var v3 uint64
	if hours || strings.HasPrefix(string(*s), ":") {
		if !s.scan(":") {
			return 0, false
		}
		if v3, n = s.digits(); n != 2 {
			return 0, false
		}
	} else {
		v1, v2, v3 = 0, v1, v2
	}
	if !s.scan(".") {
		return 0, false
	}
	v4, n := s.digits()
	if n != 3 || v2 > 59 || v3 > 59 {
		return 0, false
	}
	// base::TimeDelta, in microseconds, which saturates.
	if v1 > math.MaxInt64/3600_000_000 {
		return math.Inf(1), true
	}
	us := int64(v1)*3600e6 + int64(v2)*60e6 + int64(v3)*1e6 + int64(v4)*1e3
	return float64(us) / 1e6, true
}

// serialize is SerializeTimeStamp, of the processing instructions cue
// text's timestamps become.
func serialize(t float64) string {
	ms := t * 1000
	var v uint64
	switch {
	case ms >= math.MaxUint64:
		v = math.MaxUint64
	case ms > 0:
		v = uint64(ms)
	}
	var b []byte
	pad := func(n uint64, w int) {
		d := strconv.FormatUint(n, 10)
		for i := len(d); i < w; i++ {
			b = append(b, '0')
		}
		b = append(b, d...)
	}
	pad(v/3600000, 2)
	b = append(b, ':')
	pad(v/60000%60, 2)
	b = append(b, ':')
	pad(v/1000%60, 2)
	b = append(b, '.')
	pad(v%1000, 3)
	return string(b)
}
