package host

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// TestToastHandlerIIDs derives the IIDs of the toasts' event handlers
// from their signatures, as WinRT does for a parameterized interface: a
// version 5 UUID of the signature in WinRT's namespace.
func TestToastHandlerIIDs(t *testing.T) {
	ns, err := hex.DecodeString("11f47ad57b7342c0abae878b1e16adee")
	if err != nil {
		t.Fatal(err)
	}
	const typed = "pinterface({9de1c534-6ae1-11e0-84e1-18a905bcc53f};rc(Windows.UI.Notifications.ToastNotification;{997e2675-059e-4e60-8b06-1760917c8b80});"
	for _, c := range []struct {
		args string
		iid  windows.GUID
	}{
		{"cinterface(IInspectable))", iidToastActivatedHandler},
		{"rc(Windows.UI.Notifications.ToastDismissedEventArgs;{3f89d935-d9cb-4538-a0f0-ffe7659938f8}))", iidToastDismissedHandler},
		{"rc(Windows.UI.Notifications.ToastFailedEventArgs;{35176862-cfd4-44f8-ad64-f500fd896c3b}))", iidToastFailedHandler},
	} {
		s := sha1.Sum(append(append([]byte{}, ns...), typed+c.args...))
		s[6] = s[6]&0x0f | 0x50
		s[8] = s[8]&0x3f | 0x80
		want := guid(fmt.Sprintf("%x-%x-%x-%x-%x", s[0:4], s[4:6], s[6:8], s[8:10], s[10:16]))
		if c.iid != want {
			t.Errorf("IID of %s is %v, want %v", c.args, c.iid, want)
		}
	}
}

// TestToastXML checks the toasts' XML against what Chrome 143's
// BuildNotificationTemplate writes for the same notifications, and that
// Windows' XmlDocument takes it.
func TestToastXML(t *testing.T) {
	pic := func(img *image.NRGBA) string { return fmt.Sprintf(`C:\p\%d.png`, img.Rect.Dx()) }
	icon := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	hero := image.NewNRGBA(image.Rect(0, 0, 360, 180))
	button := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	var docs []string
	for _, c := range []struct {
		no   Notification
		want string
	}{
		{Notification{Title: "T", Body: "a & <b>", Origin: "https://x.test"},
			`<toast launch="click"><visual><binding template="ToastGeneric"><text>T</text><text>a &amp; &lt;b&gt;</text>` +
				`<text placement="attribution">x.test</text></binding></visual><actions></actions></toast>`},
		{Notification{Title: "T", Origin: "file://", Icon: icon, Image: hero, Silent: true, Timestamp: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
			Actions: []NotificationAction{{Title: `"A"`}, {Title: "B", Icon: button}}},
			`<toast launch="click" displayTimestamp="2026-01-02T03:04:05Z"><visual><binding template="ToastGeneric"><text>T</text><text></text>` +
				`<text placement="attribution">file://</text>` +
				`<image placement="appLogoOverride" src="C:\p\64.png" hint-crop="none"/><image placement="hero" src="C:\p\360.png"/>` +
				`</binding></visual><actions><action activationType="foreground" content="&#34;A&#34;" arguments="action:0"/>` +
				`<action activationType="foreground" content="B" arguments="action:1" imageUri="C:\p\16.png"/></actions>` +
				`<audio silent="true"/></toast>`},
		{Notification{Title: "T", RequireInteraction: true, Silent: true},
			`<toast launch="click" scenario="reminder"><visual><binding template="ToastGeneric"><text>T</text><text></text></binding></visual>` +
				`<actions><action activationType="background" content="Close" arguments="close"/></actions><audio silent="true"/></toast>`},
		{Notification{Title: "T", RequireInteraction: true, Actions: []NotificationAction{{Title: "A"}}},
			`<toast launch="click" scenario="reminder"><visual><binding template="ToastGeneric"><text>T</text><text></text></binding></visual>` +
				`<actions><action activationType="foreground" content="A" arguments="action:0"/></actions></toast>`},
	} {
		got := toastXML(c.no, pic)
		if got != c.want {
			t.Errorf("toast of %+v:\n%s\nwant\n%s", c.no, got, c.want)
		}
		docs = append(docs, got)
	}
	if err := loadXMLs(docs); err != nil {
		t.Error(err)
	}
}

// loadXMLs has Windows' XmlDocument load each of docs, on a thread of
// the multithreaded apartment.
func loadXMLs(docs []string) error {
	errs := make(chan error, 1)
	if err := onMTAThread(func() {
		errs <- func() error {
			for _, doc := range docs {
				xd, err := loadXML(doc)
				if err != nil {
					return fmt.Errorf("%s: %w", doc, err)
				}
				winrtRelease(xd)
			}
			return nil
		}()
	}); err != nil {
		return err
	}
	return <-errs
}

