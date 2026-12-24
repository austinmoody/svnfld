//go:build !windows

package tui

import (
	"bytes"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// fsizeChildEnv marks the re-executed child process that actually runs under
// the low RLIMIT_FSIZE. The limit is process-wide, so it must not be set in
// the main test process: the testing framework's own buffered test log can
// flush into the limit and fail the whole run.
const fsizeChildEnv = "SVNFLD_ATOMIC_SAVE_FSIZE_CHILD"

// TestInPlaceSaveFailsPartwayUnderFsizeLimit runs a real in-place save with a
// low RLIMIT_FSIZE (SIGXFSZ ignored) in a child process, so the write to the
// temporary file really fails partway: the source must stay unchanged, no
// temporary file may stay, and the save prompt must open with the error.
func TestInPlaceSaveFailsPartwayUnderFsizeLimit(t *testing.T) {
	if os.Getenv(fsizeChildEnv) == "1" {
		runSaveUnderFsizeLimit(t)
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestInPlaceSaveFailsPartwayUnderFsizeLimit$")
	cmd.Env = append(os.Environ(), fsizeChildEnv+"=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("child process under RLIMIT_FSIZE failed: %v\n%s", err, out)
	}
}

// runSaveUnderFsizeLimit is the child half of the test: it sets the low file
// size limit, attempts the in-place save, restores the limit immediately, and
// asserts the outcome.
func runSaveUnderFsizeLimit(t *testing.T) {
	// A message comfortably larger than the limit below.
	orig := append([]byte(header+"PID|1||123||SMITH^JOHN^ALBERT^JR|||M|||||||"+
		"|||||||||||||||||||||||||||||||||||||||||||||||||||||||||||||||"), '\n')
	path := tempMessage(t, "big.hl7", orig)
	m := goTo(t, openModel(firstMessage(t, orig), path, ""), "PID-3")
	m, _ = press(m, "enter")
	m, _ = retype(m, "999")
	m, _ = press(m, "enter")
	if !m.doc().dirty {
		t.Fatal("setup: document is not dirty")
	}

	var old syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 64, Max: old.Max}); err != nil {
		t.Fatal(err)
	}
	signal.Ignore(syscall.SIGXFSZ)
	restore := func() {
		_ = syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old)
		signal.Reset(syscall.SIGXFSZ)
	}
	t.Cleanup(restore) // backstop

	m, _ = press(m, "w")
	restore() // keep the limited window as short as possible

	if m.focus != focusPrompt {
		t.Fatalf("focus %v, want the save prompt after the failed write (notice %q)", m.focus, m.notice)
	}
	if !strings.Contains(m.notice, "save failed") || !strings.Contains(m.notice, path) {
		t.Errorf("notice %q does not give the failure and name the file", m.notice)
	}
	if got := readFile(t, path); !bytes.Equal(got, orig) {
		t.Errorf("the source file changed despite the failed save:\n got %q\nwant %q", got, orig)
	}
	if left := tempLeftovers(t, filepath.Dir(path)); len(left) > 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
	if !m.doc().dirty {
		t.Error("the failed save cleared the modified marker")
	}
}

// TestSaveBreaksHardLink shows that a save replaces the file rather than
// writing through it: the other hard link keeps the old bytes.
func TestSaveBreaksHardLink(t *testing.T) {
	orig := append([]byte(header+"PID|1||123"), '\n')
	path := tempMessage(t, "msg.hl7", orig)
	link := filepath.Join(t.TempDir(), "hard.hl7")
	if err := os.Link(path, link); err != nil {
		t.Fatal(err)
	}
	m := goTo(t, openModel(firstMessage(t, orig), path, ""), "PID-3")
	m, _ = press(m, "enter")
	m, _ = retype(m, "999")
	m, _ = press(m, "enter")
	m, _ = press(m, "w")
	if m.focus == focusPrompt {
		t.Fatalf("w prompted instead of saving in place (notice %q)", m.notice)
	}
	if got := readFile(t, path); !bytes.Contains(got, []byte("999")) {
		t.Errorf("the edit was not written: %q", got)
	}
	if got := readFile(t, link); !bytes.Equal(got, orig) {
		t.Errorf("the hard link changed: %q", got)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Nlink != 1 {
		t.Errorf("link count %d, want 1 — the save did not replace the file", st.Nlink)
	}
}
