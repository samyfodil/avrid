package window

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestOpenURL checks that OpenURL hands an http or https URL to xdg-open
// where no desktop portal answers, and refuses other schemes.
func TestOpenURL(t *testing.T) {
	dir := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$@\" > %s/opened.tmp && mv %s/opened.tmp %s/opened\n", dir, dir, dir)
	if err := os.WriteFile(filepath.Join(dir, "xdg-open"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(dir, "nobus"))
	for _, u := range []string{"file:///etc/passwd", "javascript:alert(1)", "custom://x", "http://", "mailto:a@b.c"} {
		if err := OpenURL(u); err == nil {
			t.Errorf("OpenURL(%q) opened it", u)
		}
	}
	if err := OpenURL("http://127.0.0.1:41234/a?b=c"); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		b, err := os.ReadFile(filepath.Join(dir, "opened"))
		if err == nil {
			if got := string(b); got != "http://127.0.0.1:41234/a?b=c\n" {
				t.Errorf("xdg-open got %q", got)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("xdg-open was not run")
		}
	}
}
