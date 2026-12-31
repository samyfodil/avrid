package host

import (
	"bufio"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// quietBus starts a session bus of the test's own that starts no
// services, so that nothing the test does reaches the desktop's.
func quietBus(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("no dbus-daemon")
	}
	conf := filepath.Join(t.TempDir(), "bus.conf")
	if err := os.WriteFile(conf, []byte(`<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN" "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig><type>session</type><listen>unix:tmpdir=`+os.TempDir()+`</listen><auth>EXTERNAL</auth>
<policy context="default"><allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy></busconfig>`), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("dbus-daemon", "--config-file="+conf, "--nofork", "--print-address")
	cmd.Env = append(os.Environ(), "DISPLAY=", "WAYLAND_DISPLAY=")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	addr, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(addr))
}

// TestFdoNotifications shows notifications through a notification server
// of the test's own on a bus of its own: what Notify is given, as
// Chrome 143's NotificationPlatformBridgeLinux gives it, a notification
// of the same ID replacing the one before, the default action a click,
// a button's a click of its action, another action nothing, and a close
// the server reports, the program's or the user's, a close.
func TestFdoNotifications(t *testing.T) {
	quietBus(t)
	var mu sync.Mutex
	var calls [][]any
	next := uint32(0)
	var srv *dbusConn
	srv, err := dialSessionBus(func(m *dbusMsg) {
		if m.typ != 1 {
			return
		}
		switch m.member {
		case "GetCapabilities":
			srv.reply(m, "as", []any{"body", "actions", "body-markup", "persistence"})
		case "GetServerInformation":
			srv.reply(m, "ssss", "fake", "test", "1", "1.2")
		case "Notify":
			mu.Lock()
			calls = append(calls, m.body)
			id := m.body[1].(uint32)
			if id == 0 {
				next++
				id = next
			}
			mu.Unlock()
			srv.reply(m, "u", id)
		case "CloseNotification":
			srv.reply(m, "")
			srv.signal(fdoNotifyPath, fdoNotifyIface, "NotificationClosed", "uu", m.body[0], uint32(3))
		default:
			srv.replyError(m, "org.freedesktop.DBus.Error.UnknownMethod", m.member)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.close()
	if r, err := srv.call(busName, busPath, busIface, "RequestName", "su", fdoNotifyName, uint32(4)); err != nil || r.body[0] != uint32(1) {
		t.Fatalf("RequestName: %v, %v", r, err)
	}
	t.Cleanup(func() {
		fdoNotes.mu.Lock()
		if c := fdoNotes.c; c != nil {
			fdoNotes.broke(c)
		}
		fdoNotes.mu.Unlock()
	})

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
	icon := image.NewNRGBA(image.Rect(0, 0, 400, 100))
	for i := range icon.Pix {
		icon.Pix[i] = 255
	}
	if err := ShowNotification(Notification{ID: "https://x.test#t:a", Title: "T <b>", Body: "a<b & c", Origin: "https://x.test",
		Icon: icon, Silent: true, RequireInteraction: true}, on("a")); err != nil {
		t.Fatal(err)
	}
	if err := ShowNotification(Notification{ID: "https://x.test#t:a", Title: "again", Origin: "http://127.0.0.1:8080"}, on("a2")); err != nil {
		t.Fatal(err)
	}
	if err := ShowNotification(Notification{ID: "https://x.test#n:1", Title: "b", Origin: "https://x.test",
		Actions: []NotificationAction{{Title: "A1"}, {Title: "A2"}}}, on("b")); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := calls
	mu.Unlock()
	app := filepath.Base(os.Args[0])
	pix := make([]byte, 200*50*4)
	for i := range pix {
		pix[i] = 255
	}
	actions := []any{"default", "Activate"}
	want := [][]any{
		{app, uint32(0), "", "T <b>", "x.test\n\na&lt;b &amp; c", actions, []any{
			[]any{"urgency", dbusVariant{"y", byte(2)}}, []any{"suppress-sound", dbusVariant{"b", true}},
			[]any{"image-data", dbusVariant{"(iiibiiay)", []any{int32(200), int32(50), int32(800), true, int32(8), int32(4), pix}}}}, int32(0)},
		{app, uint32(1), "", "again", "127.0.0.1:8080", actions, []any{[]any{"urgency", dbusVariant{"y", byte(1)}}}, int32(-1)},
		{app, uint32(0), "", "b", "x.test", []any{"0", "A1", "1", "A2", "default", "Activate"}, []any{[]any{"urgency", dbusVariant{"y", byte(1)}}}, int32(-1)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Notify given\n%#v\nwant\n%#v", got, want)
	}

	srv.signal(fdoNotifyPath, fdoNotifyIface, "ActionInvoked", "us", uint32(1), "other")
	srv.signal(fdoNotifyPath, fdoNotifyIface, "ActionInvoked", "us", uint32(1), "default")
	expect("a2:click")
	if err := CloseNotification("https://x.test#t:a"); err != nil {
		t.Fatal(err)
	}
	expect("a2:close")
	srv.signal(fdoNotifyPath, fdoNotifyIface, "ActionInvoked", "us", uint32(2), "2")
	srv.signal(fdoNotifyPath, fdoNotifyIface, "ActionInvoked", "us", uint32(2), "1")
	expect("b:click1")
	srv.signal(fdoNotifyPath, fdoNotifyIface, "NotificationClosed", "uu", uint32(2), uint32(2))
	expect("b:close")
	srv.signal(fdoNotifyPath, fdoNotifyIface, "ActionInvoked", "us", uint32(2), "default")
	if err := CloseNotification("https://x.test#n:1"); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-events:
		t.Errorf("%s after it closed", e)
	case <-time.After(200 * time.Millisecond):
	}
}
