package mllp

import (
	"crypto/tls"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestTLSConfigBuild(t *testing.T) {
	ca := newTestCA(t)
	srv := ca.issue(t, "server", true)
	bogus := filepath.Join(t.TempDir(), "bogus.pem")
	_ = os.WriteFile(bogus, []byte("not pem"), 0o600)

	tests := []struct {
		name    string
		cfg     TLSConfig
		server  bool
		wantNil bool
		wantErr bool
		check   func(t *testing.T, c *tls.Config)
	}{
		{name: "disabled", cfg: TLSConfig{}, wantNil: true},
		{name: "cert without key", cfg: TLSConfig{Enabled: true, CertFile: srv.Cert}, wantErr: true},
		{name: "key without cert", cfg: TLSConfig{Enabled: true, KeyFile: srv.Key}, wantErr: true},
		{name: "unreadable cert", cfg: TLSConfig{Enabled: true, CertFile: "/nonexistent.pem", KeyFile: srv.Key}, wantErr: true},
		{name: "unreadable ca", cfg: TLSConfig{Enabled: true, CAFile: "/nonexistent.pem"}, wantErr: true},
		{name: "ca with no certs", cfg: TLSConfig{Enabled: true, CAFile: bogus}, wantErr: true},
		{name: "server without cert", cfg: TLSConfig{Enabled: true}, server: true, wantErr: true},
		{name: "client system roots", cfg: TLSConfig{Enabled: true}, check: func(t *testing.T, c *tls.Config) {
			if c.RootCAs != nil || c.InsecureSkipVerify || len(c.Certificates) != 0 || c.MinVersion != tls.VersionTLS12 {
				t.Errorf("unexpected config %+v", c)
			}
		}},
		{name: "client with ca and cert", cfg: TLSConfig{Enabled: true, CAFile: srv.CA, CertFile: srv.Cert, KeyFile: srv.Key}, check: func(t *testing.T, c *tls.Config) {
			if c.RootCAs == nil || len(c.Certificates) != 1 {
				t.Errorf("roots or certificates missing: %+v", c)
			}
		}},
		{name: "client insecure", cfg: TLSConfig{Enabled: true, Insecure: true}, check: func(t *testing.T, c *tls.Config) {
			if !c.InsecureSkipVerify {
				t.Error("InsecureSkipVerify not set")
			}
		}},
		{name: "server plain", cfg: TLSConfig{Enabled: true, CertFile: srv.Cert, KeyFile: srv.Key}, server: true, check: func(t *testing.T, c *tls.Config) {
			if c.ClientAuth != tls.NoClientCert || c.ClientCAs != nil || len(c.Certificates) != 1 {
				t.Errorf("unexpected server config %+v", c)
			}
		}},
		{name: "server requires client cert", cfg: TLSConfig{Enabled: true, CertFile: srv.Cert, KeyFile: srv.Key, CAFile: srv.CA}, server: true, check: func(t *testing.T, c *tls.Config) {
			if c.ClientAuth != tls.RequireAndVerifyClientCert || c.ClientCAs == nil {
				t.Errorf("client auth not required: %+v", c)
			}
		}},
		{name: "server ignores insecure", cfg: TLSConfig{Enabled: true, CertFile: srv.Cert, KeyFile: srv.Key, Insecure: true}, server: true, check: func(t *testing.T, c *tls.Config) {
			if c.InsecureSkipVerify {
				t.Error("server should ignore Insecure")
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.cfg.build(tc.server)
			if tc.wantErr {
				if err == nil || !errors.Is(err, errTLS) {
					t.Fatalf("err = %v, want a tls config error", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantNil {
				if got != nil {
					t.Fatal("want nil config")
				}
				return
			}
			tc.check(t, got)
		})
	}
}

// TestTLSHandshakeLoopback proves the generated files load on both sides and
// complete a handshake.
func TestTLSHandshakeLoopback(t *testing.T) {
	ca := newTestCA(t)
	srv := ca.issue(t, "server", true)
	cli := ca.issue(t, "client", false)
	serverCfg, err := TLSConfig{Enabled: true, CertFile: srv.Cert, KeyFile: srv.Key, CAFile: srv.CA}.build(true)
	if err != nil {
		t.Fatal(err)
	}
	clientCfg, err := TLSConfig{Enabled: true, CAFile: cli.CA, CertFile: cli.Cert, KeyFile: cli.Key}.build(false)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", serverCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	done := make(chan error, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			done <- err
			return
		}
		defer func() { _ = c.Close() }()
		done <- c.(*tls.Conn).Handshake()
	}()
	host, _, _ := net.SplitHostPort(ln.Addr().String())
	clientCfg.ServerName = host
	c, err := tls.Dial("tcp", ln.Addr().String(), clientCfg)
	if err != nil {
		t.Fatalf("client handshake: %v", err)
	}
	_ = c.Close()
	if err := <-done; err != nil {
		t.Fatalf("server handshake: %v", err)
	}
}
