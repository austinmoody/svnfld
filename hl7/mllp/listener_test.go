package mllp

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/austinmoody/svnfld/hl7"
)

// syncBuffer is a bytes.Buffer safe to read while listener goroutines write.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// ackHandler is the canonical handler: AA everything.
func ackHandler(msg *hl7.Message) *hl7.Message {
	return hl7.Parse(BuildACK(msg, AA, ""))
}

// startListener binds :0, serves in the background, and returns it with its
// Serve error channel.
func startListener(t *testing.T, tc TLSConfig, h Handler, configure ...func(*Listener)) (*Listener, chan error) {
	t.Helper()
	l, err := Listen(context.Background(), "127.0.0.1:0", tc, h)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range configure {
		c(l)
	}
	served := make(chan error, 1)
	go func() { served <- l.Serve() }()
	t.Cleanup(func() { _ = l.Close() })
	return l, served
}

func msgWithID(id string) []byte {
	return []byte("MSH|^~\\&|A|B|C|D|20240101||ADT^A01|" + id + "|P|2.5.1\rPID|1\r")
}

func TestListenerInOrder(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	l, _ := startListener(t, TLSConfig{}, func(m *hl7.Message) *hl7.Message {
		mu.Lock()
		seen = append(seen, value(m, "MSH-10"))
		mu.Unlock()
		return ackHandler(m)
	})
	conn := mustDial(t, Client{Addr: l.Addr().String(), Timeout: 2 * time.Second})
	for _, id := range []string{"A", "B", "C"} {
		ack, err := conn.Send(context.Background(), msgWithID(id))
		if err != nil {
			t.Fatal(err)
		}
		if Classify(ack).ControlID != id {
			t.Errorf("reply for %s had MSA-2 %q", id, Classify(ack).ControlID)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(seen, "") != "ABC" {
		t.Errorf("handler order %v", seen)
	}
}

func TestListenerConcurrentConnections(t *testing.T) {
	l, _ := startListener(t, TLSConfig{}, ackHandler)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, id := range []string{"X", "Y"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ack, err := Send(context.Background(), Client{Addr: l.Addr().String(), Timeout: 2 * time.Second}, msgWithID(id))
			if err != nil {
				errs <- err
				return
			}
			if Classify(ack).ControlID != id {
				errs <- errors.New("wrong reply for " + id)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestListenerNilReplyWritesNothing(t *testing.T) {
	l, _ := startListener(t, TLSConfig{}, func(*hl7.Message) *hl7.Message { return nil })
	conn := mustDial(t, Client{Addr: l.Addr().String(), Timeout: 200 * time.Millisecond})
	_, err := conn.Send(context.Background(), msgWithID("Q"))
	if !errors.Is(err, ErrTimeout) {
		t.Errorf("err = %v, want ErrTimeout (nothing should be written)", err)
	}
}

func TestListenerMalformedFrameIsolated(t *testing.T) {
	var calls atomic.Int32
	var log syncBuffer
	l, _ := startListener(t, TLSConfig{}, func(m *hl7.Message) *hl7.Message {
		calls.Add(1)
		return ackHandler(m)
	}, func(l *Listener) { l.ErrorLog = &log })

	// Bad peer: no 0x0B at all, then close — or a truncated frame.
	for _, bad := range [][]byte{[]byte("no framing here"), {0x0b, 'M', 'S', 'H'}} {
		raw, err := net.Dial("tcp", l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		_, _ = raw.Write(bad)
		_ = raw.Close()
	}
	// Good peer still served.
	ack, err := Send(context.Background(), Client{Addr: l.Addr().String(), Timeout: 2 * time.Second}, msgWithID("G"))
	if err != nil || Classify(ack).ControlID != "G" {
		t.Fatalf("good peer failed: %v", err)
	}
	if calls.Load() != 1 {
		t.Errorf("handler called %d times, want 1", calls.Load())
	}
	// The truncated-frame goroutine logs asynchronously; wait for it.
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(log.String(), "inside a frame") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(log.String(), "inside a frame") {
		t.Errorf("truncated frame not logged: %q", log.String())
	}
}

func TestListenerPathologicalContent(t *testing.T) {
	var got []*hl7.Message
	var mu sync.Mutex
	l, _ := startListener(t, TLSConfig{}, func(m *hl7.Message) *hl7.Message {
		mu.Lock()
		got = append(got, m)
		mu.Unlock()
		return ackHandler(m)
	})
	conn := mustDial(t, Client{Addr: l.Addr().String(), Timeout: 2 * time.Second})
	for _, payload := range [][]byte{nil, []byte("PID|1||123\r"), {0x00, 0xff}} {
		ack, err := conn.Send(context.Background(), payload)
		if err != nil {
			t.Fatalf("send %q: %v", payload, err)
		}
		if Classify(ack).Class != Accepted {
			t.Errorf("payload %q not acknowledged: %+v", payload, Classify(ack))
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 3 || len(got[0].Diagnostics) == 0 || len(got[1].Diagnostics) == 0 {
		t.Errorf("handler should have seen 3 messages with diagnostics on the empty and headerless ones")
	}
}

func TestListenerHandlerPanicContained(t *testing.T) {
	var log syncBuffer
	var n atomic.Int32
	l, _ := startListener(t, TLSConfig{}, func(m *hl7.Message) *hl7.Message {
		if n.Add(1) == 1 {
			panic("boom")
		}
		return ackHandler(m)
	}, func(l *Listener) { l.ErrorLog = &log })
	c1 := mustDial(t, Client{Addr: l.Addr().String(), Timeout: 200 * time.Millisecond})
	if _, err := c1.Send(context.Background(), msgWithID("P")); !errors.Is(err, ErrTimeout) {
		t.Errorf("panicking handler should write nothing; err = %v", err)
	}
	ack, err := Send(context.Background(), Client{Addr: l.Addr().String(), Timeout: 2 * time.Second}, msgWithID("R"))
	if err != nil || Classify(ack).ControlID != "R" {
		t.Fatalf("listener did not survive the panic: %v", err)
	}
	if !strings.Contains(log.String(), "panic") {
		t.Errorf("panic not logged: %q", log.String())
	}
}

func TestListenerCloseUnblocksServe(t *testing.T) {
	l, served := startListener(t, TLSConfig{}, ackHandler)
	// Hold a connection open so Close has something to tear down.
	conn := mustDial(t, Client{Addr: l.Addr().String(), Timeout: time.Second})
	_ = conn
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("Serve returned %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Serve did not return within 1s of Close")
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Errorf("port not released: %v", err)
	} else {
		_ = ln.Close()
	}
	if err := l.Close(); err != nil {
		t.Errorf("second Close should be a no-op, got %v", err)
	}
}

// TestListenerCloseDuringAccept hammers the window between Accept and
// registration: connections that slip through must be closed, and Serve
// must still return.
func TestListenerCloseDuringAccept(t *testing.T) {
	for i := 0; i < 20; i++ {
		l, served := startListener(t, TLSConfig{}, ackHandler)
		addr := l.Addr().String()
		stop := make(chan struct{})
		var wg sync.WaitGroup
		for j := 0; j < 4; j++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					select {
					case <-stop:
						return
					default:
					}
					c, err := net.Dial("tcp", addr)
					if err != nil {
						return
					}
					// Idle: never send, so an untracked conn would block
					// serveConn forever.
					_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
					_, _ = c.Read(make([]byte, 1))
					_ = c.Close()
				}
			}()
		}
		time.Sleep(time.Millisecond)
		_ = l.Close()
		select {
		case err := <-served:
			if err != nil {
				t.Errorf("Serve returned %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("Serve hung after Close with connections racing Accept")
		}
		close(stop)
		wg.Wait()
	}
}

func TestListenerContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	l, err := Listen(ctx, "127.0.0.1:0", TLSConfig{}, ackHandler)
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- l.Serve() }()
	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("Serve returned %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Serve did not return within 1s of cancel")
	}
}

func TestListenerReadTimeout(t *testing.T) {
	l, _ := startListener(t, TLSConfig{}, ackHandler, func(l *Listener) { l.ReadTimeout = 100 * time.Millisecond })
	raw, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	buf := make([]byte, 1)
	_ = raw.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := raw.Read(buf); err == nil {
		t.Error("expected the idle connection to be closed by the listener")
	}
}

func TestListenerBindFailure(t *testing.T) {
	l, _ := startListener(t, TLSConfig{}, ackHandler)
	_, err := Listen(context.Background(), l.Addr().String(), TLSConfig{}, ackHandler)
	if err == nil {
		t.Fatal("second bind should fail")
	}
	if _, err := Listen(context.Background(), "127.0.0.1:0", TLSConfig{Enabled: true}, ackHandler); !errors.Is(err, errTLS) {
		t.Errorf("TLS without cert should be a config error, got %v", err)
	}
}

func TestListenerTLS(t *testing.T) {
	ca := newTestCA(t)
	srv := ca.issue(t, "server", true)
	cli := ca.issue(t, "client", false)

	t.Run("round trip", func(t *testing.T) {
		l, _ := startListener(t, TLSConfig{Enabled: true, CertFile: srv.Cert, KeyFile: srv.Key}, ackHandler)
		ack, err := Send(context.Background(), Client{Addr: l.Addr().String(), TLS: TLSConfig{Enabled: true, CAFile: srv.CA}, Timeout: 2 * time.Second}, msgWithID("T"))
		if err != nil || Classify(ack).ControlID != "T" {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("client cert required", func(t *testing.T) {
		var calls atomic.Int32
		l, _ := startListener(t, TLSConfig{Enabled: true, CertFile: srv.Cert, KeyFile: srv.Key, CAFile: srv.CA}, func(m *hl7.Message) *hl7.Message {
			calls.Add(1)
			return ackHandler(m)
		})
		_, err := Send(context.Background(), Client{Addr: l.Addr().String(), TLS: TLSConfig{Enabled: true, CAFile: srv.CA}, Timeout: 2 * time.Second}, msgWithID("NC"))
		if err == nil {
			t.Fatal("expected handshake failure without a client certificate")
		}
		if calls.Load() != 0 {
			t.Error("handler ran without a client certificate")
		}
		ack, err := Send(context.Background(), Client{Addr: l.Addr().String(), TLS: TLSConfig{Enabled: true, CAFile: srv.CA, CertFile: cli.Cert, KeyFile: cli.Key}, Timeout: 2 * time.Second}, msgWithID("WC"))
		if err != nil || Classify(ack).ControlID != "WC" {
			t.Fatalf("with client cert: err=%v", err)
		}
	})
}

// TestListenerACKIsExactlyOneFrame sends the control ID from the spec's
// first scenario — escaped 0x1C, CR, and 0x0B in MSH-10 — and reads the
// connection directly (Conn.Send reads only one frame) until a deadline,
// asserting the listener wrote exactly one reply frame.
func TestListenerACKIsExactlyOneFrame(t *testing.T) {
	l, _ := startListener(t, TLSConfig{}, ackHandler)
	raw, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	id := `X\X1C\\X0D\\X0B\MSH\X0D\ZZZ`
	if _, err := raw.Write(Frame(msgWithID(id))); err != nil {
		t.Fatal(err)
	}
	_ = raw.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, raw) // read until the deadline
	rd := NewReader(bytes.NewReader(buf.Bytes()))
	var frames [][]byte
	for {
		frame, err := rd.ReadMessage()
		if err != nil {
			break
		}
		frames = append(frames, bytes.Clone(frame))
	}
	if len(frames) != 1 {
		t.Fatalf("listener replied with %d frames, want exactly 1: %q", len(frames), buf.Bytes())
	}
	ack := hl7.Parse(frames[0])
	if len(ack.Segments) != 2 {
		t.Errorf("ACK has %d segments, want 2: %q", len(ack.Segments), frames[0])
	}
	if got, want := value(ack, "MSA-2"), "X\x1c\r\x0bMSH\rZZZ"; got != want {
		t.Errorf("MSA-2 = %q, want the received control ID %q", got, want)
	}
}

// TestLibraryRoundTrip is the whole library end to end over every fixture.
func TestLibraryRoundTrip(t *testing.T) {
	l, _ := startListener(t, TLSConfig{}, ackHandler)
	conn := mustDial(t, Client{Addr: l.Addr().String(), Timeout: 2 * time.Second})
	for _, name := range []string{"adt_a01.hl7", "oru_r01_v24.hl7", "vxu_v04.hl7", "oru_r01.hl7", "rsp_k11.hl7", "mdm_t02.hl7", "crlf_endings.hl7", "nonstandard_delims.hl7", "truncated.hl7", "batch.hl7"} {
		src := corpus(t, name)
		ack, err := conn.Send(context.Background(), src)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		r := Classify(ack)
		if r.Class != Accepted || r.ControlID != value(hl7.Parse(src), "MSH-10") {
			t.Errorf("%s: %+v", name, r)
		}
	}
}
