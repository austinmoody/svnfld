# svnfld

Sevenfold — an HL7v2 viewer, editor, and query tool for the terminal.

The `hl7` package parses HL7 version 2 messages into a lossless span tree: the original
bytes stay untouched, parsing never fails, and anything odd about the input comes back as
a diagnostic instead of an error. The `hl7/mllp` package moves messages over MLLP, with
TLS. The `svnfld` binary is a "jq for HL7v2" on top of them, plus `send` and `listen`, and
an interactive viewer that opens when you give it a file in a terminal.

## Use

```sh
go install github.com/austinmoody/svnfld/cmd/svnfld@latest

svnfld 'PID-5.1' < msg.hl7             # SMITH
svnfld 'PID-5.1' -f msg.hl7
svnfld 'OBX[*]-3.1' -f msg.hl7         # one line per match
cat batch.hl7 | svnfld 'RXA-5.1' --all # every message, not only the first
svnfld 'PID' -f msg.hl7                # the whole segment, verbatim
svnfld --json < msg.hl7                # {"MSH.9.1":"VXU","PID.5.1":"SMITH",...}
svnfld 'OBX[*]-3.1' --json -f msg.hl7  # only the matching leaves
svnfld --json --ndjson < batch.hl7     # one object per line
svnfld --json < msg.hl7 | jq '."PID.5.1"'
svnfld --version

svnfld send engine:2575 -f msg.hl7     # MLLP; prints the ACK, exit 4 if not accepted
svnfld send engine:2575 -f batch.hl7 | svnfld 'MSA-1' --all
svnfld send engine:2575 --tls --ca ca.pem --cert me.pem --key me.key -f msg.hl7
svnfld listen :2575                    # ACK everything AA, messages to stdout
svnfld listen :2575 --out captured/    # one file per message
svnfld listen :2575 --max-connections 32 --max-frame-size 4194304 --read-timeout 30s
svnfld listen :2575 --tls --cert srv.pem --key srv.key --ca clients.pem

svnfld diff old.hl7 new.hl7            # ~ PID-5.1: EVE -> ADAM; exit 1 when different
svnfld diff old.hl7 - < new.hl7       # either side may be - for stdin (not both)
svnfld diff old.hl7 new.hl7 --at 'OBX[*]-3'   # only the subtrees this path resolves to
svnfld diff old.hl7 new.hl7 --json    # {"path":"PID-5.1","kind":"changed","old":"EVE","new":"ADAM","message":1}
svnfld diff batch_a.hl7 batch_b.hl7   # messages pair by index; "message 5: + (message)" if unpaired
```

Paths are `SEG-F.C.S` with `[n]`/`[*]` for segment occurrence and `(n)`/`(*)` for field
repetition. JSON keys are positional and dotted — `PID.3[2].1`, `OBX[2].3.1` — with the
index omitted when there is exactly one; only populated leaves are emitted, values are
escape-decoded (`--raw` for the source bytes). Batches come out as a JSON array. There is no
filtering or transformation syntax: anything past selection is `| jq`.

In a JSON key, the segment identifier keeps its ASCII letters and digits, and every other
byte is written as `%` plus two uppercase hex digits, so keys stay unique within a message:
a segment named `PID.5` gives its first field the key `PID%2E5.1`, distinct from the real
`PID.5.1`. An encoded key is not a path. A path uses the identifier's plain bytes, as in
`svnfld 'A%B-1' --json`; an identifier that holds whitespace or any of `[ ] ( ) - .`
cannot be addressed by a path.

Flags: `-f FILE` (`-f -` reads stdin), `--json`, `--ndjson`, `--raw`, `--all`, `--strict`, `--hl7-version V`
(override the dictionary version read from MSH-12), `--version`. Parse diagnostics go to
stderr; `--strict` turns them into exit status 3.

Exit status: `0` success, `1` no match (or nothing to send; for `diff`, differences
were reported), `2` usage error, `3` diagnostics present with `--strict`, `4` transport or
acknowledgement failure (`send`: connection, TLS, timeout, missing/malformed ACK, or any
`AE`/`AR`/`CE`/`CR`; `listen`: bind failure). `diff` uses `0`/`1`/`2` only: `0` no reported
differences, `1` at least one change, `2` usage or input error.

