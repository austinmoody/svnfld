package mllp

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/austinmoody/svnfld/hl7"
)

// stub is a raw TCP peer whose behaviour per connection is scripted.
type stub struct {
	ln       net.Listener
	mu       sync.Mutex
	received [][]byte
}

// stubBehaviour handles one accepted connection.
type stubBehaviour func(s *stub, conn net.Conn)

func newStub(t *testing.T, b stubBehaviour) *stub {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &stub{ln: ln}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				b(s, conn)
			}()
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	return s
}

func (s *stub) addr() string { return s.ln.Addr().String() }

func (s *stub) record(m []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.received = append(s.received, m)
}

func (s *stub) got() [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]byte(nil), s.received...)
}

// ackEach reads frames and replies AA to each until the peer closes.
func ackEach(s *stub, conn net.Conn) {
	rd := NewReader(conn)
	for {
		m, err := rd.ReadMessage()
		if err != nil {
			return
		}
		s.record(m)
		_, _ = conn.Write(Frame(BuildACK(hl7.Parse(m), AA, "")))
	}
}

// readThenClose reads one frame and closes without replying.
func readThenClose(s *stub, conn net.Conn) {
	m, _ := NewReader(conn).ReadMessage()
	s.record(m)
}

// readThenHang reads one frame and never replies.
func readThenHang(s *stub, conn net.Conn) {
	m, _ := NewReader(conn).ReadMessage()
	s.record(m)
	_, _ = io.ReadAll(conn) // block until the client goes away
}

// replyGarbage reads one frame and replies with framed non-HL7 bytes.
func replyGarbage(s *stub, conn net.Conn) {
	m, _ := NewReader(conn).ReadMessage()
	s.record(m)
	_, _ = conn.Write(Frame([]byte{0x00, 0xff, 'x'}))
}

func mustDial(t *testing.T, c Client) *Conn {
	t.Helper()
	conn, err := Dial(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func TestClientRoundTrip(t *testing.T) {
	s := newStub(t, ackEach)
	want := corpus(t, "vxu_v04.hl7")
	conn := mustDial(t, Client{Addr: s.addr(), Timeout: 5 * time.Second})
	ack, err := conn.Send(context.Background(), want)
	if err != nil {
		t.Fatal(err)
	}
	if r := Classify(ack); r.Class != Accepted || r.ControlID != value(hl7.Parse(want), "MSH-10") {
		t.Errorf("ack = %+v", r)
	}
	got := s.got()
	if len(got) != 1 || !bytes.Equal(got[0], want) {
		t.Errorf("stub received %q", got)
	}
}

func TestClientSeveralOnOneConnection(t *testing.T) {
	s := newStub(t, ackEach)
	conn := mustDial(t, Client{Addr: s.addr(), Timeout: 5 * time.Second})
	ids := []string{"ONE", "TWO", "THREE"}
	for _, id := range ids {
		msg := []byte("MSH|^~\\&|A|B|C|D|20240101||ADT^A01|" + id + "|P|2.5.1\r")
		ack, err := conn.Send(context.Background(), msg)
		if err != nil {
			t.Fatal(err)
		}
		if r := Classify(ack); r.ControlID != id {
			t.Errorf("ack for %s carried MSA-2 %q", id, r.ControlID)
		}
	}
	if got := s.got(); len(got) != 3 {
		t.Errorf("stub received %d messages", len(got))
	}
}

func TestClientErrors(t *testing.T) {
	msg := []byte("MSH|^~\\&|A|B|C|D|20240101||ADT^A01|X|P|2.5.1\r")
	tests := []struct {
		name    string
		b       stubBehaviour
		timeout time.Duration
		wantErr error
	}{
		{"peer closes without reply", readThenClose, 5 * time.Second, ErrNoACK},
		{"peer never replies", readThenHang, 150 * time.Millisecond, ErrTimeout},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := newStub(t, tc.b)
			conn := mustDial(t, Client{Addr: s.addr(), Timeout: tc.timeout})
			start := time.Now()
			_, err := conn.Send(context.Background(), msg)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr == ErrTimeout && time.Since(start) > 2*time.Second {
				t.Error("timeout took too long")
			}
		})
	}
	t.Run("nothing listening", func(t *testing.T) {
		ln, _ := net.Listen("tcp", "127.0.0.1:0")
		addr := ln.Addr().String()
		_ = ln.Close()
		_, err := Dial(context.Background(), Client{Addr: addr, Timeout: time.Second})
		if err == nil {
			t.Fatal("expected a dial error")
		}
	})
	t.Run("connect timeout", func(t *testing.T) {
		// A TEST-NET-1 address is guaranteed unroutable; a SYN to it is
		// black-holed on most networks. If this network answers instantly
		// (unreachable), the case cannot be exercised here.
		_, err := Dial(context.Background(), Client{Addr: "192.0.2.1:2575", Timeout: 200 * time.Millisecond})
		if err == nil {
			t.Fatal("expected an error")
		}
		if !errors.Is(err, ErrTimeout) {
			var nerr net.Error
			if errors.As(err, &nerr) && !nerr.Timeout() {
				t.Skipf("network rejected the dial immediately rather than timing out: %v", err)
			}
			t.Fatalf("err = %v, want ErrTimeout", err)
		}
	})
	t.Run("context cancelled mid read", func(t *testing.T) {
		s := newStub(t, readThenHang)
		conn := mustDial(t, Client{Addr: s.addr(), Timeout: 10 * time.Second})
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(100 * time.Millisecond)
			cancel()
		}()
		start := time.Now()
		_, err := conn.Send(ctx, msg)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if time.Since(start) > 2*time.Second {
			t.Error("cancellation did not return promptly")
		}
	})
	t.Run("garbage reply is a message with diagnostics", func(t *testing.T) {
		s := newStub(t, replyGarbage)
		conn := mustDial(t, Client{Addr: s.addr(), Timeout: time.Second})
		ack, err := conn.Send(context.Background(), msg)
		if err != nil {
			t.Fatal(err)
		}
		if len(ack.Diagnostics) == 0 || Classify(ack).Class != Malformed {
			t.Errorf("garbage reply should carry diagnostics and be malformed: %+v", Classify(ack))
		}
	})
	t.Run("one shot Send", func(t *testing.T) {
		s := newStub(t, ackEach)
		ack, err := Send(context.Background(), Client{Addr: s.addr(), Timeout: time.Second}, msg)
		if err != nil || Classify(ack).Class != Accepted {
			t.Errorf("one-shot: err=%v class=%v", err, Classify(ack).Class)
		}
	})
}