// TestToastObjects makes the toast of a notification with all Chrome
// shows, which needs no desktop: Windows takes its tag and group and the
// handlers of its events, which it lets go with it.
func TestToastObjects(t *testing.T) {
	if v := windows.RtlGetVersion(); v.MajorVersion < 10 {
		t.Skip("toasts need Windows 10")
	}
	errs := make(chan error, 1)
	if err := onMTAThread(func() {
		errs <- func() error {
			tn := &toastNotifier{aumid: "avrid.test"}
			var err error
			if tn.factory, err = activationFactory("Windows.UI.Notifications.ToastNotification", &iidToastFactory); err != nil {
				return err
			}
			defer winrtRelease(tn.factory)
			icon := image.NewNRGBA(image.Rect(0, 0, 8, 8))
			doc := toastXML(Notification{Title: "T", Body: "a & b", Origin: "https://x.test", Icon: icon, Image: icon, Silent: true,
				RequireInteraction: true, Timestamp: time.Now(), Actions: []NotificationAction{{Title: "A", Icon: icon}, {Title: "B"}}},
				func(*image.NRGBA) string { return `C:\nowhere\x.png` })
			note := &toastNote{id: "x", tag: toastTag("x"), buttons: 2, events: func(NotificationEvent) {}}
			if err := tn.newToast(note, doc); err != nil {
				return err
			}
			err = tn.setUp(note, true)
			toastHandlers.Lock()
			held := len(toastHandlers.m)
			toastHandlers.Unlock()
			tn.drop(note, false)
			if err != nil {
				return err
			}
			toastHandlers.Lock()
			left := len(toastHandlers.m)
			toastHandlers.Unlock()
			if held != 3 || left != 0 || note.tokens != [3]int64{} {
				return fmt.Errorf("handlers held by the toast %d, after it went %d, tokens %v; want 3, 0 and none", held, left, note.tokens)
			}
			return nil
		}()
	}); err != nil {
		t.Fatal(err)
	}
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
}

