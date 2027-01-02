# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

Sevenfold (`svnfld`): a single Go binary that is both an interactive HL7v2 viewer/editor
(Bubble Tea TUI) and a "jq for HL7v2" CLI (path query, flat JSON, MLLP `send`/`listen`).
Module `github.com/austinmoody/svnfld`, Go 1.26 (the `go` directive floor in go.mod).
`README.md` documents the user-facing
CLI flags, path grammar, exit codes, and viewer keys — read it before changing behaviour.

## Commands

```sh
go build ./...                                   # CI job "test" starts here
go vet ./... && golangci-lint run                # config: .golangci.yml (standard + misspell, revive, unconvert)
go test ./...
go test -race ./...                              # what CI runs
go test ./hl7 -run TestRoundTripIsByteIdentical  # one test in one package
go test ./internal/tui -run 'TestSave' -v        # regex over test names
go test ./hl7 -run '^$' -fuzz '^FuzzParse$' -fuzztime 30s   # CI fuzz job also runs ^FuzzDiff$; FuzzReader lives in ./hl7/mllp
gofmt -l .                                       # CI "tidy" job fails on any output
go mod tidy && git diff --exit-code -- go.mod go.sum
go build -ldflags "-X main.version=1.2.3" ./cmd/svnfld
```

Dictionary data (`hl7/spec/data/*.json`) is generated, never hand-edited:
`go run ./tools/gendict -src /path/to/hl7-dictionary [-check]` against the commit pinned in
`tools/gendict/main.go`. Its drift test skips unless `HL7_DICTIONARY_SRC` points at that
checkout. To prove the public packages stayed stdlib-only:
`go list -deps -f '{{if not .Standard}}{{.ImportPath}}{{end}}' ./hl7/...` must print only
module-internal paths.

The local sandbox has no network; CI runners do.

## Architecture

**One binary, two personalities, one dispatch.** `cmd/svnfld/main.go` only wires the
process boundary (`os.Args`, TTY detection, signal context) into `cli.Run`
(`internal/cli/run.go`). `cli.Run` dispatches `send`/`listen` first; then a path argument or
`--json` means CLI; otherwise it opens the viewer when stdout is a terminal and there is input (`-f` or piped
stdin), and prints usage (exit 2) when not.
The viewer is injected as `Options.OpenViewer` so `internal/cli` never imports `internal/tui`
and the whole CLI surface is testable without a binary. The TUI reads keys from `/dev/tty`,
not stdin, because stdin may be the message.

**Public vs internal.** `hl7`, `hl7/spec`, `hl7/mllp` are public, stable-API packages and
depend on the standard library only; other people `go get` them without the TUI. Bubble
Tea, bubbles, lipgloss, and every other third-party import live only in `internal/tui`.
Each package's `doc.go` is the authoritative summary of its model — read it first.

**Invariants that gate every change:**
- Span-based and lossless. A `hl7.Message` is immutable source bytes plus a node tree
  (segment → field → repetition → component → subcomponent) that carries only
  `Span{Start, End}`. No node stores a string; values are materialized by `Raw`/`Value`.
  Serializing an unedited message is byte-identical by construction.
- `hl7.Parse` never fails. Empty input, binary garbage, no MSH — all yield a `Message`;
  anomalies attach as `Diagnostic` values, never returned errors. `hl7.Ingest` (MLLP
  de-framing, whitespace, batch envelopes, multi-message splitting) may normalize; `Parse`
  may not.
- Editing is splicing: an ordered list of `Edit{Span, replacement}` applied over the source
  (`Message.Apply`), then reparsed (`Message.Commit`). Never build a parallel object model
  that re-emits from scratch. Spans from the old message do not apply to the new one —
  resolve paths again after a commit. `SetValue` escapes so a value cannot change structure;
  a raw `Edit` is the escape hatch for structural change.
