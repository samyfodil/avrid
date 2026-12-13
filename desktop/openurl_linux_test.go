package desktop

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestRuntimeOpenURL checks the runtime's OpenURL: a promise settled
// once xdg-open, where no desktop portal answers, has the URL, and
// rejected for a scheme other than http and https.
func TestRuntimeOpenURL(t *testing.T) {
	dir := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$@\" > %s/opened.tmp && mv %s/opened.tmp %s/opened\n", dir, dir, dir)
	if err := os.WriteFile(filepath.Join(dir, "xdg-open"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(dir, "nobus"))
	a, err := New(Options{Title: "App", Assets: frontend})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- a.run(newFakeWindow(), true) }()
	defer func() {
		a.Quit()
		<-done
	}()
	eval := func(src string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for {
			a.mu.Lock()
			b := a.main.tab
			a.mu.Unlock()
			if b != nil {
				v, err := b.Evaluate(ctx, src, nil)
				if err != nil {
					t.Fatal(err)
				}
				return string(v)
			}
			time.Sleep(time.Millisecond)
		}
	}
	for deadline := time.Now().Add(10 * time.Second); eval(`typeof runtime`) != `"object"`; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the runtime did not load")
		}
	}
	if got := eval(`runtime.OpenURL('file:///etc/passwd').then(() => 'opened', () => 'refused')`); got != `"refused"` {
		t.Errorf("file: URL %s", got)
	}
	if got := eval(`runtime.OpenURL('https://example.com/docs').then(() => 'opened')`); got != `"opened"` {
		t.Fatalf("https URL: %s", got)
	}
	// xdg-open is started, not waited for.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		b, err := os.ReadFile(filepath.Join(dir, "opened"))
		if err == nil {
			if string(b) != "https://example.com/docs\n" {
				t.Errorf("xdg-open got %q", b)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("xdg-open was not run")
		}
	}
}
