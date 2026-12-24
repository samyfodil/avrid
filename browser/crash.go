package browser

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/panics"
)

// Crash is what the page a tab shows in place of one that crashed offers
// beside reloading the page and copying the report of what it crashed
// with.
type Crash struct {
	// Save saves the report under the name it suggests, as the person
	// chooses, and reports whether it did; nil saves it in the person's
	// Downloads folder, as Chrome saves a download.
	Save func(name string, report []byte) (bool, error)
	// Open opens a URL in the person's browser, without which the page
	// offers no issue to report the crash with. That issue is a GitHub
	// repository's new issue form at IssueURL, its title and body filled
	// in from the report ("": avrid's).
	Open     func(u string) error
	IssueURL string
}

// avridIssues is where a crash is reported by default.
const avridIssues = "https://github.com/samyfodil/avrid/issues/new"

// crashBinding is the binding the crash page's buttons call, which only
// its document has.
const crashBinding = "__avridCrash"

// crashPage is the page shown in place of one that crashed with err, as
// Chrome shows its sad tab, with opt's bindings and its own for its
// buttons: nil if err is.
func (b *Tab) crashPage(err error, opt *js.Options) []byte {
	if err == nil {
		return nil
	}
	report := crashReport(err)
	c := b.opt.Crash
	bound := maps.Clone(opt.Bindings)
	if bound == nil {
		bound = map[string]js.Func{}
	}
	bound[crashBinding] = func(call *js.Call) (any, error) {
		if !call.Page.UserActivated() {
			return nil, errors.New("a crash page's button acts on a click")
		}
		act, p := call.Arg(0).String(), call.Pending()
		panics.Go(func() {
			var done bool
			var err error
			switch act {
			case "save":
				save := c.Save
				if save == nil {
					save = saveDownload
				}
				done, err = save(crashName(time.Now()), []byte(report))
			case "issue":
				if c.Open != nil {
					err = c.Open(issueURL(c.IssueURL, report))
					done = err == nil
				}
			}
			if err != nil {
				p.Reject(err)
				return
			}
			p.Resolve(done)
		}, p.Reject)
		return p, nil
	}
	opt.Bindings = bound
	issue := ""
	if c.Open != nil {
		issue = `<button data-act=issue class=text title="Open an issue on GitHub, filled in with the report"><svg class=mark viewBox="0 0 16 16"><path d="` + githubMark + `"/></svg>Open issue</button>`
	}
	return []byte(`<!doctype html><title>Aw, Snap!</title>
<style>
body { font: 15px sans-serif; color: #3c4043; margin: 48px; background: #fff }
.acts { position: fixed; top: 12px; right: 12px; display: flex; gap: 4px }
.acts button { display: flex; padding: 6px; border: 0; border-radius: 6px; background: none; color: #5f6368; cursor: pointer }
.acts button:hover { background: #f1f3f4 }
.acts button.text { align-items: center; gap: 6px; padding: 6px 10px; font: 500 13px sans-serif; border: 1px solid #dadce0 }
.acts svg.mark { width: 16px; height: 16px; fill: currentColor; stroke: none }
.acts button[data-done] { color: #188038 }
.acts button[data-failed] { color: #d93025 }
.acts svg { width: 20px; height: 20px; fill: none; stroke: currentColor; stroke-width: 2; stroke-linecap: round; stroke-linejoin: round }
pre { white-space: pre-wrap; font-size: 12px }
</style>
<div class=acts>` + crashButton("reload", "Reload", `<path d="M20 11a8 8 0 1 0-2.3 5.7M20 4v7h-7"/>`) +
		crashButton("copy", "Copy the report", `<rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15V6a2 2 0 0 1 2-2h9"/>`) +
		crashButton("save", "Download the report", `<path d="M12 4v11M7 10l5 5 5-5M5 20h14"/>`) +
		issue + `</div>
<h2 style="font-weight: 500">Aw, Snap!</h2><p>Something went wrong while displaying this webpage.</p>
<pre>` + html.EscapeString(err.Error()) + `</pre>
<script>
{
	const report = ` + jsString(report) + `, act = window.` + crashBinding + `;
	delete window.` + crashBinding + `;
	const shown = (b, ok) => {
		const k = ok ? 'done' : 'failed';
		b.setAttribute('data-' + k, '');
		setTimeout(() => b.removeAttribute('data-' + k), 1500);
	};
	const acts = {
		reload: () => location.reload(),
		copy: () => navigator.clipboard.writeText(report).then(() => true),
		save: () => act('save'),
		issue: () => act('issue'),
	};
	for (const b of document.querySelectorAll('.acts button')) {
		b.addEventListener('click', () => {
			Promise.resolve(acts[b.dataset.act]()).then(ok => ok && shown(b, true), e => {
				console.error(e);
				shown(b, false);
			});
		});
	}
}
</script>`)
}

