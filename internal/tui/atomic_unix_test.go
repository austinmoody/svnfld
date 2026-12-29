//go:build !windows

package tui

import (
	"bytes"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
)

func TestWriteFileAtomicKeepsGroupOfAnotherGroup(t *testing.T) {
	usr, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	gids, err := usr.GroupIds()
	if err != nil {
		t.Fatal(err)
	}
	other := ""
	for _, g := range gids {
		if g != usr.Gid {
			other = g
			break
		}
	}
	if other == "" {
		t.Skip("the user has only one group")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "msg.hl7")
	data := []byte("new content")
	if err := os.WriteFile(path, []byte("old"), 0o640); err != nil {
		t.Fatal(err)
	}
	gid, err := strconv.Atoi(other)
	if err != nil {
		t.Fatal(err)
	}
	// The user is a member of the other group, so this is allowed.
	if err := os.Chown(path, -1, gid); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(path, data); err != nil {
		t.Fatalf("writeFileAtomic: %v", err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("no Stat_t")
	}
	if strconv.Itoa(int(st.Gid)) != other {
		t.Errorf("group %d, want %s", st.Gid, other)
	}
	if perm := fi.Mode().Perm(); perm != 0o640 {
		t.Errorf("mode %o, want 640", perm)
	}
	if got := readFile(t, path); !bytes.Equal(got, data) {
		t.Errorf("content = %q, want %q", got, data)
	}
	if left := tempLeftovers(t, dir); len(left) > 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
}

func TestWriteFileAtomicNamedPipe(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	data := []byte("MSH|^~\\&|x\rPID|1||123\r")
	// A reader must be running first: the open blocks without one.
	received := make(chan []byte, 1)
	go func() {
		b, err := os.ReadFile(fifo)
		if err != nil {
			received <- nil
			return
		}
		received <- b
	}()
	if err := writeFileAtomic(fifo, data); err != nil {
		t.Fatalf("writeFileAtomic: %v", err)
	}
	if got := <-received; !bytes.Equal(got, data) {
		t.Errorf("the pipe received %q, want %q", got, data)
	}
}
