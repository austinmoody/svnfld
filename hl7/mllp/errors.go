package mllp

import "errors"

var (
	// ErrNoACK means the peer closed the connection before sending any
	// framed reply.
	ErrNoACK = errors.New("mllp: connection closed before an acknowledgement arrived")
	// ErrTimeout means the send or its acknowledgement did not complete
	// within the client's timeout.
	ErrTimeout = errors.New("mllp: timed out waiting for acknowledgement")
	// ErrFrameTooLarge means a frame exceeded the reader's maximum size
	// before its end-of-block arrived; the stream is no longer usable.
	ErrFrameTooLarge = errors.New("mllp: frame exceeds maximum size")
)
