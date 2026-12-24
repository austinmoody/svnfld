package mllp

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/austinmoody/svnfld/hl7"
)

// scriptedListener is a net.Listener whose Accept returns scripted steps in
// order, then blocks until Close.
type scriptedListener struct {
	addr   net.Addr
	mu     sync.Mutex
	script []acceptStep
	done   chan struct{}
	closed bool
}

type acceptStep struct {
	conn net.Conn
	err  error
}

func newScriptedListener() *scriptedListener {
	return &scriptedListener{
		addr: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 12345},
		done: make(chan struct{}),
	}
}

func (s *scriptedListener) Accept() (net.Conn, error) {
	s.mu.Lock()
	if len(s.script) > 0 {
		step := s.script[0]
		s.script = s.script[1:]
		s.mu.Unlock()
		return step.conn, step.err
	}
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return nil, net.ErrClosed
	}
	<-s.done
	return nil, net.ErrClosed
}

func (s *scriptedListener) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()
	close(s.done)
	return nil
}

func (s *scriptedListener) Addr() net.Addr { return s.addr }

// tempAcceptError is an accept error that reports itself as temporary.
type tempAcceptError struct{ msg string }

func (e *tempAcceptError) Error() string   { return e.msg }
func (e *tempAcceptError) Temporary() bool { return true }

// listenWith builds a Listener over an arbitrary net.Listener, for tests that
// script accept results.
func listenWith(t *testing.T, ln net.Listener, h Handler) *Listener {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	l := &Listener{handler: h, ln: ln, ctx: ctx, cancel: cancel, conns: make(map[net.Conn]struct{})}
	go func() {
		<-ctx.Done()
		_ = l.Close()
	}()
	t.Cleanup(func() { _ = l.Close() })
	return l
}

// TestServeRetriesTemporaryAcceptErrors scripts temporary accept errors
// followed by a successful accept. Serve must not return while retrying; it
// must log the start and end of the failure period.
func TestServeRetriesTemporaryAcceptErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "temporary method", err: &tempAcceptError{"too many open files"}},
		{name: "ENOBUFS", err: syscall.ENOBUFS},
		{name: "ENOMEM", err: syscall.ENOMEM},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sl := newScriptedListener()
			peer, srv := net.Pipe()
			defer func() { _ = peer.Close() }()
			sl.script = []acceptStep{
				{err: tc.err},
				{err: tc.err},
				{conn: srv},
			}
			var log syncBuffer
			l := listenWith(t, sl, ackHandler)
			l.ErrorLog = &log
			served := make(chan error, 1)
			go func() { served <- l.Serve() }()

			// Serve must not return while retrying temporary errors.
			select {
			case err := <-served:
				t.Fatalf("Serve returned %v on temporary accept errors; want retry", err)
			case <-time.After(300 * time.Millisecond):
			}

			// The third step accepted a conn; Serve must still be running.
			select {
			case err := <-served:
				t.Fatalf("Serve returned %v after accepting; want it to keep serving", err)
			default:
			}

			// Close and expect a clean nil return.
			_ = l.Close()
			select {
			case err := <-served:
				if err != nil {
					t.Fatalf("Serve returned %v after Close; want nil", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("Serve did not return after Close")
			}

			// The failure period must have been logged with a start and an end.
			out := log.String()
			if !strings.Contains(out, "accept") || !strings.Contains(out, "recover") {
				t.Errorf("log missing period start/end: %q", out)
			}
		})
	}
}

