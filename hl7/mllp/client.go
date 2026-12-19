package mllp

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/austinmoody/svnfld/hl7"
)

// DefaultTimeout bounds each send when [Client.Timeout] is zero.
const DefaultTimeout = 30 * time.Second

// Client describes where and how to send.
type Client struct {
	// Addr is the host:port to connect to.
	Addr string
	// TLS secures the connection; the zero value is plain TCP.
	TLS TLSConfig
	// Timeout bounds each [Conn.Send] — the write and the wait for the
	// acknowledgement — and the initial connect. Zero means
	// [DefaultTimeout].
	Timeout time.Duration
	// MaxFrameSize caps an acknowledgement's size; zero means
	// [DefaultMaxFrameSize].
	MaxFrameSize int
}

func (c Client) timeout() time.Duration {
	if c.Timeout <= 0 {
		return DefaultTimeout
	}
	return c.Timeout
}

// Conn is an open connection to an MLLP peer on which messages are sent one
// at a time, each followed by its acknowledgement.
type Conn struct {
	client Client
	conn   net.Conn
	reader *Reader
}

// Dial connects to the client's address, performing the TLS handshake when
// configured, and returns a connection ready to send. The context and the
// client's timeout both bound the connect.
func Dial(ctx context.Context, c Client) (*Conn, error) {
	tlsCfg, err := c.TLS.build(false)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout())
	defer cancel()

	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", c.Addr)
	if err != nil {
		if isTimeout(ctx, err) {
			return nil, fmt.Errorf("%w (connecting to %s after %s)", ErrTimeout, c.Addr, c.timeout())
		}
		return nil, fmt.Errorf("mllp: connecting to %s: %w", c.Addr, err)
	}
	if tlsCfg != nil {
		if tlsCfg.ServerName == "" && !tlsCfg.InsecureSkipVerify {
			host, _, splitErr := net.SplitHostPort(c.Addr)
			if splitErr == nil {
				tlsCfg = tlsCfg.Clone()
				tlsCfg.ServerName = host
			}
		}
		tc := tls.Client(conn, tlsCfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			_ = conn.Close()
			if isTimeout(ctx, err) {
				return nil, fmt.Errorf("%w (tls handshake with %s after %s)", ErrTimeout, c.Addr, c.timeout())
			}
			return nil, fmt.Errorf("mllp: tls handshake with %s: %w", c.Addr, err)
		}
		conn = tc
	}
	rd := NewReader(conn)
	rd.MaxFrameSize = c.MaxFrameSize
	return &Conn{client: c, conn: conn, reader: rd}, nil
}

// Send writes one message, framed, and returns the next framed reply parsed
// as a message. Parsing never fails, so a reply that is not HL7 comes back
// as a message with diagnostics; classify it with [Classify]. The client's
// timeout and the context both bound the whole exchange: the deadline
// yields [ErrTimeout], a peer that closes without replying yields
// [ErrNoACK], and a cancelled context returns its error. After any error the
// connection should be closed; a reply may be interleaved with the wrong
// message otherwise.
func (c *Conn) Send(ctx context.Context, msg []byte) (*hl7.Message, error) {
	deadline := time.Now().Add(c.client.timeout())
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := c.conn.SetDeadline(deadline); err != nil {
		return nil, fmt.Errorf("mllp: %w", err)
	}

	// Cancellation closes the connection, which unblocks the read or write.
	done := make(chan struct{})
	cancelled := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			close(cancelled)
			_ = c.conn.Close()
		case <-done:
		}
	}()
	defer close(done)

	if _, err := c.conn.Write(Frame(msg)); err != nil {
		return nil, c.classifyErr(ctx, cancelled, err, "writing")
	}
	reply, err := c.reader.ReadMessage()
	if err != nil {
		return nil, c.classifyErr(ctx, cancelled, err, "reading acknowledgement")
	}
	return hl7.Parse(reply), nil
}

// classifyErr maps a transport error onto the package's sentinels.
func (c *Conn) classifyErr(ctx context.Context, cancelled <-chan struct{}, err error, doing string) error {
	select {
	case <-cancelled:
		return fmt.Errorf("mllp: %s: %w", doing, ctx.Err())
	default:
	}
	var nerr net.Error
	if errors.As(err, &nerr) && nerr.Timeout() {
		return fmt.Errorf("%w (%s after %s)", ErrTimeout, doing, c.client.timeout())
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return fmt.Errorf("%w (%s: %v)", ErrNoACK, doing, err)
	}
	return fmt.Errorf("mllp: %s: %w", doing, err)
}

// isTimeout reports whether an error is a deadline expiry, from the net
// layer or from the context.
func isTimeout(ctx context.Context, err error) bool {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var nerr net.Error
	return errors.As(err, &nerr) && nerr.Timeout()
}

// Close closes the connection.
func (c *Conn) Close() error { return c.conn.Close() }

// RemoteAddr reports the peer's address.
func (c *Conn) RemoteAddr() net.Addr { return c.conn.RemoteAddr() }

// Send is the one-shot form: dial, send one message, close, return the
// acknowledgement.
func Send(ctx context.Context, c Client, msg []byte) (*hl7.Message, error) {
	conn, err := Dial(ctx, c)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	return conn.Send(ctx, msg)
}
