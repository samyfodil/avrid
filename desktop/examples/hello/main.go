// Command hello is a desktop app: a page that greets from Go, shows the
// time Go sends it every second, and pings Go.
//
//	go run ./examples/hello [-dev http://localhost:5173]
package main

//go:generate go run github.com/samyfodil/avrid/desktop/cmd/avrid-desktop generate

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"time"

	"github.com/samyfodil/avrid/desktop"
)

//go:embed all:frontend
var frontend embed.FS

// Greeter is what the page calls in Go.
type Greeter struct{}

// Greeting is what Greet answers with.
type Greeting struct {
	Text string    `json:"text"`
	At   time.Time `json:"at"`
	Name string    `json:"name,omitempty"`
}

// Greet greets name, which must not be empty.
func (g *Greeter) Greet(name string) (*Greeting, error) {
	if name == "" {
		return nil, errors.New("who is there?")
	}
	return &Greeting{Text: "Hello, " + name + ", from Go!", At: time.Now(), Name: name}, nil
}

// Rename sets the window's title.
func (g *Greeter) Rename(ctx context.Context, title string) {
	desktop.FromContext(ctx).SetTitle(title)
}

func options(dev string) desktop.Options {
	assets, err := fs.Sub(frontend, "frontend")
	if err != nil {
		panic(err)
	}
	api := http.NewServeMux()
	api.HandleFunc("GET /api/version", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"version": "1.0.0"})
	})
	return desktop.Options{
		Title:     "Hello",
		Width:     800,
		Height:    600,
		Assets:    assets,
		Handler:   api,
		DevServer: dev,
		Bind:      []any{&Greeter{}},
		OnStartup: func(ctx context.Context) {
			app := desktop.FromContext(ctx)
			app.On("ping", func(data json.RawMessage) {
				app.Emit("pong", fmt.Sprintf("pong to %s at %s", data, time.Now().Format(time.TimeOnly)))
			})
			go func() {
				t := time.NewTicker(time.Second)
				defer t.Stop()
				for {
					select {
					case now := <-t.C:
						app.Emit("time", now.Format(time.TimeOnly))
					case <-ctx.Done():
						return
					}
				}
			}()
		},
	}
}

func main() {
	dev := flag.String("dev", "", "URL of a frontend development server to serve the frontend from")
	flag.Parse()
	if err := desktop.Run(options(*dev)); err != nil {
		fmt.Fprintln(os.Stderr, "hello:", err)
		os.Exit(1)
	}
}