// TestServePermanentAcceptErrorClosesPeers scripts a successful accept of an
// idle peer followed by a permanent error. Serve must close the open peer and
// return the error promptly (D2).
func TestServePermanentAcceptErrorClosesPeers(t *testing.T) {
	sl := newScriptedListener()
	peer, srv := net.Pipe()
	defer func() { _ = peer.Close() }()
	permErr := errors.New("bad file descriptor")
	sl.script = []acceptStep{
		{conn: srv}, // idle peer, accepted and served (blocks reading)
		{err: permErr},
	}
	var log syncBuffer
	l := listenWith(t, sl, ackHandler)
	l.ErrorLog = &log
	served := make(chan error, 1)
	go func() { served <- l.Serve() }()

	select {
	case err := <-served:
		if !errors.Is(err, permErr) {
			t.Fatalf("Serve returned %v; want the permanent error %v", err, permErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve hung after permanent accept error; D2 requires Close before returning")
	}

	// The idle peer must have been closed.
	_ = peer.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	_, err := peer.Read(make([]byte, 1))
	if err == nil {
		t.Error("idle peer was not closed after permanent accept error")
	}
}

// TestServeCloseDuringRetryWait scripts one temporary error so Serve enters
// the retry wait; Close must interrupt the wait and Serve must return nil.
func TestServeCloseDuringRetryWait(t *testing.T) {
	sl := newScriptedListener()
	sl.script = []acceptStep{{err: &tempAcceptError{"transient"}}}
	l := listenWith(t, sl, ackHandler)
	served := make(chan error, 1)
	go func() { served <- l.Serve() }()

	// Give Serve time to enter the retry wait.
	time.Sleep(100 * time.Millisecond)
	_ = l.Close()
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("Serve returned %v after Close during retry wait; want nil", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not return after Close during retry wait")
	}
}

// TestServeAcceptPeriodLoggedAfterWindowFrees is the regression test for the
// retry-start fix: even if the 10 s accept window has only ~100 ms left when a
// failure period begins, the start line must still be logged (retried on later
// failures) and the recovery line must follow the first success.
func TestServeAcceptPeriodLoggedAfterWindowFrees(t *testing.T) {
	sl := newScriptedListener()
	peer, srv := net.Pipe()
	defer func() { _ = peer.Close() }()
	// Enough temporary errors that the backoff (5 ms doubling to 1 s) outlasts
	// the ~100 ms of window left, then one success to end the period. Eight
	// errors take about 1.3 s of cumulative backoff, past the 100 ms mark.
	steps := make([]acceptStep, 0, 9)
	for i := 0; i < 8; i++ {
		steps = append(steps, acceptStep{err: &tempAcceptError{"boom"}})
	}
	steps = append(steps, acceptStep{conn: srv})
	sl.script = steps

	var log syncBuffer
	l := listenWith(t, sl, ackHandler)
	l.ErrorLog = &log
	// Pretend an accept line was logged 9.9 s ago: the window frees in ~100 ms.
	l.logMu.Lock()
	l.lastAcceptLog = time.Now().Add(-9*time.Second - 900*time.Millisecond)
	l.logMu.Unlock()

	served := make(chan error, 1)
	go func() { served <- l.Serve() }()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(log.String(), "recovered") {
		time.Sleep(5 * time.Millisecond)
	}
	_ = l.Close()
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("Serve returned %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not return")
	}
	out := log.String()
	if n := strings.Count(out, "accept failing"); n != 1 {
		t.Errorf("start lines = %d, want exactly 1: %q", n, out)
	}
	if n := strings.Count(out, "recovered"); n != 1 {
		t.Errorf("recovery lines = %d, want exactly 1: %q", n, out)
	}
}

// TestThrottleWindowsAreSeparate verifies that accept-period lines and refusal
// lines have independent 10-second windows, so one cannot starve the other.
func TestThrottleWindowsAreSeparate(t *testing.T) {
	var log syncBuffer
	l := &Listener{ErrorLog: &log}
	if !l.logThrottledRefusal("refused") {
		t.Fatal("first refusal should log")
	}
	if !l.logThrottledAccept("accept failing") {
		t.Fatal("accept start should log despite a refusal logged just now")
	}
	if l.logThrottledAccept("accept again") {
		t.Error("second accept line within 10s should be throttled")
	}
	if l.logThrottledRefusal("refused again") {
		t.Error("second refusal line within 10s should be throttled")
	}
}

// TestServeAcceptFailurePeriodRateLimited scripts two short failure periods
// close together; at most one period may be logged in 10 seconds.
func TestServeAcceptFailurePeriodRateLimited(t *testing.T) {
	sl := newScriptedListener()
	peer1, srv1 := net.Pipe()
	peer2, srv2 := net.Pipe()
	defer func() { _ = peer1.Close(); _ = peer2.Close() }()
	sl.script = []acceptStep{
		{err: &tempAcceptError{"boom1"}},
		{conn: srv1}, // success ends period 1
		{err: &tempAcceptError{"boom2"}},
		{conn: srv2}, // success ends period 2
	}
	var log syncBuffer
	l := listenWith(t, sl, ackHandler)
	l.ErrorLog = &log
	served := make(chan error, 1)
	go func() { served <- l.Serve() }()

	// Wait until both periods have completed.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Count(log.String(), "recover") >= 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	_ = l.Close()
	if err := <-served; err != nil {
		t.Errorf("Serve returned %v", err)
	}

	out := log.String()
	// At most one period (start+end = 2 lines about accept) in 10s.
	if n := strings.Count(out, "accept"); n > 2 {
		t.Errorf("log has %d accept lines for two rapid periods; want at most 2 (one period): %q", n, out)
	}
}

// TestMaxConnsRefused verifies that a connection beyond MaxConns is closed at
// once without a reply, while the first peer is still served.
func TestMaxConnsRefused(t *testing.T) {
	var log syncBuffer
	l, _ := startListener(t, TLSConfig{}, ackHandler, func(l *Listener) {
		l.MaxConns = 1
		l.ErrorLog = &log
	})
	// First peer connects and stays open.
	c1 := mustDial(t, Client{Addr: l.Addr().String(), Timeout: time.Second})
	defer func() { _ = c1.Close() }()
	// Second peer is refused: the connection is closed without a reply.
	raw, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	_ = raw.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := raw.Read(make([]byte, 1)); err == nil {
		t.Error("refused connection was not closed")
	}
	// First peer is still served.
	ack, err := c1.Send(context.Background(), msgWithID("OK"))
	if err != nil || Classify(ack).ControlID != "OK" {
		t.Errorf("first peer not served after refusal: %v %+v", err, Classify(ack))
	}
	// Refusal was logged.
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(log.String(), "refused") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(log.String(), "refused") {
		t.Errorf("refusal not logged: %q", log.String())
	}
}

// TestMaxConnsSlotFreed verifies that after one peer disconnects, a new peer
// is served.
func TestMaxConnsSlotFreed(t *testing.T) {
	l, _ := startListener(t, TLSConfig{}, ackHandler, func(l *Listener) { l.MaxConns = 1 })
	c1 := mustDial(t, Client{Addr: l.Addr().String(), Timeout: time.Second})
	// Occupy the single slot.
	ack, err := c1.Send(context.Background(), msgWithID("A"))
	if err != nil || Classify(ack).ControlID != "A" {
		t.Fatalf("first peer: %v", err)
	}
	// Close the first peer to free the slot.
	_ = c1.Close()
	// Wait for untrack to run.
	deadline := time.Now().Add(2 * time.Second)
	for {
		l.mu.Lock()
		n := len(l.conns)
		l.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("slot not freed after peer closed")
		}
		time.Sleep(5 * time.Millisecond)
	}
	// New peer is served.
	ack, err = Send(context.Background(), Client{Addr: l.Addr().String(), Timeout: 2 * time.Second}, msgWithID("B"))
	if err != nil || Classify(ack).ControlID != "B" {
		t.Errorf("new peer not served after slot freed: %v %+v", err, Classify(ack))
	}
}

