package pdf

import (
	"bufio"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samyfodil/avrid/canvas"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/pagemem"
)

// TestCorpus draws the pages of a local corpus and compares them with
// Chrome 143's viewer and pdftoppm. AVRID_PDF_CORPUS is a directory of
// manifest-*.tsv files (file, page, zoom, width, height, status: one line a
// page, as Chrome showed it) and png/ (NAME-pN.png from Chrome, NAME-pN.pop.png
// from pdftoppm); AVRID_PDF_ROOT is where the files are. It writes
// results.tsv there, one line a page, and with AVRID_PDF_BASE (an earlier
// results.tsv) lists the pages that got worse. AVRID_PDF_MATCH limits it to
// files matching a regular expression.
func TestCorpus(t *testing.T) {
	dir, root := os.Getenv("AVRID_PDF_CORPUS"), os.Getenv("AVRID_PDF_ROOT")
	if dir == "" || root == "" {
		t.Skip("AVRID_PDF_CORPUS and AVRID_PDF_ROOT not set")
	}
	var match *regexp.Regexp
	if m := os.Getenv("AVRID_PDF_MATCH"); m != "" {
		match = regexp.MustCompile(m)
	}
	mans, _ := filepath.Glob(filepath.Join(dir, "manifest-*.tsv"))
	type job struct {
		file   string
		page   int
		zoom   float64
		w, h   int
		status string
		// x, y place the page in Chrome's screenshot, if given.
		x, y int
		crop bool
	}
	byFile := map[string][]job{}
	var files []string
	for _, m := range mans {
		b, err := os.ReadFile(m)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range strings.Split(string(b), "\n") {
			f := strings.Split(l, "\t")
			if len(f) < 6 || match != nil && !match.MatchString(f[0]) {
				continue
			}
			j := job{file: f[0], status: f[5]}
			j.page, _ = strconv.Atoi(f[1])
			j.zoom, _ = strconv.ParseFloat(f[2], 64)
			j.w, _ = strconv.Atoi(f[3])
			j.h, _ = strconv.Atoi(f[4])
			if j.status == "ok" && (j.w == 0 || j.h == 0) {
				// PDFium's page has no area (a CropBox outside its
				// MediaBox): what Chrome shows for it is not its content.
				j.status = "chrome-empty-page"
			}
			if len(f) >= 8 {
				// Chrome draws a page at a fractional place into the
				// pixels that enclose it.
				x, _ := strconv.ParseFloat(f[6], 64)
				y, _ := strconv.ParseFloat(f[7], 64)
				j.x, j.y = int(math.Floor(x)), int(math.Floor(y))
				j.w = int(math.Ceil(x+float64(j.w))) - j.x
				j.h = int(math.Ceil(y+float64(j.h))) - j.y
				j.crop = true
			}
			if byFile[j.file] == nil {
				files = append(files, j.file)
			}
			byFile[j.file] = append(byFile[j.file], j)
		}
	}
	sort.Strings(files)
	type result struct {
		job
		res     string
		ms      int
		budget  int
		nearC   float64
		farC    float64
		nearP   float64
		farP    float64
		message string
	}
	results := make([]result, 0, len(files))
	var mu sync.Mutex
	work := make(chan string)
	var wg sync.WaitGroup
	workers := min(runtime.GOMAXPROCS(0), 4)
	if n, err := strconv.Atoi(os.Getenv("AVRID_PDF_WORKERS")); err == nil && n > 0 {
		workers = n
	}
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fc, err := font.NewBuiltinCache(64 << 20)
			if err != nil {
				panic(err)
			}
			addCJKFonts(t, fc)
			for f := range work {
				b, err := os.ReadFile(filepath.Join(root, f))
				var out []result
				var d *Document
				dead := false
				if err == nil {
					d, err = Open(b, Limits{Decoded: 256 << 20})
				}
				for _, j := range byFile[f] {
					r := result{job: j}
					switch {
					case strings.HasPrefix(j.status, "chrome-"):
						r.res = j.status
						if err != nil {
							r.message = err.Error()
						}
					case err != nil:
						r.res, r.message = "open-error", err.Error()
					case j.page >= d.NumPages():
						r.res = "no-page"
					case dead:
						r.res = "after-timeout"
					default:
						r.res, r.ms, r.message = "ok", 0, ""
						img, msg, ms := corpusRender(d, fc, j.page, j.zoom, j.w, j.h)
						r.ms, r.budget = ms, d.overBudget
						d.overBudget = 0
						switch {
						case msg == "timeout":
							r.res, dead = "timeout", true
						case strings.Contains(msg, "runtime error") || strings.Contains(msg, "panic"):
							r.res, r.message = "panic", msg
						case msg != "":
							r.res, r.message = "error", msg
						}
						if img != nil {
							name := filepath.Join(dir, "png", regexp.MustCompile(`[^A-Za-z0-9._-]`).ReplaceAllString(f, "_")+fmt.Sprintf("-p%d", j.page))
							at := image.Point{}
							if j.crop {
								at = image.Pt(j.x, j.y)
							}
							r.nearC, r.farC = corpusDiff(img, name+".png", at)
							switch r.nearC {
							case -2:
								r.res = "chrome-unpainted"
							case -3:
								r.res = "chrome-crashed"
							}
							r.nearP, r.farP = corpusDiff(img, name+".pop.png", image.Point{})
							if os.Getenv("AVRID_PDF_SAVE") != "" {
								corpusSave(name+".av.png", img)
							}
						}
					}
					out = append(out, r)
				}
				mu.Lock()
				results = append(results, out...)
				mu.Unlock()
			}
		}()
	}
	for _, f := range files {
		work <- f
	}
	close(work)
	wg.Wait()
	sort.Slice(results, func(a, b int) bool {
		if results[a].file != results[b].file {
			return results[a].file < results[b].file
		}
		return results[a].page < results[b].page
	})
	out, err := os.Create(filepath.Join(dir, "results.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	w := bufio.NewWriter(out)
	count := map[string]int{}
	var near, far []float64
	slow := 0
	for _, r := range results {
		fmt.Fprintf(w, "%s\t%d\t%s\t%d\t%d\t%.2f\t%.3f\t%.2f\t%.3f\t%s\n", r.file, r.page, r.res, r.ms, r.budget,
			r.nearC, r.farC, r.nearP, r.farP, strings.ReplaceAll(r.message, "\t", " "))
		count[r.res]++
		if r.budget > 0 {
			count["budget"]++
		}
		if r.ms > 1000 {
			slow++
		}
		if r.res == "ok" && r.nearC >= 0 {
			near = append(near, r.nearC)
			far = append(far, r.farC)
		}
	}
	w.Flush()
	out.Close()
	sort.Float64s(near)
	sort.Float64s(far)
	q := func(v []float64, p float64) float64 {
		if len(v) == 0 {
			return 0
		}
		return v[min(len(v)-1, int(p*float64(len(v))))]
	}
	good := 0
	for _, f := range far {
		if f < 0.5 {
			good++
		}
	}
	t.Logf("pages %d: %v; slower than 1 s: %d", len(results), count, slow)
	t.Logf("vs Chrome, %d pages: far < 0.5%%: %d (%.1f%%); near median %.2f%%, p10 %.2f%%; far median %.3f%%, p90 %.3f%%",
		len(far), good, 100*float64(good)/float64(max(1, len(far))), q(near, .5), q(near, .1), q(far, .5), q(far, .9))
	if base := os.Getenv("AVRID_PDF_BASE"); base != "" {
		corpusRegressions(t, base, results2map(results, func(r result) (string, string, float64) {
			return fmt.Sprintf("%s\t%d", r.file, r.page), r.res, r.farC
		}))
	}
}

func results2map[R any](rs []R, f func(R) (string, string, float64)) map[string][2]string {
	m := map[string][2]string{}
	for _, r := range rs {
		k, res, far := f(r)
		m[k] = [2]string{res, strconv.FormatFloat(far, 'f', 3, 64)}
	}
	return m
}

// corpusRegressions lists the pages whose result was ok in base and is not
// now, or whose far share grew by more than half a percent.
func corpusRegressions(t *testing.T, base string, now map[string][2]string) {
	b, err := os.ReadFile(base)
	if err != nil {
		t.Fatal(err)
	}
	worse, better := 0, 0
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Split(l, "\t")
		if len(f) < 9 {
			continue
		}
		k := f[0] + "\t" + f[1]
		n, ok := now[k]
		if !ok {
			continue
		}
		was, _ := strconv.ParseFloat(f[6], 64)
		is, _ := strconv.ParseFloat(n[1], 64)
		switch {
		case f[2] == "ok" && n[0] != "ok", f[2] == "ok" && is > was+0.5:
			worse++
			t.Logf("worse: %s: %s far %.3f -> %s far %.3f", strings.ReplaceAll(k, "\t", " p"), f[2], was, n[0], is)
		case f[2] != "ok" && n[0] == "ok", n[0] == "ok" && is < was-0.5:
			better++
		}
	}
	t.Logf("against %s: %d pages better, %d worse", base, better, worse)
}

