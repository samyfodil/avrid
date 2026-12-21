package browser

import (
	"encoding/base64"
	"encoding/binary"
	"mime"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/samyfodil/avrid/imgdec"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/panics"
)

// The page's favicon, which the browser fetches once the page has loaded,
// as Chrome's FaviconHandler does for its tab strip: it tries the icons the
// document names, best first by what their sizes say, one at a time, until
// the next could be no better than the best it got. avrid shows no favicon;
// it fetches it for what the page and its watchers see of that.

// iconSizes are the sizes in pixels of the favicon Chrome wants: 16 dips
// at each scale it keeps resources for on Linux, 1 and 2.
var iconSizes = [...]int{16, 32}

// iconMaxSize is the largest bitmap of an icon Chrome keeps, larger
// ones left out unless all are (FaviconHandler::GetMaximalIconSize).
const iconMaxSize = 32

// missingIcons are the URLs of favicons the server had none at (404),
// which the browser asks for no more, as Chrome's FaviconService's
// UnableToDownloadFavicon has it, for all its profiles.
type missingIcons struct {
	mu   sync.Mutex
	urls map[string]bool
}

func (m *missingIcons) has(u string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.urls[u]
}

func (m *missingIcons) add(u string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.urls == nil {
		m.urls = map[string]bool{}
	}
	m.urls[u] = true
}

// favicons is the state of a tab's favicon: the page, and its URL, the
// icons were last read for and the document's version then, the icons
// then, in the order they are tried, and the round of fetches under way.
type favicons struct {
	rt      *js.Runtime
	url     string
	version uint64
	read    bool
	icons   []page.Icon
	round   int
	// tries are the icons tried in turn, at, and best the score of the
	// best one fetched so far, 0 for none.
	tries []iconTry
	at    int
	best  float32
}

type iconTry struct {
	url   string
	score float32
}

// checkIcons reads the icons the page shown names, once it has loaded and
// as the document or its URL change after, and starts fetching them if
// they changed, as Chrome's FaviconHandler does as the page tells it of
// them (OnUpdateCandidates), which its tab does as its load event is done.
func (b *Tab) checkIcons() {
	f := &b.icons
	rt := b.rt
	if rt == nil || b.loading != nil || b.errorPage || !rt.Loaded() {
		return
	}
	if f.rt != rt || f.url != b.url {
		*f = favicons{rt: rt, url: b.url, round: f.round + 1}
	}
	p := rt.Page()
	v := p.TreeVersion()
	if f.read && v == f.version {
		return
	}
	f.version = v
	icons := p.Icons()
	if f.read && slices.EqualFunc(icons, f.icons, func(a, b page.Icon) bool {
		return a.URL == b.URL && slices.Equal(a.Sizes, b.Sizes)
	}) {
		return
	}
	f.read, f.icons = true, icons
	f.round++
	f.tries, f.at, f.best = nil, 0, 0
	for _, ic := range icons {
		f.tries = append(f.tries, iconTry{url: ic.URL, score: linkScore(ic.Sizes)})
	}
	sort.SliceStable(f.tries, func(i, j int) bool { return f.tries[i].score > f.tries[j].score })
	if len(f.tries) > 0 {
		b.fetchIcon()
	}
}

// fetchIcon fetches the icon f.at of the page's, on a goroutine of its
// own, the page's goroutine taking what it got.
func (b *Tab) fetchIcon() {
	f := &b.icons
	try, round, rt, from := f.tries[f.at], f.round, f.rt, f.url
	if b.missing().has(try.url) {
		b.fetchedIcon(nil, 0)
		return
	}
	if len(try.url) >= 5 && strings.EqualFold(try.url[:5], "data:") {
		b.fetchedIcon(iconFrames(dataURLBody(try.url)), 0)
		return
	}
	r := &Request{URL: try.url, Kind: page.KindImage, Dest: "image", Mode: "no-cors", Credentials: "include", Referrer: from,
		ReferrerPolicy: rt.Page().ReferrerPolicy(), Timing: new(page.Timing), initiator: "favicon"}
	panics.Go(func() {
		body, _ := b.gate.fetch(r)
		var status int
		var typ string
		if r.got != nil {
			status = r.got.Status
			typ, _, _ = mime.ParseMediaType(r.got.Header.Get("Content-Type"))
		}
		var frames [][2]int
		if status/100 == 2 {
			frames = iconFrames(body, typ)
		}
		b.call(func() {
			if b.rt == rt {
				rt.Timed(page.Timed{URL: try.url, Initiator: page.Initiator{Type: "other"}, Timing: *r.Timing})
			}
			if b.icons.round == round {
				b.fetchedIcon(frames, status)
			}
		})
	}, func(error) {})
}

// fetchedIcon takes the bitmaps' sizes the icon tried got, none if its
// fetch failed with status, and tries the next one if it may be better,
// as FaviconHandler::OnDidDownloadFavicon does.
func (b *Tab) fetchedIcon(frames [][2]int, status int) {
	f := &b.icons
	if len(frames) == 0 && status == 404 {
		b.missing().add(f.tries[f.at].url)
	}
	if s := iconScore(frames); len(frames) > 0 && s > f.best {
		f.best = s
	}
	if f.at+1 >= len(f.tries) || f.best > 0 && f.tries[f.at+1].score <= f.best {
		return
	}
	f.at++
	b.fetchIcon()
}

// missing is what favicons the browser asks for no more.
func (b *Tab) missing() *missingIcons {
	if b.opt.missingIcons == nil {
		b.opt.missingIcons = &missingIcons{}
	}
	return b.opt.missingIcons
}

