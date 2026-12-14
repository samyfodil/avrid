package js

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/warp/hostos"
)

// TestCacheFS checks that the file system the compile cache has reaches
// the files in its directory, and above it only to look at or make the
// directories it is in, and nothing else but a look at the executable.
func TestCacheFS(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "cache", "avrid", "js")
	exe := filepath.Join(root, "app")
	if err := os.WriteFile(exe, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	c := cacheFS{hostos.Real().FS, dir, exe}
	for _, d := range []string{filepath.Join(root, "cache"), filepath.Join(root, "cache", "avrid"), dir, filepath.Join(dir, "build")} {
		if err := c.Mkdir(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	unit := filepath.Join(dir, "build", "u.unit")
	f, err := c.OpenFile(unit+".tmp", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err := c.Rename(unit+".tmp", unit); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{unit, filepath.Join(dir, "build"), dir, root, exe} {
		if _, err := c.Stat(p); err != nil {
			t.Errorf("stat %s: %v", p, err)
		}
	}
	if f, err := c.Open(dir); err != nil {
		t.Errorf("open %s: %v", dir, err)
	} else {
		f.Close()
	}
	outside := filepath.Join(root, "cache", "other")
	escape := filepath.Join(dir, "..", "x")
	denials := map[string]error{
		"open above":      func() error { _, err := c.Open(filepath.Join(root, "cache")); return err }(),
		"open outside":    func() error { _, err := c.Open(outside); return err }(),
		"create outside":  func() error { _, err := c.OpenFile(outside, os.O_WRONLY|os.O_CREATE, 0o644); return err }(),
		"create escaping": func() error { _, err := c.OpenFile(escape, os.O_WRONLY|os.O_CREATE, 0o644); return err }(),
		"stat outside":    func() error { _, err := c.Stat(outside); return err }(),
		"mkdir beside":    c.Mkdir(filepath.Join(root, "cache", "avrid", "other"), 0o755),
		"rename out":      c.Rename(unit, outside),
		"rename in":       c.Rename(outside, unit),
		"remove above":    c.Remove(filepath.Join(root, "cache", "avrid")),
		"remove exe":      c.Remove(exe),
		"chmod":           c.Chmod(unit, 0o777),
		"chtimes":         c.Chtimes(unit, time.Now(), time.Now()),
	}
	for what, err := range denials {
		if !errors.Is(err, fs.ErrPermission) {
			t.Errorf("%s: got %v, want a permission error", what, err)
		}
	}
	if _, err := os.Stat(unit); err != nil {
		t.Errorf("the unit is gone: %v", err)
	}
	if err := c.Remove(unit); err != nil {
		t.Error(err)
	}
}

// TestPlatformCache checks that a page keeps the prelude and web.js in
// the compile cache, where the next process finds them.
func TestPlatformCache(t *testing.T) {
	c := platformCache()
	if c == nil {
		t.Skip("no user cache directory")
	}
	r, err := Open([]byte("<p>x"), page.Options{Width: 100, Height: 100, BaseURL: "https://x.test/"}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		units, _ := filepath.Glob(filepath.Join(c.Dir(), "*.unit"))
		if len(units) >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d units in %s, want the prelude and web.js", len(units), c.Dir())
		}
	}
}