// corpusRender draws a page at w×h as Chrome's viewer fits it at zoom, on a
// goroutine of its own, giving up after 20 s.
func corpusRender(d *Document, fc *font.Cache, page int, zoom float64, w, h int) (*image.RGBA, string, int) {
	if w <= 0 || h <= 0 {
		pw, ph := d.PageSize(page)
		w, h = int(pw*zoom*96/72), int(ph*zoom*96/72)
	}
	if w <= 0 || h <= 0 || w*h > 40<<20 {
		return nil, "page size", 0
	}
	type res struct {
		img *image.RGBA
		msg string
	}
	done := make(chan res, 1)
	start := time.Now()
	go func() {
		mem, err := pagemem.New(1 << 30)
		if err != nil {
			done <- res{msg: err.Error()}
			return
		}
		defer mem.Close()
		s := canvas.NewSurface(mem, w, h)
		msg := ""
		func() {
			defer func() {
				if r := recover(); r != nil {
					msg = fmt.Sprintf("panic: %v", r)
				}
			}()
			if err := d.RenderView(page, s, fc, mem, View{Scale: zoom * 96 / 72, W: w, H: h}); err != nil {
				msg = err.Error()
			}
		}()
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		pix := s.Pix()
		for y := range h {
			copy(img.Pix[y*img.Stride:][:4*w], pix[y*s.Stride():])
		}
		done <- res{img, msg}
	}()
	select {
	case r := <-done:
		return r.img, r.msg, int(time.Since(start).Milliseconds())
	case <-time.After(20 * time.Second):
		return nil, "timeout", 20000
	}
}

