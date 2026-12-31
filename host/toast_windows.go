package host

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"hash/fnv"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Windows 10 and 11 show a program's notifications as toasts of
// ToastNotificationManager, through WinRT, under the program's
// AppUserModelID: a program that set none for itself gets one made from
// its executable, registered under HKCU\Software\Classes\AppUserModelId
// with the executable's name to show, which an unpackaged program can do
// without a Start menu shortcut. Several are shown at once, each in the
// notification center until the user takes it away. The toasts' objects
// live in the multithreaded apartment of a thread of their own, which
// makes every call to them; their events come on the system's threads.

var (
	combase                                 = windows.NewLazySystemDLL("combase.dll")
	roInitialize                            = combase.NewProc("RoInitialize")
	roUninitialize                          = combase.NewProc("RoUninitialize")
	roGetActivationFactory                  = combase.NewProc("RoGetActivationFactory")
	roActivateInstance                      = combase.NewProc("RoActivateInstance")
	windowsCreateString                     = combase.NewProc("WindowsCreateString")
	windowsDeleteString                     = combase.NewProc("WindowsDeleteString")
	windowsGetStringRawBuffer               = combase.NewProc("WindowsGetStringRawBuffer")
	getCurrentProcessExplicitAppUserModelID = shell32.NewProc("GetCurrentProcessExplicitAppUserModelID")
)

var (
	iidAgileObject          = guid("94ea2b94-e9cc-49e0-c0ff-ee64ca8f5b90")
	iidToastManagerStatics  = guid("50ac103f-d235-4598-bbef-98fe4d1a3ad4")
	iidToastManagerStatics2 = guid("7ab93c52-0e48-4750-ba9d-1a4113981847")
	iidToastFactory         = guid("04124b20-82c6-4229-b109-fd9ed4662b53")
	iidToastNotification2   = guid("9dfb9fd1-143a-490e-90bf-b9fba7132de7")
	iidToastHistory2        = guid("3bc3d253-2f31-4092-9129-8ad5abf067da")
	iidToastActivatedArgs   = guid("e3bf92f3-c197-436f-8265-0625824f8dac")
	iidToastDismissedArgs   = guid("3f89d935-d9cb-4538-a0f0-ffe7659938f8")
	iidXMLDocument          = guid("f7f3a506-1e87-42d6-bcfb-b8c809fa5494")
	iidXMLDocumentIO        = guid("6cd0e74e-ee65-4489-9ebf-ca43e87ba637")

	// TypedEventHandler<ToastNotification, Object>,
	// <ToastNotification, ToastDismissedEventArgs> and
	// <ToastNotification, ToastFailedEventArgs>: the IIDs WinRT derives
	// from their signatures, which a test derives again.
	iidToastActivatedHandler = guid("ab54de2d-97d9-5528-b6ad-105afe156530")
	iidToastDismissedHandler = guid("61c2402f-0ed0-5a18-ab69-59f4aa99a368")
	iidToastFailedHandler    = guid("95e3e803-c969-5e3a-9753-ea2ad22a9a33")
)

// The methods called, by their places in the interfaces' tables, after
// IInspectable's six.
const (
	mQueryInterface            = 0
	mRelease                   = 2
	mCreateToastNotifierWithID = 7  // IToastNotificationManagerStatics
	mGetHistory                = 6  // IToastNotificationManagerStatics2
	mShow                      = 6  // IToastNotifier
	mCreateToastNotification   = 6  // IToastNotificationFactory
	mAddDismissed              = 9  // IToastNotification, its remove_ the next
	mAddActivated              = 11 //
	mAddFailed                 = 13 //
	mPutTag                    = 6  // IToastNotification2
	mGetTag                    = 7  //
	mPutGroup                  = 8  //
	mPutSuppressPopup          = 10 //
	mRemoveGroupedTagWithID    = 8  // IToastNotificationHistory
	mClearWithID               = 12 //
	mGetHistoryWithID          = 7  // IToastNotificationHistory2
	mVectorGetAt               = 6  // IVectorView
	mVectorSize                = 7  //
	mLoadXML                   = 6  // IXmlDocumentIO
	mGetArguments              = 6  // IToastActivatedEventArgs
	mGetReason                 = 6  // IToastDismissedEventArgs
)

