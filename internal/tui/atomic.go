package tui

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Hooks for the fallible steps of writeFileAtomic, so that a test can make
// each one fail. They are package-level variables; tests that swap them must
// not run in parallel.
var (
	writeHook = func(f *os.File, data []byte) error {
		// A write may succeed partway (for example at RLIMIT_FSIZE), so
		// loop until every byte is written or one write fails.
		for len(data) > 0 {
			n, err := f.Write(data)
			if err != nil {
				return err
			}
			if n <= 0 {
				return io.ErrShortWrite
			}
			data = data[n:]
		}
		return nil
	}
	syncHook   = func(f *os.File) error { return f.Sync() }
	renameHook = func(oldpath, newpath string) error { return os.Rename(oldpath, newpath) }
	chownHook  = chownLike
)

// replaceError marks a failure while building or moving the temporary file
// (steps 4 and 5 of writeFileAtomic). The viewer answers it by offering the
// save prompt again with the error as the notice; a failure to open the
// existing target (step 3) stays a plain error.
type replaceError struct {
	path string // the path as the user gave it
	op   string
	err  error
}

func (e *replaceError) Error() string { return e.path + ": " + e.op + ": " + e.err.Error() }
func (e *replaceError) Unwrap() error { return e.err }

// innerErr unwraps *os.PathError and *os.LinkError to their inner Err, so an
// error message never exposes the temporary file or the resolved path — the
// error names the path as the user gave it.
func innerErr(err error) error {
	for {
		switch e := err.(type) {
		case *os.PathError:
			err = e.Err
		case *os.LinkError:
			err = e.Err
		default:
			return err
		}
	}
}

// writeFileAtomic replaces the file at path with data whole: afterwards the
// target holds either its previous bytes or all of data, never a mix, also
// when the write fails partway or the process stops. A path that names an
// existing non-regular file (a pipe, a device) is written directly. A
// symbolic link is kept and the file it points to is replaced. An existing
// file keeps its owner, group, and permission bits; a file that does not
// exist is created with mode 0600. Every error names path as given.
func writeFileAtomic(path string, data []byte) error {
	// 1. An existing non-regular file is written directly. This check comes
	// first, because a path such as /dev/fd/3 can look like a broken link
	// when it is resolved.
	if fi, err := os.Stat(path); err == nil {
		if !fi.Mode().IsRegular() {
			if werr := os.WriteFile(path, data, 0o600); werr != nil {
				return fmt.Errorf("%s: %w", path, innerErr(werr))
			}
			return nil
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("%s: %w", path, innerErr(err))
	}
	// 2. Resolve symbolic links, so the replacement lands on the file the
	// link points to and the temporary file sits on the same file system.
	target := path
	if lfi, err := os.Lstat(path); err == nil {
		if lfi.Mode()&os.ModeSymlink != 0 {
			resolved, rerr := filepath.EvalSymlinks(path)
			if rerr != nil {
				return fmt.Errorf("%s: %w", path, innerErr(rerr)) // a link whose target does not exist
			}
			target = resolved
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("%s: %w", path, innerErr(err))
	}
	// 3. A rename needs only a writable directory, so prove the target
	// itself is writable before building the replacement; a read-only file
	// stays a plain error and is never replaced.
	var tfi os.FileInfo
	switch fi, err := os.Stat(target); {
	case err == nil:
		tfi = fi
		f, oerr := os.OpenFile(target, os.O_WRONLY, 0)
		if oerr != nil {
			return fmt.Errorf("%s: %w", path, innerErr(oerr))
		}
		_ = f.Close()
	case os.IsNotExist(err):
		// A new file: nothing to check.
	default:
		return fmt.Errorf("%s: %w", path, innerErr(err))
	}
	// 4. Build the replacement in a temporary file next to the target.
	tmp, err := os.CreateTemp(filepath.Dir(target), ".svnfld-*")
	if err != nil {
		return &replaceError{path, "create temporary file", innerErr(err)}
	}
	renamed := false
	defer func() {
		if !renamed {
			// Close before removing: the descriptor must not leak, and
			// Windows refuses to remove an open file.
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if err := writeHook(tmp, data); err != nil {
		return &replaceError{path, "write", innerErr(err)}
	}
	if tfi != nil {
		// Owner and group come before the mode, so a different group never
		// gains access through it.
		if err := chownHook(tmp, tfi); err != nil {
			return &replaceError{path, "set owner or group", innerErr(err)}
		}
		if err := tmp.Chmod(tfi.Mode().Perm()); err != nil {
			return &replaceError{path, "set permissions", innerErr(err)}
		}
	}
	// A new file needs no mode step: os.CreateTemp already made it 0600.
	if err := syncHook(tmp); err != nil {
		return &replaceError{path, "sync", innerErr(err)}
	}
	if err := tmp.Close(); err != nil {
		return &replaceError{path, "close", innerErr(err)}
	}
	// 5. Rename it over the target.
	if err := renameHook(tmp.Name(), target); err != nil {
		return &replaceError{path, "rename", innerErr(err)}
	}
	renamed = true
	return nil
}
