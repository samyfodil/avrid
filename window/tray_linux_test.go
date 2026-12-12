package window

import (
	"bufio"
	"encoding/binary"
	"image"
	"image/color"
	"os/exec"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDBusValues(t *testing.T) {
	sig := "ybnqiuxtdsogva(iiay)a{sv}(sa(iiay)ss)"
	vals := []any{byte(7), true, int16(-2), uint16(3), int32(-4), uint32(5), int64(-6), uint64(7), 0.5, "s", dbusPath("/o"), "a{sv}",
		dbusVariant{"as", []any{"x", "y"}},
		[]any{[]any{int32(1), int32(2), []byte{1, 2, 3}}},
		[]any{[]any{"k", dbusVariant{"u", uint32(9)}}},
		[]any{"", []any{}, "tip", ""},
	}
	var e dbusEnc
	if err := e.values(sig, vals); err != nil {
		t.Fatal(err)
	}
	d := dbusDec{b: e.b, order: binary.LittleEndian}
	var got []any
	for rest := sig; rest != ""; {
		var typ string
		typ, rest = dbusNext(rest)
		got = append(got, d.value(typ))
	}
	if !reflect.DeepEqual(got, vals) {
		t.Errorf("decoded\n%#v\nwant\n%#v", got, vals)
	}
	if d.p != len(e.b) {
		t.Errorf("decoded %d bytes of %d", d.p, len(e.b))
	}
	if err := e.value("i", "no"); err == nil {
		t.Error("encoded a string as an int32")
	}
}

// privateBus starts a session bus of the test's own.
func privateBus(t *testing.T) {
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("no dbus-daemon")
	}
	cmd := exec.Command("dbus-daemon", "--session", "--nofork", "--print-address")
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

// TestSNITray shows a tray on a bus of the test's own, the test the
// StatusNotifierWatcher and the panel: it reads the item's properties and
// menu, clicks the icon and the menu's items, sees the item's signals as
// it changes, and has it register again as the watcher starts again.
func TestSNITray(t *testing.T) {
	privateBus(t)
	var watch atomic.Pointer[dbusConn]
	registered := make(chan string, 4)
	signals := make(chan *dbusMsg, 16)
	w, err := dialSessionBus(func(m *dbusMsg) {
		switch {
		case m.typ == 1 && m.member == "RegisterStatusNotifierItem":
			watch.Load().reply(m, "")
			registered <- m.body[0].(string)
		case m.typ == 1:
			watch.Load().replyError(m, "org.freedesktop.DBus.Error.UnknownMethod", m.member)
		case m.iface == sniIface || m.iface == menuIface:
			signals <- m
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	watch.Store(w)
	defer w.close()
	own := func() {
		t.Helper()
		if r, err := w.call(busName, busPath, busIface, "RequestName", "su", watcher, uint32(4)); err != nil || r.body[0] != uint32(1) {
			t.Fatalf("RequestName: %v, %v", r, err)
		}
	}
	own()

	icon := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	icon.SetNRGBA(0, 0, color.NRGBA{255, 0, 0, 255})
	icon.SetNRGBA(1, 1, color.NRGBA{0, 0, 255, 128})
	clicks, chosen := make(chan bool, 4), make(chan int, 4)
	tray, err := NewTray(TrayOptions{Icon: icon, Tooltip: "tip",
		Menu: []MenuItem{
			{Label: "&Open", ID: 5, Key: "Ctrl+O"},
			{Separator: true},
			{Label: "More", Items: []MenuItem{{Label: "Deep_er", ID: 7, Checked: true}, {Label: "Off", ID: 8, Disabled: true}}},
		},
		OnClick: func() { clicks <- true },
		OnMenu:  func(id int) { chosen <- id },
	})
	if err != nil {
		t.Fatal(err)
	}
	var name string
	select {
	case name = <-registered:
	case <-time.After(5 * time.Second):
		t.Fatal("the item did not register")
	}
	if _, err := w.call(busName, busPath, busIface, "AddMatch", "s", "type='signal',sender='"+name+"'"); err != nil {
		t.Fatal(err)
	}
	props := func() map[string]any {
		t.Helper()
		r, err := w.call(name, sniPath, propsIface, "GetAll", "s", sniIface)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]any{}
		for _, kv := range r.body[0].([]any) {
			kv := kv.([]any)
			out[kv[0].(string)] = kv[1].(dbusVariant).v
		}
		return out
	}
	p := props()
	pix := p["IconPixmap"].([]any)[0].([]any)
	if pix[0] != int32(2) || pix[1] != int32(2) || !reflect.DeepEqual(pix[2], []byte{255, 255, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 128, 0, 0, 255}) {
		t.Errorf("IconPixmap: %v", pix)
	}
	if tip := p["ToolTip"].([]any); tip[2] != "tip" {
		t.Errorf("ToolTip: %v", tip)
	}
	if p["Menu"] != dbusPath(menuPath) || p["ItemIsMenu"] != false || p["Status"] != "Active" {
		t.Errorf("Menu %v, ItemIsMenu %v, Status %v", p["Menu"], p["ItemIsMenu"], p["Status"])
	}

	r, err := w.call(name, menuPath, menuIface, "GetLayout", "iias", int32(0), int32(-1), []any{})
	if err != nil {
		t.Fatal(err)
	}
	type node struct {
		id       int32
		props    map[string]any
		children []node
	}
	var parse func(v any) node
	parse = func(v any) node {
		l := v.([]any)
		n := node{id: l[0].(int32), props: map[string]any{}}
		for _, kv := range l[1].([]any) {
			kv := kv.([]any)
			n.props[kv[0].(string)] = kv[1].(dbusVariant).v
		}
		for _, c := range l[2].([]any) {
			n.children = append(n.children, parse(c.(dbusVariant).v))
		}
		return n
	}
	root := parse(r.body[1])
	if r.body[0] != uint32(1) || len(root.children) != 3 {
		t.Fatalf("layout %d: %+v", r.body[0], root)
	}
	open, sep, more := root.children[0], root.children[1], root.children[2]
	if open.id != 1 || open.props["label"] != "_Open" || sep.props["type"] != "separator" || more.id != 3 || more.props["children-display"] != "submenu" {
		t.Errorf("items: %+v %+v %+v", open, sep, more)
	}
	if len(more.children) != 2 || more.children[0].id != 4 || more.children[0].props["label"] != "Deep__er" ||
		more.children[0].props["toggle-state"] != int32(1) || more.children[1].props["enabled"] != false {
		t.Errorf("submenu: %+v", more.children)
	}

	click := func(id int32) {
		t.Helper()
		if _, err := w.call(name, menuPath, menuIface, "Event", "isvu", id, "clicked", dbusVariant{"i", int32(0)}, uint32(0)); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []int32{2, 5, 1, 4} {
		click(id)
	}
	for _, want := range []int{5, 7} {
		select {
		case got := <-chosen:
			if got != want {
				t.Errorf("chose %d, want %d", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no choosing of %d", want)
		}
	}
	if _, err := w.call(name, sniPath, sniIface, "Activate", "ii", int32(0), int32(0)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-clicks:
	case <-time.After(5 * time.Second):
		t.Fatal("Activate did not click")
	}

	signal := func(member string) *dbusMsg {
		t.Helper()
		for {
			select {
			case m := <-signals:
				if m.member == member {
					return m
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("no %s", member)
			}
		}
	}
	if err := tray.SetMenu([]MenuItem{{Label: "Quit", ID: 1}}); err != nil {
		t.Fatal(err)
	}
	if m := signal("LayoutUpdated"); m.body[0] != uint32(2) {
		t.Errorf("LayoutUpdated %v", m.body)
	}
	if err := tray.SetTooltip("new"); err != nil {
		t.Fatal(err)
	}
	signal("NewToolTip")
	if tip := props()["ToolTip"].([]any); tip[2] != "new" {
		t.Errorf("ToolTip after SetTooltip: %v", tip)
	}
	if err := tray.SetIcon(image.NewNRGBA(image.Rect(0, 0, 300, 150))); err != nil {
		t.Fatal(err)
	}
	signal("NewIcon")
	if pix := props()["IconPixmap"].([]any)[0].([]any); pix[0] != int32(128) || pix[1] != int32(64) {
		t.Errorf("a 300×150 icon is %v×%v", pix[0], pix[1])
	}

	if _, err := w.call(busName, busPath, busIface, "ReleaseName", "s", watcher); err != nil {
		t.Fatal(err)
	}
	own()
	select {
	case got := <-registered:
		if got != name {
			t.Errorf("registered again as %q, was %q", got, name)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the item did not register again as the watcher came back")
	}

	tray.Close()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := w.call(busName, busPath, busIface, "GetNameOwner", "s", name); err != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the item's name outlived Close")
		}
	}
}

func TestSNINoWatcher(t *testing.T) {
	privateBus(t)
	if _, err := NewTray(TrayOptions{}); err == nil {
		t.Error("a tray with no watcher to show it")
	}
}