const (
	// toastGroup is the group of every toast, which a hash of its ID
	// tags, as Chrome's NotificationPlatformBridgeWinImpl::GetTag does.
	toastGroup = "Notifications"
	// toastImageLife is how long the picture files a toast shows are
	// kept, as NotificationImageRetainer's kDeletionDelay.
	toastImageLife = 12 * time.Second
	// toastSyncEvery is how often the toasts shown are looked for in
	// the notification center, to close those gone from it, as
	// NotificationPlatformBridgeWinImpl's kSynchronizationInterval.
	toastSyncEvery = 10 * time.Minute
	// The arguments the toast's activations carry.
	toastClickArg  = "click"
	toastActionArg = "action:"
	toastCloseArg  = "close"
)

func guid(s string) windows.GUID {
	b, err := hex.DecodeString(strings.ReplaceAll(s, "-", ""))
	if err != nil || len(b) != 16 {
		panic("host: bad GUID " + s)
	}
	return windows.GUID{Data1: binary.BigEndian.Uint32(b), Data2: binary.BigEndian.Uint16(b[4:]), Data3: binary.BigEndian.Uint16(b[6:]), Data4: [8]byte(b[8:])}
}

func winrtErr(what string, hr uint32) error { return fmt.Errorf("host: %s: HRESULT %#x", what, hr) }

func newHString(s string) (uintptr, error) {
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return 0, err
	}
	var h uintptr
	if hr, _, _ := windowsCreateString.Call(uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&h))); failed(uint32(hr)) {
		return 0, winrtErr("WindowsCreateString", uint32(hr))
	}
	return h, nil
}

func hstringText(h uintptr) string {
	var n uint32
	r, _, _ := windowsGetStringRawBuffer.Call(h, uintptr(unsafe.Pointer(&n)))
	if r == 0 || n == 0 {
		return ""
	}
	return windows.UTF16ToString(unsafe.Slice(*(**uint16)(unsafe.Pointer(&r)), n))
}

// callWithHString calls fn with s as an HSTRING, deleted after.
func callWithHString(s string, fn func(h uintptr) uint32) uint32 {
	h, err := newHString(s)
	if err != nil {
		return 0x80070057 // E_INVALIDARG
	}
	defer windowsDeleteString.Call(h)
	return fn(h)
}

func winrtRelease(obj uintptr) {
	if obj != 0 {
		comCall(obj, mRelease)
	}
}

func queryInterface(obj uintptr, iid *windows.GUID) (uintptr, uint32) {
	var out uintptr
	hr := comCall(obj, mQueryInterface, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	return out, hr
}

func activationFactory(class string, iid *windows.GUID) (uintptr, error) {
	var f uintptr
	hr := callWithHString(class, func(h uintptr) uint32 {
		r, _, _ := roGetActivationFactory.Call(h, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&f)))
		return uint32(r)
	})
	if failed(hr) {
		return 0, winrtErr("RoGetActivationFactory "+class, hr)
	}
	return f, nil
}

// tokenArgs is an EventRegistrationToken as the arguments it is passed
// as: one word, or two on 386.
func tokenArgs(tok int64) []uintptr {
	if runtime.GOARCH == "386" {
		return []uintptr{uintptr(uint32(tok)), uintptr(uint32(tok >> 32))}
	}
	return []uintptr{uintptr(tok)}
}

// A toastHandler is a delegate a toast calls with its events: a COM
// object of the handler's interface, agile, so that the system calls it
// on any thread.
type toastHandler struct {
	vtbl *[4]uintptr
	refs int32
	iid  *windows.GUID
	fn   func(args uintptr)
}

