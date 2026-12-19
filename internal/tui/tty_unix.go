//go:build !windows

package tui

import "os"

// openTTY opens the controlling terminal for reading keys.
func openTTY() (*os.File, error) {
	return os.OpenFile("/dev/tty", os.O_RDWR, 0)
}