// corpusDiff compares img with the PNG named, its part at at: near is the share of pixels
// within 8 levels in every channel, far the share more than 64 levels from
// every pixel of the oracle's 3×3 neighbourhood, so that antialiasing and
// one-pixel shifts do not count. Both are -1 without the oracle, -2 if
// Chrome's page is not drawn.
func corpusDiff(img *image.RGBA, name string, at image.Point) (near, far float64) {
	f, err := os.Open(name)
	if err != nil {
		return -1, -1
	}
	defer f.Close()
	o, err := png.Decode(f)
	if err != nil {
		return -1, -1
	}
	ob := o.Bounds()
	ob.Min = ob.Min.Add(at)
	w, h := min(img.Rect.Dx(), ob.Dx()), min(img.Rect.Dy(), ob.Dy())
	if w <= 0 || h <= 0 {
		return -1, -1
	}
	if os.Getenv("AVRID_PDF_SAVE") != "" && at != (image.Point{}) {
		crop := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				crop.Set(x, y, o.At(ob.Min.X+x, ob.Min.Y+y))
			}
		}
		corpusSave(strings.TrimSuffix(name, ".png")+".chrome.png", crop)
	}
	or := image.NewRGBA(image.Rect(0, 0, w, h))
	blank := at != (image.Point{})
	for y := range h {
		for x := range w {
			or.Set(x, y, o.At(ob.Min.X+x, ob.Min.Y+y))
			if i := or.PixOffset(x, y); blank && (or.Pix[i] != 40 || or.Pix[i+1] != 40 || or.Pix[i+2] != 40) {
				blank = false
			}
		}
	}
	if blank {
		// Chrome had not drawn the page yet: its place is the viewer's
		// background.
		return -2, -2
	}
	if at != (image.Point{}) {
		// The viewer's plugin crashed: a mid gray page under a black and
		// white sad face.
		gray, other := 0, 0
		for i := 0; i < len(or.Pix); i += 4 {
			switch p := or.Pix[i : i+3]; {
			case p[0] == 128 && p[1] == 128 && p[2] == 128:
				gray++
			case !(p[0] == p[1] && p[1] == p[2] && (p[0] == 0 || p[0] == 255)):
				other++
			}
		}
		if gray > 8*w*h/10 && other < w*h/100 {
			return -3, -3
		}
	}
	px := func(m *image.RGBA, x, y int) (int, int, int) {
		i := y*m.Stride + 4*x
		return int(m.Pix[i]), int(m.Pix[i+1]), int(m.Pix[i+2])
	}
	dist := func(r0, g0, b0, r1, g1, b1 int) int {
		return max(absDiff(r0, r1), absDiff(g0, g1), absDiff(b0, b1))
	}
	nn, nf := 0, 0
	for y := range h {
		for x := range w {
			r0, g0, b0 := px(img, x, y)
			r1, g1, b1 := px(or, x, y)
			d := dist(r0, g0, b0, r1, g1, b1)
			if d <= 8 {
				nn++
			}
			if d <= 64 {
				continue
			}
			ok := false
			for dy := -1; dy <= 1 && !ok; dy++ {
				for dx := -1; dx <= 1 && !ok; dx++ {
					xx, yy := x+dx, y+dy
					if xx < 0 || yy < 0 || xx >= w || yy >= h {
						continue
					}
					r1, g1, b1 := px(or, xx, yy)
					ok = dist(r0, g0, b0, r1, g1, b1) <= 64
				}
			}
			if !ok {
				nf++
			}
		}
	}
	n := float64(w * h)
	return 100 * float64(nn) / n, 100 * float64(nf) / n
}

func corpusSave(name string, img image.Image) {
	f, err := os.Create(name)
	if err != nil {
		return
	}
	png.Encode(f, img)
	f.Close()
}
