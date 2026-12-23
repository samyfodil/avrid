//go:build linux

package host

func sysClipboard() (clipData, error) {
	if clip, ok, err := wlClipboard(); ok {
		return clip, err
	}
	w, err := x11Clipboard()
	if err != nil {
		return clipData{}, err
	}
	return w.clipboard()
}

func setSysClipboard(clip clipData) error {
	if ok, err := wlSetClipboard(clip); ok {
		return err
	}
	w, err := x11Clipboard()
	if err != nil {
		return err
	}
	return w.setClipboard(clip)
}

func keepClipboard() {
	x11Helper.Lock()
	w := x11Helper.w
	x11Helper.Unlock()
	if w != nil {
		w.keepClipboard()
	}
}
