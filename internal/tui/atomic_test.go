package tui

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// swapHook replaces a hook for the duration of a test.
func swapHook[T any](t *testing.T, ptr *T, v T) {
	t.Helper()
	old := *ptr
	*ptr = v
	t.Cleanup(func() { *ptr = old })
}

// tempLeftovers reports temporary save files left in dir.
func tempLeftovers(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".svnfld-") {
			out = append(out, e.Name())
		}
	}
	return out
}

func TestWriteFileAtomic(t *testing.T) {
	data := []byte("MSH|^~\\&|A|B|C|D|20240101||ADT^A01|1|P|2.5.1\rPID|1||123\r")

	t.Run("new file gets the content and mode 0600", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "new.hl7")
		if err := writeFileAtomic(path, data); err != nil {
			t.Fatalf("writeFileAtomic: %v", err)
		}
		if got := readFile(t, path); !bytes.Equal(got, data) {
			t.Errorf("content = %q, want %q", got, data)
		}
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := fi.Mode().Perm(); perm != 0o600 {
			t.Errorf("mode %o, want 600", perm)
		}
		if left := tempLeftovers(t, dir); len(left) > 0 {
			t.Errorf("temporary files left behind: %v", left)
		}
	})

	t.Run("existing file keeps its mode", func(t *testing.T) {
		for _, mode := range []os.FileMode{0o600, 0o640} {
			t.Run(fmt.Sprintf("mode %o", mode), func(t *testing.T) {
				dir := t.TempDir()
				path := filepath.Join(dir, "msg.hl7")
				if err := os.WriteFile(path, []byte("old"), mode); err != nil {
					t.Fatal(err)
				}
				if err := writeFileAtomic(path, data); err != nil {
					t.Fatalf("writeFileAtomic: %v", err)
				}
				if got := readFile(t, path); !bytes.Equal(got, data) {
					t.Errorf("content = %q, want %q", got, data)
				}
				fi, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				if perm := fi.Mode().Perm(); perm != mode {
					t.Errorf("mode %o, want %o", perm, mode)
				}
				if left := tempLeftovers(t, dir); len(left) > 0 {
					t.Errorf("temporary files left behind: %v", left)
				}
			})
		}
	})

	t.Run("symbolic link is kept and its target is replaced", func(t *testing.T) {
		dirA := t.TempDir()
		dirB := t.TempDir()
		realFile := filepath.Join(dirB, "real.hl7")
		if err := os.WriteFile(realFile, []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(dirA, "link.hl7")
		if err := os.Symlink(realFile, link); err != nil {
			t.Fatal(err)
		}
		if err := writeFileAtomic(link, data); err != nil {
			t.Fatalf("writeFileAtomic: %v", err)
		}
		if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Errorf("the path is no longer a symbolic link: %v %v", fi, err)
		}
		if got := readFile(t, realFile); !bytes.Equal(got, data) {
			t.Errorf("target content = %q, want %q", got, data)
		}
		for _, dir := range []string{dirA, dirB} {
			if left := tempLeftovers(t, dir); len(left) > 0 {
				t.Errorf("temporary files left in %s: %v", dir, left)
			}
		}
	})

	t.Run("dangling link is an error and creates nothing", func(t *testing.T) {
		dir := t.TempDir()
		missing := filepath.Join(dir, "missing.hl7")
		link := filepath.Join(dir, "link.hl7")
		if err := os.Symlink(missing, link); err != nil {
			t.Fatal(err)
		}
		err := writeFileAtomic(link, data)
		if err == nil {
			t.Fatal("no error for a dangling link")
		}
		if !strings.Contains(err.Error(), link) {
			t.Errorf("error %q does not name the path as given %q", err, link)
		}
		if strings.Contains(err.Error(), missing) {
			t.Errorf("error %q exposes the resolved target %q", err, missing)
		}
		if _, serr := os.Stat(missing); !os.IsNotExist(serr) {
			t.Errorf("the missing target was created: %v", serr)
		}
		if left := tempLeftovers(t, dir); len(left) > 0 {
			t.Errorf("temporary files left behind: %v", left)
		}
	})

	t.Run("read-only file is an error and stays unchanged", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores file modes")
		}
		dir := t.TempDir()
		path := filepath.Join(dir, "ro.hl7")
		old := []byte("old")
		if err := os.WriteFile(path, old, 0o400); err != nil {
			t.Fatal(err)
		}
		err := writeFileAtomic(path, data)
		if err == nil {
			t.Fatal("no error for a read-only file")
		}
		if !strings.Contains(err.Error(), path) {
			t.Errorf("error %q does not name the path %q", err, path)
		}
		var re *replaceError
		if errors.As(err, &re) {
			t.Error("a read-only target must stay a plain error, not a replaceError")
		}
		if got := readFile(t, path); !bytes.Equal(got, old) {
			t.Errorf("content = %q, want the unchanged %q", got, old)
		}
		if left := tempLeftovers(t, dir); len(left) > 0 {
			t.Errorf("temporary files left behind: %v", left)
		}
	})

	t.Run("read-only file through a symlink names the link, not the resolved file", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores file modes")
		}
		dir := t.TempDir()
		realFile := filepath.Join(dir, "real.hl7")
		old := []byte("old")
		if err := os.WriteFile(realFile, old, 0o400); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(dir, "link.hl7")
		if err := os.Symlink(realFile, link); err != nil {
			t.Fatal(err)
		}
		err := writeFileAtomic(link, data)
		if err == nil {
			t.Fatal("no error for a read-only target")
		}
		if !strings.Contains(err.Error(), link) {
			t.Errorf("error %q does not name the path as given %q", err, link)
		}
		// The step-3 open fails on the resolved target: without innerErr the
		// error text would expose it.
		if strings.Contains(err.Error(), realFile) {
			t.Errorf("error %q exposes the resolved path %q", err, realFile)
		}
		if strings.Contains(err.Error(), ".svnfld-") {
			t.Errorf("error %q exposes the temporary file name", err)
		}
		var re *replaceError
		if errors.As(err, &re) {
			t.Error("a read-only target must stay a plain error, not a replaceError")
		}
		if got := readFile(t, realFile); !bytes.Equal(got, old) {
			t.Errorf("target content = %q, want the unchanged %q", got, old)
		}
		if left := tempLeftovers(t, dir); len(left) > 0 {
			t.Errorf("temporary files left behind: %v", left)
		}
	})

	t.Run("read-only directory cannot hold the temporary file", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores file modes")
		}
		dir := t.TempDir()
		path := filepath.Join(dir, "msg.hl7")
		old := []byte("old")
		if err := os.WriteFile(path, old, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		err := writeFileAtomic(path, data)
		if err == nil {
			t.Fatal("no error with a read-only directory")
		}
		var re *replaceError
		if !errors.As(err, &re) {
			t.Errorf("error %v is not a replaceError", err)
		}
		if !strings.Contains(err.Error(), path) {
			t.Errorf("error %q does not name the path %q", err, path)
		}
		// os.CreateTemp's error carries the name it tried: without innerErr
		// the error text would expose it.
		if strings.Contains(err.Error(), ".svnfld-") {
			t.Errorf("error %q exposes the temporary file name", err)
		}
		if got := readFile(t, path); !bytes.Equal(got, old) {
			t.Errorf("content = %q, want the unchanged %q", got, old)
		}
		if left := tempLeftovers(t, dir); len(left) > 0 {
			t.Errorf("temporary files left behind: %v", left)
		}
	})
}

