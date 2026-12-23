package host

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// bareBus starts a session bus of the test's own that starts no
// services, so that no real portal answers on it, nor shows a dialog.
func bareBus(t *testing.T) {
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("no dbus-daemon")
	}
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	conf := filepath.Join(t.TempDir(), "bus.conf")
	if err := os.WriteFile(conf, []byte(`<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:tmpdir=`+os.TempDir()+`</listen>
  <auth>EXTERNAL</auth>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>`), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("dbus-daemon", "--config-file="+conf, "--nofork", "--print-address")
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

// TestPortalFiles shows the file dialogs through a fake desktop portal:
// it is asked for the dialog's options, of the window's handle, and the
// dialogs give the files of its response, or none where it was
// cancelled. With no portal on the bus, the dialogs are not its.
func TestPortalFiles(t *testing.T) {
	bareBus(t)
	if _, err := portalFiles(false, FileDialog{}, ""); !errors.Is(err, errNoPortal) {
		t.Errorf("with no portal: %v", err)
	}
	type asked struct {
		method, parent, title string
		opts                  map[string]any
	}
	calls := make(chan asked, 4)
	var code uint32
	var portal *dbusConn
	portal, err := dialSessionBus(func(m *dbusMsg) {
		if m.typ != 1 || m.iface != chooserIface {
			return
		}
		opts := map[string]any{}
		for _, kv := range m.body[2].([]any) {
			kv := kv.([]any)
			opts[kv[0].(string)] = kv[1].(dbusVariant).v
		}
		path := portalPath + "/request/" + strings.ReplaceAll(strings.TrimPrefix(m.sender, ":"), ".", "_") + "/" + opts["handle_token"].(string)
		portal.reply(m, "o", dbusPath(path))
		portal.signal(path, requestIface, "Response", "ua{sv}", code,
			[]any{[]any{"uris", dbusVariant{"as", []any{"file:///a%20b/c.md", "https://not/a/file", "file:///d"}}}})
		calls <- asked{m.member, m.body[0].(string), m.body[1].(string), opts}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer portal.close()
	if r, err := portal.call(busName, busPath, busIface, "RequestName", "su", portalName, uint32(4)); err != nil || r.body[0] != uint32(1) {
		t.Fatalf("RequestName: %v, %v", r, err)
	}
	next := func() asked {
		t.Helper()
		select {
		case a := <-calls:
			delete(a.opts, "handle_token")
			return a
		case <-time.After(5 * time.Second):
			t.Fatal("the portal was not asked")
		}
		return asked{}
	}

	paths, err := openFiles(FileDialog{Title: "Pick", Folder: "/f", Multiple: true, Filters: []FileFilter{{Name: "Notes", Types: ".md"}}}, "x11:1a")
	if want := []string{"/a b/c.md", "/d"}; err != nil || !reflect.DeepEqual(paths, want) {
		t.Errorf("OpenFiles: %q, %v, want %q", paths, err, want)
	}
	notes := []any{"Notes", []any{[]any{uint32(0), "*.md"}, []any{uint32(0), "*.MD"}}}
	want := asked{"OpenFile", "x11:1a", "Pick", map[string]any{"modal": true, "multiple": true, "directory": false,
		"filters": []any{notes, []any{"All files", []any{[]any{uint32(0), "*"}}}}, "current_filter": notes,
		"current_folder": []byte("/f\x00")}}
	if got := next(); !reflect.DeepEqual(got, want) {
		t.Errorf("asked\n%#v\nwant\n%#v", got, want)
	}

	paths, err = OpenFiles(FileDialog{Directory: true})
	if err != nil || len(paths) != 2 {
		t.Errorf("a folder: %q, %v", paths, err)
	}
	if got, want := next(), (asked{"OpenFile", "", "Open", map[string]any{"modal": true, "multiple": false, "directory": true}}); !reflect.DeepEqual(got, want) {
		t.Errorf("asked %#v, want %#v", got, want)
	}

	code = 1
	path, err := SaveFile(FileDialog{Name: "out.txt", Folder: "/s"})
	if err != nil || path != "" {
		t.Errorf("a cancelled save: %q, %v", path, err)
	}
	if got, want := next(), (asked{"SaveFile", "", "Save", map[string]any{"modal": true, "current_name": "out.txt", "current_folder": []byte("/s\x00")}}); !reflect.DeepEqual(got, want) {
		t.Errorf("asked %#v, want %#v", got, want)
	}
}