var toastHandlers = struct {
	sync.Mutex
	once    sync.Once
	methods *[4]uintptr
	m       map[uintptr]*toastHandler
}{m: map[uintptr]*toastHandler{}}

func newToastHandler(iid *windows.GUID, fn func(args uintptr)) uintptr {
	toastHandlers.once.Do(func() {
		toastHandlers.methods = &[4]uintptr{
			syscall.NewCallback(handlerQueryInterface), syscall.NewCallback(handlerAddRef),
			syscall.NewCallback(handlerRelease), syscall.NewCallback(handlerInvoke),
		}
	})
	h := &toastHandler{vtbl: toastHandlers.methods, refs: 1, iid: iid, fn: fn}
	p := uintptr(unsafe.Pointer(h))
	toastHandlers.Lock()
	toastHandlers.m[p] = h
	toastHandlers.Unlock()
	return p
}

func handlerQueryInterface(this uintptr, iid *windows.GUID, out *uintptr) uintptr {
	toastHandlers.Lock()
	defer toastHandlers.Unlock()
	h := toastHandlers.m[this]
	if h == nil || *iid != iidUnknown && *iid != iidAgileObject && *iid != *h.iid {
		*out = 0
		return eNoInterface
	}
	h.refs++
	*out = this
	return sOK
}

func handlerAddRef(this uintptr) uintptr {
	toastHandlers.Lock()
	defer toastHandlers.Unlock()
	h := toastHandlers.m[this]
	if h == nil {
		return 1
	}
	h.refs++
	return uintptr(h.refs)
}

func handlerRelease(this uintptr) uintptr {
	toastHandlers.Lock()
	defer toastHandlers.Unlock()
	h := toastHandlers.m[this]
	if h == nil {
		return 0
	}
	if h.refs--; h.refs <= 0 {
		delete(toastHandlers.m, this)
		return 0
	}
	return uintptr(h.refs)
}

func handlerInvoke(this, sender, args uintptr) uintptr {
	toastHandlers.Lock()
	h := toastHandlers.m[this]
	toastHandlers.Unlock()
	if h != nil {
		h.fn(args)
	}
	return sOK
}

// toastNotifier shows notifications as toasts: the notifier, history and
// toast factory of the program's AppUserModelID, the thread that calls
// them, the toasts shown by their IDs, and the events waiting for the
// goroutine that delivers them in order.
type toastNotifier struct {
	once  sync.Once
	err   error
	calls chan func()
	aumid string
	dir   string

	notifier, history, factory uintptr

	mu      sync.Mutex
	byID    map[string]*toastNote
	queue   []func()
	wake    chan struct{}
	syncing bool
}

// A toastNote is a toast shown: its ID and tag, the toast, the tokens of
// its handlers, how many buttons it has, what its events go to, and
// whether it is done with, closed or replaced.
type toastNote struct {
	id, tag string
	toast   uintptr
	tokens  [3]int64
	buttons int
	events  func(NotificationEvent)
	done    bool
}

var toasts toastNotifier

func startToasts() error {
	t := &toasts
	t.once.Do(func() { t.err = t.start() })
	return t.err
}

func (t *toastNotifier) start() error {
	if v := windows.RtlGetVersion(); v.MajorVersion < 10 {
		return errors.New("host: toasts need Windows 10")
	}
	if err := combase.Load(); err != nil {
		return err
	}
	id, register, err := toastAppID()
	if err != nil {
		return err
	}
	created := false
	if register {
		if created, err = registerToastAppID(id); err != nil {
			return err
		}
	}
	t.aumid = id
	t.byID = map[string]*toastNote{}
	t.wake = make(chan struct{}, 1)
	t.calls = make(chan func())
	ready := make(chan error, 1)
	err = onMTAThread(func() {
		if err := t.open(); err != nil {
			t.close()
			ready <- err
			return
		}
		ready <- nil
		for fn := range t.calls {
			fn()
		}
	})
	if err == nil {
		err = <-ready
	}
	if err != nil {
		if created {
			registry.DeleteKey(registry.CURRENT_USER, toastAppIDKey(id))
		}
		return err
	}
	t.dir = filepath.Join(os.TempDir(), "avrid-notifications", id)
	if err := os.MkdirAll(t.dir, 0o700); err == nil {
		removeOldPictures(t.dir)
	}
	go t.deliver()
	return nil
}

