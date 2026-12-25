//go:build windows

package tui

import "os"

// chownLike is a no-op on Windows, which has no owner or group to keep.
func chownLike(f *os.File, fi os.FileInfo) error { return nil }
