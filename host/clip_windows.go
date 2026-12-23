//go:build windows

package host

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
	getMessage              = user32.NewProc("GetMessageW")
	setClipboardData        = user32.NewProc("SetClipboardData")
	registerClipboardFormat = user32.NewProc("RegisterClipboardFormatW")
	globalAlloc             = kernel32.NewProc("GlobalAlloc")
	globalFree              = kernel32.NewProc("GlobalFree")
	globalLock              = kernel32.NewProc("GlobalLock")
	globalUnlock            = kernel32.NewProc("GlobalUnlock")
	globalSize              = kernel32.NewProc("GlobalSize")
)

const (
	cfDIB         = 8
	cfUnicodeText = 13
)

// pngFormat is the clipboard's format of PNG images, the one Chrome reads
// and writes, 0 if it could not be registered.
var pngFormat = sync.OnceValue(func() uintptr {
	name, err := windows.UTF16PtrFromString("PNG")
	if err != nil {
		return 0
	}
	f, _, _ := registerClipboardFormat.Call(uintptr(unsafe.Pointer(name)))
	return f
})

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

// win32Helper is the hidden window the program's clipboard is opened for,
// as GLFW's helper window is: a message-only window, made as the clipboard
// is first used, on a thread of its own that takes its messages, among
// them the one the system sends the clipboard's owner as another program
// copies, which waits until it is taken.
var win32Helper = sync.OnceValues(func() (uintptr, error) {
	made := make(chan error, 1)
	var hwnd uintptr
	go func() {
		// The thread is the window's for as long as the program runs.
		runtime.LockOSThread()
		inst, _, err := getModuleHandle.Call(0)
		if inst == 0 {
			made <- err
			return
		}
		name := windows.StringToUTF16Ptr("avrid clipboard")
		wc := struct {
			size, style            uint32
			proc                   uintptr
			clsExtra, wndExtra     int32
			inst, icon, cur, brush uintptr
			menu, class            *uint16
			iconSm                 uintptr
		}{proc: defWindowProc.Addr(), inst: inst, class: name}
		wc.size = uint32(unsafe.Sizeof(wc))
		if r, _, err := registerClassEx.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
			made <- err
			return
		}
		const hwndMessage = ^uintptr(2) // HWND_MESSAGE, -3
		hwnd, _, err = createWindowEx.Call(0, uintptr(unsafe.Pointer(name)), 0, 0, 0, 0, 0, 0, hwndMessage, 0, inst, 0)
		if hwnd == 0 {
			made <- err
			return
		}
		made <- nil
		var m msg
		for {
			if r, _, _ := getMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
				return
			}
			dispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
		}
	}()
	if err := <-made; err != nil {
		return 0, fmt.Errorf("window: the clipboard's window: %w", err)
	}
	return hwnd, nil
})

// withClipboard runs fn with the clipboard open for the helper window, on
// one thread, as the clipboard is open to the thread that opened it and
// its calls come from any goroutine. Another program may have it open
// for a moment: it tries again for a while.
func withClipboard(fn func() error) error {
	hwnd, err := win32Helper()
	if err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for i := 0; ; i++ {
		r, _, err := openClipboard.Call(hwnd)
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

// keepClipboard does nothing: the system keeps what the program put on
// the clipboard once it has gone.
func keepClipboard() {}

func sysClipboard() (clipData, error) {
	var c clipData
	err := withClipboard(func() error {
		if b := clipboardBytes(cfUnicodeText); len(b) >= 2 {
			c.Text = windows.UTF16ToString(unsafe.Slice((*uint16)(unsafe.Pointer(&b[0])), len(b)/2))
		}
		if f := htmlFormat(); f != 0 {
			c.HTML = htmlFragment(clipboardBytes(f))
		}
		if f := pngFormat(); f != 0 {
			c.PNG = clipboardBytes(f)
		}
		if len(c.PNG) == 0 {
			c.PNG = dibPNG(clipboardBytes(cfDIB))
		}
		if h, _, _ := getClipboardData.Call(cfHDrop); h != 0 {
			c.Files = hdropPaths(h)
		}
		return nil
	})
	return c, err
}

func setSysClipboard(c clipData) error {
	text := append(utf16.Encode([]rune(c.Text)), 0)
	return withClipboard(func() error {
		if r, _, err := emptyClipboard.Call(); r == 0 {
			return fmt.Errorf("window: emptying the clipboard: %w", err)
		}
		if c.hasText() {
			if err := putClip(cfUnicodeText, unsafe.Slice((*byte)(unsafe.Pointer(&text[0])), 2*len(text))); err != nil {
				return err
			}
		}
		if f := htmlFormat(); f != 0 && c.HTML != "" {
			if err := putClip(f, cfHTML(c.HTML)); err != nil {
				return err
			}
		}
		if len(c.PNG) > 0 {
			if f := pngFormat(); f != 0 {
				if err := putClip(f, c.PNG); err != nil {
					return err
				}
			}
			if dib := pngDIB(c.PNG); dib != nil {
				if err := putClip(cfDIB, dib); err != nil {
					return err
				}
			}
		}
		if len(c.Files) > 0 {
			return putClip(cfHDrop, hdropData(c.Files))
		}
		return nil
	})
}

// clipboardBytes is a copy of the clipboard's data of format f.
func clipboardBytes(f uintptr) []byte {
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
	if n > clipLimit {
		return nil
	}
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
