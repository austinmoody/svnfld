package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/austinmoody/svnfld/hl7"
	"github.com/austinmoody/svnfld/hl7/mllp"
)

// startPeer runs an mllp.Listener with the given handler on loopback.
func startPeer(t *testing.T, tc mllp.TLSConfig, h mllp.Handler) *mllp.Listener {
	t.Helper()
	l, err := mllp.Listen(context.Background(), "127.0.0.1:0", tc, h)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = l.Serve() }()
	t.Cleanup(func() { _ = l.Close() })
	return l
}

// recorder is a handler that keeps what it received and replies per code.
type recorder struct {
	mu   sync.Mutex
	msgs [][]byte
	code func(n int) mllp.Code // reply code for the nth (1-based) message
}

func (r *recorder) handle(m *hl7.Message) *hl7.Message {
	r.mu.Lock()
	r.msgs = append(r.msgs, append([]byte(nil), m.Source...))
	n := len(r.msgs)
	r.mu.Unlock()
	code := mllp.AA
	if r.code != nil {
		code = r.code(n)
	}
	text := ""
	if code != mllp.AA {
		text = "declined by test"
	}
	return hl7.Parse(mllp.BuildACK(m, code, text))
}

func (r *recorder) received() [][]byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([][]byte(nil), r.msgs...)
}

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func run(args []string, stdin io.Reader, opts Options) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := Run(args, stdin, &stdout, &stderr, opts)
	return code, stdout.String(), stderr.String()
}

func acks(t *testing.T, stdout string) []mllp.Result {
	t.Helper()
	var out []mllp.Result
	for _, item := range hl7.Ingest([]byte(stdout)) {
		if item.Kind == hl7.ItemMessage && len(item.Message.Source) > 0 {
			out = append(out, mllp.Classify(item.Message))
		}
	}
	return out
}

func TestSendUsageErrors(t *testing.T) {
	// A refusing address: if any of these ever connect, they fail loudly.
	addr := freePort(t)
	runTable(t, []runCase{
		{name: "missing address", args: []string{"send", "-f", "x"}, noStdin: true, wantErrHas: []string{"address is required"}, wantExit: ExitUsage},
		{name: "malformed address", args: []string{"send", "localhost"}, noStdin: true, wantErrHas: []string{"HOST:PORT"}, wantExit: ExitUsage},
		{name: "extra positional", args: []string{"send", addr, "PID-5"}, noStdin: true, wantErrHas: []string{"unexpected argument"}, wantExit: ExitUsage},
		{name: "ca without tls", args: []string{"send", addr, "--ca", "ca.pem"}, noStdin: true, wantErrHas: []string{"--ca requires --tls"}, wantExit: ExitUsage},
		{name: "insecure without tls", args: []string{"send", addr, "--insecure"}, noStdin: true, wantErrHas: []string{"--insecure requires --tls"}, wantExit: ExitUsage},
		{name: "cert without key", args: []string{"send", addr, "--tls", "--cert", "c.pem"}, noStdin: true, wantErrHas: []string{"--cert and --key"}, wantExit: ExitUsage},
		{name: "unknown flag", args: []string{"send", addr, "--frobnicate"}, noStdin: true, wantErrHas: []string{"frobnicate"}, wantExit: ExitUsage},
		{name: "unsupported hl7-version", args: []string{"send", addr, "--hl7-version", "2.9"}, noStdin: true, wantErrHas: []string{"2.9", "2.5.1"}, wantExit: ExitUsage},
		{name: "bad timeout", args: []string{"send", addr, "--timeout", "0s"}, noStdin: true, wantErrHas: []string{"--timeout"}, wantExit: ExitUsage},
		{name: "missing file", args: []string{"send", addr, "-f", "/nonexistent/nope.hl7"}, noStdin: true, wantErrHas: []string{"nope.hl7"}, wantExit: ExitUsage},
		{name: "help", args: []string{"send", "-h"}, noStdin: true, wantErrHas: []string{"usage:"}, wantExit: ExitOK},
	})
}

