package js

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// importMap is a window's import map, as HTML has it: the specifier maps of
// its imports and of its scopes, each with its keys in descending order, so
// that a longer key comes before one it starts with, and the specifiers it
// resolved, which the maps a page adds later may not remap.
type importMap struct {
	imports  specifierMap
	scopes   []scope
	resolved map[resolvedSpecifier]struct{}
}

// A specifierMap maps specifiers, or the prefixes ending with "/" of
// specifiers, to URLs, "" for one a map blocks.
type specifierMap []specifierEntry

type specifierEntry struct{ key, url string }

type scope struct {
	prefix  string
	imports specifierMap
}

// resolvedSpecifier is a specifier resolved from base, a module's URL, and
// whether it was a URL of a special scheme or no URL.
type resolvedSpecifier struct {
	base, specifier string
	bare            bool
}

func (m specifierMap) get(key string) (string, bool) {
	for _, e := range m {
		if e.key == key {
			return e.url, true
		}
	}
	return "", false
}

func (m specifierMap) sort() {
	slices.SortFunc(m, func(a, b specifierEntry) int { return strings.Compare(utf16Key(b.key), utf16Key(a.key)) })
}

// utf16Key orders strings by their UTF-16 code units, as HTML sorts the
// keys of import maps.
func utf16Key(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 0x10000 {
			r -= 0x10000
			b.WriteRune(0xd800 + r>>10)
			b.WriteRune(0xdc00 + r&0x3ff)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// errImportMap is the error of an import map that is not one: a SyntaxError
// for text that is not JSON, a TypeError for the others.
type errImportMap struct {
	syntax bool
	msg    string
}

func (e *errImportMap) Error() string { return "Failed to parse import map: " + e.msg }

// parseImportMap parses import map text, its relative URLs against base,
// reporting the entries it drops to warn.
func parseImportMap(text string, base *webURL, warn func(string)) (*importMap, error) {
	var parsed any
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return nil, &errImportMap{syntax: true, msg: "invalid JSON"}
	}
	top, ok := parsed.(map[string]any)
	if !ok {
		return nil, &errImportMap{msg: "not an object"}
	}
	m := &importMap{}
	if v, ok := top["imports"]; ok {
		o, ok := v.(map[string]any)
		if !ok {
			return nil, &errImportMap{msg: `"imports" top-level key must be a JSON object.`}
		}
		m.imports = normalizeSpecifierMap(o, base, warn)
	}
	if v, ok := top["scopes"]; ok {
		o, ok := v.(map[string]any)
		if !ok {
			return nil, &errImportMap{msg: `"scopes" top-level key must be a JSON object.`}
		}
		for _, prefix := range keys(o) {
			inner, ok := o[prefix].(map[string]any)
			if !ok {
				return nil, &errImportMap{msg: fmt.Sprintf(`"scopes" member "%s" must be a JSON object.`, prefix)}
			}
			u, ok := parseURL(prefix, base, nil, stNone)
			if !ok {
				warn(fmt.Sprintf(`Ignored scope "%s": not parsable as a URL.`, prefix))
				continue
			}
			m.scopes = append(m.scopes, scope{u.String(), normalizeSpecifierMap(inner, base, warn)})
		}
		sortScopes(m.scopes)
	}
	for k := range top {
		if k != "imports" && k != "scopes" && k != "integrity" {
			warn(fmt.Sprintf(`Invalid top-level key "%s". Only "imports", "scopes" and "integrity" are allowed.`, k))
		}
	}
	return m, nil
}

func sortScopes(s []scope) {
	slices.SortFunc(s, func(a, b scope) int { return strings.Compare(utf16Key(b.prefix), utf16Key(a.prefix)) })
}

// normalizeSpecifierMap is the specifier map of JSON object o.
func normalizeSpecifierMap(o map[string]any, base *webURL, warn func(string)) specifierMap {
	var m specifierMap
	for _, k := range keys(o) {
		if k == "" {
			warn("Ignored an empty string specifier key.")
			continue
		}
		key := k
		if u := urlLike(k, base); u != nil {
			key = u.String()
		}
		addr := ""
		if s, ok := o[k].(string); !ok {
			warn(fmt.Sprintf(`Ignored "%s": the address must be a string.`, k))
		} else if u := urlLike(s, base); u == nil {
			warn(fmt.Sprintf(`Ignored "%s": the address "%s" is not a URL.`, k, s))
		} else if strings.HasSuffix(k, "/") && !strings.HasSuffix(u.String(), "/") {
			warn(fmt.Sprintf(`Ignored "%s": the address "%s" of a key ending with "/" must end with "/".`, k, s))
		} else {
			addr = u.String()
		}
		if i := slices.IndexFunc(m, func(e specifierEntry) bool { return e.key == key }); i >= 0 {
			m[i].url = addr
		} else {
			m = append(m, specifierEntry{key, addr})
		}
	}
	m.sort()
	return m
}

// keys are the keys of JSON object o, in an order that does not change.
func keys(o map[string]any) []string {
	ks := make([]string, 0, len(o))
	for k := range o {
		ks = append(ks, k)
	}
	slices.Sort(ks)
	return ks
}

// urlLike is specifier as a URL, if it is one or a relative reference
// starting with "/", "./" or "../", resolved against base; nil otherwise.
func urlLike(specifier string, base *webURL) *webURL {
	if strings.HasPrefix(specifier, "/") || strings.HasPrefix(specifier, "./") || strings.HasPrefix(specifier, "../") {
		if u, ok := parseURL(specifier, base, nil, stNone); ok {
			return u
		}
		return nil
	}
	if u, ok := parseURL(specifier, nil, nil, stNone); ok {
		return u
	}
	return nil
}

// errResolve is a module specifier a window cannot resolve, and why.
type errResolve struct{ specifier, why string }

func (e *errResolve) Error() string {
	return fmt.Sprintf(`Failed to resolve module specifier "%s". %s`, e.specifier, e.why)
}

const relativeWhy = `Relative references must start with either "/", "./", or "../".`

// resolve is the URL specifier names in a module, or a script, whose base
// URL is base, as m maps it.
func (m *importMap) resolve(specifier string, base *webURL) (string, error) {
	serialized := base.String()
	asURL := urlLike(specifier, base)
	normalized, bare := specifier, true
	if asURL != nil {
		normalized, bare = asURL.String(), special(asURL.scheme)
	}
	result := ""
	for _, s := range m.scopes {
		if s.prefix == serialized || strings.HasSuffix(s.prefix, "/") && strings.HasPrefix(serialized, s.prefix) {
			u, err := s.imports.match(specifier, normalized, bare)
			if err != nil {
				return "", err
			}
			if u != "" {
				result = u
				break
			}
		}
	}
	if result == "" {
		u, err := m.imports.match(specifier, normalized, bare)
		if err != nil {
			return "", err
		}
		result = u
	}
	if result == "" && asURL != nil {
		result = normalized
	}
	if result == "" {
		return "", &errResolve{specifier, relativeWhy}
	}
	if m.resolved == nil {
		m.resolved = map[resolvedSpecifier]struct{}{}
	}
	m.resolved[resolvedSpecifier{serialized, normalized, bare}] = struct{}{}
	return result, nil
}

// match is the URL a key of m maps specifier, normalized, to, "" if none
// does; bare is whether it is no URL or one of a special scheme, which a
// prefix may map.
func (m specifierMap) match(specifier, normalized string, bare bool) (string, error) {
	for _, e := range m {
		if e.key == normalized {
			if e.url == "" {
				return "", &errResolve{specifier, fmt.Sprintf(`Import Map: "%s" matches with "%s" but is blocked by a null value`, specifier, e.key)}
			}
			return e.url, nil
		}
		if strings.HasSuffix(e.key, "/") && strings.HasPrefix(normalized, e.key) && bare {
			if e.url == "" {
				return "", &errResolve{specifier, fmt.Sprintf(`Import Map: "%s" matches with "%s" but is blocked by a null value`, specifier, e.key)}
			}
			base, _ := parseURL(e.url, nil, nil, stNone)
			u, ok := parseURL(normalized[len(e.key):], base, nil, stNone)
			if !ok || !strings.HasPrefix(u.String(), e.url) {
				return "", &errResolve{specifier, fmt.Sprintf(`Import Map: "%s" matches with "%s" but is blocked due to backtracking`, specifier, e.key)}
			}
			return u.String(), nil
		}
	}
	return "", nil
}

// merge adds the rules of n to m, as HTML merges a window's import maps: a
// rule m has, or one for a specifier m resolved, stays as it was.
func (m *importMap) merge(n *importMap, warn func(string)) {
	for _, s := range n.scopes {
		imports := slices.Clone(s.imports)
		for r := range m.resolved {
			if s.prefix != r.base && !(strings.HasSuffix(s.prefix, "/") && strings.HasPrefix(r.base, s.prefix)) {
				continue
			}
			imports = slices.DeleteFunc(imports, func(e specifierEntry) bool {
				if e.key == r.specifier || strings.HasSuffix(e.key, "/") && strings.HasPrefix(r.specifier, e.key) && r.bare {
					warn(fmt.Sprintf(`Ignored "%s" of scope "%s": it would change how a module already loaded resolves "%s".`, e.key, s.prefix, r.specifier))
					return true
				}
				return false
			})
		}
		if i := slices.IndexFunc(m.scopes, func(o scope) bool { return o.prefix == s.prefix }); i >= 0 {
			m.scopes[i].imports = mergeSpecifierMaps(imports, m.scopes[i].imports, warn)
		} else {
			m.scopes = append(m.scopes, scope{s.prefix, imports})
		}
	}
	sortScopes(m.scopes)
	imports := slices.Clone(n.imports)
	for r := range m.resolved {
		imports = slices.DeleteFunc(imports, func(e specifierEntry) bool {
			if strings.HasPrefix(e.key, r.specifier) {
				warn(fmt.Sprintf(`Ignored "%s": it would change how a module already loaded resolves "%s".`, e.key, r.specifier))
				return true
			}
			return false
		})
	}
	m.imports = mergeSpecifierMaps(imports, m.imports, warn)
}

// mergeSpecifierMaps is old with the rules of n for the keys old has no
// rule for.
func mergeSpecifierMaps(n, old specifierMap, warn func(string)) specifierMap {
	merged := slices.Clone(old)
	for _, e := range n {
		if _, ok := old.get(e.key); ok {
			warn(fmt.Sprintf(`Ignored "%s": an import map before this one has a rule for it.`, e.key))
			continue
		}
		merged = append(merged, e)
	}
	merged.sort()
	return merged
}
