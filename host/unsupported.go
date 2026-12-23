//go:build !linux && !darwin && !windows

package host

import "image"

func open(Options) (backend, error) { return nil, ErrUnsupported }

// Dark reports whether the system is set to a dark appearance.
func Dark() bool { return false }

type dialogParent = uintptr

func openFiles(FileDialog, uintptr) ([]string, error) { return nil, ErrUnsupported }

func message(MessageKind, string, string, bool) (bool, error) { return false, ErrUnsupported }
func prompt(string, string, string) (string, bool, error)     { return "", false, ErrUnsupported }
func saveFile(FileDialog, uintptr) (string, error)            { return "", ErrUnsupported }
func openURL(string) error                                    { return ErrUnsupported }

func newTray(*Tray, TrayOptions, *image.NRGBA) (trayBackend, error) { return nil, ErrUnsupported }

func sysClipboard() (Clip, error)  { return Clip{}, ErrUnsupported }
func setSysClipboard(c Clip) error { return ErrUnsupported }
func keepClipboard()               {}
