package cli

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/austinmoody/svnfld/hl7"
	"github.com/austinmoody/svnfld/hl7/mllp"
)

// assertNoControlBytes fails the test when s holds any control character
// (C0 other than the LF svnfld itself writes, DEL, or C1) or any invalid UTF-8
// byte: on a terminal, and on stderr, none of those may survive escaping.
func assertNoControlBytes(t *testing.T, what, s string) {
	t.Helper()
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			t.Errorf("%s holds invalid UTF-8 byte %#x at offset %d: %q", what, s[i], i, s)
		case (r < 0x20 && r != '\n') || r == 0x7f || (r >= 0x80 && r < 0xa0):
			t.Errorf("%s holds control character U+%04X at offset %d: %q", what, r, i, s)
		}
		i += size
	}
}

// TestErrTextEscapes guards the shared stderr error renderer: a transport
// error can hold text the peer selected, and it must arrive escaped.
func TestErrTextEscapes(t *testing.T) {
	err := errors.New("tls handshake with ev\x1b]0;x\x07il.example.com\r\n: refused")
	want := `tls handshake with ev\x1b]0;x\x07il.example.com\x0d\x0a: refused`
	if got := errText(err); got != want {
		t.Errorf("errText = %q, want %q", got, want)
	}
	assertNoControlBytes(t, "errText", errText(err))
}

// TestQueryEscapesOnTerminal is task 2.1: every input runs once with
// StdoutIsTerminal false (a pipe, exact bytes) and once true (escaped).
func TestQueryEscapesOnTerminal(t *testing.T) {
	const (
		escSrc  = "MSH|^~\\&|A\rPID|1||A\\X1B\\B"         // PID-3 decodes to A<ESC>B
		rawESC  = "MSH|^~\\&|A\rPID|1||A\x1bB"            // PID-3 holds a raw ESC byte
		crlfVal = "MSH|^~\\&|A\rPID|1||A\\X0D\\B\\X0A\\C" // PID-3 decodes to A CR B LF C
		oscSeg  = "MSH|^~\\&|A\rPID|1||\x1b]0;title\x07"  // the whole PID segment holds an OSC
		escSeg  = "MSH|^~\\&|A\rPID|1||Smith \\T\\ Jones"
		// Field separator is 0x01: control characters as delimiters.
		ctrlDlm = "MSH\x01^~\\&\x01A\x01B\x01\x0120240101\x01\x01ADT^A01\x011\x01P\x012.5.1\rPID\x011\x01\x01X"
		// Binary garbage ahead of a PID whose value holds control bytes.
		garbage = "\x00\x01not hl7\xff\rPID|1||\xff\x1b\x7f"
	)
	cases := []struct {
		name         string
		args         []string
		stdin        string
		wantPipe     string
		wantTerminal string
	}{
		{"escaped ESC, decoded", []string{"PID-3"}, escSrc, "A\x1bB\n", "A\\x1bB\n"},
		{"raw ESC byte", []string{"PID-3"}, rawESC, "A\x1bB\n", "A\\x1bB\n"},
		{"raw ESC byte with --raw", []string{"PID-3", "--raw"}, rawESC, "A\x1bB\n", "A\\x1bB\n"},
		{"escaped ESC with --raw", []string{"PID-3", "--raw"}, escSrc, "A\\X1B\\B\n", "A\\X1B\\B\n"},
		{"CR and LF in a value", []string{"PID-3"}, crlfVal, "A\rB\nC\n", "A\\x0dB\\x0aC\n"},
		{"whole segment holds OSC", []string{"PID"}, oscSeg, "PID|1||\x1b]0;title\x07\n", "PID|1||\\x1b]0;title\\x07\n"},
		{"whole segment is never decoded", []string{"PID"}, escSeg, "PID|1||Smith \\T\\ Jones\n", "PID|1||Smith \\T\\ Jones\n"},
		{"control characters as delimiters", []string{"MSH"}, ctrlDlm,
			"MSH\x01^~\\&\x01A\x01B\x01\x0120240101\x01\x01ADT^A01\x011\x01P\x012.5.1\n",
			"MSH\\x01^~\\&\\x01A\\x01B\\x01\\x0120240101\\x01\\x01ADT^A01\\x011\\x01P\\x012.5.1\n"},
		{"garbage value", []string{"PID-3"}, garbage, "\xff\x1b\x7f\n", "\\xff\\x1b\\x7f\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var outPipe, errPipe bytes.Buffer
			exit := Run(tc.args, strings.NewReader(tc.stdin), &outPipe, &errPipe, Options{})
			if exit != ExitOK || outPipe.String() != tc.wantPipe {
				t.Errorf("pipe: exit %d stdout %q, want %d %q", exit, outPipe.String(), ExitOK, tc.wantPipe)
			}
			var outTerm, errTerm bytes.Buffer
			exit = Run(tc.args, strings.NewReader(tc.stdin), &outTerm, &errTerm, Options{StdoutIsTerminal: true})
			if exit != ExitOK || outTerm.String() != tc.wantTerminal {
				t.Errorf("terminal: exit %d stdout %q, want %d %q", exit, outTerm.String(), ExitOK, tc.wantTerminal)
			}
			assertNoControlBytes(t, "terminal stdout", outTerm.String())
		})
	}
}