func TestSend(t *testing.T) {
	vxu := fixture(t, "vxu_v04.hl7")
	vxuID := controlID(hl7.Parse(vxu))

	t.Run("single message", func(t *testing.T) {
		rec := &recorder{}
		l := startPeer(t, mllp.TLSConfig{}, rec.handle)
		code, out, errs := run([]string{"send", l.Addr().String(), "-f", fixturePath("vxu_v04.hl7")}, failReader{t}, Options{})
		if code != ExitOK {
			t.Fatalf("exit %d, stderr %q", code, errs)
		}
		got := acks(t, out)
		if len(got) != 1 || got[0].Class != mllp.Accepted || got[0].ControlID != vxuID {
			t.Errorf("acks = %+v", got)
		}
		if r := rec.received(); len(r) != 1 || !bytes.Equal(r[0], vxu) {
			t.Errorf("peer received %q", r)
		}
		if errs != "" {
			t.Errorf("stderr = %q", errs)
		}
	})

	t.Run("batch sends inner messages in order", func(t *testing.T) {
		rec := &recorder{}
		l := startPeer(t, mllp.TLSConfig{}, rec.handle)
		code, out, _ := run([]string{"send", l.Addr().String()}, bytes.NewReader(fixture(t, "batch.hl7")), Options{})
		if code != ExitOK {
			t.Fatalf("exit %d", code)
		}
		var wantIDs []string
		var wantSources [][]byte
		for _, item := range hl7.Ingest(fixture(t, "batch.hl7")) {
			if item.Kind == hl7.ItemMessage {
				wantIDs = append(wantIDs, controlID(item.Message))
				wantSources = append(wantSources, item.Message.Source)
			}
		}
		got := acks(t, out)
		if len(got) != len(wantIDs) || len(rec.received()) != len(wantIDs) {
			t.Fatalf("got %d acks, peer got %d, want %d", len(got), len(rec.received()), len(wantIDs))
		}
		for i := range got {
			if got[i].ControlID != wantIDs[i] {
				t.Errorf("ack %d for %q, want %q", i, got[i].ControlID, wantIDs[i])
			}
		}
		// The fixture's messages share a control ID, so the order is checked
		// on the bytes the peer received: the third message differs.
		for i, r := range rec.received() {
			if !bytes.Equal(bytes.TrimSpace(r), bytes.TrimSpace(wantSources[i])) {
				t.Errorf("peer message %d = %q, want %q", i, r, wantSources[i])
			}
		}
		if bytes.Equal(wantSources[1], wantSources[2]) {
			t.Error("fixture messages 2 and 3 are identical; the order check proves nothing")
		}
		for _, r := range rec.received() {
			if bytes.HasPrefix(r, []byte("FHS")) || bytes.HasPrefix(r, []byte("BHS")) {
				t.Errorf("envelope was sent: %q", r[:20])
			}
		}
	})

	t.Run("framed stdin is not double framed", func(t *testing.T) {
		rec := &recorder{}
		l := startPeer(t, mllp.TLSConfig{}, rec.handle)
		code, _, _ := run([]string{"send", l.Addr().String()}, bytes.NewReader(mllp.Frame(vxu)), Options{})
		if code != ExitOK {
			t.Fatalf("exit %d", code)
		}
		r := rec.received()
		if len(r) != 1 || !bytes.Equal(r[0], vxu) {
			t.Errorf("peer received %d messages; first %q", len(r), r)
		}
	})

	t.Run("AE on second of three", func(t *testing.T) {
		rec := &recorder{code: func(n int) mllp.Code {
			if n == 2 {
				return mllp.AE
			}
			return mllp.AA
		}}
		l := startPeer(t, mllp.TLSConfig{}, rec.handle)
		three := strings.Repeat(string(vxu)+"\n", 3)
		code, out, errs := run([]string{"send", l.Addr().String()}, strings.NewReader(three), Options{})
		if code != ExitTransport {
			t.Errorf("exit %d, want 4", code)
		}
		if got := acks(t, out); len(got) != 3 || got[1].Class != mllp.Errored {
			t.Errorf("acks = %+v", got)
		}
		if len(rec.received()) != 3 {
			t.Errorf("peer received %d, want all 3", len(rec.received()))
		}
		if !strings.Contains(errs, "message 2") || !strings.Contains(errs, "AE") || !strings.Contains(errs, "declined by test") {
			t.Errorf("stderr = %q", errs)
		}
	})

	t.Run("connection refused", func(t *testing.T) {
		addr := freePort(t)
		code, out, errs := run([]string{"send", addr}, bytes.NewReader(vxu), Options{})
		if code != ExitTransport || out != "" || !strings.Contains(errs, addr) {
			t.Errorf("exit %d out %q err %q", code, out, errs)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		l := startPeer(t, mllp.TLSConfig{}, func(*hl7.Message) *hl7.Message { return nil })
		code, _, errs := run([]string{"send", l.Addr().String(), "--timeout", "200ms"}, bytes.NewReader(vxu), Options{})
		if code != ExitTransport || !strings.Contains(errs, "timed out") {
			t.Errorf("exit %d err %q", code, errs)
		}
	})

	t.Run("malformed acknowledgement", func(t *testing.T) {
		l := startPeer(t, mllp.TLSConfig{}, func(*hl7.Message) *hl7.Message {
			return hl7.Parse([]byte("MSH|^~\\&|X|Y|A|B|20240101||ACK|1|P|2.5.1\r"))
		})
		code, out, errs := run([]string{"send", l.Addr().String()}, bytes.NewReader(vxu), Options{})
		if code != ExitTransport || !strings.Contains(out, "MSH|^~\\&|X|Y") || !strings.Contains(errs, "malformed") {
			t.Errorf("exit %d out %q err %q", code, out, errs)
		}
	})

	t.Run("strict with diagnostics and AA", func(t *testing.T) {
		l := startPeer(t, mllp.TLSConfig{}, (&recorder{}).handle)
		short := "MSH|^~|APP|FAC|||20240101||ADT^A01|S1|P|2.5.1\rPID|1\r"
		code, out, errs := run([]string{"send", l.Addr().String(), "--strict"}, strings.NewReader(short), Options{})
		if code != ExitStrict || len(acks(t, out)) != 1 || !strings.Contains(errs, "encoding") {
			t.Errorf("exit %d out %q err %q", code, out, errs)
		}
	})

	t.Run("strict outranks rejection", func(t *testing.T) {
		rec := &recorder{code: func(int) mllp.Code { return mllp.AR }}
		l := startPeer(t, mllp.TLSConfig{}, rec.handle)
		short := "MSH|^~|APP|FAC|||20240101||ADT^A01|S1|P|2.5.1\rPID|1\r"
		code, _, errs := run([]string{"send", l.Addr().String(), "--strict"}, strings.NewReader(short), Options{})
		if code != ExitStrict || !strings.Contains(errs, "AR") || !strings.Contains(errs, "encoding") {
			t.Errorf("exit %d err %q", code, errs)
		}
	})

	t.Run("empty stdin sends nothing", func(t *testing.T) {
		rec := &recorder{}
		l := startPeer(t, mllp.TLSConfig{}, rec.handle)
		code, out, errs := run([]string{"send", l.Addr().String()}, strings.NewReader(""), Options{})
		if code != ExitNoMatch || out != "" || !strings.Contains(errs, "empty") || len(rec.received()) != 0 {
			t.Errorf("exit %d out %q err %q received %d", code, out, errs, len(rec.received()))
		}
		code, _, _ = run([]string{"send", l.Addr().String(), "--strict"}, strings.NewReader("   \n"), Options{})
		if code != ExitStrict {
			t.Errorf("strict empty: exit %d, want 3", code)
		}
	})

	t.Run("hl7-version override suppresses diagnostic", func(t *testing.T) {
		l := startPeer(t, mllp.TLSConfig{}, (&recorder{}).handle)
		v99 := "MSH|^~\\&|APP|FAC|||20240101||ADT^A01|V1|P|9.9\r"
		_, _, errs := run([]string{"send", l.Addr().String()}, strings.NewReader(v99), Options{})
		if !strings.Contains(errs, "9.9") {
			t.Errorf("unknown version not reported: %q", errs)
		}
		_, _, errs = run([]string{"send", l.Addr().String(), "--hl7-version", "2.5.1"}, strings.NewReader(v99), Options{})
		if strings.Contains(errs, "9.9") {
			t.Errorf("override did not suppress: %q", errs)
		}
	})

	t.Run("composes with query", func(t *testing.T) {
		l := startPeer(t, mllp.TLSConfig{}, (&recorder{}).handle)
		two := string(vxu) + "\n" + string(fixture(t, "adt_a01.hl7"))
		_, out, _ := run([]string{"send", l.Addr().String()}, strings.NewReader(two), Options{})
		code, lines, _ := run([]string{"MSA-1", "--all"}, strings.NewReader(out), Options{})
		if code != ExitOK || lines != "AA\nAA\n" {
			t.Errorf("query over acks: exit %d, %q", code, lines)
		}
	})
}

func TestSendTLS(t *testing.T) {
	ca := newTestCA(t)
	srv := ca.issue(t, "server", true)
	other := newTestCA(t).issue(t, "other", true)
	vxu := fixture(t, "vxu_v04.hl7")
	serverTLS := mllp.TLSConfig{Enabled: true, CertFile: srv.Cert, KeyFile: srv.Key}

	t.Run("private CA", func(t *testing.T) {
		l := startPeer(t, serverTLS, (&recorder{}).handle)
		code, out, errs := run([]string{"send", l.Addr().String(), "--tls", "--ca", srv.CA}, bytes.NewReader(vxu), Options{})
		if code != ExitOK || len(acks(t, out)) != 1 {
			t.Errorf("exit %d err %q", code, errs)
		}
	})
	t.Run("untrusted", func(t *testing.T) {
		l := startPeer(t, mllp.TLSConfig{Enabled: true, CertFile: other.Cert, KeyFile: other.Key}, (&recorder{}).handle)
		code, _, errs := run([]string{"send", l.Addr().String(), "--tls", "--ca", srv.CA}, bytes.NewReader(vxu), Options{})
		if code != ExitTransport || !strings.Contains(errs, "tls") {
			t.Errorf("exit %d err %q", code, errs)
		}
	})
	t.Run("insecure", func(t *testing.T) {
		l := startPeer(t, mllp.TLSConfig{Enabled: true, CertFile: other.Cert, KeyFile: other.Key}, (&recorder{}).handle)
		code, _, errs := run([]string{"send", l.Addr().String(), "--tls", "--insecure"}, bytes.NewReader(vxu), Options{})
		if code != ExitOK {
			t.Errorf("exit %d err %q", code, errs)
		}
	})
}

func TestSendTLSConfigIsUsageError(t *testing.T) {
	addr := freePort(t)
	runTable(t, []runCase{
		{name: "unreadable ca", args: []string{"send", addr, "--tls", "--ca", "/nonexistent/ca.pem"}, noStdin: true, wantErrHas: []string{"ca.pem"}, wantExit: ExitUsage},
		{name: "unreadable cert", args: []string{"send", addr, "--tls", "--cert", "/nonexistent/c.pem", "--key", "/nonexistent/k.pem"}, noStdin: true, wantErrHas: []string{"certificate"}, wantExit: ExitUsage},
	})
}

func TestListenWriteFailureIsAE(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := t.TempDir()
	l := startListen(t, "--out", dir)
	// Make the directory unwritable after the listener has proven it
	// writable, so the per-message write is what fails.
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	r, err := sendTo(t, l.addr, mllp.TLSConfig{}, fixture(t, "vxu_v04.hl7"))
	if err != nil {
		t.Fatal(err)
	}
	if r.Class != mllp.Errored || r.Code != mllp.AE || !strings.Contains(r.Text, "could not store") {
		t.Errorf("expected AE for a failed write, got %+v", r)
	}
	l.stop(t)
	if !strings.Contains(l.stderr.String(), "writing message") {
		t.Errorf("stderr = %q", l.stderr.String())
	}
	if n := dirNames(t, dir); len(n) != 0 {
		t.Errorf("unexpected files %v", n)
	}
}

func TestListenUsageErrors(t *testing.T) {
	unwritable := filepath.Join(t.TempDir(), "file")
	_ = os.WriteFile(unwritable, nil, 0o600) // a file where a dir is needed
	runTable(t, []runCase{
		{name: "missing address", args: []string{"listen"}, noStdin: true, wantErrHas: []string{"address is required"}, wantExit: ExitUsage},
		{name: "no port", args: []string{"listen", "localhost"}, noStdin: true, wantErrHas: []string{"HOST:PORT"}, wantExit: ExitUsage},
		{name: "tls without cert", args: []string{"listen", ":0", "--tls"}, noStdin: true, wantErrHas: []string{"--cert and --key"}, wantExit: ExitUsage},
		{name: "ca without tls", args: []string{"listen", ":0", "--ca", "x.pem"}, noStdin: true, wantErrHas: []string{"--ca requires --tls"}, wantExit: ExitUsage},
		{name: "unwritable out", args: []string{"listen", ":0", "--out", filepath.Join(unwritable, "sub")}, noStdin: true, wantErrHas: []string{"--out"}, wantExit: ExitUsage},
		{name: "unknown flag", args: []string{"listen", ":0", "--frobnicate"}, noStdin: true, wantErrHas: []string{"frobnicate"}, wantExit: ExitUsage},
		{name: "help", args: []string{"listen", "-h"}, noStdin: true, wantErrHas: []string{"usage:"}, wantExit: ExitOK},
	})
	t.Run("port in use", func(t *testing.T) {
		ln, _ := net.Listen("tcp", "127.0.0.1:0")
		defer func() { _ = ln.Close() }()
		// Terminal or not, listen dispatches rather than falling into TUI mode.
		code, _, errs := run([]string{"listen", ln.Addr().String()}, failReader{t}, Options{StdoutIsTerminal: true})
		if code != ExitTransport || !strings.Contains(errs, ln.Addr().String()) {
			t.Errorf("exit %d err %q", code, errs)
		}
	})
}

// listener drives runListen in the background and exposes its outputs.
type listener struct {
	addr   string
	cancel context.CancelFunc
	done   chan int
	stdout *lockedBuffer
	stderr *lockedBuffer
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func startListen(t *testing.T, extra ...string) *listener {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan net.Addr, 1)
	l := &listener{cancel: cancel, done: make(chan int, 1), stdout: &lockedBuffer{}, stderr: &lockedBuffer{}}
	args := append([]string{"listen", "127.0.0.1:0"}, extra...)
	go func() {
		l.done <- Run(args, failReader{t}, l.stdout, l.stderr, Options{Context: ctx, listenReady: func(a net.Addr) { ready <- a }})
	}()
	select {
	case a := <-ready:
		l.addr = a.String()
	case code := <-l.done:
		t.Fatalf("listen exited %d before binding: %s", code, l.stderr.String())
	case <-time.After(2 * time.Second):
		t.Fatal("listen did not bind")
	}
	t.Cleanup(cancel)
	return l
}

// stop cancels and returns the exit code.
func (l *listener) stop(t *testing.T) int {
	t.Helper()
	l.cancel()
	select {
	case code := <-l.done:
		return code
	case <-time.After(3 * time.Second):
		t.Fatal("listen did not exit after cancel")
		return -1
	}
}

func sendTo(t *testing.T, addr string, tc mllp.TLSConfig, msg []byte) (mllp.Result, error) {
	t.Helper()
	ack, err := mllp.Send(context.Background(), mllp.Client{Addr: addr, TLS: tc, Timeout: 2 * time.Second}, msg)
	if err != nil {
		return mllp.Result{}, err
	}
	return mllp.Classify(ack), nil
}

func pinClock(t *testing.T) {
	t.Helper()
	old := mllp.Clock
	mllp.Clock = func() time.Time { return time.Date(2024, 1, 2, 3, 4, 5, 678901000, time.UTC) }
	t.Cleanup(func() { mllp.Clock = old })
}

func TestListen(t *testing.T) {
	vxu := fixture(t, "vxu_v04.hl7")
	vxuID := controlID(hl7.Parse(vxu))

	t.Run("stdout mode", func(t *testing.T) {
		l := startListen(t)
		for i := 0; i < 3; i++ {
			r, err := sendTo(t, l.addr, mllp.TLSConfig{}, vxu)
			if err != nil || r.Class != mllp.Accepted || r.ControlID != vxuID {
				t.Fatalf("send %d: %v %+v", i, err, r)
			}
		}
		if code := l.stop(t); code != ExitOK {
			t.Errorf("exit %d", code)
		}
		if want := strings.Repeat(string(vxu)+"\n", 3); l.stdout.String() != want {
			t.Errorf("stdout = %q", l.stdout.String())
		}
		code, lines, _ := run([]string{"MSH-10", "--all"}, strings.NewReader(l.stdout.String()), Options{})
		if code != ExitOK || lines != strings.Repeat(vxuID+"\n", 3) {
			t.Errorf("query over listen output: %d %q", code, lines)
		}
	})

	t.Run("per-file output", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "cap", "nested")
		l := startListen(t, "--out", dir)
		for _, id := range []string{"A1", "B2"} {
			msg := []byte("MSH|^~\\&|A|B|C|D|20240101||ADT^A01|" + id + "|P|2.5.1\rPID|1\r")
			if r, err := sendTo(t, l.addr, mllp.TLSConfig{}, msg); err != nil || r.ControlID != id {
				t.Fatalf("%s: %v %+v", id, err, r)
			}
		}
		l.stop(t)
		names := dirNames(t, dir)
		if len(names) != 2 || !strings.HasSuffix(names[0], "_A1.hl7") || !strings.HasSuffix(names[1], "_B2.hl7") {
			t.Fatalf("files = %v", names)
		}
		b, _ := os.ReadFile(filepath.Join(dir, names[0]))
		if !strings.Contains(string(b), "|A1|") || strings.Contains(string(b), "B2") {
			t.Errorf("first file holds %q", b)
		}
		if l.stdout.String() != "" {
			t.Errorf("stdout should be empty in --out mode: %q", l.stdout.String())
		}
	})

	t.Run("duplicate ids in the same instant", func(t *testing.T) {
		pinClock(t)
		dir := t.TempDir()
		l := startListen(t, "--out", dir)
		msg := []byte("MSH|^~\\&|A|B|C|D|20240101||ADT^A01|DUP|P|2.5.1\r")
		for i := 0; i < 3; i++ {
			if _, err := sendTo(t, l.addr, mllp.TLSConfig{}, msg); err != nil {
				t.Fatal(err)
			}
		}
		l.stop(t)
		names := dirNames(t, dir)
		if len(names) != 3 {
			t.Fatalf("files = %v, want 3 distinct", names)
		}
		want := map[string]bool{"20240102T030405.678901Z_DUP.hl7": true, "20240102T030405.678901Z_DUP-1.hl7": true, "20240102T030405.678901Z_DUP-2.hl7": true}
		for _, n := range names {
			if !want[n] {
				t.Errorf("unexpected name %q", n)
			}
		}
	})

	t.Run("unsafe control id", func(t *testing.T) {
		dir := t.TempDir()
		l := startListen(t, "--out", dir)
		msg := []byte("MSH|^~\\&|A|B|C|D|20240101||ADT^A01|../x\\F\\y|P|2.5.1\r")
		if _, err := sendTo(t, l.addr, mllp.TLSConfig{}, msg); err != nil {
			t.Fatal(err)
		}
		l.stop(t)
		names := dirNames(t, dir)
		if len(names) != 1 || strings.ContainsAny(names[0], "/|\\") || !strings.HasSuffix(names[0], "_x_y.hl7") {
			t.Errorf("names = %v", names)
		}
		if parent := dirNames(t, filepath.Dir(dir)); len(parent) != 1 {
			t.Errorf("something escaped the out dir: %v", parent)
		}
	})

	t.Run("no MSH is acknowledged and written", func(t *testing.T) {
		l := startListen(t)
		r, err := sendTo(t, l.addr, mllp.TLSConfig{}, []byte("PID|1||123\r"))
		if err != nil || r.Class != mllp.Accepted || r.ControlID != "" {
			t.Fatalf("%v %+v", err, r)
		}
		l.stop(t)
		if l.stdout.String() != "PID|1||123\r\n" || !strings.Contains(l.stderr.String(), "MSH") {
			t.Errorf("stdout %q stderr %q", l.stdout.String(), l.stderr.String())
		}
	})

	t.Run("peer closes mid frame", func(t *testing.T) {
		l := startListen(t)
		raw, err := net.Dial("tcp", l.addr)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = raw.Write([]byte{0x0b, 'M', 'S', 'H'})
		_ = raw.Close()
		// The next message is still handled.
		if r, err := sendTo(t, l.addr, mllp.TLSConfig{}, vxu); err != nil || r.Class != mllp.Accepted {
			t.Fatalf("%v %+v", err, r)
		}
		l.stop(t)
		if !strings.Contains(l.stderr.String(), "inside a frame") {
			t.Errorf("partial frame not noted: %q", l.stderr.String())
		}
		if strings.Count(l.stdout.String(), "MSH|") != 1 {
			t.Errorf("stdout = %q", l.stdout.String())
		}
	})

	t.Run("cancel exits 0 with files complete", func(t *testing.T) {
		dir := t.TempDir()
		l := startListen(t, "--out", dir)
		for i := 0; i < 2; i++ {
			if _, err := sendTo(t, l.addr, mllp.TLSConfig{}, vxu); err != nil {
				t.Fatal(err)
			}
		}
		if code := l.stop(t); code != ExitOK {
			t.Errorf("exit %d", code)
		}
		for _, n := range dirNames(t, dir) {
			b, _ := os.ReadFile(filepath.Join(dir, n))
			if !bytes.Equal(b, vxu) {
				t.Errorf("%s incomplete", n)
			}
		}
		if len(dirNames(t, dir)) != 2 {
			t.Errorf("files = %v", dirNames(t, dir))
		}
	})
}

