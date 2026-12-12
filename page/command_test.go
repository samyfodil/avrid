package page

import (
	"runtime"
	"testing"
)

// TestCommandKeys checks that the editing commands take Command on macOS
// and Control elsewhere, as Chrome binds them.
func TestCommandKeys(t *testing.T) {
	cmd, other := Mods{Ctrl: true}, Mods{Meta: true}
	if runtime.GOOS == "darwin" {
		cmd, other = other, cmd
	}
	if got := clipboardKey("c", cmd); got != "copy" {
		t.Errorf("copy: %q", got)
	}
	if got := clipboardKey("c", other); got != "" {
		t.Errorf("the other modifier copies: %q", got)
	}
	shifted := cmd
	shifted.Shift = true
	if redo, ok := historyKey("Z", shifted); !ok || !redo {
		t.Errorf("redo: %v, %v", redo, ok)
	}
	if _, ok := historyKey("z", other); ok {
		t.Error("the other modifier undoes")
	}
	if _, ok := historyKey("y", cmd); ok == (runtime.GOOS == "darwin") {
		t.Errorf("Y redoes: %v", ok)
	}
}
