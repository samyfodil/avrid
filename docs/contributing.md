# Contributing

Read [principles.md](principles.md) first: a change that works but breaks one of them is not
accepted. This page covers the mechanics.

## A change

- **One behaviour per change**, with the test that checks it against Chrome
  ([testing.md](testing.md)). A fix for something a real site does comes with a small test page
  that does the same thing, not with the site.
- **The smallest correct diff.** No drive-by refactors, renames or reformatting of code the
  change does not need to touch.
- **Generic.** Nothing keyed to a site, a URL, a framework or a script's contents.
- **Grounded.** The comment on new behaviour names the spec section or the Chromium function it
  follows, where that is not obvious.
- **Measured.** A change made for speed or memory gives before and after numbers from the same
  machine.
- **Green.** `go test ./...` passes, and `go vet ./...` is clean. Code is formatted with `gofmt`.

## Code style

- Comments are few and short: good code says what it does. Write one where the code cannot say
  why, or which spec or Chrome behaviour it follows. Comments are full sentences.
- Do not write `_ =` to discard a return value; call the function. Handle an error that matters.
- No new dependencies without a reason that holds up: avrid is pure Go, and most of what it needs
  it implements.
- Library packages change no process-wide settings (the collector, signals, the working
  directory); a behaviour a caller may want to change is an option.
- Page data goes in page memory as pointer-free records ([page-memory.md](page-memory.md)).
  Assembly follows [assembly.md](assembly.md).
- Generated files are regenerated, never edited by hand: `charset/tables.go` and
  `charset/index.bin` (`go generate ./charset`), `html/entities_table.go` (`go generate
  ./html`), `layout/casetables.go` (`go generate ./layout`), `font/ucd_tables.go` and
  `font/autohint_tables.go` (from the Unicode Character Database and Skrifa's tables, as their
  headers say).
- Other engines are oracles, not sources: read Chromium and the libraries it draws with to learn
  what they do and test against them, then write avrid's own code; never copy theirs in. Fonts,
  data and test suites taken from other projects keep their licenses and are listed in
  [THIRD_PARTY.md](../THIRD_PARTY.md).

## Commit messages

A commit message is one sentence, in the imperative, saying what avrid does now and what it did
before, and how it is checked:

> Give pages layout shift entries as Chrome has them, scored for each frame presented by the
> part of the viewport the boxes that moved cover, …, rather than none, with tests checking them
> against Chrome 143's

- Start with the verb (`Give`, `Draw`, `Keep`, `Run`, `Fill`, …); no prefixes or tags.
- Describe behaviour, not code: what a page or a user sees.
- Say what it replaces (`rather than …`) and what checks it.

## What is never committed

- Scratch: files named `zz_*` (probes, experiments, their test pages), which `.gitignore` keeps
  out.
- Notes about your own machines or sessions: keep them in `docs/local-*` or `CLAUDE.local.md`,
  which are ignored too.
- Build output and test binaries (`*.test`, `out/`), profiles, and captured screenshots.
- New fuzz corpus entries, unless they are a regression case for a bug the change fixes.

## Pull requests

Open them against `main`. The description says what changed for pages and users, how it was
checked against Chrome, and, for performance work, the numbers. Keep a pull request to one
change; a series of related changes is a series of pull requests.
Continuous integration must pass ([testing.md](testing.md)).

## Releases

A version is an annotated tag on `main`, `vMAJOR.MINOR.PATCH`, whose message is the release
notes:

```sh
git tag -a v0.1.0 -F notes.md
git push origin v0.1.0
```

Pushing it runs `.github/workflows/release.yml`: the continuous integration checks again, then
`avrid` and `avrid-render` built for Linux, macOS and Windows on amd64 and arm64, and a GitHub
release with those archives, their SHA-256 sums and the tag's notes. A tag with a hyphen
(`v0.2.0-rc.1`) makes a pre-release.
