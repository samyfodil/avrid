package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/samyfodil/avrid/desktop/internal/gen"
)

// project is the app's package in dir, as its avrid.json configures it.
type project struct {
	dir      string
	tags     string
	frontend gen.Frontend
}

func open(dir string) (*project, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	c, root, err := gen.FindConfig(dir)
	if err != nil {
		return nil, err
	}
	p := &project{dir: dir}
	if c == nil {
		c, root = &gen.Config{}, dir
	}
	p.tags = strings.Join(c.Tags, ",")
	p.frontend = c.Frontend.Defaults()
	if !filepath.IsAbs(p.frontend.Dir) {
		p.frontend.Dir = filepath.Join(root, filepath.FromSlash(p.frontend.Dir))
	}
	return p, nil
}

// dev runs the app in dir with its frontend from its development server:
// it writes the bindings, starts the server, and once it answers runs the
// app, which takes it from AVRID_DEV_SERVER, until the app exits, then
// stops the server.
func dev(dir string) error {
	p, err := open(dir)
	if err != nil {
		return err
	}
	if err := bindings(p.dir); err != nil {
		return err
	}
	// The terminal's interrupt goes to the app, which then exits; dev
	// catches it to outlive the app and stop the server, which has a
	// process group of its own. Caught, not ignored: the app would
	// inherit an ignored one.
	signal.Notify(make(chan os.Signal, 1), os.Interrupt)
	server := shell(p.frontend.Dev)
	server.Dir = p.frontend.Dir
	server.Stdout, server.Stderr = os.Stdout, os.Stderr
	group(server)
	if err := server.Start(); err != nil {
		return fmt.Errorf("frontend dev server: %w", err)
	}
	var waited error
	exited := make(chan struct{})
	go func() {
		waited = server.Wait()
		close(exited)
	}()
	defer stop(server, exited)
	if err := ready(p.frontend.URL, exited, time.Minute); err != nil {
		if errors.Is(err, errExited) {
			err = fmt.Errorf("%w: %v", err, waited)
		}
		return err
	}
	app := goCmd("run", p.tags, ".")
	app.Dir = p.dir
	app.Env = append(os.Environ(), "AVRID_DEV_SERVER="+p.frontend.URL)
	app.Stdin, app.Stdout, app.Stderr = os.Stdin, os.Stdout, os.Stderr
	return app.Run()
}

// build builds the app in dir for release to out: it writes the
// bindings, builds the frontend, and then the app, which embeds it.
func build(dir, out string) error {
	p, err := open(dir)
	if err != nil {
		return err
	}
	if err := bindings(p.dir); err != nil {
		return err
	}
	fe := shell(p.frontend.Build)
	fe.Dir = p.frontend.Dir
	fe.Stdout, fe.Stderr = os.Stdout, os.Stderr
	if err := fe.Run(); err != nil {
		return fmt.Errorf("frontend build: %w", err)
	}
	args := []string{}
	if out != "" {
		args = append(args, "-o", out)
	}
	app := goCmd("build", p.tags, append(args, ".")...)
	app.Dir = p.dir
	app.Stdout, app.Stderr = os.Stdout, os.Stderr
	return app.Run()
}

// bindings writes the bindings of the app in dir, if it binds values.
func bindings(dir string) error {
	if err := generate(gen.Options{Dir: dir}, "", false); err != nil && !errors.Is(err, gen.ErrNoBindings) {
		return err
	}
	return nil
}

func goCmd(verb, tags string, args ...string) *exec.Cmd {
	a := []string{verb}
	if tags != "" {
		a = append(a, "-tags", tags)
	}
	return exec.Command("go", append(a, args...)...)
}

var errExited = errors.New("the frontend dev server exited before it served")

// ready waits until url answers, any status, the server exits, closing
// exited, or wait passes.
func ready(url string, exited <-chan struct{}, wait time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	client := &http.Client{Timeout: 2 * time.Second}
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		if resp, err := client.Do(req); err == nil {
			resp.Body.Close()
			return nil
		}
		select {
		case <-exited:
			return fmt.Errorf("%w %s", errExited, url)
		case <-ctx.Done():
			return fmt.Errorf("the frontend dev server did not serve %s in %v", url, wait)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// stop ends c, which exited reports the end of, and what it started,
// which may outlive it: it waits for them all, and kills them after a
// while.
func stop(c *exec.Cmd, exited <-chan struct{}) {
	end(c)
	deadline := time.After(5 * time.Second)
	for done := false; !done || alive(c); {
		select {
		case <-exited:
			done = true
		case <-deadline:
			kill(c)
			<-exited
			return
		case <-time.After(50 * time.Millisecond):
		}
	}
}