// TestMaxConnsZeroMeansNoLimit verifies that MaxConns=0 refuses nothing.
func TestMaxConnsZeroMeansNoLimit(t *testing.T) {
	l, _ := startListener(t, TLSConfig{}, ackHandler) // MaxConns defaults to 0
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ack, err := Send(context.Background(), Client{Addr: l.Addr().String(), Timeout: 2 * time.Second}, msgWithID("Z"))
			if err != nil || Classify(ack).Class != Accepted {
				t.Errorf("peer refused with MaxConns=0: %v", err)
			}
		}()
	}
	wg.Wait()
}

// TestMaxConnsRefusalLogThrottled verifies that many rapid refusals produce at
// most one log line.
func TestMaxConnsRefusalLogThrottled(t *testing.T) {
	var log syncBuffer
	l, _ := startListener(t, TLSConfig{}, ackHandler, func(l *Listener) {
		l.MaxConns = 1
		l.ErrorLog = &log
	})
	// Hold the single slot.
	c1 := mustDial(t, Client{Addr: l.Addr().String(), Timeout: time.Second})
	defer func() { _ = c1.Close() }()
	// Hammer with 50 refused connections.
	for i := 0; i < 50; i++ {
		raw, err := net.Dial("tcp", l.Addr().String())
		if err != nil {
			continue
		}
		_ = raw.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		_, _ = raw.Read(make([]byte, 1))
		_ = raw.Close()
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && strings.Count(log.String(), "refused") == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond) // let any extra lines land
	if n := strings.Count(log.String(), "refused"); n != 1 {
		t.Errorf("log has %d refusal lines for 50 refusals; want 1: %q", n, log.String())
	}
}

// blockingWriter blocks every Write until released.
type blockingWriter struct {
	release chan struct{}
}

func (b *blockingWriter) Write(p []byte) (int, error) {
	<-b.release
	return len(p), nil
}

