package page_test

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/html"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/pagemem"
)

var (
	wptUpdate = flag.Bool("wpt.update", false, "rewrite testdata/wpt/expectations.txt from the current results")
	wptOut    = flag.String("wpt.out", "", "write test, reference and diff PNGs of failing WPT reftests under this directory")
)

const (
	wptRoot         = "../testdata/wpt"
	wptExpectations = wptRoot + "/expectations.txt"
	wptOrigin       = "http://wpt.test/"
	wptWidth        = 800
	wptHeight       = 600
)

// wptNeedsLayout lists what avrid cannot lay out or paint yet. A test whose
// text, references or linked stylesheets match one of these is skipped with
// that reason.
var wptNeedsLayout = []struct {
	reason string
	re     *regexp.Regexp
}{
	{"float: inline-start/end", regexp.MustCompile(`(?i)\bfloat\s*:\s*inline-(start|end)`)},
	{"scrolling", regexp.MustCompile(`(?i)\bscroll(To|By|Top|Left|IntoView)\b`)},
}

type wptRef struct {
	path     string
	mismatch bool
}

type wptRange struct{ lo, hi int }

type wptFuzzy struct {
	ref            string // empty: applies to every reference
	maxDiff, total wptRange
}

type wptTest struct {
	path  string
	refs  []wptRef
	fuzzy []wptFuzzy
	skip  string
}

// wptDoc is what the runner reads from a vendored HTML file.
type wptDoc struct {
	refs   []wptRef
	fuzzy  []wptFuzzy
	sheets []string
}

func TestWPT(t *testing.T) {
	tests := wptManifest(t)
	expected := wptReadExpectations(t)

	byPath := map[string]*wptTest{}
	for _, wt := range tests {
		byPath[wt.path] = wt
	}
	for p := range expected {
		if wt := byPath[p]; wt == nil || wt.skip != "" {
			if !*wptUpdate {
				t.Errorf("%s: listed in expectations.txt but not a runnable test", p)
			}
		}
	}

	type counts struct {
		pass, fail int
		skip       map[string]int
	}
	perDir := map[string]*counts{}
	failing := map[string]bool{}
	ran := map[string]bool{}
	refs := map[string]*image.RGBA{}

	for _, wt := range tests {
		dir := path.Dir(wt.path)
		c := perDir[dir]
		if c == nil {
			c = &counts{skip: map[string]int{}}
			perDir[dir] = c
		}
		t.Run(wt.path, func(t *testing.T) {
			if wt.skip != "" {
				c.skip[wt.skip]++
				t.Skip("needs layout: " + wt.skip)
			}
			ran[wt.path] = true
			err := wptRun(wt, refs)
			_, listed := expected[wt.path]
			if err != nil {
				c.fail++
				failing[wt.path] = true
				if !listed && !*wptUpdate {
					t.Error(err)
				}
				return
			}
			c.pass++
			if listed && !*wptUpdate {
				t.Errorf("passes but is listed in expectations.txt; remove it (or run with -wpt.update)")
			}
		})
	}

	dirs := make([]string, 0, len(perDir))
	for d := range perDir {
		dirs = append(dirs, d)
	}
	slices.Sort(dirs)
	for _, d := range dirs {
		c := perDir[d]
		skipped, reasons := 0, []string{}
		for r, n := range c.skip {
			skipped += n
			reasons = append(reasons, fmt.Sprintf("%s %d", r, n))
		}
		slices.Sort(reasons)
		t.Logf("%s: %d pass, %d fail, %d skip %v", d, c.pass, c.fail, skipped, reasons)
	}

	if *wptUpdate {
		next := map[string]string{}
		for p, reason := range expected {
			if wt := byPath[p]; wt != nil && wt.skip == "" && !ran[p] {
				next[p] = reason
			}
		}
		for p := range failing {
			reason, ok := expected[p]
			if !ok {
				reason = "unclassified"
			}
			next[p] = reason
		}
		wptWriteExpectations(t, next)
	}
}