// TestJSONEscapesOnTerminal is task 2.2: on a terminal, DEL and C1 in values
// become JSON \u escapes; the pipe output is unchanged; both decode to the
// same keys and values, for every corpus fixture and for a segment identifier
// that holds DEL (percent-encoded in the key, so the key itself is plain).
func TestJSONEscapesOnTerminal(t *testing.T) {
	// Segment identifier holds DEL, encoded as P%7FD in the key; PID-3 holds
	// C1 (U+0085) and DEL.
	crafted := "MSH|^~\\&|A\rP\x7fD|1\rPID|1||\xc2\x85x\x7f"
	wantPipe := "{\"MSH.1\":\"|\",\"MSH.2\":\"^~\\\\&\",\"MSH.3\":\"A\",\"P%7FD.1\":\"1\",\"PID.1\":\"1\",\"PID.3\":\"\xc2\x85x\x7f\"}\n"
	wantTerm := "{\"MSH.1\":\"|\",\"MSH.2\":\"^~\\\\&\",\"MSH.3\":\"A\",\"P%7FD.1\":\"1\",\"PID.1\":\"1\",\"PID.3\":\"\\u0085x\\u007f\"}\n"
	var outPipe, outTerm bytes.Buffer
	if exit := Run([]string{"--json"}, strings.NewReader(crafted), &outPipe, io.Discard, Options{}); exit != ExitOK {
		t.Fatalf("pipe exit %d", exit)
	}
	if exit := Run([]string{"--json"}, strings.NewReader(crafted), &outTerm, io.Discard, Options{StdoutIsTerminal: true}); exit != ExitOK {
		t.Fatalf("terminal exit %d", exit)
	}
	if outPipe.String() != wantPipe {
		t.Errorf("pipe stdout = %q, want %q (the pipe output must not change)", outPipe.String(), wantPipe)
	}
	if !strings.Contains(outPipe.String(), "\x7f") || strings.Contains(outPipe.String(), `\u007f`) {
		t.Errorf("pipe stdout should hold the raw DEL byte and no \\u007f escape: %q", outPipe.String())
	}
	if outTerm.String() != wantTerm {
		t.Errorf("terminal stdout = %q, want %q", outTerm.String(), wantTerm)
	}
	if strings.ContainsAny(outTerm.String(), "\x7f") || bytes.Contains(outTerm.Bytes(), []byte("\xc2\x85")) {
		t.Errorf("terminal stdout holds a raw DEL or C1 byte: %q", outTerm.String())
	}
	if !json.Valid(outTerm.Bytes()) {
		t.Errorf("terminal stdout is not valid JSON: %q", outTerm.String())
	}
	var decPipe, decTerm any
	if err := json.Unmarshal(outPipe.Bytes(), &decPipe); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(outTerm.Bytes(), &decTerm); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decPipe, decTerm) {
		t.Errorf("terminal and pipe decode differently:\npipe: %v\nterm: %v", decPipe, decTerm)
	}

	// Every C1 control character, DEL included, in a value: each must appear
	// as a \u escape on a terminal and as raw bytes in a pipe, and both must
	// decode to the same value. U+009B (CSI) matters most: a terminal obeys it.
	for r := 0x7f; r < 0xa0; r++ {
		name := fmt.Sprintf("U+%04X", r)
		t.Run(name, func(t *testing.T) {
			val := "x" + string(rune(r)) + "y"
			stdin := "MSH|^~\\&|A\rPID|1||" + val
			var p, term bytes.Buffer
			Run([]string{"--json", "PID-3"}, strings.NewReader(stdin), &p, io.Discard, Options{})
			Run([]string{"--json", "PID-3"}, strings.NewReader(stdin), &term, io.Discard, Options{StdoutIsTerminal: true})
			esc := fmt.Sprintf(`\u%04x`, r)
			if !strings.Contains(term.String(), esc) {
				t.Errorf("terminal output %q lacks %s", term.String(), esc)
			}
			if strings.Contains(term.String(), val) {
				t.Errorf("terminal output %q holds the raw character", term.String())
			}
			if !strings.Contains(p.String(), val) {
				t.Errorf("pipe output %q lacks the raw character (pipe must not change)", p.String())
			}
			assertNoControlBytes(t, "terminal stdout", term.String())
			var dp, dt any
			if err := json.Unmarshal(p.Bytes(), &dp); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(term.Bytes(), &dt); err != nil {
				t.Fatalf("terminal output not valid JSON: %q", term.String())
			}
			if !reflect.DeepEqual(dp, dt) {
				t.Errorf("pipe %v and terminal %v decode differently", dp, dt)
			}
		})
	}

	// Every corpus fixture: terminal and pipe decode to equal JSON.
	files, err := filepath.Glob(filepath.Join("..", "..", "testdata", "corpus", "*.hl7"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no corpus: %v", err)
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			src, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var p, term bytes.Buffer
			Run([]string{"--json", "--all"}, bytes.NewReader(src), &p, io.Discard, Options{})
			Run([]string{"--json", "--all"}, bytes.NewReader(src), &term, io.Discard, Options{StdoutIsTerminal: true})
			if !json.Valid(p.Bytes()) || !json.Valid(term.Bytes()) {
				t.Fatalf("invalid JSON: pipe %v term %v", json.Valid(p.Bytes()), json.Valid(term.Bytes()))
			}
			var dp, dt any
			if err := json.Unmarshal(p.Bytes(), &dp); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(term.Bytes(), &dt); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(dp, dt) {
				t.Errorf("terminal and pipe decode differently for %s", file)
			}
			assertNoControlBytes(t, "terminal stdout", term.String())
		})
	}
}

