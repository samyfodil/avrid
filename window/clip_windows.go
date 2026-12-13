//go:build windows

package window

import (
	"bytes"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32                = windows.NewLazySystemDLL("kernel32.dll")
	openClipboard           = user32.NewProc("OpenClipboard")
	closeClipboard          = user32.NewProc("CloseClipboard")
	emptyClipboard          = user32.NewProc("EmptyClipboard")
	getClipboardData        = user32.NewProc("GetClipboardData")
	setClipboardData        = user32.NewProc("SetClipboardData")
	registerClipboardFormat = user32.NewProc("RegisterClipboardFormatW")
	globalAlloc             = kernel32.NewProc("GlobalAlloc")
	globalFree              = kernel32.NewProc("GlobalFree")
	globalLock              = kernel32.NewProc("GlobalLock")
	globalUnlock            = kernel32.NewProc("GlobalUnlock")
	globalSize              = kernel32.NewProc("GlobalSize")
)

const cfUnicodeText = 13

// htmlFormat is the clipboard's format of HTML, CF_HTML, 0 if it could
// not be registered.
var htmlFormat = sync.OnceValue(func() uintptr {
	name, err := windows.UTF16PtrFromString("HTML Format")
	if err != nil {
		return 0
	}
	f, _, _ := registerClipboardFormat.Call(uintptr(unsafe.Pointer(name)))
	return f
})

// withClipboard runs fn with the clipboard open for the window, on one
// thread, as the clipboard is open to the thread that opened it and its
// calls come from any goroutine. Another program may have it open for
// a moment: it tries again for a while.
func (w *win32Window) withClipboard(fn func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for i := 0; ; i++ {
		r, _, err := openClipboard.Call(w.wakeTo.Load())
		if r != 0 {
			break
		}
		if i == 50 {
			return fmt.Errorf("window: opening the clipboard: %w", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	defer closeClipboard.Call()
	return fn()
}

func (w *win32Window) clipboard() (Clip, error) {
	var c Clip
	err := w.withClipboard(func() error {
		if b := clipData(cfUnicodeText); len(b) >= 2 {
			c.Text = windows.UTF16ToString(unsafe.Slice((*uint16)(unsafe.Pointer(&b[0])), len(b)/2))
		}
		if f := htmlFormat(); f != 0 {
			c.HTML = htmlFragment(clipData(f))
		}
		return nil
	})
	return c, err
}

func (w *win32Window) setClipboard(c Clip) error {
	text := append(utf16.Encode([]rune(c.Text)), 0)
	return w.withClipboard(func() error {
		if r, _, err := emptyClipboard.Call(); r == 0 {
			return fmt.Errorf("window: emptying the clipboard: %w", err)
		}
		if err := putClip(cfUnicodeText, unsafe.Slice((*byte)(unsafe.Pointer(&text[0])), 2*len(text))); err != nil {
			return err
		}
		if f := htmlFormat(); f != 0 && c.HTML != "" {
			return putClip(f, cfHTML(c.HTML))
		}
		return nil
	})
}

// clipData is a copy of the clipboard's data of format f.
func clipData(f uintptr) []byte {
	h, _, _ := getClipboardData.Call(f)
	if h == 0 {
		return nil
	}
	p, _, _ := globalLock.Call(h)
	if p == 0 {
		return nil
	}
	defer globalUnlock.Call(h)
	n, _, _ := globalSize.Call(h)
	return bytes.Clone(unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&p))), n))
}

// putClip puts data b of format f on the clipboard, which then owns the
// memory it is copied to.
func putClip(f uintptr, b []byte) error {
	h, _, err := globalAlloc.Call(2, uintptr(len(b))) // GMEM_MOVEABLE
	if h == 0 {
		return fmt.Errorf("window: memory for the clipboard: %w", err)
	}
	p, _, err := globalLock.Call(h)
	if p == 0 {
		globalFree.Call(h)
		return fmt.Errorf("window: memory for the clipboard: %w", err)
	}
	copy(unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&p))), len(b)), b)
	globalUnlock.Call(h)
	if r, _, err := setClipboardData.Call(f, h); r == 0 {
		globalFree.Call(h)
		return fmt.Errorf("window: setting the clipboard: %w", err)
	}
	return nil
}

// cfHTML is HTML fragment frag as CF_HTML has it: a header of where the
// HTML and the fragment start and end, bytes, then a document of it.
func cfHTML(frag string) []byte {
	const head = "Version:0.9\r\nStartHTML:%010d\r\nEndHTML:%010d\r\nStartFragment:%010d\r\nEndFragment:%010d\r\n"
	const pre, post = "<html><body>\r\n<!--StartFragment-->", "<!--EndFragment-->\r\n</body>\r\n</html>"
	start := len(fmt.Sprintf(head, 0, 0, 0, 0))
	from := start + len(pre)
	to := from + len(frag)
	return append([]byte(fmt.Sprintf(head, start, to+len(post), from, to)+pre+frag+post), 0)
}

// htmlFragment is the fragment of CF_HTML data b, or, wanting one, its
// HTML.
func htmlFragment(b []byte) string {
	b, _, _ = bytes.Cut(b, []byte{0})
	s := string(b)
	offset := func(key string) int {
		i := strings.Index(s, "\n"+key+":")
		if i < 0 {
			return -1
		}
		v := s[i+len(key)+2:]
		if j := strings.IndexFunc(v, func(r rune) bool { return r != '-' && (r < '0' || r > '9') }); j >= 0 {
			v = v[:j]
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			return -1
		}
		return n
	}
	for _, k := range [][2]string{{"StartFragment", "EndFragment"}, {"StartHTML", "EndHTML"}} {
		if from, to := offset(k[0]), offset(k[1]); from >= 0 && from <= to && to <= len(s) {
			return s[from:to]
		}
	}
	return ""
}