// wptManifest finds the vendored reftests: HTML files with rel=match or
// rel=mismatch that are not reference or support files.
func wptManifest(t *testing.T) []*wptTest {
	var tests []*wptTest
	err := filepath.WalkDir(wptRoot, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		rel, err := filepath.Rel(wptRoot, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if ext := path.Ext(rel); ext != ".html" && ext != ".htm" && ext != ".xht" && ext != ".xhtml" {
			return nil
		}
		base := strings.TrimSuffix(path.Base(rel), path.Ext(rel))
		if strings.HasSuffix(base, "-ref") || strings.HasSuffix(base, "-notref") {
			return nil
		}
		for _, d := range []string{"/reference/", "/support/", "/resources/"} {
			if strings.Contains("/"+rel, d) {
				return nil
			}
		}
		doc, src, err := wptParse(rel)
		if err != nil {
			return err
		}
		if len(doc.refs) == 0 {
			return nil
		}
		wt := &wptTest{path: rel, refs: doc.refs, fuzzy: doc.fuzzy}
		texts := []string{string(src)}
		sheets := doc.sheets
		for _, r := range doc.refs {
			rd, rsrc, err := wptParse(r.path)
			if err != nil {
				return fmt.Errorf("%s: reference: %w", rel, err)
			}
			texts = append(texts, string(rsrc))
			sheets = append(sheets, rd.sheets...)
		}
		for _, s := range sheets {
			if b, err := os.ReadFile(wptFile(s)); err == nil {
				texts = append(texts, string(b))
			}
		}
		wt.skip = wptClassify(strings.Join(texts, "\n"))
		tests = append(tests, wt)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(tests) == 0 {
		t.Fatal("no WPT reftests under " + wptRoot)
	}
	return tests
}

func wptClassify(text string) string {
	for _, n := range wptNeedsLayout {
		if n.re.MatchString(text) {
			return n.reason
		}
	}
	return ""
}

// wptParse reads the links and fuzzy metadata of a vendored HTML file with
// the renderer's own parser.
func wptParse(rel string) (*wptDoc, []byte, error) {
	src, err := wptSource(rel)
	if err != nil {
		return nil, nil, err
	}
	mem, err := pagemem.New(1 << 26)
	if err != nil {
		return nil, nil, err
	}
	defer mem.Close()
	d := dom.New(pagemem.NewArena(mem))
	html.Parse(d, src, pagemem.NewArena(mem))

	attr := func(n dom.Ref, name string) string {
		v, _ := d.Attr(n, name)
		return string(v)
	}
	doc := &wptDoc{}
	var fuzzy []string
	for n := d.FirstChild(d.Root); n != 0; n = wptNext(d, n) {
		switch {
		case d.IsHTML(n, dom.TagLink):
			href, ok := wptResolve(rel, attr(n, "href"))
			if !ok {
				continue
			}
			for _, r := range strings.Fields(strings.ToLower(attr(n, "rel"))) {
				switch r {
				case "match", "mismatch":
					doc.refs = append(doc.refs, wptRef{href, r == "mismatch"})
				case "stylesheet":
					doc.sheets = append(doc.sheets, href)
				}
			}
		case d.IsHTML(n, dom.TagMeta) && strings.EqualFold(attr(n, "name"), "fuzzy"):
			fuzzy = append(fuzzy, attr(n, "content"))
		}
	}
	for _, f := range fuzzy {
		fz, err := wptParseFuzzy(rel, f)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", rel, err)
		}
		doc.fuzzy = append(doc.fuzzy, fz)
	}
	return doc, src, nil
}

// wptParseFuzzy parses a <meta name=fuzzy> content attribute:
// [ref-url:]["maxDifference="]range;["totalPixels="]range, where a range is
// N or N-M.
func wptParseFuzzy(rel, content string) (wptFuzzy, error) {
	var fz wptFuzzy
	if i := strings.IndexByte(content, ':'); i >= 0 {
		ref, ok := wptResolve(rel, strings.TrimSpace(content[:i]))
		if !ok {
			return fz, fmt.Errorf("fuzzy ref %q", content[:i])
		}
		fz.ref, content = ref, content[i+1:]
	}
	parts := strings.Split(content, ";")
	if len(parts) != 2 {
		return fz, fmt.Errorf("fuzzy %q", content)
	}
	for i, part := range parts {
		part = strings.TrimSpace(part)
		if k, v, ok := strings.Cut(part, "="); ok {
			switch strings.TrimSpace(k) {
			case "maxDifference":
				i = 0
			case "totalPixels":
				i = 1
			default:
				return fz, fmt.Errorf("fuzzy key %q", k)
			}
			part = strings.TrimSpace(v)
		}
		lo, hi, isRange := strings.Cut(part, "-")
		if !isRange {
			hi = lo
		}
		a, err1 := strconv.Atoi(strings.TrimSpace(lo))
		b, err2 := strconv.Atoi(strings.TrimSpace(hi))
		if err1 != nil || err2 != nil {
			return fz, fmt.Errorf("fuzzy range %q", part)
		}
		if i == 0 {
			fz.maxDiff = wptRange{a, b}
		} else {
			fz.total = wptRange{a, b}
		}
	}
	return fz, nil
}

// wptResolve resolves href against the vendored file rel and returns the
// target's path when it is on the test origin.
func wptResolve(rel, href string) (string, bool) {
	base, err := url.Parse(wptOrigin + rel)
	if err != nil {
		return "", false
	}
	u, err := base.Parse(strings.TrimSpace(href))
	if err != nil || u.Scheme+"://"+u.Host+"/" != wptOrigin {
		return "", false
	}
	p := strings.TrimPrefix(path.Clean(u.Path), "/")
	return p, p != "" && p != "."
}

// wptSource reads a vendored page. XHTML pages are adapted to the HTML
// parser: CDATA section markers are dropped, keeping their text, and
// self-closing tags of non-void elements get an end tag.
func wptSource(rel string) ([]byte, error) {
	src, err := os.ReadFile(wptFile(rel))
	if err != nil {
		return nil, err
	}
	if ext := path.Ext(rel); ext != ".xht" && ext != ".xhtml" {
		return src, nil
	}
	src = bytes.ReplaceAll(src, []byte("<![CDATA["), nil)
	src = bytes.ReplaceAll(src, []byte("]]>"), nil)
	// The svg: prefix the tests bind to the SVG namespace: the parser puts
	// <svg> and its content there itself.
	src = bytes.ReplaceAll(src, []byte("<svg:"), []byte("<"))
	src = bytes.ReplaceAll(src, []byte("</svg:"), []byte("</"))
	return wptSelfClosing.ReplaceAllFunc(src, func(m []byte) []byte {
		sub := wptSelfClosing.FindSubmatch(m)
		if wptVoid[strings.ToLower(string(sub[1]))] {
			return m
		}
		out := append([]byte{'<'}, sub[1]...)
		out = append(out, sub[2]...)
		out = append(out, "></"...)
		out = append(out, sub[1]...)
		return append(out, '>')
	}), nil
}

var (
	wptSelfClosing = regexp.MustCompile(`<([A-Za-z][A-Za-z0-9:-]*)((?:\s[^<>]*?)?)\s*/>`)
	wptVoid        = map[string]bool{"area": true, "base": true, "br": true, "col": true, "embed": true,
		"hr": true, "img": true, "input": true, "link": true, "meta": true, "source": true, "track": true, "wbr": true}
)

func wptFile(rel string) string {
	return filepath.Join(wptRoot, filepath.FromSlash(rel))
}

// wptResources serves http://wpt.test/<path> from testdata/wpt/<path>.
func wptResources(u string, _ page.Kind) ([]byte, error) {
	if !strings.HasPrefix(u, wptOrigin) || strings.Contains(u, "..") {
		return nil, fmt.Errorf("refused %q", u)
	}
	p, err := url.Parse(u)
	if err != nil {
		return nil, err
	}
	rel := strings.TrimPrefix(p.Path, "/")
	if !fs.ValidPath(rel) {
		return nil, fmt.Errorf("refused %q", u)
	}
	return os.ReadFile(wptFile(rel))
}

// wptRender renders a vendored page into an 800x600 viewport image. A page
// with scripts runs them, and is drawn as a WPT runner screenshots it:
// after its load event, once it has no reftest-wait class and no fetch is
// unanswered, two animation frames later.
func wptRender(rel string) (*image.RGBA, error) {
	src, err := wptSource(rel)
	if err != nil {
		return nil, err
	}
	opt := page.Options{
		Width: wptWidth, Height: wptHeight, MinHeight: wptHeight, MaxHeight: wptHeight,
		BaseURL: wptOrigin + rel, Resources: wptResources, GrayText: true,
	}
	if !wptScripted.Match(src) {
		p, err := page.Load(src, opt)
		if err != nil {
			return nil, err
		}
		defer p.Close()
		return wptCopy(p.Image()), nil
	}
	r, err := js.Open(src, opt, js.Options{})
	if err != nil {
		return nil, err
	}
	defer r.Close()
	if err := r.Load(); err != nil {
		return nil, err
	}
	const frame = 16 * time.Millisecond
	after := -1
	for range 5 * time.Second / frame {
		r.Advance(frame)
		if err := r.Frame(); err != nil {
			return nil, err
		}
		if after < 0 && r.Loaded() && !r.Fetching() && !wptWaiting(r.Page()) {
			after = 2
		}
		if after == 0 {
			break
		}
		if after > 0 {
			after--
		}
	}
	return wptCopy(r.Page().Image()), nil
}

var wptScripted = regexp.MustCompile(`(?i)<script\b|\son[a-z]+\s*=`)

// wptWaiting reports whether the root element of p's document still has
// the reftest-wait class.
func wptWaiting(p *page.Page) bool {
	c, _ := p.DocumentElement().Attr("class")
	return slices.Contains(strings.Fields(c), "reftest-wait")
}

// wptCopy copies img out of page memory, which Close frees.
func wptCopy(got *image.RGBA) *image.RGBA {
	img := image.NewRGBA(got.Rect)
	copy(img.Pix, got.Pix)
	return img
}

// wptCompare returns the largest per-channel difference and the number of
// differing pixels.
func wptCompare(a, b *image.RGBA) (maxDiff, total int) {
	for i := 0; i < len(a.Pix); i += 4 {
		d := 0
		for c := range 4 {
			x, y := int(a.Pix[i+c]), int(b.Pix[i+c])
			d = max(d, x-y, y-x)
		}
		if d > 0 {
			total++
			maxDiff = max(maxDiff, d)
		}
	}
	return maxDiff, total
}

// wptEqual applies WPT's fuzzy rule: identical images always match;
// otherwise both measures must fall in the allowed ranges.
func wptEqual(wt *wptTest, ref string, maxDiff, total int) bool {
	if total == 0 {
		return true
	}
	var allowed wptFuzzy
	for _, f := range wt.fuzzy {
		if f.ref == "" {
			allowed = f
		}
	}
	for _, f := range wt.fuzzy {
		if f.ref == ref {
			allowed = f
		}
	}
	return allowed.maxDiff.lo <= maxDiff && maxDiff <= allowed.maxDiff.hi &&
		allowed.total.lo <= total && total <= allowed.total.hi
}

func wptRun(wt *wptTest, cache map[string]*image.RGBA) error {
	img, err := wptRender(wt.path)
	if err != nil {
		return fmt.Errorf("render: %w", err)
	}
	// The test must match one of its match references, if it has any, and
	// none of its mismatch references.
	var fails []string
	matches, matched := 0, false
	for i, r := range wt.refs {
		ref := cache[r.path]
		if ref == nil {
			if ref, err = wptRender(r.path); err != nil {
				return fmt.Errorf("render %s: %w", r.path, err)
			}
			cache[r.path] = ref
		}
		maxDiff, total := wptCompare(img, ref)
		eq := wptEqual(wt, r.path, maxDiff, total)
		if !r.mismatch {
			matches++
			matched = matched || eq
		}
		switch {
		case !r.mismatch && !eq:
			fails = append(fails, fmt.Sprintf("differs from %s: %d pixels, max channel difference %d", r.path, total, maxDiff))
		case r.mismatch && eq:
			return fmt.Errorf("matches mismatch reference %s", r.path)
		default:
			continue
		}
		if *wptOut != "" {
			wptDump(wt.path, i, img, ref)
		}
	}
	if matches > 0 && !matched {
		return fmt.Errorf("%s", strings.Join(fails, "; "))
	}
	return nil
}

// wptDump writes <out>/<test path>/{test,ref-N,diff-N}.png.
func wptDump(rel string, i int, img, ref *image.RGBA) {
	dir := filepath.Join(*wptOut, filepath.FromSlash(rel))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	diff := image.NewRGBA(img.Rect)
	for o := 0; o < len(img.Pix); o += 4 {
		c := color.RGBA{255, 0, 0, 255}
		if [4]byte(img.Pix[o:o+4]) == [4]byte(ref.Pix[o:o+4]) {
			g := 192 + img.Pix[o+1]/4
			c = color.RGBA{g, g, g, 255}
		}
		diff.Pix[o], diff.Pix[o+1], diff.Pix[o+2], diff.Pix[o+3] = c.R, c.G, c.B, c.A
	}
	for name, m := range map[string]*image.RGBA{
		"test.png":                    img,
		fmt.Sprintf("ref-%d.png", i):  ref,
		fmt.Sprintf("diff-%d.png", i): diff,
	} {
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			return
		}
		png.Encode(f, m)
		f.Close()
	}
}

