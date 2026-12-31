package host

import (
	"errors"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// TestUNNotUnbundled checks a program not in an app bundle, as a test
// binary is, shows no notifications, and says so, where asking for the
// user notification center would end it.
func TestUNNotUnbundled(t *testing.T) {
	if os.Getenv("AVRID_UN_BUNDLED") != "" {
		t.Skip("in a bundle")
	}
	if err := ShowNotification(Notification{ID: "a", Title: "avrid test", Silent: true}, func(NotificationEvent) {}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("unbundled: %v", err)
	}
	if _, err := RequestNotificationPermission("https://x.test"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("permission unbundled: %v", err)
	}
}

// TestUNBundled runs TestUNInBundle in the test binary put in an app
// bundle of the test's own, which has a user notification center.
func TestUNBundled(t *testing.T) {
	if os.Getenv("AVRID_COCOA_TEST") == "" {
		t.Skip("set AVRID_COCOA_TEST to ask the user notification center")
	}
	app := filepath.Join(t.TempDir(), "AvridNotifyTest.app", "Contents")
	if err := os.MkdirAll(filepath.Join(app, "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app, "Info.plist"), []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>dev.avrid.notifytest</string>
<key>CFBundleExecutable</key><string>test</string><key>CFBundleName</key><string>AvridNotifyTest</string>
<key>CFBundlePackageType</key><string>APPL</string></dict></plist>`), 0o644); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(app, "MacOS", "test")
	if err := os.WriteFile(exe, src, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestUNInBundle$", "-test.v", "-test.timeout=60s")
	cmd.Env = append(os.Environ(), "AVRID_UN_BUNDLED=1")
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatal(err)
	}
}

// TestUNInBundle shows a silent notification through the program's user
// notification center, where the user allows it, and closes it. Where
// they do not, as with no one logged in, it checks it is refused.
func TestUNInBundle(t *testing.T) {
	if os.Getenv("AVRID_UN_BUNDLED") == "" {
		t.Skip("TestUNBundled runs it in a bundle")
	}
	events := make(chan NotificationEvent, 4)
	err := ShowNotification(Notification{ID: "https://x.test#t:a", Title: "avrid test", Body: "b", Origin: "https://x.test",
		Icon: image.NewNRGBA(image.Rect(0, 0, 8, 8)), Silent: true}, func(e NotificationEvent) { events <- e })
	if err != nil {
		if errors.Is(err, ErrUnsupported) {
			t.Fatalf("in a bundle: %v", err)
		}
		t.Logf("not shown: %v", err)
		if state, err := RequestNotificationPermission("https://x.test"); state != "denied" || err == nil {
			t.Errorf("refused, the permission is %q, %v", state, err)
		}
		return
	}
	if err := CloseNotification("https://x.test#t:a"); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-events:
		if e != NotificationClose {
			t.Errorf("event %v", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no close")
	}

	var got []string
	record := func(id string) func(NotificationEvent) {
		return func(e NotificationEvent) { got = append(got, id+eventName(e)) }
	}
	two := []NotificationAction{{Title: "A1"}, {Title: "A2"}}
	for _, id := range []string{"b", "c"} {
		if err := ShowNotification(Notification{ID: id, Title: "avrid test", Origin: "https://x.test", Silent: true, Actions: two}, record(id)); err != nil {
			t.Fatal(err)
		}
	}
	if err := ShowNotification(Notification{ID: "d", Title: "avrid test", Origin: "https://x.test", Silent: true, Actions: two[:1]}, record("d")); err != nil {
		t.Fatal(err)
	}
	if n := len(unNotes.cats); n != 2 {
		t.Errorf("%d categories for two sets of buttons", n)
	}
	unRespond("b", unButtonTwo)
	unRespond("c", "other")
	unRespond("d", unButtonOne)
	if n := len(unNotes.cats); n != 1 {
		t.Errorf("%d categories for one set of buttons", n)
	}
	CloseNotification("c")
	if n := len(unNotes.cats); n != 0 || !slices.Equal(got, []string{"b:click1", "b:close", "d:click0", "d:close", "c:close"}) {
		t.Errorf("events %q, %d categories", got, n)
	}
}
