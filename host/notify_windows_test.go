package host

import (
	"image"
	"os"
	"testing"
	"time"
)

// TestWin32Notifications shows silent notifications as balloons of the
// notification area's icon, as where toasts cannot be shown, where the
// session has one: a click the
// notification area reports clicks and closes it, the next takes the
// place of the one before, which closes, and CloseNotification closes
// the one shown.
func TestWin32Notifications(t *testing.T) {
	if os.Getenv("AVRID_WIN32_TEST") == "" {
		t.Skip("set AVRID_WIN32_TEST to show notifications")
	}
	events := make(chan string, 8)
	on := func(name string) func(NotificationEvent) {
		return func(e NotificationEvent) {
			events <- name + eventName(e)
		}
	}
	expect := func(want string) {
		t.Helper()
		select {
		case got := <-events:
			if got != want {
				t.Errorf("event %s, want %s", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no %s", want)
		}
	}
	icon := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	if err := showBalloon(Notification{ID: "a", Title: "avrid test", Body: "a", Origin: "https://x.test", Icon: icon, Silent: true}, on("a")); err != nil {
		t.Skipf("no notification area: %v", err)
	}
	postMessage.Call(win32Notes.hwnd, noteMessage, 0, ninBalloonUserClick)
	expect("a:click")
	expect("a:close")
	if err := showBalloon(Notification{ID: "b", Title: "avrid test", Silent: true}, on("b")); err != nil {
		t.Fatal(err)
	}
	if err := showBalloon(Notification{ID: "c", Title: "avrid test", Body: "c", Silent: true}, on("c")); err != nil {
		t.Fatal(err)
	}
	expect("b:close")
	if err := closeBalloon("b"); err != nil {
		t.Fatal(err)
	}
	if err := closeBalloon("c"); err != nil {
		t.Fatal(err)
	}
	expect("c:close")
	select {
	case e := <-events:
		t.Errorf("%s after they closed", e)
	case <-time.After(200 * time.Millisecond):
	}
}