// onMTAThread calls run on a thread of its own in the multithreaded
// apartment. A thread Go hands it that other code left in a
// single-threaded apartment ends, and another is tried.
func onMTAThread(run func()) error {
	const roInitMultithreaded, rpcEChangedMode = 1, 0x80010106
	for range 8 {
		ready := make(chan uint32, 1)
		go func() {
			runtime.LockOSThread()
			hr, _, _ := roInitialize.Call(roInitMultithreaded)
			ready <- uint32(hr)
			if failed(uint32(hr)) {
				return
			}
			defer roUninitialize.Call()
			run()
		}()
		if hr := <-ready; hr != rpcEChangedMode {
			if failed(hr) {
				return winrtErr("RoInitialize", hr)
			}
			return nil
		}
	}
	return errors.New("host: no thread for the multithreaded apartment")
}

// toastAppID is the AppUserModelID the program's toasts are shown under,
// and whether it is to be registered: the one the process set for itself,
// or else "avrid.", the executable's name and a hash of its path, the same
// for every run of that executable.
func toastAppID() (string, bool, error) {
	var p *uint16
	if hr, _, _ := getCurrentProcessExplicitAppUserModelID.Call(uintptr(unsafe.Pointer(&p))); hr == sOK && p != nil {
		id := windows.UTF16PtrToString(p)
		coTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
		if id != "" {
			return id, false, nil
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return "", false, err
	}
	name := []byte(exeName(exe))
	for i, c := range name {
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '-') {
			name[i] = '-'
		}
	}
	h := fnv.New64a()
	h.Write([]byte(strings.ToLower(exe)))
	return fmt.Sprintf("avrid.%s.%016x", name[:min(len(name), 64)], h.Sum64()), true, nil
}

func exeName(exe string) string {
	return strings.TrimSuffix(filepath.Base(exe), filepath.Ext(exe))
}

