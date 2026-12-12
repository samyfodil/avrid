//go:build !windows

package main

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestDev checks that dev starts the frontend's dev server, runs the app
// with AVRID_DEV_SERVER once the server answers, and stops the server,
// its children too, once the app exits; an app with no bindings it runs
// all the same.
func TestDev(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":     "module devapp\n\ngo 1.24\n",
		"avrid.json": fmt.Sprintf(`{"bindings": "", "frontend": {"dir": "web", "dev": "go run ./server %d", "url": "http://127.0.0.1:%d/"}}`, port, port),
		"main.go": `package main

import (
	"io"
	"net/http"
	"os"
)

func main() {
	resp, err := http.Get(os.Getenv("AVRID_DEV_SERVER"))
	if err != nil {
		panic(err)
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		panic(err)
	}
	if err := os.WriteFile("got.txt", b, 0o644); err != nil {
		panic(err)
	}
}
`,
		"web/server/main.go": `package main

import (
	"io"
	"net/http"
	"os"
)

func main() {
	http.ListenAndServe("127.0.0.1:"+os.Args[1], http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "from the dev server")
	}))
}
`,
	}
	for name, src := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := dev(dir); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "got.txt")); err != nil || string(got) != "from the dev server" {
		t.Errorf("the app got %q, %v", got, err)
	}
	if c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second); err == nil {
		c.Close()
		t.Error("the dev server still serves after the app exited")
	}
}

// TestDevServerFails checks that dev reports a dev server that exits
// before it serves, and does not run the app.
func TestDevServerFails(t *testing.T) {
	dir := t.TempDir()
	for name, src := range map[string]string{
		"go.mod":     "module devapp\n\ngo 1.24\n",
		"main.go":    "package main\n\nfunc main() { panic(\"ran\") }\n",
		"avrid.json": `{"frontend": {"dir": ".", "dev": "exit 3", "url": "http://127.0.0.1:1/"}}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := dev(dir); err == nil || !strings.Contains(err.Error(), "exited before it served") {
		t.Errorf("got %v", err)
	}
}

// TestBuild checks that build builds the frontend, then the app, which
// may embed it, to the file asked for.
func TestBuild(t *testing.T) {
	dir := t.TempDir()
	for name, src := range map[string]string{
		"go.mod": "module buildapp\n\ngo 1.24\n",
		"main.go": `package main

import _ "embed"

//go:embed web/dist.txt
var dist string

func main() { println(dist) }
`,
		"avrid.json": `{"frontend": {"dir": "web", "build": "echo built > dist.txt"}}`,
		"web/.keep":  "",
	} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(dir, "bin", "app")
	if err := build(dir, out); err != nil {
		t.Fatal(err)
	}
	if got, err := exec.Command(out).CombinedOutput(); err != nil || string(got) != "built\n\n" {
		t.Errorf("the app printed %q, %v", got, err)
	}
}
