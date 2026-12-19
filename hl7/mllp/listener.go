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
	// malformed frame, a handler panic, a failed write. Nil discards.
	ErrorLog io.Writer
	// MaxFrameSize caps an inbound frame; zero means [DefaultMaxFrameSize].
	MaxFrameSize int
	// ReadTimeout, when positive, closes a connection that sends nothing
	// for that long. Zero means idle connections are held open, which is
	// what interface engines expect.
	ReadTimeout time.Duration

	handler Handler
	ln      net.Listener
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup

	mu     sync.Mutex // guards conns and closed
	conns  map[net.Conn]struct{}
	closed bool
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

// Addr is the bound address.
func (l *Listener) Addr() net.Addr { return l.ln.Addr() }

// Serve accepts connections until the listener is closed, then waits for
// every connection goroutine to finish and returns nil. Any other accept
// error is returned.
func (l *Listener) Serve() error {
	defer l.wg.Wait()
	for {
		conn, err := l.ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) || l.ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("mllp: accept: %w", err)
		}
		if !l.track(conn) {
			// Close ran between Accept and registration; this connection
			// would otherwise outlive the listener.
			_ = conn.Close()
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

// track registers a connection, reporting false once the listener is
// closed so the caller can drop it instead of serving it.
func (l *Listener) track(conn net.Conn) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return false
	}
	l.conns[conn] = struct{}{}
	return true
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
		reply := l.handle(conn, hl7.Parse(frame))
		if reply == nil {
			continue
		}
		if _, err := conn.Write(Frame(reply.Serialize())); err != nil {
			if l.ctx.Err() == nil {
				l.logf("%s: writing reply: %v", conn.RemoteAddr(), err)
			}
			return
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
