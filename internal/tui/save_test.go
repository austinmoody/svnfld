package tui

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/austinmoody/svnfld/hl7"
)

// tempMessage writes src to a file in a fresh temp dir and returns the path.
func tempMessage(t *testing.T, name string, src []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, src, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSaveInPlace(t *testing.T) {
	t.Run("unedited save is byte-identical", func(t *testing.T) {
		for _, fixture := range []string{"vxu_v04.hl7", "crlf_endings.hl7", "nonstandard_delims.hl7"} {
			// A trailing newline is what real .hl7 files carry and what
			// intake trims; the save must put it back.
			orig := append(readFile(t, corpusPath(fixture)), '\n')
			path := tempMessage(t, fixture, orig)
			m := openModel(firstMessage(t, orig), path, "")
			m, _ = press(m, "w")
			if m.focus == focusPrompt {
				t.Errorf("%s: w prompted instead of saving in place (notice %q)", fixture, m.notice)
				continue
			}
			if got := readFile(t, path); !bytes.Equal(got, orig) {
				t.Errorf("%s: unedited save is not byte-identical\n got %q\nwant %q", fixture, got, orig)
			}
		}
	})

	t.Run("edited save differs only in the edited span", func(t *testing.T) {
		orig := append([]byte(header+"PID|1||123||SMITH^JOHN^A|||F"), '\n')
		orig = bytes.ReplaceAll(orig, []byte("\n"), []byte("\r"))
		orig = append(orig, '\n')
		path := tempMessage(t, "msg.hl7", orig)
		m := goTo(t, openModel(firstMessage(t, orig), path, ""), "PID-5.1")
		span := m.doc().selectedSpan()
		m, _ = press(m, "enter")
		m, _ = retype(m, "JONES")
		m, _ = press(m, "enter")
		if !m.doc().dirty {
			t.Fatal("edit did not mark the document modified")
		}
		m, _ = press(m, "w")
		if m.doc().dirty {
			t.Error("save did not clear the modified marker")
		}
		got := readFile(t, path)
		if !bytes.Equal(got[:span.Start], orig[:span.Start]) {
			t.Error("bytes before the edited span changed on disk")
		}
		if !bytes.HasSuffix(got, orig[span.End:]) {
			t.Errorf("bytes after the edited span changed on disk:\n got %q\nwant suffix %q", got, orig[span.End:])
		}
		if !bytes.Contains(got, []byte("JONES")) {
			t.Errorf("edit not written: %q", got)
		}
	})

	t.Run("permission bits are preserved", func(t *testing.T) {
		orig := []byte(header + "PID|1||123")
		path := tempMessage(t, "msg.hl7", orig)
		if err := os.Chmod(path, 0o600); err != nil {
			t.Fatal(err)
		}
		m, _ := press(openModel(firstMessage(t, orig), path, ""), "w")
		if m.focus == focusPrompt {
			t.Fatalf("w prompted instead of saving in place (notice %q)", m.notice)
		}
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := fi.Mode().Perm(); perm != 0o600 {
			t.Errorf("permissions %o, want 600", perm)
		}
	})
}

func TestSavePromptsWhenInPlaceIsUnsafe(t *testing.T) {
	batch := readFile(t, corpusPath("batch.hl7"))
	var batchMsgs []*hl7.Message
	for _, item := range hl7.Ingest(batch) {
		if item.Kind == hl7.ItemMessage {
			batchMsgs = append(batchMsgs, item.Message)
		}
	}
	framed := readFile(t, filepath.Join("..", "..", "testdata", "mllp", "vxu_v04.mllp"))

	tests := []struct {
		name  string
		build func(t *testing.T) (Model, string) // model and the source path to guard, if any
	}{
		{
			name: "stdin input",
			build: func(t *testing.T) (Model, string) {
				return openModel(parseFixture(t, "vxu_v04.hl7"), "", ""), ""
			},
		},
		{
			name: "batch source",
			build: func(t *testing.T) (Model, string) {
				path := tempMessage(t, "batch.hl7", batch)
				return openModels(batchMsgs, path, ""), path
			},
		},
		{
			name: "MLLP-framed source",
			build: func(t *testing.T) (Model, string) {
				path := tempMessage(t, "framed.mllp", framed)
				return openModel(firstMessage(t, framed), path, ""), path
			},
		},
		{
			name: "file changed on disk",
			build: func(t *testing.T) (Model, string) {
				orig := []byte(header + "PID|1||123")
				path := tempMessage(t, "msg.hl7", orig)
				m := openModel(firstMessage(t, orig), path, "")
				if err := os.WriteFile(path, []byte(header+"PID|1||999"), 0o644); err != nil {
					t.Fatal(err)
				}
				return m, path
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, guarded := tc.build(t)
			var before []byte
			if guarded != "" {
				before = readFile(t, guarded)
			}
			m, _ = press(m, "w")
			if m.focus != focusPrompt || m.promptKind != promptSavePath {
				t.Fatalf("focus %v kind %v; want the save-path prompt", m.focus, m.promptKind)
			}
			if v := view(m); !strings.Contains(v, "save to:") {
				t.Errorf("prompt not shown in the footer:\n%s", v)
			}
			if guarded != "" {
				if after := readFile(t, guarded); !bytes.Equal(after, before) {
					t.Error("the source file was modified")
				}
			}
			// Confirming writes to the given path and leaves the source alone.
			out := filepath.Join(t.TempDir(), "out.hl7")
			m, _ = retype(m, out)
			m, _ = press(m, "enter")
			if m.focus != focusTree {
				t.Errorf("focus %v after confirming, notice %q", m.focus, m.notice)
			}
			if got := readFile(t, out); !bytes.Equal(got, m.doc().msg.Source) {
				t.Errorf("written bytes differ from the message source")
			}
			if guarded != "" {
				if after := readFile(t, guarded); !bytes.Equal(after, before) {
					t.Error("the source file was modified by the prompted save")
				}
			}
		})
	}
}

func TestSavePromptBehavior(t *testing.T) {
	newDirty := func(t *testing.T) Model {
		t.Helper()
		m := goTo(t, openModel(parseInline(header+"PID|1||123"), "", ""), "PID-3")
		m, _ = press(m, "enter")
		m, _ = retype(m, "999")
		m, _ = press(m, "enter")
		if !m.doc().dirty {
			t.Fatal("setup: document is not dirty")
		}
		return m
	}

	t.Run("empty path is rejected", func(t *testing.T) {
		m, _ := press(newDirty(t), "w")
		m, _ = press(m, "enter")
		if m.focus != focusPrompt {
			t.Errorf("focus %v; the prompt must stay open", m.focus)
		}
		if m.notice == "" {
			t.Error("no notice for an empty path")
		}
		if !m.doc().dirty {
			t.Error("modified marker cleared without a save")
		}
	})

	t.Run("esc cancels", func(t *testing.T) {
		dir := t.TempDir()
		m, _ := press(newDirty(t), "w")
		m, _ = retype(m, filepath.Join(dir, "out.hl7"))
		m, _ = press(m, "esc")
		if m.focus != focusTree {
			t.Errorf("focus %v after esc", m.focus)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Errorf("esc wrote a file: %v", entries)
		}
		if !m.doc().dirty {
			t.Error("esc cleared the modified marker")
		}
	})

	t.Run("write failure keeps the edits", func(t *testing.T) {
		bad := filepath.Join(t.TempDir(), "no-such-dir", "out.hl7")
		m, _ := press(newDirty(t), "w")
		m, _ = retype(m, bad)
		m, _ = press(m, "enter")
		if m.focus != focusPrompt {
			t.Errorf("focus %v; the prompt must stay open after a failed write", m.focus)
		}
		if !strings.Contains(m.notice, "save failed") || !strings.Contains(m.notice, bad) {
			t.Errorf("notice = %q, want the failure and the path", m.notice)
		}
		if !m.doc().dirty {
			t.Error("a failed save cleared the modified marker")
		}
		if m.quitting {
			t.Error("a failed save quit the viewer")
		}
	})
}

func TestQuitGuard(t *testing.T) {
	// A dirty model over a savable file.
	setup := func(t *testing.T) (Model, string, []byte) {
		t.Helper()
		orig := []byte(header + "PID|1||123")
		path := tempMessage(t, "msg.hl7", orig)
		m := goTo(t, openModel(firstMessage(t, orig), path, ""), "PID-3")
		m, _ = press(m, "enter")
		m, _ = retype(m, "999")
		m, _ = press(m, "enter")
		if !m.doc().dirty {
			t.Fatal("setup: not dirty")
		}
		return m, path, orig
	}

	t.Run("q with unsaved changes opens the guard", func(t *testing.T) {
		m, _, _ := setup(t)
		m, cmd := press(m, "q")
		if cmd != nil || m.quitting {
			t.Error("q quit with unsaved changes")
		}
		if m.focus != focusQuitGuard {
			t.Fatalf("focus %v, want the guard", m.focus)
		}
		if v := view(m); !strings.Contains(v, "unsaved changes") || !strings.Contains(v, "s save") ||
			!strings.Contains(v, "d discard") || !strings.Contains(v, "esc cancel") {
			t.Errorf("guard does not offer save, discard, and cancel:\n%s", v)
		}
	})

	t.Run("discard quits without writing", func(t *testing.T) {
		m, path, orig := setup(t)
		m, _ = press(m, "q")
		m, cmd := press(m, "d")
		if cmd == nil || !m.quitting {
			t.Error("discard did not quit")
		}
		if got := readFile(t, path); !bytes.Equal(got, orig) {
			t.Errorf("discard wrote the file: %q", got)
		}
	})

	t.Run("save writes then quits", func(t *testing.T) {
		m, path, _ := setup(t)
		m, _ = press(m, "q")
		m, cmd := press(m, "s")
		if cmd == nil || !m.quitting {
			t.Errorf("save did not quit (notice %q)", m.notice)
		}
		if got := readFile(t, path); !bytes.Contains(got, []byte("999")) {
			t.Errorf("save did not write the edit: %q", got)
		}
	})

	t.Run("cancel returns with everything intact", func(t *testing.T) {
		m, _, _ := setup(t)
		selected := selectedPath(m)
		m, _ = press(m, "q")
		m, cmd := press(m, "esc")
		if cmd != nil || m.quitting {
			t.Error("cancel quit")
		}
		if m.focus != focusTree {
			t.Errorf("focus %v after cancel", m.focus)
		}
		if !m.doc().dirty {
			t.Error("cancel cleared the modified marker")
		}
		if selectedPath(m) != selected {
			t.Errorf("selection moved to %s, want %s", selectedPath(m), selected)
		}
	})

	t.Run("clean quit is immediate", func(t *testing.T) {
		m := openModel(parseFixture(t, "vxu_v04.hl7"), "", "")
		m, cmd := press(m, "q")
		if cmd == nil || !m.quitting {
			t.Error("q did not quit a clean message")
		}
		if m.focus == focusQuitGuard {
			t.Error("the guard appeared with no unsaved changes")
		}
	})

	t.Run("ctrl+c is never guarded", func(t *testing.T) {
		// Every state that does not itself write: the tree, the filter, an
		// overlay, the send prompt, and the inline editor. (`w` is absent
		// because saving is exactly what it is supposed to do.)
		for _, state := range []string{"", "/", "?", "s", "enter"} {
			m, path, orig := setup(t)
			if state != "" {
				m, _ = press(m, state)
			}
			m, cmd := press(m, "ctrl+c")
			if cmd == nil || !m.quitting {
				t.Errorf("state %q: ctrl+c did not quit", state)
			}
			if got := readFile(t, path); !bytes.Equal(got, orig) {
				t.Errorf("state %q: ctrl+c wrote the file", state)
			}
		}
		// And from the guard itself.
		m, _, _ := setup(t)
		m, _ = press(m, "q")
		m, cmd := press(m, "ctrl+c")
		if cmd == nil || !m.quitting {
			t.Error("ctrl+c from the guard did not quit")
		}
	})
}

func TestNoticeClearsOnNextKey(t *testing.T) {
	m := goTo(t, openModel(parseFixture(t, "vxu_v04.hl7"), "", ""), "MSH-2")
	m, _ = press(m, "enter") // refused: a delimiter-defining field
	if m.notice == "" {
		t.Fatal("no notice after a refusal")
	}
	if !strings.Contains(view(m), m.notice) {
		t.Error("the notice is not rendered in the footer")
	}
	m, _ = press(m, "down")
	if m.notice != "" {
		t.Errorf("notice %q survived the next key", m.notice)
	}
}

func TestSaveInPlaceTwice(t *testing.T) {
	// The first in-place save rewrites the file; the second must still
	// recognise it as the viewer's own and write in place again.
	orig := append([]byte(header+"PID|1||123"), '\n')
	path := tempMessage(t, "msg.hl7", orig)
	m := goTo(t, openModel(firstMessage(t, orig), path, ""), "PID-3")
	for i, value := range []string{"111", "222"} {
		m, _ = press(m, "enter")
		m, _ = retype(m, value)
		m, _ = press(m, "enter")
		m, _ = press(m, "w")
		if m.focus == focusPrompt {
			t.Fatalf("save #%d prompted instead of writing in place (notice %q)", i+1, m.notice)
		}
		got := readFile(t, path)
		if !bytes.Contains(got, []byte("PID|1||"+value)) || !bytes.HasSuffix(got, []byte("\n")) {
			t.Fatalf("save #%d: file = %q", i+1, got)
		}
		if m.doc().dirty {
			t.Fatalf("save #%d left the document modified", i+1)
		}
	}
}

func TestSaveInPlaceWithCRLF(t *testing.T) {
	orig := append(readFile(t, corpusPath("crlf_endings.hl7")), '\r', '\n')
	path := tempMessage(t, "crlf.hl7", orig)
	m := goTo(t, openModel(firstMessage(t, orig), path, ""), "PID-5.1")
	span := m.doc().selectedSpan()
	m, _ = press(m, "enter")
	m, _ = retype(m, "REPLACED")
	m, _ = press(m, "enter")
	m, _ = press(m, "w")
	if m.focus == focusPrompt {
		t.Fatalf("prompted instead of saving in place (notice %q)", m.notice)
	}
	got := readFile(t, path)
	if !bytes.Equal(got[:span.Start], orig[:span.Start]) {
		t.Error("bytes before the edited span changed on disk")
	}
	if !bytes.HasSuffix(got, orig[span.End:]) {
		t.Error("bytes after the edited span, terminators included, changed on disk")
	}
	if bytes.Count(got, []byte("\r\n")) != bytes.Count(orig, []byte("\r\n")) {
		t.Error("CRLF terminators were not preserved on disk")
	}
}

func TestInPlaceWriteFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file modes")
	}
	orig := []byte(header + "PID|1||123")
	path := tempMessage(t, "msg.hl7", orig)
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
	m := goTo(t, openModel(firstMessage(t, orig), path, ""), "PID-3")
	m, _ = press(m, "enter")
	m, _ = retype(m, "999")
	m, _ = press(m, "enter")
	m, _ = press(m, "w")
	if !strings.Contains(m.notice, "save failed") || !strings.Contains(m.notice, path) {
		t.Errorf("notice = %q, want the failure and the path", m.notice)
	}
	if !m.doc().dirty || m.quitting || m.focus != focusTree {
		t.Errorf("after a failed in-place write: dirty %v quitting %v focus %v", m.doc().dirty, m.quitting, m.focus)
	}
	if got := readFile(t, path); !bytes.Equal(got, orig) {
		t.Error("the file changed despite the failure")
	}
}

