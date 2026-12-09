package html

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

type tokenizerCase struct {
	Description   string   `json:"description"`
	Input         string   `json:"input"`
	Output        []any    `json:"output"`
	InitialStates []string `json:"initialStates"`
	LastStartTag  string   `json:"lastStartTag"`
	DoubleEscaped bool     `json:"doubleEscaped"`
}

var initialStates = map[string]state{
	"Data state":          sData,
	"PLAINTEXT state":     sPLAINTEXT,
	"RCDATA state":        sRCDATA,
	"RAWTEXT state":       sRAWTEXT,
	"Script data state":   sScriptData,
	"CDATA section state": sCDATASection,
}

// unescapeJS decodes the \uXXXX escapes of doubleEscaped tests. Lone
// surrogates cannot be UTF-8 and become U+FFFD, as they would on input.
func unescapeJS(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+5 < len(s)+0 && s[i+1] == 'u' {
			if v, err := strconv.ParseUint(s[i+2:i+6], 16, 32); err == nil {
				r := rune(v)
				if r >= 0xD800 && r < 0xDC00 && i+11 < len(s)+0 && s[i+6] == '\\' && s[i+7] == 'u' {
					if lo, err := strconv.ParseUint(s[i+8:i+12], 16, 32); err == nil && lo >= 0xDC00 && lo < 0xE000 {
						b.WriteRune(0x10000 + (r-0xD800)<<10 + rune(lo-0xDC00))
						i += 11
						continue
					}
				}
				b.WriteRune(r)
				i += 5
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func unescapeAll(v any) any {
	switch x := v.(type) {
	case string:
		return unescapeJS(x)
	case []any:
		for i := range x {
			x[i] = unescapeAll(x[i])
		}
	case map[string]any:
		m := map[string]any{}
		for k, e := range x {
			m[unescapeJS(k)] = unescapeAll(e)
		}
		return m
	}
	return v
}

func nullable(has bool, b []byte) any {
	if !has {
		return nil
	}
	return string(b)
}

// tokenize runs the tokenizer alone and returns the tokens in the suite's
// JSON form, adjacent characters merged.
func tokenize(t *testing.T, input string, st state, lastStart string, slow bool) []any {
	m, err := pagemem.New(1 << 26)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	tk := newTokenizer([]byte(input), pagemem.NewArena(m))
	tk.state = st
	tk.slow = slow
	tk.lastStart.AppendSlice([]byte(lastStart))
	var out []any
	for {
		switch tk.next() {
		case tkEOF:
			return out
		case tkChars:
			s := string(tk.chars())
			if n := len(out); n > 0 {
				if prev, ok := out[n-1].([]any); ok && prev[0] == "Character" {
					prev[1] = prev[1].(string) + s
					continue
				}
			}
			out = append(out, []any{"Character", s})
		case tkStartTag:
			attrs := map[string]any{}
			for i := range tk.attrs.Len() {
				a := tk.attrs.At(i)
				attrs[string(tk.attrName(a))] = string(tk.attrValue(a))
			}
			tok := []any{"StartTag", string(tk.tagName), attrs}
			if tk.selfClosing {
				tok = append(tok, true)
			}
			out = append(out, tok)
		case tkEndTag:
			out = append(out, []any{"EndTag", string(tk.tagName)})
		case tkComment:
			out = append(out, []any{"Comment", string(tk.comment.Slice())})
		case tkDoctype:
			out = append(out, []any{"DOCTYPE", nullable(tk.hasName, tk.name.Slice()),
				nullable(tk.hasPublic, tk.public.Slice()), nullable(tk.hasSystem, tk.system.Slice()), !tk.forceQuirks})
		}
	}
}

// TestHTML5LibTokenizer runs html5lib-tests/tokenizer. Parse errors (the
// "errors" lists) are not checked.
func TestHTML5LibTokenizer(t *testing.T) {
	files, err := filepath.Glob("../testdata/html5lib-tests/tokenizer/*.test")
	if err != nil || len(files) == 0 {
		t.Fatalf("no tokenizer tests: %v", err)
	}
	pass, total := 0, 0
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var suite struct {
			Tests []tokenizerCase `json:"tests"`
		}
		if err := json.Unmarshal(src, &suite); err != nil {
			continue // xmlViolation.test and the like have another shape
		}
		for i, tc := range suite.Tests {
			input := tc.Input
			want := any(tc.Output)
			if tc.DoubleEscaped {
				input = unescapeJS(input)
				want = unescapeAll(want)
			}
			states := tc.InitialStates
			if len(states) == 0 {
				states = []string{"Data state"}
			}
			for _, s := range states {
				total++
				got := tokenize(t, input, initialStates[s], tc.LastStartTag, false)
				if got == nil {
					got = []any{}
				}
				if slow := tokenize(t, input, initialStates[s], tc.LastStartTag, true); len(slow) != len(got) || len(got) > 0 && normalize(slow) != normalize(got) {
					t.Errorf("%s #%d: fast path %v, state machine %v", filepath.Base(f), i, got, slow)
				}
				if reflect.DeepEqual(normalize(got), normalize(want)) {
					pass++
					continue
				}
				t.Errorf("%s #%d %q (%s)\ninput %q\n got  %v\n want %v", filepath.Base(f), i, tc.Description, s, input, got, want)
			}
		}
	}
	t.Logf("tokenizer: %d/%d passed", pass, total)
}

// normalize makes decoded JSON and built values compare equal.
func normalize(v any) string { return fmt.Sprintf("%#v", jsonRound(v)) }

func jsonRound(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		panic(err)
	}
	return out
}
