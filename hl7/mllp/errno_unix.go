//go:build unix

package mllp

import (
	"errors"
	"syscall"
)

// resourceShort reports whether err is ENOBUFS or ENOMEM. Go does not
// classify these as temporary on Unix, but they mean memory or buffer space
// is short for a while, so an accept error carrying them is retried.
func resourceShort(err error) bool {
	return errors.Is(err, syscall.ENOBUFS) || errors.Is(err, syscall.ENOMEM)
}
