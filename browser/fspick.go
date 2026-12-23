package browser

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/panics"
	"github.com/samyfodil/avrid/window"
)

// fsPick shows the File System Access picker p a page asks for in the
// tab's dialogs, calling done on the page's goroutine with what the user
// picked: nothing if there is no one to pick, as headless Chrome cancels
// it, and ErrPickIntercepted while a program watches for file choosers,
// as DevTools' interception fails it.
func (b *Tab) fsPick(p js.Pick, done func([]string, error)) {
	if b.opt.chooserOn != nil && b.opt.chooserOn() {
		done(nil, js.ErrPickIntercepted)
		return
	}
	pk := b.picker()
	if pk == nil {
		done(nil, nil)
		return
	}
	d := pickDialog(p)
	ctx, cancel := context.WithCancel(context.Background())
	stop := b.stop
	go func() {
		select {
		case <-stop:
		case <-ctx.Done():
		}
		cancel()
	}()
	panics.Go(func() {
		defer cancel()
		var paths []string
		var err error
		if p.Save {
			var path string
			if path, err = pk.SaveFile(ctx, d); path != "" {
				paths = []string{path}
			}
		} else {
			paths, err = pk.OpenFiles(ctx, d)
		}
		if err != nil {
			b.logError(fmt.Errorf("file dialog: %w", err))
		}
		b.call(func() { done(paths, nil) })
	}, func(err error) {
		b.logError(fmt.Errorf("file dialog: %w", err))
		b.call(func() { done(nil, nil) })
	})
}

// pickDialog is the dialog of picker p, as Chrome's
// FileSystemAccessManagerImpl::SetDefaultPathAndShowPicker shows it: with
// ChromeFileSystemAccessPermissionContext::GetPickerTitle's title, the
// types offered by their descriptions, whitespace collapsed, and the
// folder it starts in, Documents if that is not there.
func pickDialog(p js.Pick) window.FileDialog {
	d := window.FileDialog{Directory: p.Directory, Multiple: p.Multiple, Name: p.Name, NoAllFiles: p.NoAllFiles}
	switch {
	case p.Directory && p.Write:
		d.Title = "Select where this site can save changes"
	case p.Directory:
		d.Title = "Select a folder this site can view"
	case p.Save:
		d.Title = "Warning: this site can see edits you make"
	case p.Multiple:
		d.Title = "Select files this site can read"
	default:
		d.Title = "Select a file this site can read"
	}
	for _, t := range p.Types {
		d.Filters = append(d.Filters, window.FileFilter{Name: strings.Join(strings.Fields(t.Description), " "), Types: strings.Join(t.Accept, ",")})
	}
	d.Folder = p.Folder
	if d.Folder == "" && p.WellKnown != "" {
		d.Folder = wellKnownDir(p.WellKnown)
	}
	if st, err := os.Stat(d.Folder); d.Folder != "" && (err != nil || !st.IsDir()) {
		d.Folder = wellKnownDir("documents")
	}
	return d
}

// wellKnownDir is the user's folder a picker's startIn names, as Chrome's
// GetWellKnownDirectoryPath finds it: on Linux the XDG user directory,
// else the folder of the user's of that name, "" if there is no home.
func wellKnownDir(name string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	var key, folder string
	switch name {
	case "desktop":
		key, folder = "DESKTOP", "Desktop"
	case "documents":
		key, folder = "DOCUMENTS", "Documents"
	case "downloads":
		key, folder = "DOWNLOAD", "Downloads"
	case "music":
		key, folder = "MUSIC", "Music"
	case "pictures":
		key, folder = "PICTURES", "Pictures"
	case "videos":
		key, folder = "VIDEOS", "Videos"
		if runtime.GOOS == "darwin" {
			folder = "Movies"
		}
	default:
		return ""
	}
	if runtime.GOOS == "linux" {
		if dir := xdgUserDir(home, key); dir != "" {
			return dir
		}
	}
	return filepath.Join(home, folder)
}

// xdgUserDir is the folder user-dirs.dirs names for key, as
// xdg-user-dir reads it, "" if it names none.
func xdgUserDir(home, key string) string {
	conf := os.Getenv("XDG_CONFIG_HOME")
	if conf == "" {
		conf = filepath.Join(home, ".config")
	}
	f, err := os.Open(filepath.Join(conf, "user-dirs.dirs"))
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if !ok || k != "XDG_"+key+"_DIR" {
			continue
		}
		v = strings.Trim(v, `"`)
		if rest, ok := strings.CutPrefix(v, "$HOME"); ok {
			v = home + rest
		}
		if !filepath.IsAbs(v) {
			return ""
		}
		return v
	}
	return ""
}