func TestGuardSaveViaPromptThenQuits(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out.hl7")
	m := goTo(t, openModel(parseInline(header+"PID|1||123"), "", ""), "PID-3") // stdin: never in place
	m, _ = press(m, "enter")
	m, _ = retype(m, "999")
	m, _ = press(m, "enter")
	m, _ = press(m, "q", "s")
	if m.focus != focusPrompt || m.promptKind != promptSavePath {
		t.Fatalf("guard save did not open the path prompt (focus %v)", m.focus)
	}
	m, _ = retype(m, out)
	m, cmd := press(m, "enter")
	if cmd == nil || !m.quitting {
		t.Errorf("did not quit after the prompted save (notice %q)", m.notice)
	}
	if got := readFile(t, out); !bytes.Contains(got, []byte("999")) {
		t.Errorf("edit not written: %q", got)
	}
}

func TestGuardSaveNeverDiscardsAnotherDocument(t *testing.T) {
	edit := func(m Model, value string) Model {
		m, _ = press(m, "enter")
		m, _ = retype(m, value)
		m, _ = press(m, "enter")
		return m
	}
	m := edit(goTo(t, batchModel(t), "MSH-10"), "ONE")
	m, _ = press(m, "tab")
	m = edit(goTo(t, m, "MSH-10"), "TWO")
	if !m.docs[0].dirty || !m.docs[1].dirty {
		t.Fatal("setup: both documents should be modified")
	}
	dir := t.TempDir()
	m, _ = press(m, "q", "s") // saves the one on screen (document 2)
	m, _ = retype(m, filepath.Join(dir, "two.hl7"))
	m, cmd := press(m, "enter")
	if cmd != nil || m.quitting {
		t.Fatal("quit while another document still had unsaved changes")
	}
	if m.docs[1].dirty {
		t.Error("the saved document is still marked modified")
	}
	if !m.docs[0].dirty {
		t.Error("the other document lost its modified state")
	}
	if m.current != 0 {
		t.Errorf("current %d, want the remaining modified document (0)", m.current)
	}
	if !strings.Contains(m.notice, "unsaved") {
		t.Errorf("notice %q does not say another document is unsaved", m.notice)
	}
	m, _ = press(m, "q", "s")
	m, _ = retype(m, filepath.Join(dir, "one.hl7"))
	m, cmd = press(m, "enter")
	if cmd == nil || !m.quitting {
		t.Error("did not quit once every document was saved")
	}
	for _, name := range []string{"one.hl7", "two.hl7"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s was not written: %v", name, err)
		}
	}
}

