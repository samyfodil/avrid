//go:build windows || darwin

package window

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// childClip is the clipboard as another program has it: this test run
// again to copy or paste once.
type childClip struct{ t *testing.T }

func (c childClip) run(op string, clip Clip) (Clip, error) {
	dir := c.t.TempDir()
	in, out := filepath.Join(dir, "in.json"), filepath.Join(dir, "out.json")
	b, err := json.Marshal(clip)
	if err != nil {
		return Clip{}, err
	}
	if err := os.WriteFile(in, b, 0o600); err != nil {
		return Clip{}, err
	}
	exe, err := os.Executable()
	if err != nil {
		return Clip{}, err
	}
	cmd := exec.Command(exe, "-test.run=^TestClipboardChild$", "-test.count=1")
	cmd.Env = append(os.Environ(), "AVRID_CLIP_CHILD="+op, "AVRID_CLIP_IN="+in, "AVRID_CLIP_OUT="+out)
	if msg, err := cmd.CombinedOutput(); err != nil {
		return Clip{}, fmt.Errorf("%v: %s", err, msg)
	}
	var got Clip
	if b, err = os.ReadFile(out); err == nil {
		err = json.Unmarshal(b, &got)
	}
	return got, err
}

func (c childClip) clipboard() (Clip, error) { return c.run("paste", Clip{}) }

func (c childClip) setClipboard(clip Clip) error {
	_, err := c.run("copy", clip)
	return err
}

// TestClipboardChild is the other program of childClip.
func TestClipboardChild(t *testing.T) {
	op := os.Getenv("AVRID_CLIP_CHILD")
	if op == "" {
		t.Skip("childClip runs it")
	}
	defer childWindow(t)()
	var clip Clip
	b, err := os.ReadFile(os.Getenv("AVRID_CLIP_IN"))
	if err == nil {
		err = json.Unmarshal(b, &clip)
	}
	if err == nil {
		if op == "copy" {
			err = SetClipboard(clip)
		} else {
			clip, err = Clipboard()
		}
	}
	if err == nil {
		b, err = json.Marshal(clip)
	}
	if err == nil {
		err = os.WriteFile(os.Getenv("AVRID_CLIP_OUT"), b, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
}
