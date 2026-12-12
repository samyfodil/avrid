package browser

import "context"

// contentScript gives the markup of a document, its doctype's then its
// root element's, as Playwright's content gives it.
const contentScript = `() => {
	let s = '';
	if (document.doctype) s = new XMLSerializer().serializeToString(document.doctype);
	if (document.documentElement) s += document.documentElement.outerHTML;
	return s;
}`

// setContentScript writes html into the document in place of what it
// holds, as Playwright's setContent does.
const setContentScript = `html => {
	document.open();
	document.write(html);
	document.close();
}`

// Content is the markup of the page's document: its doctype, then its
// root element's outer HTML, as Playwright's content gives it.
func (p *Page) Content(ctx context.Context) (string, error) { return p.MainFrame().Content(ctx) }

// SetContent puts html in the page's document in place of what it holds,
// as document.open, write and close do, the document keeping its URL and
// its window, and waits for it to load as far as opt says, as
// Playwright's setContent does.
func (p *Page) SetContent(ctx context.Context, html string, opt GotoOptions) error {
	return p.MainFrame().SetContent(ctx, html, opt)
}

// Content is the page's Content of f's document.
func (f *Frame) Content(ctx context.Context) (string, error) { return f.read(ctx, contentScript) }

// SetContent is the page's SetContent of f's document.
func (f *Frame) SetContent(ctx context.Context, html string, opt GotoOptions) error {
	if _, err := waitUntil(opt); err != nil {
		return err
	}
	if _, err := f.Evaluate(ctx, setContentScript, html); err != nil {
		return err
	}
	return f.p.waitForURL(ctx, f.target(), URLPattern{}, opt)
}
