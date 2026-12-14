package font

import (
	"embed"
	"encoding/binary"
	"errors"
	"sync"

	"github.com/samyfodil/avrid/inflate"
	"github.com/samyfodil/avrid/pagemem"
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
	for i := range faces {
		name, normal := builtinFile(i)
		f, err := load(name)
		if err != nil {
			return nil, err
		}
		f.hintNormal = normal
		faces[i] = f
	}
	return faces, nil
}

func load(name string) (*Font, error) {
	b, err := decompress(name, func(n int) []byte { return make([]byte, n) })
	if err != nil {
		return nil, err
	}
	return Parse(b)
}

// builtinFile is the name of built-in face i's file, and whether it is
// hinted as FreeType's normal mode hints, not its light one.
func builtinFile(i int) (name string, normal bool) {
	switch i {
	case FaceArabic:
		return "arabic-r", true
	case FaceMath:
		return "math-r", true
	}
	return files[i/4] + "-" + styles[i%4], false
}

// decompress decompresses built-in font file name into the buffer alloc gives
// for its size.
func decompress(name string, alloc func(n int) []byte) ([]byte, error) {
	z, err := data.ReadFile("data/" + name + ".ttf.gz")
	if err != nil {
		return nil, err
	}
	if len(z) < 4 {
		return nil, errors.New("font: built-in file " + name + " is truncated")
	}
	b := alloc(int(binary.LittleEndian.Uint32(z[len(z)-4:])))
	if err := inflate.Gzip(z, b, new(inflate.Tables)); err != nil {
		return nil, err
	}
	return b, nil
}

// builtinBytes bounds the memory the built-in faces are decompressed
// into: they take 11 MiB.
const builtinBytes = 32 << 20

// builtins are a Cache's built-in faces, decompressed into memory of
// their own, which needs no lock of the cache's, the first time each is
// asked for.
type builtins struct {
	once  [BuiltinFaces + 2]sync.Once
	mu    sync.Mutex
	mem   *pagemem.Memory
	arena *pagemem.Arena
}

func (b *builtins) load(i int) *Font {
	b.mu.Lock()
	defer b.mu.Unlock()
	name, normal := builtinFile(i)
	data, err := decompress(name, func(n int) []byte {
		return b.mem.Slice(b.arena.AllocUninit(uint32(n), 8), uint32(n))
	})
	if err != nil {
		panic(err)
	}
	f, err := Parse(data)
	if err != nil {
		panic(err)
	}
	f.hintNormal = normal
	return f
}
