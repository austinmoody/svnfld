package mllp

import (
	"crypto/tls"
	"net"
)

// tlsServer wraps a raw connection as a TLS server side.
func tlsServer(conn net.Conn, cfg *tls.Config) *tls.Conn { return tls.Server(conn, cfg) }
