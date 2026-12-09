package window

import (
	"mime"
	"slices"
	"strings"
)

// PickFiles shows a dialog for the user to pick a file, or several if
// multiple, of the types accept names as a file input's accept attribute
// does, and returns their paths, none if the user picked none. It
// returns once the dialog is closed.
func PickFiles(accept string, multiple bool) ([]string, error) {
	return pickFiles(fileFilter(accept), multiple)
}

// filter is the files a dialog offers: those with exts, extensions
// without the dot, and those of kinds, "image", "video" or "audio". It
// offers all files if it names none.
type filter struct {
	exts  []string
	kinds []string
}

// kindExts are the extensions of the files of each kind a dialog that
// cannot name kinds offers.
var kindExts = map[string][]string{
	"image": {"png", "jpg", "jpeg", "gif", "webp", "avif", "svg", "bmp", "ico", "apng", "tif", "tiff"},
	"video": {"mp4", "webm", "ogv", "mov", "m4v", "mkv", "avi"},
	"audio": {"mp3", "wav", "ogg", "oga", "m4a", "aac", "flac", "opus", "weba"},
}

// fileFilter is the filter of accept: its extensions, its MIME types'
// extensions, and its kinds, as image/* names them. A type it knows no
// extension of leaves all files offered.
func fileFilter(accept string) filter {
	var f filter
	for tok := range strings.SplitSeq(accept, ",") {
		tok = strings.ToLower(strings.TrimSpace(tok))
		switch {
		case tok == "":
		case strings.HasPrefix(tok, "."):
			f.exts = append(f.exts, tok[1:])
		case strings.HasSuffix(tok, "/*") && kindExts[strings.TrimSuffix(tok, "/*")] != nil:
			f.kinds = append(f.kinds, strings.TrimSuffix(tok, "/*"))
		default:
			exts, _ := mime.ExtensionsByType(tok)
			if len(exts) == 0 {
				return filter{}
			}
			for _, e := range exts {
				f.exts = append(f.exts, e[1:])
			}
		}
	}
	slices.Sort(f.exts)
	f.exts = slices.Compact(f.exts)
	return f
}

// all reports whether f offers all files.
func (f filter) all() bool { return len(f.exts) == 0 && len(f.kinds) == 0 }

// allExts are the extensions of the files f offers, its kinds' among
// them.
func (f filter) allExts() []string {
	exts := slices.Clone(f.exts)
	for _, k := range f.kinds {
		exts = append(exts, kindExts[k]...)
	}
	slices.Sort(exts)
	return slices.Compact(exts)
}

// name is what a dialog calls the files f offers.
func (f filter) name() string {
	if len(f.exts) == 0 && len(f.kinds) == 1 {
		return map[string]string{"image": "Images", "video": "Videos", "audio": "Audio"}[f.kinds[0]]
	}
	return "Accepted files"
}