// TestToasts shows silent notifications as toasts under the test's own
// AppUserModelID, registered for the user and removed after: several at
// once, one taking the place of another with its ID, closed by
// CloseNotification and by leaving the notification center. Where the
// session has a desktop, UI Automation clicks a toast's button and its
// body, as the user would.
func TestToasts(t *testing.T) {
	if os.Getenv("AVRID_WIN32_TEST") == "" {
		t.Skip("set AVRID_WIN32_TEST to show notifications")
	}
	if err := startToasts(); err != nil {
		t.Skipf("no toasts: %v", err)
	}
	tn := &toasts
	_, registered, err := toastAppID()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		tn.do(func() {
			callWithHString(tn.aumid, func(id uintptr) uint32 { return comCall(tn.history, mClearWithID, id) })
		})
		if registered {
			if err := registry.DeleteKey(registry.CURRENT_USER, toastAppIDKey(tn.aumid)); err != nil {
				t.Error(err)
			}
		}
		time.Sleep(100 * time.Millisecond)
		os.RemoveAll(tn.dir)
		os.Remove(filepath.Dir(tn.dir))
	})
	if registered {
		k, err := registry.OpenKey(registry.CURRENT_USER, toastAppIDKey(tn.aumid), registry.QUERY_VALUE)
		if err != nil {
			t.Fatal(err)
		}
		name, _, err := k.GetStringValue("DisplayName")
		k.Close()
		exe, _ := os.Executable()
		if err != nil || name != exeName(exe) {
			t.Errorf("DisplayName %q, %v, want %q", name, err, exeName(exe))
		}
	}
	t.Logf("AppUserModelID %s", tn.aumid)

	events := make(chan string, 16)
	on := func(name string) func(NotificationEvent) {
		return func(e NotificationEvent) { events <- name + eventName(e) }
	}
	expect := func(want string, wait time.Duration) {
		t.Helper()
		select {
		case got := <-events:
			if got != want {
				t.Errorf("event %s, want %s", got, want)
			}
		case <-time.After(wait):
			t.Fatalf("no %s", want)
		}
	}
	none := func() {
		t.Helper()
		select {
		case e := <-events:
			t.Errorf("unexpected %s", e)
		case <-time.After(300 * time.Millisecond):
		}
	}
	shown := func(ids ...string) map[string]bool {
		t.Helper()
		var tags map[string]bool
		var err error
		tn.do(func() { tags, err = tn.shownTags() })
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, id := range ids {
			got[id] = tags[toastTag(id)]
		}
		return got
	}

	icon := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for i := range icon.Pix {
		icon.Pix[i] = 0xff
	}
	for _, id := range []string{"a", "b", "c"} {
		no := Notification{ID: id, Title: "avrid test " + id, Body: "body " + id, Origin: "https://x.test", Icon: icon, Silent: true,
			Actions: []NotificationAction{{Title: "one"}, {Title: "two"}}}
		if err := ShowNotification(no, on(id)); err != nil {
			t.Fatalf("show %s: %v", id, err)
		}
	}
	if got := shown("a", "b", "c"); !got["a"] || !got["b"] || !got["c"] {
		t.Fatalf("toasts in the notification center: %v, want a, b and c", got)
	}
	if err := ShowNotification(Notification{ID: "b", Title: "avrid test b again", Silent: true}, on("b2")); err != nil {
		t.Fatal(err)
	}
	none()
	if got := shown("b"); !got["b"] {
		t.Error("b's replacement is not in the notification center")
	}

	if err := CloseNotification("c"); err != nil {
		t.Fatal(err)
	}
	expect("c:close", 5*time.Second)
	if got := shown("c"); got["c"] {
		t.Error("c is still in the notification center once closed")
	}

	tn.do(func() {
		callWithHString(toastTag("a"), func(tag uintptr) uint32 {
			return callWithHString(toastGroup, func(group uintptr) uint32 {
				return callWithHString(tn.aumid, func(id uintptr) uint32 {
					return comCall(tn.history, mRemoveGroupedTagWithID, tag, group, id)
				})
			})
		})
	})
	tn.do(tn.syncHistory)
	expect("a:close", 5*time.Second)

	if desktop(t) {
		var r [6]byte
		rand.Read(r[:])
		mark := hex.EncodeToString(r[:])
		no := Notification{ID: "d", Title: "avrid " + mark, Body: "click a button", Silent: true,
			Actions: []NotificationAction{{Title: "zero " + mark}, {Title: "one " + mark}}}
		if err := ShowNotification(no, on("d")); err != nil {
			t.Fatal(err)
		}
		if err := invoke(`$e=$A::RootElement.FindFirst($S::Descendants,(New-Object System.Windows.Automation.PropertyCondition($A::NameProperty,'one ` + mark + `')))`); err != nil {
			t.Fatalf("clicking d's button: %v", err)
		}
		expect("d:click1", 10*time.Second)
		expect("d:close", 5*time.Second)

		no = Notification{ID: "e", Title: "avrid " + mark + " e", Body: "click me", Silent: true}
		if err := ShowNotification(no, on("e")); err != nil {
			t.Fatal(err)
		}
		if err := invoke(`$e=$null;foreach($x in $A::RootElement.FindAll($S::Descendants,[System.Windows.Automation.Condition]::TrueCondition)){if($x.Current.Name -like '*` + mark + ` e*'){$p=$null;if($x.TryGetCurrentPattern($I::Pattern,[ref]$p)){$e=$x;break}}}`); err != nil {
			t.Fatalf("clicking e: %v", err)
		}
		expect("e:click", 10*time.Second)
		expect("e:close", 5*time.Second)
	}

	if err := CloseNotification("b"); err != nil {
		t.Fatal(err)
	}
	expect("b2:close", 5*time.Second)
	none()
}

// desktop reports whether the test runs in a session with a desktop that
// shows toasts, which has the taskbar.
func desktop(t *testing.T) bool {
	class := windows.StringToUTF16Ptr("Shell_TrayWnd")
	if hwnd, _, _ := user32.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(class)), 0); hwnd == 0 {
		t.Log("no taskbar in this session: toasts are not clicked")
		return false
	}
	return true
}

// invoke runs find, PowerShell setting $e to an element, through UI
// Automation, retrying for 15 s until it finds one, and invokes it.
func invoke(find string) error {
	script := `Add-Type -AssemblyName UIAutomationClient,UIAutomationTypes
$A=[System.Windows.Automation.AutomationElement];$S=[System.Windows.Automation.TreeScope];$I=[System.Windows.Automation.InvokePattern]
$end=(Get-Date).AddSeconds(15)
while((Get-Date) -lt $end){` + find + `
if($e){$p=$null;if($e.TryGetCurrentPattern($I::Pattern,[ref]$p)){$p.Invoke();exit 0}}
Start-Sleep -Milliseconds 300}
exit 1`
	out, err := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