func TestListenTLS(t *testing.T) {
	ca := newTestCA(t)
	srv := ca.issue(t, "server", true)
	cli := ca.issue(t, "client", false)
	vxu := fixture(t, "vxu_v04.hl7")

	t.Run("round trip", func(t *testing.T) {
		l := startListen(t, "--tls", "--cert", srv.Cert, "--key", srv.Key)
		r, err := sendTo(t, l.addr, mllp.TLSConfig{Enabled: true, CAFile: srv.CA}, vxu)
		if err != nil || r.Class != mllp.Accepted {
			t.Fatalf("%v %+v", err, r)
		}
		l.stop(t)
		if !bytes.Equal(bytes.TrimSuffix([]byte(l.stdout.String()), []byte("\n")), vxu) {
			t.Error("message not written")
		}
	})
	t.Run("client cert enforced", func(t *testing.T) {
		l := startListen(t, "--tls", "--cert", srv.Cert, "--key", srv.Key, "--ca", srv.CA)
		if _, err := sendTo(t, l.addr, mllp.TLSConfig{Enabled: true, CAFile: srv.CA}, vxu); err == nil {
			t.Fatal("expected handshake failure without a client certificate")
		}
		r, err := sendTo(t, l.addr, mllp.TLSConfig{Enabled: true, CAFile: srv.CA, CertFile: cli.Cert, KeyFile: cli.Key}, vxu)
		if err != nil || r.Class != mllp.Accepted {
			t.Fatalf("with cert: %v %+v", err, r)
		}
		l.stop(t)
		if strings.Count(l.stdout.String(), "MSH|") != 1 {
			t.Errorf("stdout = %q", l.stdout.String())
		}
	})
}

// TestSendToListen is svnfld talking to svnfld.
func TestSendToListen(t *testing.T) {
	vxu := fixture(t, "vxu_v04.hl7")
	l := startListen(t)
	code, out, errs := run([]string{"send", l.addr, "-f", fixturePath("vxu_v04.hl7")}, failReader{t}, Options{})
	if code != ExitOK || len(acks(t, out)) != 1 {
		t.Fatalf("send: exit %d err %q", code, errs)
	}
	if l.stop(t) != ExitOK {
		t.Error("listen exit")
	}
	if l.stdout.String() != string(vxu)+"\n" {
		t.Errorf("listen wrote %q", l.stdout.String())
	}
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".") {
			names = append(names, e.Name())
		}
	}
	return names
}

func TestPlaceExclusive(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	_ = os.WriteFile(src, []byte("payload"), 0o600)
	target := filepath.Join(dir, "target.hl7")
	if err := placeExclusive(src, target); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != "payload" {
		t.Errorf("target holds %q", b)
	}
	if err := placeExclusive(src, target); !errors.Is(err, os.ErrExist) {
		t.Errorf("second placement should refuse to overwrite, got %v", err)
	}
}
