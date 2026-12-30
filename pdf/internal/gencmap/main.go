// Command gencmap writes cmaps.bin, the predefined CJK CMaps PDFium reads
// (their codes to CIDs) and the CIDs to Unicode of the four Adobe
// character collections, from Adobe's cmap-resources (the Adobe-GB1,
// Adobe-CNS1, Adobe-Japan1 and Adobe-Korea1 directories, as poppler-data
// installs them in /usr/share/poppler/cMap).
//
// cmaps.bin is a count, then for each member its name, offset and length
// (uvarints, the name a length and bytes; aliases share a member's data),
// then the members, each raw DEFLATE data of uvarints and zigzag varints.
// A CMap member is the index plus one of the CMap it uses (usecmap), or 0,
// then 0 and ranges: their count, and for each the gap from the end of the
// one before, its length less one, and its first CID less the CID that
// would continue the one before (zigzag); or, for a Unicode-coded CMap, 1
// and single codes: their count, and for each the gap from the code
// before plus one and its CID less the first CID of the code's character
// in the collection (zigzag). A collection member, named by its ordering
// (Japan1, ...), is the CIDs PDFium gives characters, the CIDs the member
// has, and each CID's character less the one before's (zigzag).
package main

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// cmaps are the predefined CMaps PDFium has tables for, by collection.
// PDFium reads UniJIS-UTF16-H, UniGB-UTF16-H and their -V with the UCS2
// CMaps' tables, so they are given as aliases.
var cmaps = map[string][]string{
	"GB1": {"GB-EUC-H", "GB-EUC-V", "GBpc-EUC-H", "GBpc-EUC-V", "GBK-EUC-H", "GBK-EUC-V", "GBKp-EUC-H", "GBKp-EUC-V",
		"GBK2K-H", "GBK2K-V", "UniGB-UCS2-H", "UniGB-UCS2-V", "UniGB-UTF16-H=UniGB-UCS2-H", "UniGB-UTF16-V=UniGB-UCS2-V"},
	"CNS1": {"B5pc-H", "B5pc-V", "HKscs-B5-H", "HKscs-B5-V", "ETen-B5-H", "ETen-B5-V", "ETenms-B5-H", "ETenms-B5-V",
		"UniCNS-UCS2-H", "UniCNS-UCS2-V", "UniCNS-UTF16-H", "UniCNS-UTF16-V"},
	"Japan1": {"83pv-RKSJ-H", "90ms-RKSJ-H", "90ms-RKSJ-V", "90msp-RKSJ-H", "90msp-RKSJ-V", "90pv-RKSJ-H", "Add-RKSJ-H",
		"Add-RKSJ-V", "EUC-H", "EUC-V", "Ext-RKSJ-H", "Ext-RKSJ-V", "H", "V", "UniJIS-UCS2-H", "UniJIS-UCS2-V",
		"UniJIS-UCS2-HW-H", "UniJIS-UCS2-HW-V", "UniJIS-UTF16-H=UniJIS-UCS2-H", "UniJIS-UTF16-V=UniJIS-UCS2-V"},
	"Korea1": {"KSC-EUC-H", "KSC-EUC-V", "KSCms-UHC-H", "KSCms-UHC-V", "KSCms-UHC-HW-H", "KSCms-UHC-HW-V", "KSCpc-EUC-H",
		"UniKS-UCS2-H", "UniKS-UCS2-V", "UniKS-UTF16-H", "UniKS-UTF16-V"},
}

// uses are the CMaps PDFium reads another's table after, where Adobe's
// do not use it.
var uses = map[string]string{"Ext-RKSJ-H": "Add-RKSJ-H"}

// cidCount is the CIDs of each collection's supplement whose characters
// PDFium has: Japan1-4, GB1-5, CNS1-5, Korea1-2.
var cidCount = map[string]int{"Japan1": 15444, "GB1": 30284, "CNS1": 19088, "Korea1": 18352}

var orderings = []string{"GB1", "CNS1", "Japan1", "Korea1"}

type rng struct{ lo, hi, cid uint32 }

type parsed struct {
	use    string
	ranges []rng
	// bf is a ToUnicode-style CMap's codes to text.
	bf map[uint32][]rune
}

