package mllp

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/austinmoody/svnfld/hl7"
)

// Handler receives every message a [Listener] de-frames and returns the
// reply to write back, framed, on the same connection — normally
// hl7.Parse(BuildACK(msg, AA, "")). A nil reply writes nothing. The
// handler may be called concurrently from different connections; calls on
// one connection are sequential.
type Handler func(msg *hl7.Message) *hl7.Message

// Listener accepts MLLP connections and dispatches their messages.
type Listener struct {
	// ErrorLog receives one line per connection-level problem — a
	// malformed frame, a handler panic, a failed write, a refused
	// connection, an accept failure period. Nil discards.
	ErrorLog io.Writer
	// MaxFrameSize caps an inbound frame; zero means [DefaultMaxFrameSize].
	MaxFrameSize int
	// ReadTimeout, when positive, closes a connection that sends nothing
	// for that long. The deadline covers the whole frame, not each read.
	// Zero means idle connections are held open, which is what interface
	// engines expect.
	ReadTimeout time.Duration
	// MaxConns, when positive, limits the number of open connections; a
	// new connection beyond the limit is closed at once, before any byte
	// is read or a TLS handshake is made. Refusals are logged at most once
	// in 10 seconds. Zero means no limit.
	MaxConns int
	// MaxActive, when positive, limits how many messages are parsed and
	// handled at the same time; other complete frames wait their turn and
	// are never dropped, also when the listener is closed while they wait.
	// Writing the reply does not count as processing. Zero means no limit.
	MaxActive int
	// WriteTimeout, when positive, bounds each reply write; a reply that
	// cannot be written in that time closes the connection. Zero means no
	// limit.
	WriteTimeout time.Duration

	handler Handler
	ln      net.Listener
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup

	mu     sync.Mutex // guards conns and closed
	conns  map[net.Conn]struct{}
	closed bool

	logMu          sync.Mutex // guards lastAcceptLog and lastRefusalLog
	lastAcceptLog  time.Time  // last throttled accept-period line
	lastRefusalLog time.Time  // last throttled refusal line

	active chan struct{} // semaphore for MaxActive, nil when no limit
}

// Listen binds addr ("[host]:port"; ":0" picks a free port, see
// [Listener.Addr]) and returns a listener ready to [Listener.Serve]. With
// TLS enabled it serves TLS on the bound port. Cancelling ctx closes the
// listener.
func Listen(ctx context.Context, addr string, tc TLSConfig, h Handler) (*Listener, error) {
	tlsCfg, err := tc.build(true)
	if err != nil {
		return nil, err
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("mllp: listening on %s: %w", addr, err)
	}
	if tlsCfg != nil {
		ln = tls.NewListener(ln, tlsCfg)
	}
	ctx, cancel := context.WithCancel(ctx)
	l := &Listener{handler: h, ln: ln, ctx: ctx, cancel: cancel, conns: make(map[net.Conn]struct{})}
	go func() {
		<-ctx.Done()
		_ = l.Close()
	}()
	return l, nil
}

// semaphore lazily creates the MaxActive semaphore channel on first use.
func (l *Listener) semaphore() chan struct{} {
	if l.MaxActive <= 0 {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active == nil {
		l.active = make(chan struct{}, l.MaxActive)
	}
	return l.active
}

// Addr is the bound address.
func (l *Listener) Addr() net.Addr { return l.ln.Addr() }

// Serve accepts connections until the listener is closed, then waits for
// every connection goroutine to finish and returns nil. A temporary accept
// error — one that reports itself as temporary, or ENOBUFS/ENOMEM — is logged
// and retried with a backoff that grows from 5 ms to at most 1 s; the start
// and end of each failure period are logged, at most one period per 10
// seconds. Any other accept error closes the listener and is returned.
func (l *Listener) Serve() error {
	defer l.wg.Wait()
	var (
		inPeriod     bool
		periodLogged bool
		periodStart  time.Time
		wait         time.Duration
	)
	for {
		conn, err := l.ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) || l.ctx.Err() != nil {
				return nil
			}
			if temporaryAcceptErr(err) {
				now := time.Now()
				if !inPeriod {
					inPeriod = true
					periodStart = now
					wait = 5 * time.Millisecond
				}
				// Retry the start line on each failure until it lands, so a
				// period is never left completely unlogged however long the
				// outage lasts and whatever was logged just before it.
				if !periodLogged {
					periodLogged = l.logThrottledAccept("mllp: accept failing (%v); retrying", err)
				}
				timer := time.NewTimer(wait)
				select {
				case <-l.ctx.Done():
					timer.Stop()
					return nil
				case <-timer.C:
				}
				if wait < time.Second {
					wait *= 2
					if wait > time.Second {
						wait = time.Second
					}
				}
				continue
			}
			// Permanent error: close before returning so the deferred
			// wait does not depend on open peers (D2).
			_ = l.Close()
			return fmt.Errorf("mllp: accept: %w", err)
		}
		if inPeriod {
			inPeriod = false
			if periodLogged {
				l.logf("mllp: accept recovered after %v", time.Since(periodStart))
				l.markAcceptLogged()
			}
			periodLogged = false
			wait = 0
		}
		ok, refused := l.track(conn)
		if !ok {
			// Close ran between Accept and registration, or the connection
			// was refused (MaxConns); either way this connection would
			// otherwise outlive the listener.
			_ = conn.Close()
			if refused {
				l.logThrottledRefusal("mllp: connection from %s refused: at most %d open connections", conn.RemoteAddr(), l.MaxConns)
			}
			continue
		}
		l.wg.Add(1)
		go func() {
			defer l.wg.Done()
			defer l.untrack(conn)
			defer func() { _ = conn.Close() }()
			l.serveConn(conn)
		}()
	}
}