// githubMark is the path of GitHub's mark, Octicons' mark-github.
const githubMark = "M8 0c4.42 0 8 3.58 8 8a8.013 8.013 0 0 1-5.45 7.59c-.4.08-.55-.17-.55-.38 0-.27.01-1.13.01-2.2 0-.75-.25-1.23-.54-1.48 1.78-.2 3.65-.88 3.65-3.95 0-.88-.31-1.59-.82-2.15.08-.2.36-1.02-.08-2.12 0 0-.67-.22-2.2.82-.64-.18-1.32-.27-2-.27-.68 0-1.36.09-2 .27-1.53-1.03-2.2-.82-2.2-.82-.44 1.1-.16 1.92-.08 2.12-.51.56-.82 1.28-.82 2.15 0 3.06 1.86 3.75 3.64 3.95-.23.2-.44.55-.51 1.07-.46.21-1.61.55-2.33-.66-.15-.24-.6-.83-1.23-.82-.67.01-.27.38.01.53.34.19.73.9.82 1.13.16.45.68 1.31 2.69.94 0 .67.01 1.3.01 1.49 0 .21-.15.45-.55.38A7.995 7.995 0 0 1 0 8c0-4.42 3.58-8 8-8Z"

// crashButton is the crash page's button for act, its icon an SVG of
// paths.
func crashButton(act, label, paths string) string {
	return `<button data-act=` + act + ` title="` + label + `" aria-label="` + label + `"><svg viewBox="0 0 24 24">` + paths + `</svg></button>`
}

// jsString is s as a JS string literal, which json escapes < in: safe
// in a script element.
func jsString(s string) string {
	q, _ := json.Marshal(s)
	return string(q)
}

// crashReport is the report of what a page crashed with, err: the
// version of avrid and Go, and err.
func crashReport(err error) string {
	v := "(devel)"
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, m := range append([]*debug.Module{&bi.Main}, bi.Deps...) {
			if m.Path == "github.com/samyfodil/avrid" {
				v = m.Version
				if m.Replace != nil {
					v += " => " + m.Replace.Path
				}
				break
			}
		}
	}
	return fmt.Sprintf("avrid %s, %s %s/%s\n\n%s", v, runtime.Version(), runtime.GOOS, runtime.GOARCH, err.Error())
}

// crashName is the name a report saved at t is given.
func crashName(t time.Time) string { return "crash-" + t.Format("20060102-150405") + ".txt" }

// maxIssueURL is about the longest URL GitHub takes for a new issue.
const maxIssueURL = 8000

// issueURL is the new issue form at base ("": avrid's) with report as its
// body, its first line of what crashed its title, the body cut to fit in
// maxIssueURL.
func issueURL(base, report string) string {
	if base == "" {
		base = avridIssues
	}
	_, msg, _ := strings.Cut(report, "\n\n")
	title, _, _ := strings.Cut(msg, "\n")
	if r := []rune(title); len(r) > 120 {
		title = string(r[:120]) + "…"
	}
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	for body, cut := report, false; ; {
		text := "The page crashed:\n\n```\n" + body + "\n```\n"
		if cut {
			text += "\nThe report is cut here; the crash page's Copy has all of it.\n"
		}
		u := base + sep + url.Values{"title": {title}, "body": {text}}.Encode()
		if len(u) <= maxIssueURL || len(body) == 0 {
			return u
		}
		body, cut = strings.ToValidUTF8(body[:len(body)*9/10], ""), true
	}
}

// saveDownload saves report as name in the person's Downloads folder, as
// Chrome saves a download: as "name (1)" and so on when name is taken.
func saveDownload(name string, report []byte) (bool, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return false, err
	}
	dir := filepath.Join(home, "Downloads")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 0; ; i++ {
		p := filepath.Join(dir, name)
		if i > 0 {
			p = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
		}
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return false, err
		}
		if _, err := f.Write(report); err != nil {
			f.Close()
			return false, err
		}
		return true, f.Close()
	}
}