// TestMaxConnsRefusedClosedWhileLogBlocks verifies that a refused connection
// is closed even when the error log blocks (D3: log only after closing, never
// while holding the mutex).
func TestMaxConnsRefusedClosedWhileLogBlocks(t *testing.T) {
	bw := &blockingWriter{release: make(chan struct{})}
	l, _ := startListener(t, TLSConfig{}, ackHandler, func(l *Listener) {
		l.MaxConns = 1
		l.ErrorLog = bw
	})
	// Hold the single slot.
	c1 := mustDial(t, Client{Addr: l.Addr().String(), Timeout: time.Second})
	defer func() { _ = c1.Close() }()
	// Refused connection: even though the log will block, the conn must close.
	raw, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	_ = raw.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := raw.Read(make([]byte, 1)); err == nil {
		t.Error("refused connection was not closed while the log blocked")
	}
	close(bw.release)
}

// TestMaxActiveNoConcurrentHandler verifies that with MaxActive=1 the handler
// never runs twice at once, even with three peers sending simultaneously, and
// all three get a reply.
func TestMaxActiveNoConcurrentHandler(t *testing.T) {
	var concurrent atomic.Int32
	var maxSeen atomic.Int32
	var handled atomic.Int32
	l, _ := startListener(t, TLSConfig{}, func(m *hl7.Message) *hl7.Message {
		c := concurrent.Add(1)
		for {
			old := maxSeen.Load()
			if c <= old || maxSeen.CompareAndSwap(old, c) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond) // hold the slot so overlap would show
		concurrent.Add(-1)
		handled.Add(1)
		return ackHandler(m)
	}, func(l *Listener) { l.MaxActive = 1 })

	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ack, err := Send(context.Background(), Client{Addr: l.Addr().String(), Timeout: 5 * time.Second}, msgWithID("M"))
			if err != nil || Classify(ack).Class != Accepted {
				t.Errorf("peer failed: %v %+v", err, Classify(ack))
			}
		}()
	}
	wg.Wait()
	if got := maxSeen.Load(); got != 1 {
		t.Errorf("max concurrent handler calls = %d, want 1", got)
	}
	if got := handled.Load(); got != 3 {
		t.Errorf("handler ran %d times, want 3", got)
	}
}

// TestMaxActiveHandlerPanicFreesTurn verifies that a handler panic does not
// wedge the semaphore: the next message is still handled.
func TestMaxActiveHandlerPanicFreesTurn(t *testing.T) {
	var n atomic.Int32
	var log syncBuffer
	l, _ := startListener(t, TLSConfig{}, func(m *hl7.Message) *hl7.Message {
		if n.Add(1) == 1 {
			panic("boom")
		}
		return ackHandler(m)
	}, func(l *Listener) { l.MaxActive = 1; l.ErrorLog = &log })
	c1 := mustDial(t, Client{Addr: l.Addr().String(), Timeout: 200 * time.Millisecond})
	if _, err := c1.Send(context.Background(), msgWithID("P")); !errors.Is(err, ErrTimeout) {
		t.Errorf("panicking handler should write nothing; err = %v", err)
	}
	ack, err := Send(context.Background(), Client{Addr: l.Addr().String(), Timeout: 2 * time.Second}, msgWithID("R"))
	if err != nil || Classify(ack).ControlID != "R" {
		t.Fatalf("next message not handled after panic: %v %+v", err, Classify(ack))
	}
}

