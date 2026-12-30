package pdf

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

// TestPasswords opens PDFium's encrypted test files (RC4 revisions 2 and
// 3, AESV2, AESV3 revisions 5 and 6) with the passwords PDFium's
// cpdf_security_handler_embeddertest.cpp opens them with, as owner and
// as user, in UTF-8 and in Latin-1, and with wrong ones.
func TestPasswords(t *testing.T) {
	const (
		ageUTF8, ageLatin1     = "\xc3\xa2ge", "\xe2ge"
		hotelUTF8, hotelLatin1 = "h\xc3\xb4tel", "h\xf4tel"
	)
	for _, c := range []struct {
		file, password string
		ok             bool
	}{
		{"encrypted.pdf", "", false},
		{"encrypted.pdf", "tiger", false},
		{"encrypted.pdf", "1234", true},
		{"encrypted.pdf", "5678", true},
		{"bug_644.pdf", "tiger", false},
		{"encrypted_hello_world_r2_bad_okey.pdf", "a", false},
		{"encrypted_hello_world_r3_bad_okey.pdf", "a", false},
		{"encrypted_hello_world_r2.pdf", "", false},
		{"encrypted_hello_world_r5.pdf", "", false},
		{"encrypted_hello_world_r6.pdf", "wrong", false},
	} {
		t.Run(c.file+"/"+c.password, func(t *testing.T) { openCrypt(t, c.file, c.password, c.ok) })
	}
	for _, r := range []string{"r2", "r3", "r5", "r6"} {
		for _, pw := range []string{ageUTF8, ageLatin1, hotelUTF8, hotelLatin1} {
			file := "encrypted_hello_world_" + r + ".pdf"
			t.Run(file+"/"+pw, func(t *testing.T) {
				d := openCrypt(t, file, pw, true)
				if d == nil {
					return
				}
				mem, err := pagemem.New(16 << 20)
				if err != nil {
					t.Fatal(err)
				}
				defer mem.Close()
				txt, err := d.Text(0, fonts(t), mem)
				if err != nil {
					t.Fatal(err)
				}
				if got := txt.String(); !strings.Contains(got, "Hello, world!") {
					t.Errorf("text %q, want Hello, world!", got)
				}
			})
		}
	}
}

func openCrypt(t *testing.T, file, password string, ok bool) *Document {
	t.Helper()
	b, err := os.ReadFile("testdata/pdfium-crypt/" + file)
	if err != nil {
		t.Fatal(err)
	}
	d, err := Open(b, Limits{Password: password})
	switch {
	case ok && err != nil:
		t.Errorf("%s with %q: %v", file, password, err)
	case !ok && !errors.Is(err, ErrPassword):
		t.Errorf("%s with %q: %v, want ErrPassword", file, password, err)
	}
	return d
}