// toastAppIDKey is where an AppUserModelID is registered for the user.
func toastAppIDKey(id string) string { return `Software\Classes\AppUserModelId\` + id }

// registerToastAppID registers id with the executable's name, which the
// toasts and the notification settings show, reporting whether it made
// the key.
func registerToastAppID(id string) (bool, error) {
	exe, err := os.Executable()
	if err != nil {
		return false, err
	}
	k, existed, err := registry.CreateKey(registry.CURRENT_USER, toastAppIDKey(id), registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return false, err
	}
	defer k.Close()
	name := exeName(exe)
	if v, _, err := k.GetStringValue("DisplayName"); err != nil || v != name {
		err = k.SetStringValue("DisplayName", name)
		return !existed, err
	}
	return !existed, nil
}

// removeOldPictures removes the pictures left in dir by runs before, as
// NotificationImageRetainer::CleanupFilesFromPrevSessions does, those of
// a run of the same executable still going taken away when they would
// have been anyway.
func removeOldPictures(dir string) {
	es, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range es {
		if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > toastImageLife {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// open makes the notifier, history and factory, on t's thread.
func (t *toastNotifier) open() error {
	statics, err := activationFactory("Windows.UI.Notifications.ToastNotificationManager", &iidToastManagerStatics)
	if err != nil {
		return err
	}
	defer winrtRelease(statics)
	if hr := callWithHString(t.aumid, func(h uintptr) uint32 {
		return comCall(statics, mCreateToastNotifierWithID, h, uintptr(unsafe.Pointer(&t.notifier)))
	}); failed(hr) {
		return winrtErr("CreateToastNotifierWithId", hr)
	}
	statics2, hr := queryInterface(statics, &iidToastManagerStatics2)
	if failed(hr) {
		return winrtErr("IToastNotificationManagerStatics2", hr)
	}
	defer winrtRelease(statics2)
	if hr := comCall(statics2, mGetHistory, uintptr(unsafe.Pointer(&t.history))); failed(hr) {
		return winrtErr("ToastNotificationManager.History", hr)
	}
	t.factory, err = activationFactory("Windows.UI.Notifications.ToastNotification", &iidToastFactory)
	return err
}

// close lets go of what open made.
func (t *toastNotifier) close() {
	for _, p := range []*uintptr{&t.notifier, &t.history, &t.factory} {
		winrtRelease(*p)
		*p = 0
	}
}

// do calls fn on t's thread.
func (t *toastNotifier) do(fn func()) {
	done := make(chan struct{})
	t.calls <- func() {
		defer close(done)
		fn()
	}
	<-done
}

// post has the deliver goroutine call events with e, t.mu held.
func (t *toastNotifier) post(events func(NotificationEvent), e NotificationEvent) {
	t.queue = append(t.queue, func() { events(e) })
	select {
	case t.wake <- struct{}{}:
	default:
	}
}

func (t *toastNotifier) deliver() {
	for range t.wake {
		for {
			t.mu.Lock()
			q := t.queue
			t.queue = nil
			t.mu.Unlock()
			if len(q) == 0 {
				break
			}
			for _, fn := range q {
				fn()
			}
		}
	}
}

// picture is the path of a PNG file of img, removed once toastImageLife
// has passed, as NotificationImageRetainer::RegisterTemporaryImage keeps
// one: "" if it could not be written.
func (t *toastNotifier) picture(img *image.NRGBA) string {
	f, err := os.CreateTemp(t.dir, "*.png")
	if err != nil {
		return ""
	}
	err = png.Encode(f, img)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return ""
	}
	time.AfterFunc(toastImageLife, func() { os.Remove(f.Name()) })
	return f.Name()
}

// toastTag is the tag of the toast of a notification with id: a hash of
// it, short enough for a tag, as NotificationPlatformBridgeWinImpl::GetTag
// makes one.
func toastTag(id string) string {
	h := fnv.New64a()
	h.Write([]byte(id))
	return strconv.FormatUint(h.Sum64(), 16)
}

// toastXML is the toast of no, as Chrome's BuildNotificationTemplate
// writes it, with pic the path of the file of each of its pictures.
func toastXML(no Notification, pic func(*image.NRGBA) string) string {
	var b strings.Builder
	attr := func(k, v string) {
		b.WriteString(" " + k + `="`)
		xml.EscapeText(&b, []byte(v))
		b.WriteByte('"')
	}
	b.WriteString("<toast")
	attr("launch", toastClickArg)
	if no.RequireInteraction {
		// StartToastElement: a reminder stays until the user acts on it.
		attr("scenario", "reminder")
	}
	if !no.Timestamp.IsZero() {
		attr("displayTimestamp", no.Timestamp.UTC().Format("2006-01-02T15:04:05Z"))
	}
	b.WriteString(`><visual><binding template="ToastGeneric">`)
	text := func(s string, attribution bool) {
		b.WriteString("<text")
		if attribution {
			attr("placement", "attribution")
		}
		b.WriteString(">")
		xml.EscapeText(&b, []byte(s))
		b.WriteString("</text>")
	}
	text(no.Title, false)
	text(no.Body, false)
	if s := no.SourceText(); s != "" {
		text(s, true)
	}
	picture := func(img *image.NRGBA, placement, crop string) {
		if img == nil {
			return
		}
		if src := pic(img); src != "" {
			b.WriteString("<image")
			attr("placement", placement)
			attr("src", src)
			if crop != "" {
				attr("hint-crop", crop)
			}
			b.WriteString("/>")
		}
	}
	picture(no.Icon, "appLogoOverride", "none")
	picture(no.Image, "hero", "")
	b.WriteString("</binding></visual><actions>")
	for i, a := range no.Actions {
		b.WriteString("<action")
		attr("activationType", "foreground")
		attr("content", a.Title)
		attr("arguments", toastActionArg+strconv.Itoa(i))
		if a.Icon != nil {
			if src := pic(a.Icon); src != "" {
				attr("imageUri", src)
			}
		}
		b.WriteString("/>")
	}
	if no.RequireInteraction && len(no.Actions) == 0 {
		// EnsureReminderHasButton: Windows shows a reminder only with a
		// button.
		b.WriteString("<action")
		attr("activationType", "background")
		attr("content", "Close")
		attr("arguments", toastCloseArg)
		b.WriteString("/>")
	}
	b.WriteString("</actions>")
	if no.Silent {
		b.WriteString(`<audio silent="true"/>`)
	}
	b.WriteString("</toast>")
	return b.String()
}