// wptReadExpectations reads expectations.txt: one "path  # reason" per line.
func wptReadExpectations(t *testing.T) map[string]string {
	exp := map[string]string{}
	f, err := os.Open(wptExpectations)
	if os.IsNotExist(err) {
		return exp
	}
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		p, reason, _ := strings.Cut(line, "#")
		reason = strings.TrimSpace(reason)
		if reason == "" {
			reason = "unclassified"
		}
		exp[strings.TrimSpace(p)] = reason
	}
	if err := s.Err(); err != nil {
		t.Fatal(err)
	}
	return exp
}

func wptWriteExpectations(t *testing.T, exp map[string]string) {
	paths := make([]string, 0, len(exp))
	for p := range exp {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	var b strings.Builder
	b.WriteString("# Known WPT reftest failures, one \"path  # reason\" per line.\n")
	b.WriteString("# Regenerate with: go test ./page -run TestWPT -wpt.update\n")
	for _, p := range paths {
		fmt.Fprintf(&b, "%s  # %s\n", p, exp[p])
	}
	if err := os.WriteFile(wptExpectations, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// wptNext is the node after n in tree order.
func wptNext(d *dom.Document, n dom.Ref) dom.Ref {
	if c := d.FirstChild(n); c != 0 {
		return c
	}
	for ; n != 0; n = d.Parent(n) {
		if s := d.Next(n); s != 0 {
			return s
		}
	}
	return 0
}
