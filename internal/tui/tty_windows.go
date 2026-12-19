//go:build windows

package tui

import "os"

// openTTY opens the console input for reading keys.
func openTTY() (*os.File, error) {
	return os.OpenFile("CONIN$", os.O_RDWR, 0)
}