func (t *toastNotifier) show(no Notification, events func(NotificationEvent)) error {
	doc := toastXML(no, t.picture)
	note := &toastNote{id: no.ID, tag: toastTag(no.ID), buttons: len(no.Actions), events: events}
	t.mu.Lock()
	replace := t.byID[no.ID] != nil
	t.mu.Unlock()
	var err error
	t.do(func() { err = t.showToast(note, doc, replace) })
	if err != nil {
		return err
	}
	t.mu.Lock()
	old := t.byID[no.ID]
	if old != nil {
		old.done = true
		delete(t.byID, no.ID)
	}
	if !note.done {
		t.byID[no.ID] = note
		t.syncLater()
	}
	t.mu.Unlock()
	if old != nil {
		t.do(func() { t.drop(old, false) })
	}
	return nil
}

// showToast shows a toast of doc for note, its popup suppressed where it
// takes the place of one still shown, as
// NotificationPlatformBridgeWinImpl::GetToastNotification does of a
// notification that is not to renotify, which is the default.
func (t *toastNotifier) showToast(note *toastNote, doc string, replace bool) error {
	err := t.newToast(note, doc)
	if err == nil {
		err = t.setUp(note, replace)
	}
	if err == nil {
		if hr := comCall(t.notifier, mShow, note.toast); failed(hr) {
			err = winrtErr("ToastNotifier.Show", hr)
		}
	}
	if err != nil {
		t.drop(note, false)
	}
	return err
}

// newToast makes note's toast of doc.
func (t *toastNotifier) newToast(note *toastNote, doc string) error {
	xd, err := loadXML(doc)
	if err != nil {
		return err
	}
	defer winrtRelease(xd)
	if hr := comCall(t.factory, mCreateToastNotification, xd, uintptr(unsafe.Pointer(&note.toast))); failed(hr) {
		return winrtErr("CreateToastNotification", hr)
	}
	return nil
}

// loadXML is an XmlDocument of doc, its IXmlDocument.
func loadXML(doc string) (uintptr, error) {
	var inst uintptr
	if hr := callWithHString("Windows.Data.Xml.Dom.XmlDocument", func(h uintptr) uint32 {
		r, _, _ := roActivateInstance.Call(h, uintptr(unsafe.Pointer(&inst)))
		return uint32(r)
	}); failed(hr) {
		return 0, winrtErr("RoActivateInstance XmlDocument", hr)
	}
	defer winrtRelease(inst)
	io, hr := queryInterface(inst, &iidXMLDocumentIO)
	if failed(hr) {
		return 0, winrtErr("IXmlDocumentIO", hr)
	}
	defer winrtRelease(io)
	if hr := callWithHString(doc, func(h uintptr) uint32 { return comCall(io, mLoadXML, h) }); failed(hr) {
		return 0, winrtErr("LoadXml", hr)
	}
	xd, hr := queryInterface(inst, &iidXMLDocument)
	if failed(hr) {
		return 0, winrtErr("IXmlDocument", hr)
	}
	return xd, nil
}

