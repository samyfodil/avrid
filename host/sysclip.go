package host

import "github.com/samyfodil/avrid/js"

// SystemClipboard is the system's clipboard, Clipboard's, for
// browser.Options.Clipboard: the text pages copy goes to other programs,
// and what those copy pastes in the pages.
func SystemClipboard() *js.Clipboard { return js.NewSystemClipboard(systemClipboard{}) }

type systemClipboard struct{}

func (systemClipboard) ReadText() (string, string, error) {
	clip, err := Clipboard()
	return clip.Text, clip.HTML, err
}

func (systemClipboard) WriteText(text, html string) error {
	return SetClipboard(Clip{Text: text, HTML: html})
}
