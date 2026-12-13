//go:build !linux && !darwin && !windows

package window

import "image"

func open(title string, width, height int) (backend, error) { return nil, ErrUnsupported }

// Dark reports whether the system is set to a dark appearance.
func Dark() bool { return false }

func pickFiles(f filter, multiple bool) ([]string, error) { return nil, ErrUnsupported }

func message(MessageKind, string, string, bool) (bool, error) { return false, ErrUnsupported }
func prompt(string, string, string) (string, bool, error)     { return "", false, ErrUnsupported }
func saveFile(string) (string, error)                         { return "", ErrUnsupported }
func pickFolder() (string, error)                             { return "", ErrUnsupported }
func openURL(string) error                                    { return ErrUnsupported }

func newTray(*Tray, TrayOptions, *image.NRGBA) (trayBackend, error) { return nil, ErrUnsupported }

func sysClipboard() (Clip, error)  { return Clip{}, ErrUnsupported }
func setSysClipboard(c Clip) error { return ErrUnsupported }
func keepClipboard()               {}