// setUp tags note's toast and adds its handlers.
func (t *toastNotifier) setUp(note *toastNote, replace bool) error {
	t2, hr := queryInterface(note.toast, &iidToastNotification2)
	if failed(hr) {
		return winrtErr("IToastNotification2", hr)
	}
	defer winrtRelease(t2)
	if hr := callWithHString(note.tag, func(h uintptr) uint32 { return comCall(t2, mPutTag, h) }); failed(hr) {
		return winrtErr("put_Tag", hr)
	}
	if hr := callWithHString(toastGroup, func(h uintptr) uint32 { return comCall(t2, mPutGroup, h) }); failed(hr) {
		return winrtErr("put_Group", hr)
	}
	if replace {
		if hr := comCall(t2, mPutSuppressPopup, 1); failed(hr) {
			return winrtErr("put_SuppressPopup", hr)
		}
	}
	handlers := [3]struct {
		add int
		iid *windows.GUID
		fn  func(uintptr)
	}{
		{mAddActivated, &iidToastActivatedHandler, func(a uintptr) { t.activated(note, a) }},
		{mAddDismissed, &iidToastDismissedHandler, func(a uintptr) { t.dismissed(note, a) }},
		{mAddFailed, &iidToastFailedHandler, func(uintptr) { t.finish(note, 0, false) }},
	}
	for i, h := range handlers {
		d := newToastHandler(h.iid, h.fn)
		hr := comCall(note.toast, h.add, d, uintptr(unsafe.Pointer(&note.tokens[i])))
		handlerRelease(d)
		if failed(hr) {
			return winrtErr("add a toast's handler", hr)
		}
	}
	return nil
}

// drop removes note's handlers and lets its toast go, taking it out of
// the notification center too if remove, as
// NotificationPlatformBridgeWinImpl::Close does, on t's thread.
func (t *toastNotifier) drop(note *toastNote, remove bool) {
	if note.toast == 0 {
		return
	}
	for i, add := range []int{mAddActivated, mAddDismissed, mAddFailed} {
		if note.tokens[i] != 0 {
			comCall(note.toast, add+1, tokenArgs(note.tokens[i])...)
			note.tokens[i] = 0
		}
	}
	if remove {
		callWithHString(note.tag, func(tag uintptr) uint32 {
			return callWithHString(toastGroup, func(group uintptr) uint32 {
				return callWithHString(t.aumid, func(id uintptr) uint32 {
					return comCall(t.history, mRemoveGroupedTagWithID, tag, group, id)
				})
			})
		})
	}
	winrtRelease(note.toast)
	note.toast = 0
}

// take marks note done with, reporting whether it was not already.
func (t *toastNotifier) take(note *toastNote) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if note.done {
		return false
	}
	note.done = true
	if t.byID[note.id] == note {
		delete(t.byID, note.id)
	}
	return true
}

// finish reports note's click, if any, and its close, and lets its toast
// go, taking it out of the notification center if remove.
func (t *toastNotifier) finish(note *toastNote, click NotificationEvent, remove bool) {
	if !t.take(note) {
		return
	}
	t.mu.Lock()
	if click != 0 {
		t.post(note.events, click)
	}
	t.post(note.events, NotificationClose)
	t.mu.Unlock()
	go t.do(func() { t.drop(note, remove) })
}

// activated takes a click of note's toast or one of its buttons, which
// takes the toast away, as NotificationPlatformBridgeWinImpl::
// HandleActivation and ParseActionIndex take them: the Close button
// Chrome gives a reminder closes it only.
func (t *toastNotifier) activated(note *toastNote, args uintptr) {
	arg := ""
	if a, hr := queryInterface(args, &iidToastActivatedArgs); !failed(hr) {
		var h uintptr
		if !failed(comCall(a, mGetArguments, uintptr(unsafe.Pointer(&h)))) {
			arg = hstringText(h)
			windowsDeleteString.Call(h)
		}
		winrtRelease(a)
	}
	click := NotificationClick
	if arg == toastCloseArg {
		click = 0
	} else if s, ok := strings.CutPrefix(arg, toastActionArg); ok {
		if i, err := strconv.Atoi(s); err == nil && i >= 0 && i < note.buttons {
			click = NotificationActionClick(i)
		}
	}
	t.finish(note, click, true)
}

