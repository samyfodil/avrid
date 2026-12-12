package gen

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// ConfigFile is the name of the file that configures the bindings of the
// packages in its directory and under it. Its directory is their root:
// the page has a bound type at avrid.<path>.<Type>, the path being its
// package's from there, and its modules are at <path>/<Type>.js.
const ConfigFile = "avrid.json"

// A Config is what an avrid.json holds. Its paths are from its directory.
type Config struct {
	// Schema is the JSON schema an editor checks the file with.
	Schema string `json:"$schema,omitempty"`
	// Bindings is the directory the JavaScript modules and TypeScript
	// declarations go to: frontend/bindings if it is not given, none if
	// it is empty.
	Bindings *string `json:"bindings,omitempty"`
	// Tags are the build tags the packages load with, and the app builds
	// and runs with.
	Tags []string `json:"tags,omitempty"`
	// Frontend is how avrid-desktop dev and build run the app's frontend.
	Frontend Frontend `json:"frontend,omitzero"`
}

// Frontend is how the app's frontend is served while it is developed and
// built for release. The zero values are those of a Vite frontend in the
// frontend directory.
type Frontend struct {
	// Dir is its directory: frontend if it is not given.
	Dir string `json:"dir,omitempty"`
	// Dev is the command that runs its development server, in Dir: npm
	// run dev if it is not given.
	Dev string `json:"dev,omitempty"`
	// URL is where that server serves it: http://localhost:5173, Vite's,
	// if it is not given.
	URL string `json:"url,omitempty"`
	// Build is the command that builds it for release, in Dir: npm run
	// build if it is not given.
	Build string `json:"build,omitempty"`
}

// Defaults is f with the defaults for what it does not give.
func (f Frontend) Defaults() Frontend {
	f.Dir = cmp.Or(f.Dir, "frontend")
	f.Dev = cmp.Or(f.Dev, "npm run dev")
	f.URL = cmp.Or(f.URL, "http://localhost:5173")
	f.Build = cmp.Or(f.Build, "npm run build")
	return f
}

// FindConfig is the avrid.json of the package in dir, the nearest in dir
// and its parents up to its module's root, and the directory it is in;
// none, and "", if there is none.
func FindConfig(dir string) (*Config, string, error) {
	for d := dir; ; {
		p := filepath.Join(d, ConfigFile)
		src, err := os.ReadFile(p)
		if err == nil {
			c, err := parseConfig(src)
			if err != nil {
				return nil, "", fmt.Errorf("%s: %w", p, err)
			}
			return c, d, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, "", err
		}
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			return nil, "", nil
		}
		up := filepath.Dir(d)
		if up == d {
			return nil, "", nil
		}
		d = up
	}
}

// parseConfig parses src, refusing the fields a Config has not, which
// are misspelt ones.
func parseConfig(src []byte) (*Config, error) {
	dec := json.NewDecoder(bytes.NewReader(src))
	dec.DisallowUnknownFields()
	var c Config
	if err := dec.Decode(&c); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("more than one JSON value")
	}
	return &c, nil
}