func TestWriteFileAtomicHookFailures(t *testing.T) {
	data := []byte("MSH|^~\\&|x\rPID|1||123\r")
	old := []byte("old content")
	fail := errors.New("injected failure")

	setup := func(t *testing.T) (dir, path string) {
		t.Helper()
		dir = t.TempDir()
		path = filepath.Join(dir, "msg.hl7")
		if err := os.WriteFile(path, old, 0o644); err != nil {
			t.Fatal(err)
		}
		return dir, path
	}

	check := func(t *testing.T, dir, path string, err error) {
		t.Helper()
		var re *replaceError
		if !errors.As(err, &re) {
			t.Fatalf("error %v is not a replaceError", err)
		}
		if !strings.Contains(err.Error(), path) {
			t.Errorf("error %q does not name the path as given %q", err, path)
		}
		if strings.Contains(err.Error(), ".svnfld-") {
			t.Errorf("error %q exposes the temporary file name", err)
		}
		if got := readFile(t, path); !bytes.Equal(got, old) {
			t.Errorf("content = %q, want the unchanged %q", got, old)
		}
		if left := tempLeftovers(t, dir); len(left) > 0 {
			t.Errorf("temporary files left behind: %v", left)
		}
	}

	// assertClosed checks that a failing hook's file was closed by the
	// cleanup: f.Stat() must fail with os.ErrClosed afterwards.
	assertClosed := func(t *testing.T, f *os.File, what string) {
		t.Helper()
		if f == nil {
			t.Fatal("the hook did not run")
		}
		if _, err := f.Stat(); err == nil {
			t.Errorf("the temporary file was not closed after the failed %s", what)
		} else if !errors.Is(err, os.ErrClosed) {
			t.Errorf("f.Stat() after the failed %s: %v, want os.ErrClosed", what, err)
		}
	}

	t.Run("write fails partway", func(t *testing.T) {
		dir, path := setup(t)
		var tmpFile *os.File
		swapHook(t, &writeHook, func(f *os.File, d []byte) error {
			tmpFile = f
			if _, err := f.Write(d[:len(d)/2]); err != nil {
				return err
			}
			// The injected failure carries the temp file's path, so the
			// error-text assertions can fail if innerErr is removed.
			return &os.PathError{Op: "write", Path: f.Name(), Err: fail}
		})
		err := writeFileAtomic(path, data)
		check(t, dir, path, err)
		assertClosed(t, tmpFile, "write")
	})

	t.Run("sync fails", func(t *testing.T) {
		dir, path := setup(t)
		var tmpFile *os.File
		swapHook(t, &syncHook, func(f *os.File) error {
			tmpFile = f
			return &os.PathError{Op: "sync", Path: f.Name(), Err: fail}
		})
		err := writeFileAtomic(path, data)
		check(t, dir, path, err)
		assertClosed(t, tmpFile, "sync")
	})

	t.Run("rename fails", func(t *testing.T) {
		dir, path := setup(t)
		swapHook(t, &renameHook, func(oldpath, newpath string) error {
			// LinkError carries both paths: without innerErr the error text
			// would expose the temporary file name.
			return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: fail}
		})
		check(t, dir, path, writeFileAtomic(path, data))
	})

	t.Run("setting the owner or group fails", func(t *testing.T) {
		dir, path := setup(t)
		var tmpFile *os.File
		swapHook(t, &chownHook, func(f *os.File, _ os.FileInfo) error {
			tmpFile = f
			return &os.PathError{Op: "chown", Path: f.Name(), Err: fail}
		})
		err := writeFileAtomic(path, data)
		check(t, dir, path, err)
		assertClosed(t, tmpFile, "chown")
	})

	t.Run("rename fails through a symlink and names the link", func(t *testing.T) {
		dirA := t.TempDir()
		dirB := t.TempDir()
		realFile := filepath.Join(dirB, "real.hl7")
		if err := os.WriteFile(realFile, old, 0o644); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(dirA, "link.hl7")
		if err := os.Symlink(realFile, link); err != nil {
			t.Fatal(err)
		}
		swapHook(t, &renameHook, func(oldpath, newpath string) error {
			// newpath is the resolved target: without innerErr the error text
			// would expose it.
			return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: fail}
		})
		err := writeFileAtomic(link, data)
		if err == nil {
			t.Fatal("no error with an injected rename failure")
		}
		if !strings.Contains(err.Error(), link) {
			t.Errorf("error %q does not name the path as given %q", err, link)
		}
		if strings.Contains(err.Error(), realFile) {
			t.Errorf("error %q exposes the resolved path %q", err, realFile)
		}
		if strings.Contains(err.Error(), ".svnfld-") {
			t.Errorf("error %q exposes the temporary file name", err)
		}
		if got := readFile(t, realFile); !bytes.Equal(got, old) {
			t.Errorf("target content = %q, want the unchanged %q", got, old)
		}
		for _, dir := range []string{dirA, dirB} {
			if left := tempLeftovers(t, dir); len(left) > 0 {
				t.Errorf("temporary files left in %s: %v", dir, left)
			}
		}
	})
}
