//go:build darwin

package host

import (
	"errors"
	"strings"
	"sync"
	"unsafe"

	"github.com/samyfodil/jit/cfunc"
)

// mainJobs are what other goroutines have the windows' thread do, in the
// poll that wake wakes.
var mainJobs struct {
	sync.Mutex
	fns []func()
}

// onMainThread has the windows' thread run fn in its next poll.
func onMainThread(fn func()) {
	mainJobs.Lock()
	mainJobs.fns = append(mainJobs.fns, fn)
	mainJobs.Unlock()
	wake()
}

// runMainJobs runs the jobs other goroutines gave the windows' thread.
func runMainJobs() {
	mainJobs.Lock()
	fns := mainJobs.fns
	mainJobs.fns = nil
	mainJobs.Unlock()
	for _, fn := range fns {
		fn()
	}
}

// objcBlock is a global block, as a completion handler is passed: its
// invoke function called with the block and the handler's argument.
type objcBlock struct {
	isa             uintptr
	flags, reserved int32
	invoke          unsafe.Pointer
	desc            *blockDesc
}

type blockDesc struct{ reserved, size uint64 }

// blocks are the completion handlers of the sheets shown and the calls
// made, by the addresses of their blocks, which AppKit holds while they
// are; the user notification center calls them on threads of its own.
var blocks struct {
	mu     sync.Mutex
	once   sync.Once
	err    error
	isa    uintptr
	invoke unsafe.Pointer
	desc   blockDesc
	fns    map[uintptr]heldBlock
}

// newBlock is a block calling fn with its argument, once.
func newBlock(fn func(uintptr)) (*objcBlock, error) {
	blocks.once.Do(func() {
		lib, err := cfunc.Open("/usr/lib/libSystem.B.dylib")
		if err != nil {
			blocks.err = err
			return
		}
		isa, err := lib.Symbol("_NSConcreteGlobalBlock")
		if err != nil {
			blocks.err = err
			return
		}
		blocks.isa = uintptr(isa)
		blocks.invoke = cfunc.Callback2(func(b, arg uintptr) uintptr {
			blocks.mu.Lock()
			h, ok := blocks.fns[b]
			delete(blocks.fns, b)
			blocks.mu.Unlock()
			if ok {
				h.fn(arg)
			}
			return 0
		})
		blocks.desc.size = uint64(unsafe.Sizeof(objcBlock{}))
		blocks.fns = map[uintptr]heldBlock{}
	})
	if blocks.err != nil {
		return nil, blocks.err
	}
	const blockIsGlobal = 1 << 28
	b := &objcBlock{isa: blocks.isa, flags: blockIsGlobal, invoke: blocks.invoke, desc: &blocks.desc}
	blocks.mu.Lock()
	blocks.fns[uintptr(unsafe.Pointer(b))] = heldBlock{b, fn}
	blocks.mu.Unlock()
	return b, nil
}

// heldBlock is a block AppKit holds and the function it calls.
type heldBlock struct {
	b  *objcBlock
	fn func(uintptr)
}

// nsModalResponseOK is the response of a panel the user accepted.
const nsModalResponseOK = 1

// errSheet is a sheet AppKit could not show.
var errSheet = errors.New("window: dialog: no sheet")

// sheetDialog shows AppKit's open panel, or its save panel if save, as a
// sheet on window win, the app running while it is open, and returns the
// paths chosen.
func sheetDialog(save bool, d FileDialog, win uintptr) ([]string, error) {
	type result struct {
		paths []string
		err   error
	}
	res := make(chan result, 1)
	onMainThread(func() {
		panel := filePanel(save, d)
		send(panel, "retain")
		blk, err := newBlock(func(resp uintptr) {
			defer send(panel, "release")
			res <- result{panelPaths(save, panel, resp), nil}
		})
		if err != nil {
			send(panel, "release")
			res <- result{nil, err}
			return
		}
		send(panel, "beginSheetModalForWindow:completionHandler:", win, uintptr(unsafe.Pointer(blk)))
	})
	r := <-res
	return r.paths, r.err
}

// filePanel is a panel set up as d says.
func filePanel(save bool, d FileDialog) uintptr {
	str := func(s string) uintptr { return nsString(s) }
	var panel uintptr
	if save {
		panel = send(class("NSSavePanel"), "savePanel")
		send(panel, "setCanCreateDirectories:", 1)
		if d.Name != "" {
			send(panel, "setNameFieldStringValue:", str(d.Name))
		}
	} else {
		panel = send(class("NSOpenPanel"), "openPanel")
		yes := func(b bool) uintptr {
			if b {
				return 1
			}
			return 0
		}
		send(panel, "setCanChooseFiles:", yes(!d.Directory))
		send(panel, "setCanChooseDirectories:", yes(d.Directory))
		send(panel, "setAllowsMultipleSelection:", yes(d.Multiple))
		send(panel, "setResolvesAliases:", 1)
	}
	if d.Title != "" {
		send(panel, "setTitle:", str(d.Title))
		send(panel, "setMessage:", str(d.Title))
	}
	if d.Folder != "" {
		send(panel, "setDirectoryURL:", send(class("NSURL"), "fileURLWithPath:isDirectory:", str(d.Folder), 1))
	}
	if !d.Directory {
		if types := contentTypes(d); types != 0 {
			send(panel, "setAllowedContentTypes:", types)
			if save {
				send(panel, "setAllowsOtherFileTypes:", 1)
			}
		}
	}
	return panel
}

// contentTypes are the UTTypes of the files d's filters offer, 0 where it
// offers all files or the system has no UTType.
func contentTypes(d FileDialog) uintptr {
	ut := class("UTType")
	if ut == 0 {
		return 0
	}
	types := send(class("NSMutableArray"), "array")
	n := 0
	for _, ff := range d.Filters {
		f := fileFilter(ff.Types)
		if f.all() {
			continue
		}
		add := func(t uintptr) {
			if t != 0 {
				send(types, "addObject:", t)
				n++
			}
		}
		for _, k := range f.kinds {
			add(send(ut, "typeWithIdentifier:", nsString(kindUTIs[k])))
		}
		for _, e := range f.exts {
			add(send(ut, "typeWithFilenameExtension:", nsString(e)))
		}
	}
	if n == 0 {
		return 0
	}
	return types
}

// panelPaths are the paths panel was left with, which the user accepted
// with resp, none if they did not.
func panelPaths(save bool, panel, resp uintptr) []string {
	if resp != nsModalResponseOK {
		return nil
	}
	path := func(u uintptr) string { return strings.TrimSuffix(goString(send(u, "path")), "/") }
	if save {
		if u := send(panel, "URL"); u != 0 {
			return []string{path(u)}
		}
		return nil
	}
	var paths []string
	urls := send(panel, "URLs")
	for i := range send(urls, "count") {
		paths = append(paths, path(send(urls, "objectAtIndex:", i)))
	}
	return paths
}