func main() {
	dir := flag.String("dir", "/usr/share/poppler/cMap", "directory of Adobe's cmap-resources, by collection")
	out := flag.String("o", "cmaps.bin", "output file")
	flag.Parse()

	type member struct {
		name, alias string
		data        []byte
	}
	var members []member
	index := map[string]int{}
	var names []string
	alias := map[string]string{}
	for _, o := range orderings {
		for _, n := range cmaps[o] {
			if a, b, ok := strings.Cut(n, "="); ok {
				alias[a] = b
				n = a
			}
			index[n] = len(names)
			names = append(names, n)
		}
	}
	// The collections' CIDs to characters, all of them, first: a
	// Unicode-coded CMap's CIDs are coded as their difference from the
	// first CID of the code's character.
	inverse := map[string]map[uint32]uint32{}
	var colls []member
	for _, o := range orderings {
		p := parse(filepath.Join(*dir, "Adobe-"+o, "Adobe-"+o+"-UCS2"))
		n := 0
		for c := range p.bf {
			n = max(n, int(c)+1)
		}
		inv := map[uint32]uint32{}
		b := binary.AppendUvarint(nil, uint64(cidCount[o]))
		b = binary.AppendUvarint(b, uint64(n))
		prev := int64(0)
		for c := range n {
			// PDFium's tables have the last character of Korea1's
			// sequences and the first of others', and a space where
			// Adobe's have an en space.
			u := int64(0)
			if t := p.bf[uint32(c)]; len(t) > 0 {
				u = int64(t[0])
				if o == "Korea1" {
					u = int64(t[len(t)-1])
				}
				if u == 0x2002 {
					u = ' '
				}
			}
			if _, ok := inv[uint32(u)]; !ok && u != 0 && u < 0x10000 {
				inv[uint32(u)] = uint32(c)
			}
			b = binary.AppendVarint(b, u-prev)
			prev = u
		}
		inverse[o] = inv
		colls = append(colls, member{name: o, data: b})
	}
	offsets := map[string]int{}
	for _, o := range orderings {
		for _, n := range cmaps[o] {
			n, _, _ = strings.Cut(n, "=")
			if a, ok := alias[n]; ok {
				members = append(members, member{name: n, alias: a})
				continue
			}
			p := parse(filepath.Join(*dir, "Adobe-"+o, n))
			if u, ok := uses[n]; ok {
				p.use = u
			}
			// PDFium's tables are of the supplements cidCount has, its
			// UniCNS-UTF16-H of CNS1-0's 14099 CIDs.
			limit := cidCount[o]
			if strings.HasPrefix(n, "Uni") {
				limit = 1 << 16
			}
			if n == "UniCNS-UTF16-H" {
				limit = 14099
			}
			p.ranges = slices.DeleteFunc(p.ranges, func(r rng) bool { return int(r.cid) >= limit })
			use := 0
			if p.use != "" {
				i, ok := index[p.use]
				if !ok {
					log.Fatalf("%s uses %s, which is not kept", n, p.use)
				}
				use = i + 1
			}
			b := binary.AppendUvarint(nil, uint64(use))
			if strings.HasPrefix(n, "Uni") {
				// Singles, each CID less the first CID of its code's character.
				var codes []uint32
				cid := map[uint32]uint32{}
				for _, r := range p.ranges {
					for c := r.lo; c <= r.hi; c++ {
						if c > 0xffff {
							continue
						}
						if _, dup := cid[c]; dup {
							log.Fatalf("%s: code %x twice", n, c)
						}
						codes = append(codes, c)
						cid[c] = r.cid + c - r.lo
					}
				}
				b = binary.AppendUvarint(b, 1)
				b = binary.AppendUvarint(b, uint64(len(codes)))
				next := uint32(0)
				for _, c := range codes {
					b = binary.AppendUvarint(b, uint64(c-next))
					b = binary.AppendVarint(b, int64(cid[c])-int64(inverse[o][c]))
					next = c + 1
				}
			} else {
				b = binary.AppendUvarint(b, 0)
				b = binary.AppendUvarint(b, uint64(len(p.ranges)))
				var end, next uint32
				for i, r := range p.ranges {
					if i > 0 && r.lo <= end {
						log.Fatalf("%s: ranges overlap at %x", n, r.lo)
					}
					gap := r.lo
					if i > 0 {
						gap = r.lo - end - 1
					}
					b = binary.AppendUvarint(b, uint64(gap))
					b = binary.AppendUvarint(b, uint64(r.hi-r.lo))
					b = binary.AppendVarint(b, int64(r.cid)-int64(next))
					end, next = r.hi, r.cid+r.hi-r.lo+1
				}
			}
			members = append(members, member{name: n, data: b})
		}
	}
	members = append(members, colls...)

	var body bytes.Buffer
	var head []byte
	head = binary.AppendUvarint(head, uint64(len(members)))
	for _, m := range members {
		if m.alias != "" {
			head = binary.AppendUvarint(head, uint64(len(m.name)))
			head = append(head, m.name...)
			off := offsets[m.alias]
			head = binary.AppendUvarint(head, uint64(off))
			head = binary.AppendUvarint(head, uint64(offsets[m.alias+"\x00"]))
			continue
		}
		var z bytes.Buffer
		w, err := flate.NewWriter(&z, flate.BestCompression)
		if err != nil {
			log.Fatal(err)
		}
		w.Write(m.data)
		if err := w.Close(); err != nil {
			log.Fatal(err)
		}
		head = binary.AppendUvarint(head, uint64(len(m.name)))
		head = append(head, m.name...)
		offsets[m.name], offsets[m.name+"\x00"] = body.Len(), z.Len()
		head = binary.AppendUvarint(head, uint64(body.Len()))
		head = binary.AppendUvarint(head, uint64(z.Len()))
		body.Write(z.Bytes())
	}
	if err := os.WriteFile(*out, append(head, body.Bytes()...), 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Fprintf(os.Stderr, "gencmap: %d members, %d bytes\n", len(members), len(head)+body.Len())
}

// parse reads the CMap file name: its usecmap, cidrange and cidchar
// mappings, and bfrange and bfchar ones.
func parse(name string) parsed {
	b, err := os.ReadFile(name)
	if err != nil {
		log.Fatal(err)
	}
	var lines []string
	for _, l := range strings.Split(string(b), "\n") {
		if !strings.HasPrefix(l, "%") {
			lines = append(lines, l)
		}
	}
	toks := tokens(strings.Join(lines, "\n"))
	p := parsed{bf: map[uint32][]rune{}}
	section := ""
	var args []string
	for i, t := range toks {
		switch t {
		case "begincidrange", "begincidchar", "beginbfrange", "beginbfchar", "beginnotdefrange", "begincodespacerange":
			section, args = t, args[:0]
			continue
		case "endcidrange":
			for k := 0; k+2 < len(args); k += 3 {
				p.ranges = append(p.ranges, rng{hex(args[k]), hex(args[k+1]), dec(args[k+2])})
			}
		case "endcidchar":
			for k := 0; k+1 < len(args); k += 2 {
				c := hex(args[k])
				p.ranges = append(p.ranges, rng{c, c, dec(args[k+1])})
			}
		case "endbfchar":
			for k := 0; k+1 < len(args); k += 2 {
				p.bf[hex(args[k])] = text(args[k+1])
			}
		case "endbfrange":
			for k := 0; k+2 < len(args); k += 3 {
				lo, hi := hex(args[k]), hex(args[k+1])
				if strings.HasPrefix(args[k+2], "[") {
					log.Fatalf("%s: array target", name)
				}
				t := text(args[k+2])
				for c := lo; c <= hi && len(t) > 0; c++ {
					u := slices.Clone(t)
					u[len(u)-1] += rune(c - lo)
					p.bf[c] = u
				}
			}
		case "usecmap":
			if i > 0 {
				p.use = strings.TrimPrefix(toks[i-1], "/")
			}
		case "endnotdefrange", "endcodespacerange":
		default:
			if section != "" {
				args = append(args, t)
			}
			continue
		}
		section, args = "", args[:0]
	}
	slices.SortFunc(p.ranges, func(a, b rng) int { return int(int64(a.lo) - int64(b.lo)) })
	return p
}

func tokens(s string) []string {
	var t []string
	for i := 0; i < len(s); {
		switch c := s[i]; {
		case c == ' ' || c == '\n' || c == '\r' || c == '\t':
			i++
		case c == '<':
			j := strings.IndexByte(s[i:], '>')
			t = append(t, s[i:i+j+1])
			i += j + 1
		case c == '(':
			j := strings.IndexByte(s[i:], ')')
			i += j + 1
		case c == '[' || c == ']':
			t = append(t, s[i:i+1])
			i++
		default:
			j := i
			for j < len(s) && !strings.ContainsRune(" \n\r\t<([]", rune(s[j])) {
				j++
			}
			t = append(t, s[i:j])
			i = j
		}
	}
	return t
}

func hex(s string) uint32 {
	v, err := strconv.ParseUint(strings.Trim(s, "<>"), 16, 32)
	if err != nil {
		log.Fatalf("bad code %q", s)
	}
	return uint32(v)
}

func dec(s string) uint32 {
	v, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		log.Fatalf("bad CID %q", s)
	}
	return uint32(v)
}

// text is a UTF-16BE target's characters.
func text(s string) []rune {
	h := strings.Trim(s, "<>")
	var u []uint16
	for i := 0; i+4 <= len(h); i += 4 {
		v, err := strconv.ParseUint(h[i:i+4], 16, 16)
		if err != nil {
			log.Fatalf("bad target %q", s)
		}
		u = append(u, uint16(v))
	}
	return utf16.Decode(u)
}
