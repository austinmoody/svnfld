package mllp

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
)

// TLSConfig describes how to secure a connection. The zero value means plain
// TCP. Its fields map one to one onto the svnfld command-line flags.
type TLSConfig struct {
	// Enabled turns TLS on; every other field is ignored when it is false.
	Enabled bool
	// CAFile is a PEM bundle. A client verifies the server against it
	// instead of the system roots; a listener, when it is set, requires
	// and verifies a client certificate against it.
	CAFile string
	// CertFile and KeyFile are a PEM certificate and private key. Optional
	// for a client (presented when given), required for a listener.
	CertFile string
	KeyFile  string
	// Insecure makes a client skip server verification. It is an explicit
	// choice separate from every other field, and a listener ignores it.
	Insecure bool
}

// ErrTLSConfig marks a TLS configuration error — missing or unreadable
// files, a certificate without its key — as opposed to a handshake failure.
var ErrTLSConfig = errors.New("mllp: tls configuration")

// errTLS is the short alias used inside the package.
var errTLS = ErrTLSConfig

// Validate checks the configuration without opening anything: files must
// exist and parse, a certificate needs its key, and a listener needs a
// certificate. It returns an error wrapping [ErrTLSConfig], or nil. Dial
// and Listen perform the same check, so callers that want configuration
// errors reported before any connection is attempted call this first.
func (c TLSConfig) Validate(server bool) error {
	_, err := c.build(server)
	return err
}

// build turns the configuration into a *tls.Config for a client or server.
// It returns (nil, nil) when TLS is not enabled.
func (c TLSConfig) build(server bool) (*tls.Config, error) {
	if !c.Enabled {
		return nil, nil
	}
	if (c.CertFile == "") != (c.KeyFile == "") {
		return nil, fmt.Errorf("%w: certificate and key must be given together", errTLS)
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}

	if c.CertFile != "" {
		cert, err := tls.LoadX509KeyPair(c.CertFile, c.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("%w: loading certificate: %w", errTLS, err)
		}
		cfg.Certificates = []tls.Certificate{cert}
	} else if server {
		return nil, fmt.Errorf("%w: a listener needs a certificate and key", errTLS)
	}

	var pool *x509.CertPool
	if c.CAFile != "" {
		pem, err := os.ReadFile(c.CAFile)
		if err != nil {
			return nil, fmt.Errorf("%w: reading CA file: %w", errTLS, err)
		}
		pool = x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("%w: no certificates found in %s", errTLS, c.CAFile)
		}
	}

	if server {
		if pool != nil {
			cfg.ClientCAs = pool
			cfg.ClientAuth = tls.RequireAndVerifyClientCert
		}
		return cfg, nil
	}
	cfg.RootCAs = pool // nil means the system roots
	cfg.InsecureSkipVerify = c.Insecure
	return cfg, nil
}