// tlsStub is a stub that speaks TLS with the given server files; it counts
// application bytes read so tests can assert nothing was sent before a
// failed handshake.
func tlsStub(t *testing.T, srv certFiles, requireClient bool) (*stub, *int64) {
	t.Helper()
	cfg := TLSConfig{Enabled: true, CertFile: srv.Cert, KeyFile: srv.Key}
	if requireClient {
		cfg.CAFile = srv.CA
	}
	tcfg, err := cfg.build(true)
	if err != nil {
		t.Fatal(err)
	}
	var appBytes int64
	var mu sync.Mutex
	s := newStub(t, func(s *stub, conn net.Conn) {
		tc := tlsServer(conn, tcfg)
		if err := tc.Handshake(); err != nil {
			return
		}
		rd := NewReader(tc)
		for {
			m, err := rd.ReadMessage()
			if err != nil {
				return
			}
			mu.Lock()
			appBytes += int64(len(m))
			mu.Unlock()
			s.record(m)
			_, _ = tc.Write(Frame(BuildACK(hl7.Parse(m), AA, "")))
		}
	})
	return s, &appBytes
}

func TestClientTLS(t *testing.T) {
	ca := newTestCA(t)
	srv := ca.issue(t, "server", true)
	other := newTestCA(t).issue(t, "other-server", true)
	msg := corpus(t, "adt_a01.hl7")

	t.Run("private CA", func(t *testing.T) {
		s, _ := tlsStub(t, srv, false)
		ack, err := Send(context.Background(), Client{Addr: s.addr(), TLS: TLSConfig{Enabled: true, CAFile: srv.CA}, Timeout: 2 * time.Second}, msg)
		if err != nil || Classify(ack).Class != Accepted {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("untrusted server fails before sending", func(t *testing.T) {
		s, appBytes := tlsStub(t, other, false)
		_, err := Send(context.Background(), Client{Addr: s.addr(), TLS: TLSConfig{Enabled: true, CAFile: srv.CA}, Timeout: 2 * time.Second}, msg)
		if err == nil {
			t.Fatal("expected verification failure")
		}
		if *appBytes != 0 {
			t.Errorf("%d application bytes reached the server", *appBytes)
		}
	})
	t.Run("insecure skips verification", func(t *testing.T) {
		s, _ := tlsStub(t, other, false)
		ack, err := Send(context.Background(), Client{Addr: s.addr(), TLS: TLSConfig{Enabled: true, Insecure: true}, Timeout: 2 * time.Second}, msg)
		if err != nil || Classify(ack).Class != Accepted {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("client certificate presented", func(t *testing.T) {
		s, _ := tlsStub(t, srv, true)
		cli := ca.issue(t, "client", false)
		ack, err := Send(context.Background(), Client{Addr: s.addr(), TLS: TLSConfig{Enabled: true, CAFile: srv.CA, CertFile: cli.Cert, KeyFile: cli.Key}, Timeout: 2 * time.Second}, msg)
		if err != nil || Classify(ack).Class != Accepted {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("plain client to TLS server fails fast", func(t *testing.T) {
		s, _ := tlsStub(t, srv, false)
		start := time.Now()
		_, err := Send(context.Background(), Client{Addr: s.addr(), Timeout: 2 * time.Second}, msg)
		if err == nil {
			t.Fatal("expected an error")
		}
		if time.Since(start) >= 2*time.Second {
			t.Errorf("took the full timeout (%v): %v", time.Since(start), err)
		}
	})
}