// temporaryAcceptErr reports whether err is worth retrying: it, or an error
// it wraps, has a Temporary() bool method that returns true, or it is
// ENOBUFS/ENOMEM, which Go does not classify as temporary on Unix but which
// mean resources are short for a while.
func temporaryAcceptErr(err error) bool {
	if resourceShort(err) {
		return true
	}
	var t interface{ Temporary() bool }
	if errors.As(err, &t) {
		return t.Temporary()
	}
	return false
}

// track registers a connection. It returns ok=false when the listener is
// closed or the connection is refused (MaxConns), with refused=true in the
// latter case, so the caller can close and optionally log.
func (l *Listener) track(conn net.Conn) (ok, refused bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return false, false
	}
	if l.MaxConns > 0 && len(l.conns) >= l.MaxConns {
		return false, true
	}
	l.conns[conn] = struct{}{}
	return true, false
}

func (l *Listener) untrack(conn net.Conn) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.conns, conn)
}

// Close stops accepting, closes every open connection, and makes
// [Listener.Serve] return. It is safe to call more than once.
func (l *Listener) Close() error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	l.closed = true
	conns := make([]net.Conn, 0, len(l.conns))
	for c := range l.conns {
		conns = append(conns, c)
	}
	l.mu.Unlock()

	l.cancel()
	err := l.ln.Close()
	for _, c := range conns {
		_ = c.Close()
	}
	return err
}

// serveConn reads frames until the connection fails.
func (l *Listener) serveConn(conn net.Conn) {
	rd := NewReader(conn)
	rd.MaxFrameSize = l.MaxFrameSize
	sem := l.semaphore()
	for {
		if l.ReadTimeout > 0 {
			_ = conn.SetReadDeadline(time.Now().Add(l.ReadTimeout))
		}
		frame, err := rd.ReadMessage()
		if err != nil {
			if err != io.EOF && l.ctx.Err() == nil {
				l.logf("%s: %v", conn.RemoteAddr(), err)
			}
			return
		}
		// Acquire a processing slot (D4). The wait is not interrupted by
		// Close: every complete frame is handled, also during shutdown.
		// The wait is finite because each connection has at most one
		// waiting frame.
		if sem != nil {
			sem <- struct{}{}
		}
		reply := l.handle(conn, hl7.Parse(frame))
		// Released before the reply write: writing does not count as
		// processing.
		if sem != nil {
			<-sem
		}
		if reply == nil {
			continue
		}
		if l.WriteTimeout > 0 {
			_ = conn.SetWriteDeadline(time.Now().Add(l.WriteTimeout))
		}
		if _, err := conn.Write(Frame(reply.Serialize())); err != nil {
			if l.ctx.Err() == nil {
				l.logf("%s: writing reply: %v", conn.RemoteAddr(), err)
			}
			return
		}
		if l.WriteTimeout > 0 {
			// Clear the per-reply deadline so later writes — including
			// TLS-internal ones issued during a read, such as a KeyUpdate
			// response — are not bounded by an already-expired deadline.
			_ = conn.SetWriteDeadline(time.Time{})
		}
	}
}

// handle invokes the handler, containing a panic to the connection.
func (l *Listener) handle(conn net.Conn, msg *hl7.Message) (reply *hl7.Message) {
	defer func() {
		if r := recover(); r != nil {
			l.logf("%s: handler panic: %v", conn.RemoteAddr(), r)
			reply = nil
		}
	}()
	return l.handler(msg)
}

func (l *Listener) logf(format string, args ...any) {
	if l.ErrorLog != nil {
		_, _ = fmt.Fprintf(l.ErrorLog, format+"\n", args...)
	}
}

// logThrottledAccept logs at most one accept-period line per 10 seconds,
// returning whether it logged. Accept periods have their own window, separate
// from refusals, so neither starves the other.
func (l *Listener) logThrottledAccept(format string, args ...any) bool {
	return l.throttled(&l.lastAcceptLog, format, args...)
}

// logThrottledRefusal logs at most one refusal line per 10 seconds.
func (l *Listener) logThrottledRefusal(format string, args ...any) bool {
	return l.throttled(&l.lastRefusalLog, format, args...)
}

func (l *Listener) throttled(last *time.Time, format string, args ...any) bool {
	l.logMu.Lock()
	defer l.logMu.Unlock()
	now := time.Now()
	if now.Sub(*last) < 10*time.Second {
		return false
	}
	*last = now
	if l.ErrorLog != nil {
		_, _ = fmt.Fprintf(l.ErrorLog, format+"\n", args...)
	}
	return true
}

// markAcceptLogged records that an accept-period line was written now, so the
// next period waits 10 seconds.
func (l *Listener) markAcceptLogged() {
	l.logMu.Lock()
	l.lastAcceptLog = time.Now()
	l.logMu.Unlock()
}