// TestMaxActiveWriteDoesNotBlockOthers verifies that the semaphore is released
// before the reply write: a peer that does not read its reply must not stop
// other peers' messages from being handled (MaxActive=1).
func TestMaxActiveWriteDoesNotBlockOthers(t *testing.T) {
	release := make(chan struct{})
	var inHandler atomic.Int32
	l, _ := startListener(t, TLSConfig{}, func(m *hl7.Message) *hl7.Message {
		inHandler.Add(1)
		<-release // handler blocks until released
		return ackHandler(m)
	}, func(l *Listener) { l.MaxActive = 1 })

	// Peer 1 sends a message; the handler blocks on `release`, holding the
	// slot. The reply write will also block because peer 1 never reads.
	raw1, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw1.Close() }()
	if _, err := raw1.Write(Frame(msgWithID("S"))); err != nil {
		t.Fatal(err)
	}
	// Wait until the handler has the slot.
	deadline := time.Now().Add(2 * time.Second)
	for inHandler.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if inHandler.Load() == 0 {
		t.Fatal("handler never ran")
	}
	// Release the handler; the reply write will block on raw1 (never read).
	close(release)
	// Peer 2 sends a message; it must still be handled (the slot was released
	// before the write).
	ackCh := make(chan error, 1)
	go func() {
		ack, err := Send(context.Background(), Client{Addr: l.Addr().String(), Timeout: 3 * time.Second}, msgWithID("T"))
		if err != nil {
			ackCh <- err
			return
		}
		if Classify(ack).ControlID != "T" {
			ackCh <- errors.New("wrong ack")
			return
		}
		ackCh <- nil
	}()
	select {
	case err := <-ackCh:
		if err != nil {
			t.Errorf("peer 2 not served while peer 1's write blocked: %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("peer 2 hung: the semaphore was not released before the write")
	}
}

// TestMaxActiveCloseWhileFramesWait verifies that when the listener is closed
// while complete frames wait for a turn, the handler still gets all of them
// before Serve returns. It uses scriptedListener with net.Pipe connections: a
// pipe Write returns only once the server has read every byte, so after the
// three Writes all frames are in the server's buffers and Close is safe with
// no sleep.
func TestMaxActiveCloseWhileFramesWait(t *testing.T) {
	sl := newScriptedListener()
	release := make(chan struct{})
	var handled []string
	var mu sync.Mutex

	peers := make([]net.Conn, 3)
	steps := make([]acceptStep, 3)
	for i := range peers {
		p, srv := net.Pipe()
		peers[i] = p
		steps[i] = acceptStep{conn: srv}
		defer func() { _ = p.Close() }()
	}
	sl.script = steps
	l := listenWith(t, sl, func(m *hl7.Message) *hl7.Message {
		<-release // block until released
		mu.Lock()
		handled = append(handled, value(m, "MSH-10"))
		mu.Unlock()
		return ackHandler(m)
	})
	l.MaxActive = 1
	served := make(chan error, 1)
	go func() { served <- l.Serve() }()

	// Each Write returns only once the server has read every byte of the
	// frame, so after these three calls all frames are received.
	for i := range peers {
		if _, err := peers[i].Write(Frame(msgWithID(string(rune('A' + i))))); err != nil {
			t.Fatal(err)
		}
	}
	// Close the listener while frames 2 and 3 wait on the semaphore.
	_ = l.Close()
	// Release the handler; all three must be handled before Serve returns.
	close(release)
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("Serve returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after Close with frames waiting")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(handled) != 3 {
		t.Errorf("handler ran %d times, want 3: %v", len(handled), handled)
	}
}

// TestWriteTimeoutPeerNeverReads verifies that a peer which never reads its
// reply has its connection closed after WriteTimeout, while the listener
// keeps serving. net.Pipe is synchronous, so the reply write blocks at once
// when the peer does not read.
func TestWriteTimeoutPeerNeverReads(t *testing.T) {
	sl := newScriptedListener()
	peer1, srv1 := net.Pipe()
	peer2, srv2 := net.Pipe()
	defer func() { _ = peer1.Close(); _ = peer2.Close() }()
	sl.script = []acceptStep{{conn: srv1}, {conn: srv2}}
	var log syncBuffer
	l := listenWith(t, sl, ackHandler)
	l.WriteTimeout = 200 * time.Millisecond
	l.ErrorLog = &log
	served := make(chan error, 1)
	go func() { served <- l.Serve() }()

	// Peer 1 sends a frame but does not read the reply. net.Pipe makes the
	// server's reply write block immediately; the 200 ms deadline fires and
	// the server closes the conn.
	if _, err := peer1.Write(Frame(msgWithID("NR"))); err != nil {
		t.Fatal(err)
	}
	// Wait past the write deadline without reading, then the read must fail.
	time.Sleep(500 * time.Millisecond)
	_ = peer1.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := peer1.Read(make([]byte, 1)); err == nil {
		t.Error("connection not closed after WriteTimeout with a non-reading peer")
	}
	// The failure was logged.
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(log.String(), "writing reply") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(log.String(), "writing reply") {
		t.Errorf("write failure not logged: %q", log.String())
	}

	// Peer 2 is still served.
	if _, err := peer2.Write(Frame(msgWithID("OK"))); err != nil {
		t.Fatal(err)
	}
	rd := NewReader(peer2)
	_ = peer2.SetReadDeadline(time.Now().Add(2 * time.Second))
	ack, err := rd.ReadMessage()
	if err != nil || Classify(hl7.Parse(ack)).ControlID != "OK" {
		t.Errorf("peer 2 not served after peer 1 timed out: %v", err)
	}

	_ = l.Close()
	if err := <-served; err != nil {
		t.Errorf("Serve returned %v", err)
	}
}