// TestSendAckEscapes is task 3.1: an AE whose MSA-3 holds ESC, \X0D\, \X0A\
// (HL7 escapes, because raw line breaks would split the segment) and whose
// MSH-3 holds a raw ESC. stdout is the exact ack bytes in a pipe and one
// escaped line per segment on a terminal; stderr always shows MSA-3 escaped
// on one line.
func TestSendAckEscapes(t *testing.T) {
	// MSA-3 carries ESC, CR, and LF as HL7 hex escapes (raw line breaks would
	// split the segment); MSH-3 holds a raw ESC byte.
	ack := []byte("MSH|^~\\&|A\x1b|B|C|D|20240101||ACK^A01|ACK1|P|2.5.1\rMSA|AE|CTL1|\\X1B\\\\X0D\\\\X0A\\\r")
	l := startPeer(t, mllp.TLSConfig{}, func(*hl7.Message) *hl7.Message { return hl7.Parse(ack) })
	msg := "MSH|^~\\&|S|F|C|D|20240101||ADT^A01|CTL1|P|2.5.1\r"
	wantTerm := "MSH|^~\\&|A\\x1b|B|C|D|20240101||ACK^A01|ACK1|P|2.5.1\nMSA|AE|CTL1|\\X1B\\\\X0D\\\\X0A\\\n"
	wantErr := "svnfld: errored AE: \\x1b\\x0d\\x0a\n"

	code, out, errs := run([]string{"send", l.Addr().String()}, strings.NewReader(msg), Options{})
	if code != ExitTransport {
		t.Errorf("pipe: exit %d, want 4", code)
	}
	if out != string(ack)+"\n" {
		t.Errorf("pipe stdout = %q, want the exact ack bytes + LF", out)
	}
	if errs != wantErr {
		t.Errorf("pipe stderr = %q, want %q", errs, wantErr)
	}
	assertNoControlBytes(t, "pipe stderr", errs)

	code, out, errs = run([]string{"send", l.Addr().String()}, strings.NewReader(msg), Options{StdoutIsTerminal: true})
	if code != ExitTransport {
		t.Errorf("terminal: exit %d, want 4", code)
	}
	if out != wantTerm {
		t.Errorf("terminal stdout = %q, want %q", out, wantTerm)
	}
	if errs != wantErr {
		t.Errorf("terminal stderr = %q, want %q", errs, wantErr)
	}
	assertNoControlBytes(t, "terminal stdout", out)
	assertNoControlBytes(t, "terminal stderr", errs)
}