func TestPromptsReturnToTheViewTheyOpenedFrom(t *testing.T) {
	m := openModel(parseFixture(t, "vxu_v04.hl7"), "", "") // stdin, so w prompts too
	for _, k := range []string{"s", "w"} {
		r, _ := press(m, "r", k)
		if r.focus != focusPrompt {
			t.Fatalf("%q from the raw view did not open a prompt", k)
		}
		r, _ = press(r, "esc")
		if r.focus != focusRaw {
			t.Errorf("%q prompt cancelled from the raw view returned to %v, want raw", k, r.focus)
		}
	}
	orig := append([]byte(header+"PID|1||123"), '\n')
	f := openModel(firstMessage(t, orig), tempMessage(t, "msg.hl7", orig), "")
	f, _ = press(f, "r", "w") // in place, from the raw view
	if f.focus != focusRaw || !strings.HasPrefix(f.notice, "saved") {
		t.Errorf("in-place save from the raw view: focus %v notice %q", f.focus, f.notice)
	}
}

// dirtyFileModel returns a model over a single savable file with PID-3
// edited to 999, plus the source path and its original bytes.
func dirtyFileModel(t *testing.T) (Model, string, []byte) {
	t.Helper()
	orig := []byte(header + "PID|1||123")
	path := tempMessage(t, "msg.hl7", orig)
	m := goTo(t, openModel(firstMessage(t, orig), path, ""), "PID-3")
	m, _ = press(m, "enter")
	m, _ = retype(m, "999")
	m, _ = press(m, "enter")
	if !m.doc().dirty {
		t.Fatal("setup: document is not dirty")
	}
	return m, path, orig
}