`--version` prints the build's version: the release tag for release binaries and for
`go install ...@vX.Y.Z` (both print e.g. `0.1.0`), `dev-<commit>[-dirty]` for a local
`go build` in the repository, and `dev` when no version information is available.

### Install

On macOS with Homebrew (Homebrew 6+ asks you to trust a third-party tap once):
`brew tap austinmoody/tap && brew trust austinmoody/tap && brew install --cask svnfld`
(the cask strips the Gatekeeper quarantine attribute on install). Or download the
archive for your OS and architecture from
[GitHub Releases](https://github.com/austinmoody/svnfld/releases), or use Go:
`go install github.com/austinmoody/svnfld/cmd/svnfld@latest`. Until the macOS binary
is signed and notarized, Gatekeeper may refuse a downloaded binary on first run —
System Settings → Privacy & Security → "Open Anyway", or
`xattr -dr com.apple.quarantine svnfld`. Windows
may warn about or block the unsigned `.exe` when launched from Explorer (launching it
from a terminal usually avoids the SmartScreen prompt). Verify a download against the
release's attestation with `gh attestation verify <file> --repo austinmoody/svnfld`,
and check it against `checksums.txt` from the same release.

### Terminal output

A message can hold bytes that would control the terminal — escape sequences that clear
the screen, set the window title, or write the clipboard — and for `listen` the sender
is a network peer. So when stdout is a terminal, message text written by query mode,
`--json`, `send`, and `listen` (also with `--raw`) shows every C0, DEL, and C1 control
character and every invalid UTF-8 byte as a visible escape: `\x1b` for ESC, `\x0d` for CR,
`\t` for tab, `\u0085` for a C1 character. `send` and `listen` write each segment on
its own line, and `--json` writes DEL and C1 as JSON `\u` escapes, so the output is still
valid JSON that
decodes to the same keys and values. Text from a message or a peer on stderr (MSA-3,
connection and TLS errors, the `listen` error log) is always escaped, terminal or not.

A pipe or a file gets the exact bytes instead, unchanged:

```sh
svnfld 'PID-5' -f msg.hl7            # on a terminal: control characters shown as escapes
svnfld 'PID-5' -f msg.hl7 | cat      # in a pipe: the decoded bytes exactly, ESC included
svnfld listen :2575 --out captured/  # --out files always hold the exact message bytes
```

### Viewer

```sh
svnfld -f msg.hl7                      # interactive viewer
cat msg.hl7 | svnfld                   # same, from a pipe (keys come from the terminal)
svnfld -f msg.hl7 --hl7-version 2.3    # start with a dictionary override
```

The viewer opens when there is input, no path and no `--json`, and stdout is a terminal.
The left pane is the message as a tree — segments, fields, repetitions, components,
subcomponents — each row showing its path, the spec name and data type for the effective
HL7 version, and the value. The right pane describes the selected element: segment, field,
name, data type and its components, optionality, repeats, length, table, and the decoded
and raw values. The status line shows message type, version (detected, fallback, or
override), segment count, file name, diagnostics count, a modified marker once an edit is
committed, and `n of N` when more than one message is open; `Tab` and `Shift-Tab` cycle
through them.

| Key | Action |
| --- | --- |
| `↑`/`k`, `↓`/`j` | move |
| `→`/`l`, `←`/`h` | expand; collapse or go to parent |
| `Enter` | edit the selected leaf value (`Enter` confirms, `Esc` cancels); on a composite, expand or collapse |
| `Tab`, `Shift-Tab` | next and previous message |
| `Home`/`g`, `End`/`G`, `PgUp`, `PgDn` | jump and page |
| `/` | live filter by path or value; `Enter` keeps it, `Esc` clears it |
| `e` | show or hide empty fields (including fields the dictionary defines but the message omits) |
| `r` | raw view: the source bytes with the selected element highlighted |
| `v` | cycle the dictionary version override: 2.3 → 2.3.1 → 2.4 → 2.5 → 2.5.1 → detected |
| `w` | save |
| `s` | send over MLLP to `HOST:PORT` and open the acknowledgement |
| `Esc`, `x` | on an acknowledgement: back to the message it answers; close it |
| `d` | list parse diagnostics |
| `?` | help |
| `Ctrl-N`/`Ctrl-P` | scroll the detail pane |
| `q` | quit, asking first if there are unsaved edits |
| `Ctrl-C` | quit immediately, discarding unsaved edits |

**Editing** replaces one leaf value. The value is escaped, so typing a delimiter cannot
change the message structure, and every byte outside the edited value is left as it was.
The delimiter fields (MSH-1, MSH-2) are not editable, and adding or removing segments,
fields, or repetitions is not supported yet.

**Saving** writes back to the opened file when that file holds exactly one unframed message
and has not changed on disk since it was opened. Otherwise — stdin, a batch or MLLP-framed
file, an acknowledgement — `w` asks for a path, so a file the viewer cannot rewrite
faithfully is never overwritten. A save replaces the whole file: it writes a temporary file
in the same directory and renames it over the target, so a failed or interrupted save leaves
the previous bytes intact and never a partial file or a leftover temporary file. Saving
through a symbolic link replaces the file the link points to and keeps the link. An existing
file keeps its owner, group, and permission bits; a file a save creates is readable and
writable by its owner only (mode 0600). When the replacement fails — the directory does not
permit a new file, the disk is full, the owner or group cannot be kept — `w` opens the path
prompt with the reason, so the edits can be saved elsewhere. A save breaks hard links to the
file: the other links keep the old bytes.

**Sending** delivers the message as it stands, unsaved edits included, over plain TCP (for
TLS use the `send` subcommand). The target is remembered for the session only. The reply
opens as another message whose status line shows whether it was accepted, errored, or
rejected; a refused connection or timeout is reported and the viewer keeps running.

The viewer is the only part of the module that uses third-party code (Bubble Tea, bubbles,
lipgloss), all confined to `internal/tui`; `go get github.com/austinmoody/svnfld/hl7` pulls
none of it.

### send and listen

`send` runs the input through intake (framing stripped, batch envelopes dropped), delivers
every message on one connection, and writes each acknowledgement to stdout — so the output
is valid input for another `svnfld`. A transport failure stops the run; an errored or
rejected ACK is reported and the remaining messages still go. `--timeout D` bounds each
exchange (default 30s). TLS: `--tls`, `--ca FILE` (trust that bundle instead of the system
roots), `--cert`/`--key FILE` (client certificate), `--insecure` (skip verification).

`listen` writes every message out and acknowledges it `AA` once stored — `AE`, with fixed text in MSA-3, if it could not be (the cause goes to stderr). With `--out DIR` each message
gets its own file, `<UTC time>_<MSH-10>.hl7`, written whole and never overwritten, so an
interrupted run cannot corrupt what was already captured and each file can be processed as
it lands. Without `--out`, messages stream to stdout. `--tls --cert --key` serves TLS;
adding `--ca` requires and verifies client certificates. It runs until interrupted.

`listen` also limits what a peer can consume: `--max-connections N` (default 16) refuses
connections beyond N, `--max-frame-size BYTES` (default 8388608) closes a connection whose
frame exceeds that many bytes, and `--read-timeout D` (default 0, no limit) closes a
connection that takes longer than D to deliver one frame. One message is parsed and written
at a time, and a peer that does not read its acknowledgement is dropped after 30 seconds.
Live reply buffers are about `5 × max-connections × max-frame-size` in the worst case — an
ACK echoes MSH fields with escaping, so a reply can be 5× its frame (a raw 0x0B becomes
`\X0B\`) — about 0.6 GiB at the defaults — plus one parse tree at a time (`listen` handles
one message at a time). Resident memory runs higher than the live figure until the Go heap
collector catches up; measured on the whole listener at the defaults with 16 peers each
sending one nearly-8 MiB frame whose replies are never read, peak resident was about 2.6 GiB
(`|` frames), so size for roughly that. Parsing one frame after the allocation fix peaked at
1.66 GiB for an 8 MiB `|` frame (1.08 GiB `~`, 0.71 GiB `^`, 0.27 GiB `&`); a 16 MiB `|` frame
peaked at 3.32 GiB, which is why the frame-size default is 8 MiB.

Saved targets and TLS profiles are not implemented yet; when they are, they will live under
`os.UserConfigDir()/svnfld/` (`~/.config/svnfld/` on Linux, `~/Library/Application
Support/svnfld/` on macOS).

### diff

`svnfld diff OLD NEW [--at PATH] [--json]` compares two messages — or two batches, whose
messages pair up by index — and prints every difference as a path-addressed change, following
`diff(1)` conventions. OLD and NEW are file paths, and either may be `-` for stdin, but not
both; `-f` is not accepted (`diff` takes its inputs as operands). Parse diagnostics from
either input go to stderr without affecting the exit status.

Without flags, each change is one line on stdout:

```sh
svnfld diff old.hl7 new.hl7
# ~ PID-5.1: EVE -> ADAM     a changed value
# + NK1[2]: NK1|2|...        an added node (segments print their raw source)
# - SPM[2]: SPM|1|...        a removed node
# ~ PD1: moved               a segment whose relative order changed
```

Lines begin with `message N: ` when either input holds multiple messages, and a message
present on only one side prints as `message N: + (message)` or `message N: - (message)`.
With `--at PATH` only the subtrees the path resolves to in both inputs are compared, so an
added segment under the path is still reported at its own path (`--at 'OBX[*]-3'` reports a
new third OBX at `OBX[3]-3`); a path that matches nothing anywhere prints a note on stderr
and exits 0. Under `--at`, an unpaired batch message reports each element the path resolves
to in it, as added/removed at its own path. Moved segments are a whole-message concept and
are not reported under `--at`. With `--json` the output is NDJSON, one object per change:
`{"path":"PID-5.1","kind":"changed","old":"EVE","new":"ADAM","message":1}` — `path` is empty
for an unpaired whole message, and `message` is the 1-based message index. On a terminal,
control characters in the output are escaped (as `\x7f`/`\u0085` in human output, as JSON
`\u` escapes with `--json`); a pipe gets the exact bytes.

Exit status: `0` no reported differences, `1` at least one change was reported, `2` usage or
input error (bad flags, unreadable input, malformed `--at` path, empty operand, both sides
`-`). Values compare escape-decoded, so a difference that is only an escape-encoding change
(`\X41\BC` vs `ABC`) reports nothing, while a delimiter change surfaces at MSH-1/MSH-2.
The library form is `hl7.Diff(a, b)` / `hl7.DiffAt(a, b, path)`, returning `[]hl7.Change`.

Build with a version string: `go build -ldflags "-X main.version=1.2.3" ./cmd/svnfld`.

### Library

```go
import "github.com/austinmoody/svnfld/hl7"

for _, item := range hl7.Ingest(input) {          // de-frames MLLP, splits batches
    if item.Kind != hl7.ItemMessage { continue }  // skip FHS/BHS/BTS/FTS envelopes
    m := item.Message
    fmt.Println(m.Value(m.Segment("PID").Field(5).Span))   // escape-decoded
    fmt.Println(m.Diagnostics)                             // anything unusual
}
```

`hl7.Parse(input)` parses one message directly. `Message.Raw` gives verbatim bytes,
`Message.Value` gives escape-decoded text, and `Message.HitAt(offset)` says which element
sits at a byte offset.

```go
import "github.com/austinmoody/svnfld/hl7/mllp"

ack, err := mllp.Send(ctx, mllp.Client{Addr: "engine:2575"}, m.Serialize())
r := mllp.Classify(ack)                        // r.Class: Accepted, Errored, Rejected, Malformed

l, _ := mllp.Listen(ctx, ":2575", mllp.TLSConfig{}, func(m *hl7.Message) *hl7.Message {
    return hl7.Parse(mllp.BuildACK(m, mllp.AA, ""))
})
_ = l.Serve()
```

## Develop

```sh
go test ./...
go test -run Fuzz -fuzz FuzzParse -fuzztime 60s ./hl7
go test -run Fuzz -fuzz FuzzDiff -fuzztime 60s ./hl7
go test -run Fuzz -fuzz FuzzReader -fuzztime 60s ./hl7/mllp
go vet ./... && golangci-lint run
```

CI (`.github/workflows/ci.yml`) runs the same on every PR into `develop` or `main`: build,
vet, race-enabled tests, golangci-lint, a gofmt / `go mod tidy` drift check, and 30 seconds
each of `FuzzParse` and `FuzzDiff`. All four checks must be green to merge
(`.github/rulesets/`).

Licensed under the Apache License 2.0 — see `LICENSE` and `NOTICE`.
