//go:build !windows

package tui

import (
	"os"
	"syscall"
)

// chownLike gives f the owner and group of fi when they differ. If they
// cannot be set, the save fails and the target is left unchanged.
func chownLike(f *os.File, fi os.FileInfo) error {
	want, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	var have syscall.Stat_t
	if err := syscall.Fstat(int(f.Fd()), &have); err != nil {
		return err
	}
	if have.Uid == want.Uid && have.Gid == want.Gid {
		return nil
	}
	return f.Chown(int(want.Uid), int(want.Gid))
}