// linkScore is how well an icon's link says it fits, as
// FaviconCandidate::FromFaviconURL has it for the desktop: 1 for one of
// any size or none given, else how well the sizes given fit.
func linkScore(sizes [][2]int) float32 {
	if len(sizes) == 0 || slices.Contains(sizes, [2]int{}) {
		return 1
	}
	return iconScore(sizes)
}

// iconScore is how well bitmaps of sizes fit the sizes Chrome wants, as
// select_favicon_frames' GetCandidateIndicesWithBestScores has it: the
// mean, over those sizes, of the best fit of one of them.
func iconScore(sizes [][2]int) float32 {
	if len(sizes) == 0 {
		return 0
	}
	var total float32
	for _, want := range iconSizes {
		total += fit(sizes, want)
	}
	return total / float32(len(iconSizes))
}

// fit is how well the best of bitmaps of sizes fits a square of side
// want (GetCandidateIndexWithBestScore): one of that size best, then one
// not huge, then one scaled down rather than up, then one scaled least.
func fit(sizes [][2]int, want int) float32 {
	if slices.Contains(sizes, [2]int{want, want}) {
		return 1
	}
	huge := want * 8
	d := float32(want)
	var best float32
	for i, s := range sizes {
		edge := float32(s[0]+s[1]) / 2
		var score float32
		switch {
		case s[0] >= huge || s[1] >= huge:
			score = float32(min(1, d/edge) * 0.01)
		case s[0] >= want && s[1] >= want:
			score = float32(d/edge*0.01) + 0.15
		default:
			score = float32(min(1, edge/d)*0.01) + 0.1
		}
		if i == 0 || score > best {
			best = score
		}
	}
	return best
}

// iconFrames are the sizes of the bitmaps Chrome takes of an icon's
// image, body of MIME type typ: an SVG drawn at the size it most wants,
// else the first frame of each size, up to 8, of an image it decodes
// (WebImage::FramesFromData); then those that fit the most it keeps, or
// if none does, the smallest, as ImageDownloaderImpl's
// FilterAndResizeImagesForMaximalSize has it. None if it decodes none.
func iconFrames(body []byte, typ string) [][2]int {
	var frames [][2]int
	switch {
	case typ == "image/svg+xml":
		if strings.Contains(string(body), "<svg") {
			frames = [][2]int{{iconMaxSize, iconMaxSize}}
		}
	case len(body) >= 6 && binary.LittleEndian.Uint16(body) == 0 && (binary.LittleEndian.Uint16(body[2:]) == 1 || binary.LittleEndian.Uint16(body[2:]) == 2):
		frames = icoFrames(body)
	case len(body) >= 26 && string(body[:2]) == "BM":
		w, h := int32(binary.LittleEndian.Uint32(body[18:])), int32(binary.LittleEndian.Uint32(body[22:]))
		if h < 0 {
			h = -h
		}
		if w > 0 && h > 0 {
			frames = [][2]int{{int(w), int(h)}}
		}
	case imgdec.Type(body) != "":
		if m, err := pagemem.New(64 << 20); err == nil {
			img, err := imgdec.Decode(body, pagemem.NewArena(m), pagemem.NewArena(m), 1<<24)
			if err == nil {
				frames = [][2]int{{int(img.W), int(img.H)}}
			}
			m.Close()
		}
	}
	var kept [][2]int
	least := -1
	for i, s := range frames {
		if least < 0 || max(s[0], s[1]) < max(frames[least][0], frames[least][1]) {
			least = i
		}
		if s[0] <= iconMaxSize && s[1] <= iconMaxSize {
			kept = append(kept, s)
		}
	}
	if len(kept) == 0 && least >= 0 {
		kept = [][2]int{frames[least]}
	}
	return kept
}

// icoFrames are the sizes of the images of an ICO or CUR file, in the
// order Blink's ICOImageDecoder gives them, larger first, then deeper,
// the first of each size, of the first 8.
func icoFrames(b []byte) [][2]int {
	type entry struct{ w, h, bits int }
	n := int(binary.LittleEndian.Uint16(b[4:]))
	var es []entry
	for i := range n {
		o := 6 + 16*i
		if o+16 > len(b) {
			break
		}
		w, h := int(b[o]), int(b[o+1])
		if w == 0 {
			w = 256
		}
		if h == 0 {
			h = 256
		}
		es = append(es, entry{w, h, int(binary.LittleEndian.Uint16(b[o+6:]))})
	}
	sort.SliceStable(es, func(i, j int) bool {
		a, b := es[i].w*es[i].h, es[j].w*es[j].h
		if a == b {
			return es[i].bits > es[j].bits
		}
		return a > b
	})
	var out [][2]int
	for i, e := range es {
		if i == 8 {
			break
		}
		if s := [2]int{e.w, e.h}; len(out) == 0 || out[len(out)-1] != s {
			out = append(out, s)
		}
	}
	return out
}

// dataURLBody is the body of data: URL u and its MIME type.
func dataURLBody(u string) ([]byte, string) {
	head, data, ok := strings.Cut(u[5:], ",")
	if !ok {
		return nil, ""
	}
	typ, params, _ := strings.Cut(head, ";")
	typ = strings.ToLower(strings.TrimSpace(typ))
	if v, err := url.PathUnescape(data); err == nil {
		data = v
	}
	if strings.HasSuffix(strings.ToLower(params), "base64") {
		b, err := base64.StdEncoding.DecodeString(strings.Map(func(r rune) rune {
			if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' {
				return -1
			}
			return r
		}, data))
		if err != nil {
			return nil, typ
		}
		return b, typ
	}
	return []byte(data), typ
}