// issueNamed writes a server leaf with the given DNS names and IP SANs,
// issued by ca.
func issueNamed(t *testing.T, ca *testCA, dns []string, ips []net.IP) certFiles {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: "probe"},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     dns,
		IPAddresses:  ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	f := certFiles{
		CA:   ca.CA,
		Cert: filepath.Join(ca.dir, "named.pem"),
		Key:  filepath.Join(ca.dir, "named.key"),
	}
	writePEM(t, f.Cert, "CERTIFICATE", der)
	writePEM(t, f.Key, "EC PRIVATE KEY", keyDER)
	return f
}

// TestSendTransportErrorEscapes is task 3.2: Dial and Conn.Send errors go to
// stderr escaped. The spec scenario runs as written: the peer's certificate
// is NOT from the given CA and carries a DNS name with ESC and BEL; dialing
// by name makes the handshake error carry that name, and stderr must show
// the ESC and BEL as visible escapes with no raw control byte.
func TestSendTransportErrorEscapes(t *testing.T) {
	vxu := fixture(t, "vxu_v04.hl7")
	trusted := newTestCA(t)
	evilCA := newTestCA(t)
	evilDNS := []string{"ev\x1b]0;x\x07il.example.com"}

	t.Run("certificate not from the given CA with a hostile DNS name", func(t *testing.T) {
		srv := issueNamed(t, evilCA, evilDNS, nil)
		l := startPeer(t, mllp.TLSConfig{Enabled: true, CertFile: srv.Cert, KeyFile: srv.Key}, (&recorder{}).handle)
		_, port, _ := net.SplitHostPort(l.Addr().String())
		code, _, errs := run([]string{"send", "localhost:" + port, "--tls", "--ca", trusted.CA}, bytes.NewReader(vxu), Options{})
		if code != ExitTransport {
			t.Errorf("exit %d, want 4", code)
		}
		if !strings.Contains(errs, `\x1b`) || !strings.Contains(errs, `\x07`) {
			t.Errorf("stderr should show the DNS name's ESC and BEL as visible escapes: %q", errs)
		}
		assertNoControlBytes(t, "stderr", errs)
	})

	t.Run("send exchange error is escaped too", func(t *testing.T) {
		// The peer never replies: Conn.Send fails; the stderr line must be
		// control-free. (No real Send error carries peer bytes — counts and
		// fixed strings only — so the escaping itself is guarded by
		// TestErrTextEscapes on the shared helper both paths use.)
		l := startPeer(t, mllp.TLSConfig{}, func(*hl7.Message) *hl7.Message { return nil })
		code, _, errs := run([]string{"send", l.Addr().String(), "--timeout", "200ms"}, bytes.NewReader(vxu), Options{})
		if code != ExitTransport || !strings.Contains(errs, "timed out") {
			t.Errorf("exit %d err %q", code, errs)
		}
		assertNoControlBytes(t, "stderr", errs)
	})
}

// TestListenEscapes is task 3.3: on a terminal each segment takes one line
// with control characters escaped; on a pipe the bytes are exact; an --out
// file always holds the exact bytes.
func TestListenEscapes(t *testing.T) {
	msg := []byte("MSH|^~\\&|A|B|C|D|20240101||ADT^A01|ESC1|P|2.5.1\rPID|1||\x1b]0;x\x07\r")
	wantTerm := "MSH|^~\\&|A|B|C|D|20240101||ADT^A01|ESC1|P|2.5.1\nPID|1||\\x1b]0;x\\x07\n"

	t.Run("terminal", func(t *testing.T) {
		l := startListen(t, true)
		r, err := sendTo(t, l.addr, mllp.TLSConfig{}, msg)
		if err != nil || r.Class != mllp.Accepted {
			t.Fatalf("%v %+v", err, r)
		}
		if code := l.stop(t); code != ExitOK {
			t.Errorf("exit %d", code)
		}
		if l.stdout.String() != wantTerm {
			t.Errorf("stdout = %q, want %q", l.stdout.String(), wantTerm)
		}
		assertNoControlBytes(t, "stdout", l.stdout.String())
	})

	t.Run("pipe", func(t *testing.T) {
		l := startListen(t, false)
		if _, err := sendTo(t, l.addr, mllp.TLSConfig{}, msg); err != nil {
			t.Fatal(err)
		}
		l.stop(t)
		if l.stdout.String() != string(msg)+"\n" {
			t.Errorf("stdout = %q, want the exact message bytes + LF", l.stdout.String())
		}
	})

	t.Run("store failure with ESC in the out dir name is escaped", func(t *testing.T) {
		// The --out directory name holds ESC and BEL. The directory is
		// removed after startup (prepareOutDir already proved it writable),
		// so the per-message write fails with an error that names the
		// directory — peer-adjacent text that must arrive escaped.
		dir := filepath.Join(t.TempDir(), "cap\x1b]0;x\x07")
		l := startListen(t, false, "--out", dir)
		if err := os.Remove(dir); err != nil {
			t.Fatal(err)
		}
		r, err := sendTo(t, l.addr, mllp.TLSConfig{}, fixture(t, "vxu_v04.hl7"))
		if err != nil {
			t.Fatal(err)
		}
		if r.Class != mllp.Errored || r.Code != mllp.AE {
			t.Fatalf("want AE for a failed store, got %+v", r)
		}
		l.stop(t)
		if !strings.Contains(l.stderr.String(), `\x1b`) || !strings.Contains(l.stderr.String(), `\x07`) {
			t.Errorf("stderr should show the dir name's ESC and BEL escaped: %q", l.stderr.String())
		}
		assertNoControlBytes(t, "stderr", l.stderr.String())
	})

	t.Run("out file is exact on a terminal", func(t *testing.T) {
		dir := t.TempDir()
		l := startListen(t, true, "--out", dir)
		if _, err := sendTo(t, l.addr, mllp.TLSConfig{}, msg); err != nil {
			t.Fatal(err)
		}
		l.stop(t)
		if l.stdout.String() != "" {
			t.Errorf("stdout should be empty with --out: %q", l.stdout.String())
		}
		names := dirNames(t, dir)
		if len(names) != 1 || !strings.HasSuffix(names[0], "_ESC1.hl7") {
			t.Fatalf("files = %v", names)
		}
		b, _ := os.ReadFile(filepath.Join(dir, names[0]))
		if !bytes.Equal(b, msg) {
			t.Errorf("file holds %q, want the exact message bytes %q", b, msg)
		}
	})
}