// checkPromptAfterFailedSave asserts the state after an in-place replacement
// failed and then completes the save from the prompt.
func checkPromptAfterFailedSave(t *testing.T, m Model, path string, orig []byte, wantQuit bool) {
	t.Helper()
	if m.focus != focusPrompt || m.promptKind != promptSavePath {
		t.Fatalf("focus %v kind %v; want the save-path prompt (notice %q)", m.focus, m.promptKind, m.notice)
	}
	if !strings.Contains(m.notice, "save failed") || !strings.Contains(m.notice, path) {
		t.Errorf("notice %q does not give the failure and name the source file", m.notice)
	}
	if got := readFile(t, path); !bytes.Equal(got, orig) {
		t.Error("the source file changed despite the failed save")
	}
	if !m.doc().dirty {
		t.Error("the failed save cleared the modified marker")
	}
	out := filepath.Join(t.TempDir(), "out.hl7")
	m, _ = retype(m, out)
	m, cmd := press(m, "enter")
	if got := readFile(t, out); !bytes.Contains(got, []byte("999")) {
		t.Errorf("the prompted save did not write the edit: %q", got)
	}
	if m.doc().dirty {
		t.Error("the prompted save did not clear the modified marker")
	}
	if wantQuit && (cmd == nil || !m.quitting) {
		t.Errorf("the quit-guard save did not quit after the prompted save (notice %q)", m.notice)
	}
	if !wantQuit && m.quitting {
		t.Error("a save from w quit the viewer")
	}
}