// dismissed takes note's toast leaving the screen: unless the program
// hid it, it is looked for in the notification center a moment later,
// and closed if it is not there, as Chrome closes a notification once
// its toast is gone from it. One that timed out stays there.
func (t *toastNotifier) dismissed(note *toastNote, args uintptr) {
	const applicationHidden = 1
	reason := int32(-1)
	if a, hr := queryInterface(args, &iidToastDismissedArgs); !failed(hr) {
		comCall(a, mGetReason, uintptr(unsafe.Pointer(&reason)))
		winrtRelease(a)
	}
	if reason == applicationHidden {
		return
	}
	// The center takes a toast the user dismissed away after the event.
	time.AfterFunc(time.Second, func() { t.do(t.syncHistory) })
}

// syncLater looks for the toasts shown in the notification center every
// toastSyncEvery while there are any, as NotificationPlatformBridgeWinImpl::
// MaybeStartNotificationSynchronizationTimer does, t.mu held.
func (t *toastNotifier) syncLater() {
	if t.syncing || len(t.byID) == 0 {
		return
	}
	t.syncing = true
	time.AfterFunc(toastSyncEvery, func() {
		t.do(t.syncHistory)
		t.mu.Lock()
		t.syncing = false
		t.syncLater()
		t.mu.Unlock()
	})
}

// syncHistory closes the notifications whose toasts are no longer in the
// notification center, as NotificationPlatformBridgeWinImpl::
// SynchronizeNotifications does, on t's thread.
func (t *toastNotifier) syncHistory() {
	tags, err := t.shownTags()
	if err != nil {
		return
	}
	var gone []*toastNote
	t.mu.Lock()
	for _, n := range t.byID {
		if !tags[n.tag] {
			gone = append(gone, n)
		}
	}
	t.mu.Unlock()
	for _, n := range gone {
		if t.take(n) {
			t.mu.Lock()
			t.post(n.events, NotificationClose)
			t.mu.Unlock()
			t.drop(n, false)
		}
	}
}

// shownTags are the tags of the program's toasts in the notification
// center, on t's thread.
func (t *toastNotifier) shownTags() (map[string]bool, error) {
	h2, hr := queryInterface(t.history, &iidToastHistory2)
	if failed(hr) {
		return nil, winrtErr("IToastNotificationHistory2", hr)
	}
	defer winrtRelease(h2)
	var list uintptr
	if hr := callWithHString(t.aumid, func(id uintptr) uint32 {
		return comCall(h2, mGetHistoryWithID, id, uintptr(unsafe.Pointer(&list)))
	}); failed(hr) {
		return nil, winrtErr("GetHistoryWithId", hr)
	}
	defer winrtRelease(list)
	var n uint32
	if hr := comCall(list, mVectorSize, uintptr(unsafe.Pointer(&n))); failed(hr) {
		return nil, winrtErr("IVectorView.Size", hr)
	}
	tags := map[string]bool{}
	for i := range n {
		var toast uintptr
		if failed(comCall(list, mVectorGetAt, uintptr(i), uintptr(unsafe.Pointer(&toast)))) {
			continue
		}
		if t2, hr := queryInterface(toast, &iidToastNotification2); !failed(hr) {
			var h uintptr
			if !failed(comCall(t2, mGetTag, uintptr(unsafe.Pointer(&h)))) {
				tags[hstringText(h)] = true
				windowsDeleteString.Call(h)
			}
			winrtRelease(t2)
		}
		winrtRelease(toast)
	}
	return tags, nil
}

func (t *toastNotifier) closeID(id string) error {
	t.mu.Lock()
	note := t.byID[id]
	t.mu.Unlock()
	if note == nil || !t.take(note) {
		return nil
	}
	t.do(func() { t.drop(note, true) })
	t.mu.Lock()
	t.post(note.events, NotificationClose)
	t.mu.Unlock()
	return nil
}