// TestLockedWriterEscapes guards the listen error log: peer-caused lines are
// escaped unconditionally, keeping their trailing line feed.
func TestLockedWriterEscapes(t *testing.T) {
	var mu sync.Mutex
	var buf bytes.Buffer
	lw := lockedWriter{w: &buf, mu: &mu}
	in := []byte("frame from \x1b]0;evil\x07 peer\r\n")
	n, err := lw.Write(in)
	if err != nil || n != len(in) {
		t.Fatalf("Write = %d, %v; want %d, nil", n, err, len(in))
	}
	if want := "frame from \\x1b]0;evil\\x07 peer\n"; buf.String() != want {
		t.Errorf("log line = %q, want %q", buf.String(), want)
	}
}

// TestExistingBehaviorCoverage is task 4.3: the scenarios that state
// behavior that exists today.
func TestExistingBehaviorCoverage(t *testing.T) {
	t.Run("nonstandard escape character with and without --raw", func(t *testing.T) {
		// The message declares ! as its escape character, so !T! decodes
		// to the subcomponent separator &.
		stdin := "MSH|^~!&|A\rPID|1||a!T!b"
		runTable(t, []runCase{
			{name: "decoded", args: []string{"PID-3"}, stdin: stdin, wantOut: "a&b\n"},
			{name: "raw", args: []string{"PID-3", "--raw"}, stdin: stdin, wantOut: "a!T!b\n"},
		})
	})

	t.Run("diagnostic about an identifier that contains ESC", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		exit := Run([]string{"PID-1"}, strings.NewReader("MSH|^~\\&|A\rP\x1bD|1\r"), &stdout, &stderr, Options{})
		if exit != ExitNoMatch {
			t.Errorf("exit %d, want 1", exit)
		}
		if !strings.Contains(stderr.String(), "unusualSegmentIdentifier") || !strings.Contains(stderr.String(), `P\x1bD`) {
			t.Errorf("stderr = %q", stderr.String())
		}
		assertNoControlBytes(t, "stderr", stderr.String())
	})

	t.Run("message with no control ID gets a time-only file name", func(t *testing.T) {
		pinClock(t)
		dir := t.TempDir()
		l := startListen(t, false, "--out", dir)
		if _, err := sendTo(t, l.addr, mllp.TLSConfig{}, []byte("PID|1||123\r")); err != nil {
			t.Fatal(err)
		}
		l.stop(t)
		names := dirNames(t, dir)
		if len(names) != 1 || names[0] != "20240102T030405.678901Z.hl7" {
			t.Fatalf("files = %v", names)
		}
		b, _ := os.ReadFile(filepath.Join(dir, names[0]))
		if string(b) != "PID|1||123\r" {
			t.Errorf("file holds %q", b)
		}
	})
}