func TestStartSaveReplacementFailureOffersPrompt(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file modes")
	}

	readOnlyDir := func(t *testing.T, path string) {
		t.Helper()
		dir := filepath.Dir(path)
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	}

	t.Run("read-only directory from w", func(t *testing.T) {
		m, path, orig := dirtyFileModel(t)
		readOnlyDir(t, path)
		m, _ = press(m, "w")
		checkPromptAfterFailedSave(t, m, path, orig, false)
	})

	t.Run("read-only directory from the quit guard", func(t *testing.T) {
		m, path, orig := dirtyFileModel(t)
		readOnlyDir(t, path)
		m, _ = press(m, "q", "s")
		checkPromptAfterFailedSave(t, m, path, orig, true)
	})

	failWriteOnce := func(t *testing.T) {
		t.Helper()
		failed := false
		swapHook(t, &writeHook, func(f *os.File, d []byte) error {
			if !failed {
				failed = true
				return errors.New("injected write failure")
			}
			for len(d) > 0 {
				n, err := f.Write(d)
				if err != nil {
					return err
				}
				d = d[n:]
			}
			return nil
		})
	}

	t.Run("failed write from w", func(t *testing.T) {
		m, path, orig := dirtyFileModel(t)
		failWriteOnce(t)
		m, _ = press(m, "w")
		checkPromptAfterFailedSave(t, m, path, orig, false)
	})

	t.Run("failed write from the quit guard", func(t *testing.T) {
		m, path, orig := dirtyFileModel(t)
		failWriteOnce(t)
		m, _ = press(m, "q", "s")
		checkPromptAfterFailedSave(t, m, path, orig, true)
	})
}

