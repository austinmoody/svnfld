//go:build !unix

package mllp

// resourceShort always returns false on platforms whose syscall package does
// not define ENOBUFS/ENOMEM (Plan 9, JavaScript/WASM, ...). The Temporary()
// interface check in temporaryAcceptErr still covers what those platforms
// report.
func resourceShort(error) bool { return false }
