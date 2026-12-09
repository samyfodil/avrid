package font

import (
	"bytes"
	"compress/gzip"
	"embed"
	"io"
)

// Face bits select a style of a built-in family.
const (
	Bold   = 1
	Italic = 2
	Mono   = 4 // a monospaced family; the family itself picks the face
)

// The built-in families, the fonts Chrome on Linux draws the generic and
// common families in. A family's faces are at Family*4 + Bold|Italic.
const (
	FamilySerif      = iota // Liberation Serif
	FamilySans              // Liberation Sans
	FamilyMono              // Liberation Mono
	FamilyDejaVuMono        // DejaVu Sans Mono
	FamilyNoto              // Noto Sans
	FamilyDejaVu            // DejaVu Sans
	BuiltinFamilies
)

// BuiltinFaces is the number of built-in faces, which come first in a Cache.
const BuiltinFaces = BuiltinFamilies * 4

// FaceArabic is the face after them, Noto Sans Arabic, in which Chrome on
// Linux draws Arabic that a face lacks.
const FaceArabic = BuiltinFaces

// FaceMath is Noto Sans Math, in which Chrome on Linux draws the
// mathematical symbols and alphanumerics a face lacks.
const FaceMath = BuiltinFaces + 1

//go:embed data/*.ttf.gz
var data embed.FS

var files = [BuiltinFamilies]string{"serif", "sans", "mono", "dejavumono", "noto", "dejavu"}

var styles = [4]string{"r", "b", "i", "bi"}

// Builtin parses the built-in faces, indexed by family*4 + Bold|Italic,
// and FaceArabic and FaceMath after them.
func Builtin() ([]*Font, error) {
	faces := make([]*Font, BuiltinFaces+2)
	for fam, name := range files {
		for st, suffix := range styles {
			f, err := load(name + "-" + suffix)
			if err != nil {
				return nil, err
			}
			faces[fam*4+st] = f
		}
	}
	f, err := load("arabic-r")
	if err != nil {
		return nil, err
	}
	f.hintNormal = true
	faces[FaceArabic] = f
	if faces[FaceMath], err = load("math-r"); err != nil {
		return nil, err
	}
	faces[FaceMath].hintNormal = true
	return faces, nil
}

func load(name string) (*Font, error) {
	z, err := data.ReadFile("data/" + name + ".ttf.gz")
	if err != nil {
		return nil, err
	}
	r, err := gzip.NewReader(bytes.NewReader(z))
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	return Parse(b)
}