func TestConfirmPromptSaveAtomic(t *testing.T) {
	newDirty := func(t *testing.T) Model {
		t.Helper()
		m := goTo(t, openModel(parseInline(header+"PID|1||123"), "", ""), "PID-3")
		m, _ = press(m, "enter")
		m, _ = retype(m, "999")
		m, _ = press(m, "enter")
		if !m.doc().dirty {
			t.Fatal("setup: document is not dirty")
		}
		return m
	}

	t.Run("new file is created with mode 0600", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "new.hl7")
		m, _ := press(newDirty(t), "w")
		m, _ = retype(m, out)
		m, _ = press(m, "enter")
		fi, err := os.Stat(out)
		if err != nil {
			t.Fatal(err)
		}
		if perm := fi.Mode().Perm(); perm != 0o600 {
			t.Errorf("mode %o, want 600", perm)
		}
		if got := readFile(t, out); !bytes.Equal(got, m.doc().msg.Source) {
			t.Errorf("written bytes differ from the message source")
		}
	})

	t.Run("existing file keeps its mode", func(t *testing.T) {
		out := tempMessage(t, "out.hl7", []byte("old"))
		if err := os.Chmod(out, 0o640); err != nil {
			t.Fatal(err)
		}
		m, _ := press(newDirty(t), "w")
		m, _ = retype(m, out)
		m, _ = press(m, "enter")
		fi, err := os.Stat(out)
		if err != nil {
			t.Fatal(err)
		}
		if perm := fi.Mode().Perm(); perm != 0o640 {
			t.Errorf("mode %o, want 640", perm)
		}
		if got := readFile(t, out); !bytes.Equal(got, m.doc().msg.Source) {
			t.Errorf("written bytes differ from the message source")
		}
	})

	t.Run("failed replacement keeps the prompt open", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "out.hl7")
		if err := os.WriteFile(out, []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
		swapHook(t, &renameHook, func(_, _ string) error {
			return errors.New("injected rename failure")
		})
		m, _ := press(newDirty(t), "w")
		m, _ = retype(m, out)
		m, _ = press(m, "enter")
		if m.focus != focusPrompt {
			t.Errorf("focus %v; the prompt must stay open after a failed save", m.focus)
		}
		if !strings.Contains(m.notice, "save failed") || !strings.Contains(m.notice, out) {
			t.Errorf("notice = %q, want the failure and the path", m.notice)
		}
		if !m.doc().dirty {
			t.Error("a failed save cleared the modified marker")
		}
		if got := readFile(t, out); !bytes.Equal(got, []byte("old")) {
			t.Errorf("the target changed despite the failed save: %q", got)
		}
		if left := tempLeftovers(t, filepath.Dir(out)); len(left) > 0 {
			t.Errorf("temporary files left behind: %v", left)
		}
	})

	t.Run("empty message saves exactly its bytes", func(t *testing.T) {
		msg := hl7.Parse(nil)
		m := openModel(msg, "", "")
		m, _ = press(m, "w")
		out := filepath.Join(t.TempDir(), "empty.hl7")
		m, _ = retype(m, out)
		_, _ = press(m, "enter")
		if got := readFile(t, out); !bytes.Equal(got, msg.Source) {
			t.Errorf("written bytes %q, want exactly the source %q", got, msg.Source)
		}
	})

	t.Run("garbage message saves exactly its bytes", func(t *testing.T) {
		garbage := []byte{0xff, 0xfe, 0x00, 'x', 0x0b, 0x1c, 'y'}
		msg := hl7.Parse(garbage)
		m := openModel(msg, "", "")
		m, _ = press(m, "w")
		out := filepath.Join(t.TempDir(), "garbage.hl7")
		m, _ = retype(m, out)
		_, _ = press(m, "enter")
		if got := readFile(t, out); !bytes.Equal(got, msg.Source) {
			t.Errorf("written bytes %q, want exactly the source %q", got, msg.Source)
		}
	})
}

func TestPromptConfirmedFromRawView(t *testing.T) {
	m := openModel(parseFixture(t, "vxu_v04.hl7"), "", "") // stdin, so w prompts
	m, _ = press(m, "r", "w")
	if m.focus != focusPrompt || m.promptKind != promptSavePath {
		t.Fatalf("w from the raw view did not open the save prompt (focus %v)", m.focus)
	}
	out := filepath.Join(t.TempDir(), "out.hl7")
	m, _ = retype(m, out)
	m, _ = press(m, "enter")
	if m.focus != focusRaw {
		t.Errorf("focus %v after confirming, want the raw view", m.focus)
	}
	if got := readFile(t, out); !bytes.Equal(got, m.doc().msg.Source) {
		t.Errorf("written bytes differ from the message source")
	}
}