- Version selection reads MSH-12 and maps exactly to a shipped dictionary (2.3–2.5.1);
  unknown or missing falls back to 2.5.1 with a diagnostic. `--hl7-version` overrides.
  Never silently remap one version to another.
- The CLI has no filtering or transformation DSL. Anything past path selection is `| jq`.
- MLLP carries message bytes verbatim; the transport never re-serializes from the tree.
  `mllp.Reader` and `hl7.Ingest` strip the same framing bytes and are cross-tested.

**TUI shape** (`internal/tui`). `Model` (model.go) holds `[]*document` and shows one.
A `document` (document.go) bundles everything derived from one message: the `*hl7.Message`,
its `spec.Detection`, the version override and the dictionary layer that follows from it,
tree state (expansion/selection keyed by `position`, which survives a reparse), the raw
view, `openedSource`/`dirty` for save safety, and `ackOf` — an MLLP acknowledgement is
opened as another document pointing back at what it acknowledges. Key handling is split by
`focus` (tree, filter, raw, help, diagnostics, edit, prompt, quit guard); bindings live in
keys.go. Tests construct the model directly and drive it with `press(m, "j", "enter", ...)`
(model_test.go) — no terminal — and send tests use an in-process `mllp.Listen` loopback.

**Fixtures are the specification.** `testdata/corpus/*.hl7` (ADT, VXU, ORU, batch, CRLF,
nonstandard delimiters, truncated, garbage, Z-heavy) plus the inline pathological table in
`hl7` and `testdata/mllp/*.mllp` all run through the corpus invariants
(`hl7/invariants_test.go`: byte-identical round-trip, total decomposition without panic,
exhaustive byte-offset hit-test). When a fixture and the code disagree, the fixture is
usually right. `.gitattributes` marks `*.hl7 -text`; never normalize their line endings.
Fuzz crashers land in `hl7/testdata/fuzz/` and are committed as regression seeds. Tests are table-driven.

## Workflow

- **OpenSpec.** Work is planned as OpenSpec changes (proposal, design, specs, tasks), one
  change per piece of work. The specs and change history are not in this repository; they
  live in a separate OpenSpec store. Run `openspec list` to see whether a store is
  configured for this checkout: its first line names the OpenSpec root in use. When one is,
  the `openspec-*` skills read and write there, and its `config.yaml` carries the project
  context and per-artifact rules. When none is, work from this file, the package `doc.go`
  files, and `README.md`. A checkout finds its store through a local, untracked
  `openspec/config.yaml` holding a one-line `store:` pointer; never commit anything under
  `openspec/` in this repository.
- Before reporting a task complete: `go vet ./...`, `golangci-lint run`, `go test ./...`.
- Commit messages reference the OpenSpec change name: `feat(tui-viewer): ...`.
- `develop` and `main` are PR-only (rulesets in `.github/rulesets/`); feature branch → PR to
  `develop` → `main`. All four CI checks (`test`, `lint`, `tidy`, `fuzz`) must be green.
- Embedded dictionary data is MIT from `fernandojsg/hl7-dictionary`; any change touching it
  must keep the root `NOTICE` and `hl7/spec/data/NOTICE.md` accurate.

### CI gotchas

- CI's `golangci-lint-action` (v9.x) bundles a newer golangci-lint than a local v2.1.x and
  flags more errcheck cases — notably **receiving an error from a `chan error` without
  checking it** (`<-ch`). Always write `err := <-ch` / `case err := <-ch:` and handle it.
- Tests that rely on kernel TCP buffer sizes (flooding small frames to make a write block)
  are platform- and CI-fragile, especially under `-race` where the server is CPU-bound.
  For write-timeout behavior, make the *reply* large (e.g. one frame with a 16 MiB MSH-3,
  echoed into the ACK) or use `net.Pipe`; and poll the server-side stderr log for the
  timeout line instead of reading the peer side first (buffered bytes can make a single
  peer `Read` succeed even as the connection closes).
