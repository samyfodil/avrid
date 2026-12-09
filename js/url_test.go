package js

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// The URL Standard's web platform tests.
func TestURLData(t *testing.T) {
	b, err := os.ReadFile("testdata/url/urltestdata.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []json.RawMessage
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	fails := 0
	for _, raw := range cases {
		var c struct {
			Input, Href, Protocol, Username, Password, Host, Hostname, Port, Pathname, Search, Hash, Origin string
			Base                                                                                            *string
			Failure                                                                                         bool
		}
		if json.Unmarshal(raw, &c) != nil {
			continue
		}
		var base *webURL
		if c.Base != nil {
			var ok bool
			if base, ok = parseURL(*c.Base, nil, nil, stNone); !ok {
				if !c.Failure {
					t.Errorf("base %q failed", *c.Base)
					fails++
				}
				continue
			}
		}
		u, ok := parseURL(c.Input, base, nil, stNone)
		if c.Failure {
			if ok {
				t.Errorf("%q against %v: parsed as %q, want failure", c.Input, c.Base, u.String())
				fails++
			}
			continue
		}
		if !ok {
			t.Errorf("%q against %v: failed, want %q", c.Input, c.Base, c.Href)
			fails++
			continue
		}
		p := u.parts()
		got := []string{p[0], p[2], p[3], p[4], p[5], p[6], p[7], p[8], p[9], p[10]}
		want := []string{c.Href, c.Protocol, c.Username, c.Password, c.Host, c.Hostname, c.Port, c.Pathname, c.Search, c.Hash}
		if strings.Join(got, "|") != strings.Join(want, "|") || c.Origin != "" && p[1] != c.Origin {
			t.Errorf("%q against %v:\n got %q %s\nwant %q %s", c.Input, c.Base, got, p[1], want, c.Origin)
			fails++
		}
	}
	if fails > 0 {
		t.Logf("%d failures", fails)
	}
}

// TestURLLongOpaque parses a data: URL of megabytes, whose path and
// fragment grow a rune at a time, in time linear in its length.
func TestURLLongOpaque(t *testing.T) {
	body := strings.Repeat("ab ", 1<<20) + "c"
	u, ok := parseURL("data:text/plain,"+body+"?q#"+body, nil, nil, stNone)
	if !ok {
		t.Fatal("failed")
	}
	p := u.parts()
	esc := strings.ReplaceAll(body, " ", "%20")
	if p[8] != "text/plain,"+body || p[9] != "?q" || p[10] != "#"+esc {
		t.Fatalf("pathname %d bytes, search %q, hash %d bytes", len(p[8]), p[9], len(p[10]))
	}
}

func TestURLSetters(t *testing.T) {
	b, err := os.ReadFile("testdata/url/setters_tests.json")
	if err != nil {
		t.Fatal(err)
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(b, &all); err != nil {
		t.Fatal(err)
	}
	names := map[string]int{"href": 0, "protocol": 2, "username": 3, "password": 4, "host": 5, "hostname": 6, "port": 7, "pathname": 8, "search": 9, "hash": 10}
	for attr, raw := range all {
		if attr == "comment" {
			continue
		}
		var cases []struct {
			Href     string
			NewValue string `json:"new_value"`
			Expected map[string]string
		}
		if err := json.Unmarshal(raw, &cases); err != nil {
			t.Fatal(err)
		}
		for _, c := range cases {
			href, ok := setURL(c.Href, attr, c.NewValue)
			if !ok && attr != "href" {
				t.Errorf("%s %q = %q: failed", attr, c.Href, c.NewValue)
				continue
			}
			u, ok := parseURL(href, nil, nil, stNone)
			if !ok {
				t.Errorf("%s %q = %q: %q does not parse", attr, c.Href, c.NewValue, href)
				continue
			}
			p := u.parts()
			for k, want := range c.Expected {
				if got := p[names[k]]; got != want {
					t.Errorf("%s of %q = %q: %s %q, want %q", attr, c.Href, c.NewValue, k, got, want)
				}
			}
		}
	}
}

func TestURLToASCII(t *testing.T) {
	b, err := os.ReadFile("testdata/url/toascii.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []json.RawMessage
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	for _, raw := range cases {
		var c struct {
			Input  string
			Output *string
		}
		if json.Unmarshal(raw, &c) != nil {
			continue
		}
		u, ok := parseURL("https://"+c.Input+"/x", nil, nil, stNone)
		switch {
		case c.Output == nil && ok:
			t.Errorf("%q: host %q, want failure", c.Input, u.host)
		case c.Output != nil && !ok:
			t.Errorf("%q: failed, want %q", c.Input, *c.Output)
		case c.Output != nil && u.host != *c.Output:
			t.Errorf("%q: host %q, want %q", c.Input, u.host, *c.Output)
		}
	}
}
