package tui

import (
	"bytes"
	"context"
	"fmt"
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

// peer is a loopback MLLP listener that records what it received.
type peer struct {
	mu    sync.Mutex
	msgs  [][]byte
	reply func(*hl7.Message) *hl7.Message
	addr  string
}

func startPeer(t *testing.T, reply func(*hl7.Message) *hl7.Message) *peer {
	t.Helper()
	p := &peer{reply: reply}
	l, err := mllp.Listen(context.Background(), "127.0.0.1:0", mllp.TLSConfig{}, func(m *hl7.Message) *hl7.Message {
		p.mu.Lock()
		p.msgs = append(p.msgs, append([]byte(nil), m.Source...))
		p.mu.Unlock()
		return p.reply(m)
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = l.Serve() }()
	t.Cleanup(func() { _ = l.Close() })
	p.addr = l.Addr().String()
	return p
}

func (p *peer) received() [][]byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([][]byte(nil), p.msgs...)
}

func ackWith(code mllp.Code) func(*hl7.Message) *hl7.Message {
	return func(m *hl7.Message) *hl7.Message {
		return hl7.Parse(mllp.BuildACK(m, code, ""))
	}
}

// sendTo drives the send flow to completion and returns the resulting model.
func sendTo(t *testing.T, m Model, addr string) Model {
	t.Helper()
	m, _ = press(m, "s")
	if m.focus != focusPrompt || m.promptKind != promptSendTarget {
		t.Fatalf("focus %v kind %v; want the send-target prompt", m.focus, m.promptKind)
	}
	m, _ = retype(m, addr)
	m, cmd := press(m, "enter")
	if cmd == nil {
		t.Fatalf("no send command (focus %v, notice %q)", m.focus, m.notice)
	}
	if !m.sending {
		t.Error("the sending flag was not set")
	}
	next, _ := m.Update(cmd())
	out := next.(Model)
	if out.sending {
		t.Error("the sending flag survived the result")
	}
	return out
}

func TestSendTargetPrompt(t *testing.T) {
	t.Run("malformed target keeps the prompt open", func(t *testing.T) {
		m, _ := press(openModel(parseFixture(t, "vxu_v04.hl7"), "", ""), "s")
		m, _ = retype(m, "localhost")
		m, cmd := press(m, "enter")
		if cmd != nil {
			t.Error("a malformed target started a send")
		}
		if m.focus != focusPrompt {
			t.Errorf("focus %v; the prompt must stay open", m.focus)
		}
		if !strings.Contains(m.notice, "host:port") {
			t.Errorf("notice = %q", m.notice)
		}
		if m.sending {
			t.Error("sending flag set for a malformed target")
		}
	})

	t.Run("esc opens no connection", func(t *testing.T) {
		m, _ := press(openModel(parseFixture(t, "vxu_v04.hl7"), "", ""), "s")
		m, _ = retype(m, "127.0.0.1:1")
		m, cmd := press(m, "esc")
		if cmd != nil || m.sending {
			t.Error("esc started a send")
		}
		if m.focus != focusTree {
			t.Errorf("focus %v after esc", m.focus)
		}
		if m.lastTarget != "" {
			t.Errorf("a cancelled target was remembered: %q", m.lastTarget)
		}
	})

	t.Run("the session's last target is prefilled", func(t *testing.T) {
		p := startPeer(t, ackWith(mllp.AA))
		m := sendTo(t, openModel(parseFixture(t, "vxu_v04.hl7"), "", ""), p.addr)
		m, _ = press(m, "s")
		if m.prompt.Value() != p.addr {
			t.Errorf("prompt prefilled with %q, want %q", m.prompt.Value(), p.addr)
		}
	})
}

func TestSendDeliversTheCurrentBytes(t *testing.T) {
	t.Run("exactly the message source, once", func(t *testing.T) {
		p := startPeer(t, ackWith(mllp.AA))
		msg := parseFixture(t, "vxu_v04.hl7")
		m := sendTo(t, openModel(msg, "vxu_v04.hl7", ""), p.addr)
		got := p.received()
		if len(got) != 1 {
			t.Fatalf("listener received %d messages, want 1", len(got))
		}
		if !bytes.Equal(got[0], msg.Source) {
			t.Errorf("received bytes differ from the message source")
		}
		if m.notice == "" {
			t.Error("no result notice after a send")
		}
	})

	t.Run("unsaved edits are what is sent", func(t *testing.T) {
		p := startPeer(t, ackWith(mllp.AA))
		m := goTo(t, openModel(parseInline(header+"PID|1||123"), "", ""), "PID-3")
		m, _ = press(m, "enter")
		m, _ = retype(m, "999")
		m, _ = press(m, "enter")
		if !m.doc().dirty {
			t.Fatal("setup: not dirty")
		}
		edited := append([]byte(nil), m.doc().msg.Source...)
		sendTo(t, m, p.addr)
		got := p.received()
		if len(got) != 1 || !bytes.Equal(got[0], edited) {
			t.Errorf("listener received %q, want the edited bytes %q", got, edited)
		}
	})

	t.Run("diagnostics do not block sending", func(t *testing.T) {
		p := startPeer(t, ackWith(mllp.AA))
		msg := hl7.Parse([]byte("PID|1||123")) // no MSH: carries diagnostics
		if len(msg.Diagnostics) == 0 {
			t.Fatal("setup: expected diagnostics")
		}
		sendTo(t, openModel(msg, "", ""), p.addr)
		if got := p.received(); len(got) != 1 {
			t.Errorf("listener received %d messages, want 1", len(got))
		}
	})
}

func TestAcknowledgementBecomesAMessage(t *testing.T) {
	tests := []struct {
		name  string
		reply func(*hl7.Message) *hl7.Message
		want  string
	}{
		{"accepted", ackWith(mllp.AA), "accepted"},
		{"errored", ackWith(mllp.AE), "errored"},
		{"rejected", ackWith(mllp.AR), "rejected"},
		{
			name: "no MSA",
			reply: func(*hl7.Message) *hl7.Message {
				return hl7.Parse([]byte("MSH|^~\\&|R|F|S|F|20240101||ACK|9|P|2.5.1"))
			},
			want: "unclassifiable",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := startPeer(t, tc.reply)
			before := parseFixture(t, "vxu_v04.hl7")
			m := goTo(t, openModel(before, "vxu_v04.hl7", ""), "PID-5")
			m = sendTo(t, m, p.addr)

			if len(m.docs) != 2 || m.current != 1 {
				t.Fatalf("docs %d current %d; want the ACK appended and shown", len(m.docs), m.current)
			}
			d := m.doc()
			if d.ackOf != 0 {
				t.Errorf("ackOf = %d, want 0", d.ackOf)
			}
			v := view(m)
			if !strings.Contains(v, tc.want) {
				t.Errorf("status line lacks %q:\n%s", tc.want, strings.SplitN(v, "\n", 2)[0])
			}
			if !strings.Contains(v, "2 of 2") {
				t.Errorf("status line lacks the message count:\n%s", strings.SplitN(v, "\n", 2)[0])
			}
			if tc.name == "accepted" {
				// The ACK is a real message: its tree resolves MSA-2.
				if got := valueAt(t, d.msg, "MSA-2"); got == "" {
					t.Error("MSA-2 is not resolvable on the ACK document")
				}
				if !strings.Contains(v, "MSA") {
					t.Errorf("the ACK's tree is not shown:\n%s", v)
				}
			}

			// Esc returns to the message that was acknowledged, intact.
			m, _ = press(m, "esc")
			if m.current != 0 {
				t.Fatalf("esc left current at %d, want 0", m.current)
			}
			if selectedPath(m) != "PID-5" {
				t.Errorf("selection is %s, want PID-5", selectedPath(m))
			}
			if !bytes.Equal(m.doc().msg.Source, before.Source) {
				t.Error("the original message changed")
			}
		})
	}
}

func TestSendFailuresLeaveTheViewerRunning(t *testing.T) {
	t.Run("connection refused", func(t *testing.T) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := l.Addr().String()
		_ = l.Close() // nothing listens there now

		msg := parseFixture(t, "vxu_v04.hl7")
		m := sendTo(t, openModel(msg, "vxu_v04.hl7", ""), addr)
		if len(m.docs) != 1 {
			t.Errorf("%d documents; a failed send must append nothing", len(m.docs))
		}
		if !strings.Contains(m.notice, addr) || !strings.Contains(m.notice, "failed") {
			t.Errorf("notice = %q, want the target and the failure", m.notice)
		}
		if m.quitting {
			t.Error("a failed send quit the viewer")
		}
		if !bytes.Equal(m.doc().msg.Source, msg.Source) {
			t.Error("the open message changed")
		}
	})

	t.Run("timeout", func(t *testing.T) {
		// Accept connections and never reply.
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				t.Cleanup(func() { _ = c.Close() })
			}
		}()

		addr := l.Addr().String()
		m := openModel(parseFixture(t, "vxu_v04.hl7"), "", "")
		m.sendTimeout = 300 * time.Millisecond
		m = sendTo(t, m, addr)
		if len(m.docs) != 1 {
			t.Errorf("%d documents after a timeout, want 1", len(m.docs))
		}
		if !strings.Contains(m.notice, addr) || !strings.Contains(m.notice, "failed") {
			t.Errorf("notice = %q, want the target and the failure", m.notice)
		}
		if m.quitting {
			t.Error("a timeout quit the viewer")
		}
	})
}

// blockedSend puts the model into the in-flight state without completing it,
// returning the model and the pending send command.
func blockedSend(t *testing.T, m Model, addr string) Model {
	t.Helper()
	m, _ = press(m, "s")
	m, _ = retype(m, addr)
	m, cmd := press(m, "enter")
	if cmd == nil || !m.sending {
		t.Fatal("send did not start")
	}
	return m
}

func TestSendInFlightBlocksMutatingKeys(t *testing.T) {
	orig := append([]byte(header+"PID|1||123"), '\n')
	path := tempMessage(t, "msg.hl7", orig)
	p := startPeer(t, ackWith(mllp.AA))

	base := goTo(t, openModel(firstMessage(t, orig), path, ""), "PID-3")
	inFlight := blockedSend(t, base, p.addr)

	for _, k := range []string{"enter", "w", "s", "q"} {
		m, cmd := press(inFlight, k)
		if m.focus != focusTree {
			t.Errorf("%q opened %v mid-send", k, m.focus)
		}
		if m.notice != sendingNotice {
			t.Errorf("%q mid-send: notice %q, want the in-progress notice", k, m.notice)
		}
		if m.quitting || (k == "q" && cmd != nil) {
			t.Errorf("%q quit mid-send", k)
		}
		if got := readFile(t, path); !bytes.Equal(got, orig) {
			t.Errorf("%q wrote the file mid-send", k)
		}
	}

	// Navigation still works. The path is captured first: documents are
	// shared by pointer across model copies, so the "before" reading has to
	// be taken before the key is pressed.
	beforePath := selectedPath(inFlight)
	moved, _ := press(inFlight, "up")
	if selectedPath(moved) == beforePath {
		t.Errorf("navigation is blocked mid-send (still on %s)", beforePath)
	}
	// Ctrl-C still quits.
	quit, cmd := press(inFlight, "ctrl+c")
	if cmd == nil || !quit.quitting {
		t.Error("ctrl+c did not quit mid-send")
	}
}

func TestSwitchingDocumentsClearsTheFilter(t *testing.T) {
	p := startPeer(t, ackWith(mllp.AA))
	m := openModel(parseFixture(t, "vxu_v04.hl7"), "vxu_v04.hl7", "")
	m, _ = press(m, "/")
	m, _ = press(m, "PID")
	m, _ = press(m, "enter") // keep the filter applied, back to the tree
	if m.filter.Value() == "" || m.doc().tree.matched == nil {
		t.Fatal("setup: the filter is not applied")
	}
	m = sendTo(t, m, p.addr)
	if m.filter.Value() != "" {
		t.Errorf("the filter query %q survived onto the ACK document", m.filter.Value())
	}
	if m.doc().tree.matched != nil {
		t.Error("the ACK document carries match state from another document")
	}
	if v := view(m); strings.Contains(v, `filter "PID"`) {
		t.Errorf("a stale filter is rendered over the ACK:\n%s", strings.SplitN(v, "\n", 3)[2])
	}
}

func TestSaveStaysInPlaceAfterASend(t *testing.T) {
	p := startPeer(t, ackWith(mllp.AA))
	orig := append([]byte(header+"PID|1||123"), '\n')
	path := tempMessage(t, "msg.hl7", orig)

	m := goTo(t, openModel(firstMessage(t, orig), path, ""), "PID-3")
	m, _ = press(m, "enter")
	m, _ = retype(m, "999")
	m, _ = press(m, "enter")
	m = sendTo(t, m, p.addr) // the doc list grows to 2

	// On the ACK, w must prompt rather than touch the source file.
	m, _ = press(m, "w")
	if m.focus != focusPrompt {
		t.Errorf("w on an ACK did not prompt (focus %v)", m.focus)
	}
	out := filepath.Join(t.TempDir(), "ack.hl7")
	m, _ = retype(m, out)
	m, _ = press(m, "enter")
	if got := readFile(t, out); !bytes.Equal(got, m.doc().msg.Source) {
		t.Error("the ACK was not written to the prompted path")
	}
	if got := readFile(t, path); !bytes.Equal(got, orig) {
		t.Error("saving the ACK touched the original source file")
	}

	// Back on the input message, w still saves in place even though the
	// document list has grown past one.
	m, _ = press(m, "esc")
	if m.current != 0 {
		t.Fatalf("esc left current at %d", m.current)
	}
	m, _ = press(m, "w")
	if m.focus == focusPrompt {
		t.Fatalf("w prompted for the input message after a send (notice %q)", m.notice)
	}
	got := readFile(t, path)
	if !bytes.Contains(got, []byte("999")) {
		t.Errorf("the edit was not saved in place: %q", got)
	}
	if !bytes.HasSuffix(got, []byte("\n")) {
		t.Errorf("the file's trailing newline was lost: %q", got)
	}
	if m.doc().dirty {
		t.Error("save did not clear the modified marker")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

// batchModel opens the second and third messages of the batch fixture as
// the input: two documents are enough to exercise switching between them,
// and those two differ (the third carries a different PID-7).
func batchModel(t *testing.T) Model {
	t.Helper()
	var msgs []*hl7.Message
	for _, item := range hl7.Ingest(readFile(t, corpusPath("batch.hl7"))) {
		if item.Kind == hl7.ItemMessage {
			msgs = append(msgs, item.Message)
		}
	}
	if len(msgs) < 3 {
		t.Fatalf("batch fixture yields %d messages, want at least 3", len(msgs))
	}
	return openModels(msgs[1:3], "batch.hl7", "")
}

func TestCycleDocuments(t *testing.T) {
	t.Run("tab and shift-tab wrap in both directions", func(t *testing.T) {
		p := startPeer(t, ackWith(mllp.AA))
		m := sendTo(t, batchModel(t), p.addr) // three documents, showing the ACK
		if m.current != 2 {
			t.Fatalf("current %d after send, want 2", m.current)
		}
		for i, want := range []int{0, 1, 2, 0} {
			m, _ = press(m, "tab")
			if m.current != want {
				t.Fatalf("tab #%d: current %d, want %d", i+1, m.current, want)
			}
			if !strings.Contains(view(m), fmt.Sprintf("%d of 3", want+1)) {
				t.Errorf("status line does not read %d of 3:\n%s", want+1, strings.SplitN(view(m), "\n", 2)[0])
			}
		}
		for i, want := range []int{2, 1, 0, 2} {
			m, _ = press(m, "shift+tab")
			if m.current != want {
				t.Fatalf("shift+tab #%d: current %d, want %d", i+1, m.current, want)
			}
		}
	})

	t.Run("every document keeps its own selection", func(t *testing.T) {
		m := goTo(t, batchModel(t), "PID-5")
		m, _ = press(m, "tab")
		if m.current != 1 {
			t.Fatalf("current %d, want 1", m.current)
		}
		m = goTo(t, m, "MSH-10")
		m, _ = press(m, "tab") // back to the first
		if m.current != 0 || selectedPath(m) != "PID-5" {
			t.Errorf("document 1 is on %s (current %d), want PID-5", selectedPath(m), m.current)
		}
		m, _ = press(m, "shift+tab")
		if m.current != 1 || selectedPath(m) != "MSH-10" {
			t.Errorf("document 2 is on %s (current %d), want MSH-10", selectedPath(m), m.current)
		}
	})

	t.Run("a single document is a no-op", func(t *testing.T) {
		m := goTo(t, openModel(parseFixture(t, "vxu_v04.hl7"), "", ""), "PID-5")
		m, _ = press(m, "/")
		m, _ = press(m, "PID")
		m, _ = press(m, "enter")
		m, _ = press(m, "tab")
		if m.current != 0 || m.filter.Value() != "PID" {
			t.Errorf("tab on a single document changed state: current %d, filter %q", m.current, m.filter.Value())
		}
	})

	t.Run("switching clears the filter", func(t *testing.T) {
		m := batchModel(t)
		m, _ = press(m, "/")
		m, _ = press(m, "PID")
		m, _ = press(m, "enter")
		m, _ = press(m, "tab")
		if m.filter.Value() != "" || m.doc().tree.matched != nil {
			t.Errorf("filter %q, matched %v survived a switch", m.filter.Value(), m.doc().tree.matched != nil)
		}
	})

	t.Run("tab does not switch inside the editor or a prompt", func(t *testing.T) {
		m := goTo(t, batchModel(t), "PID-5.1")
		for _, open := range []string{"enter", "w", "s"} {
			opened, _ := press(m, open)
			if opened.focus == focusTree {
				t.Fatalf("%q did not open a state", open)
			}
			moved, _ := press(opened, "tab")
			if moved.current != 0 {
				t.Errorf("tab in the %q state switched documents", open)
			}
		}
	})
}

func TestAckAttachesToTheDocumentItWasSentFrom(t *testing.T) {
	p := startPeer(t, ackWith(mllp.AA))
	m := blockedSend(t, batchModel(t), p.addr) // sending document 0
	m, _ = press(m, "tab")                     // wander off to document 1 mid-send
	if m.current != 1 {
		t.Fatalf("current %d, want 1", m.current)
	}
	next, _ := m.Update(sendResultMsg{target: p.addr, ack: hl7.Parse(mllp.BuildACK(m.docs[0].msg, mllp.AA, ""))})
	m = next.(Model)
	ack := m.doc()
	if ack.ackOf != 0 {
		t.Errorf("ackOf = %d, want 0 — the ACK must attach to the document that was sent", ack.ackOf)
	}
	m, _ = press(m, "esc")
	if m.current != 0 {
		t.Errorf("esc from the ACK went to %d, want 0", m.current)
	}
}

func TestCloseAcknowledgement(t *testing.T) {
	t.Run("x closes the ACK and returns to the acknowledged message", func(t *testing.T) {
		p := startPeer(t, ackWith(mllp.AE))
		m := goTo(t, openModel(parseInline(header+"PID|1||123"), "", ""), "PID-3")
		m, _ = press(m, "enter")
		m, _ = retype(m, "999")
		m, _ = press(m, "enter") // dirty, so the round trip proves state survives
		m = sendTo(t, m, p.addr)
		if v := view(m); !strings.Contains(v, "errored") || !strings.Contains(v, "x close ACK") || !strings.Contains(v, "esc back") {
			t.Fatalf("ACK view lacks the classification or its footer:\n%s", v)
		}
		m, _ = press(m, "x")
		if len(m.docs) != 1 || m.current != 0 {
			t.Fatalf("docs %d current %d after close, want 1 and 0", len(m.docs), m.current)
		}
		if selectedPath(m) != "PID-3" || !m.doc().dirty {
			t.Errorf("original not intact: selection %s, dirty %v", selectedPath(m), m.doc().dirty)
		}
		if v := view(m); strings.Contains(v, " of ") || strings.Contains(v, "x close") {
			t.Errorf("status or footer still shows ACK state:\n%s", v)
		}
		// The loop the key exists for: edit and resend.
		m, _ = press(m, "enter")
		m, _ = retype(m, "1000")
		m, _ = press(m, "enter")
		m = sendTo(t, m, p.addr)
		if len(m.docs) != 2 || m.doc().ackOf != 0 {
			t.Errorf("resend: docs %d ackOf %d, want 2 and 0", len(m.docs), m.doc().ackOf)
		}
	})

	t.Run("input messages do not close", func(t *testing.T) {
		m := batchModel(t)
		m, _ = press(m, "x")
		if len(m.docs) != 2 || m.notice == "" {
			t.Errorf("x on an input message: docs %d, notice %q", len(m.docs), m.notice)
		}
		if strings.Contains(view(m), "x close") {
			t.Error("the footer offers close on an input message")
		}
	})

	t.Run("refused while a send is in flight", func(t *testing.T) {
		p := startPeer(t, ackWith(mllp.AA))
		m := sendTo(t, openModel(parseFixture(t, "vxu_v04.hl7"), "", ""), p.addr) // on the ACK
		m = blockedSend(t, m, p.addr)                                             // sending the ACK itself
		m, _ = press(m, "x")
		if len(m.docs) != 2 || m.notice != sendingNotice {
			t.Errorf("x mid-send: docs %d, notice %q", len(m.docs), m.notice)
		}
	})

	t.Run("closing one ACK keeps the others attached", func(t *testing.T) {
		p := startPeer(t, ackWith(mllp.AA))
		m := sendTo(t, batchModel(t), p.addr) // [m0, m1, ack2(of 0)]
		m, _ = press(m, "tab")                // to m0
		m, _ = press(m, "tab")                // to m1
		m = sendTo(t, m, p.addr)              // [m0, m1, ack2(of 0), ack3(of 1)]
		m, _ = press(m, "shift+tab")          // to ack2
		if m.doc().ackOf != 0 {
			t.Fatalf("setup: on ackOf %d, want 0", m.doc().ackOf)
		}
		m, _ = press(m, "x") // → [m0, m1, ack(of 1)], showing m0
		if len(m.docs) != 3 || m.current != 0 {
			t.Fatalf("docs %d current %d, want 3 and 0", len(m.docs), m.current)
		}
		if got := m.docs[2].ackOf; got != 1 {
			t.Errorf("surviving ACK points at %d, want 1", got)
		}
		m, _ = press(m, "shift+tab", "esc") // to the surviving ACK, then back
		if m.current != 1 {
			t.Errorf("esc from the surviving ACK went to %d, want 1", m.current)
		}
	})

	t.Run("an ACK of a closed ACK collapses onto its origin", func(t *testing.T) {
		p := startPeer(t, ackWith(mllp.AA))
		m := sendTo(t, openModel(parseFixture(t, "vxu_v04.hl7"), "", ""), p.addr) // [m0, a1(of 0)]
		m = sendTo(t, m, p.addr)                                                  // [m0, a1, a2(of 1)]
		m, _ = press(m, "shift+tab")                                              // to a1
		m, _ = press(m, "x")                                                      // → [m0, a2], showing m0
		if len(m.docs) != 2 || m.current != 0 || m.docs[1].ackOf != 0 {
			t.Errorf("docs %d current %d ackOf %d; want 2, 0, 0", len(m.docs), m.current, m.docs[1].ackOf)
		}
	})

	t.Run("a filter on the ACK does not leak onto the origin", func(t *testing.T) {
		p := startPeer(t, ackWith(mllp.AA))
		m := sendTo(t, openModel(parseFixture(t, "vxu_v04.hl7"), "", ""), p.addr)
		m, _ = press(m, "/")
		m, _ = press(m, "MSA")
		m, _ = press(m, "enter")
		m, _ = press(m, "x")
		if m.filter.Value() != "" || m.doc().tree.matched != nil {
			t.Errorf("filter %q / matched %v leaked onto the origin", m.filter.Value(), m.doc().tree.matched != nil)
		}
	})
}

func TestAckArrivingDuringFilterTyping(t *testing.T) {
	p := startPeer(t, ackWith(mllp.AA))
	m := blockedSend(t, openModel(parseFixture(t, "vxu_v04.hl7"), "", ""), p.addr)
	m, _ = press(m, "/")
	m, _ = press(m, "MS")
	if m.focus != focusFilter {
		t.Fatal("setup: the filter input is not open")
	}
	next, _ := m.Update(sendResultMsg{target: p.addr, ack: hl7.Parse(mllp.BuildACK(m.docs[0].msg, mllp.AA, ""))})
	m = next.(Model)
	if m.focus != focusTree || m.filter.Value() != "" {
		t.Errorf("after the ACK arrived: focus %v filter %q; want the tree with the filter cleared", m.focus, m.filter.Value())
	}
	m, _ = press(m, "/")
	m, _ = press(m, "MSA")
	if m.filter.Value() != "MSA" || m.doc().tree.matched == nil {
		t.Errorf("the filter is dead after the ACK arrived: value %q", m.filter.Value())
	}
}

func TestEscFromAckKeepsTheOriginModified(t *testing.T) {
	p := startPeer(t, ackWith(mllp.AA))
	m := goTo(t, openModel(parseInline(header+"PID|1||123"), "", ""), "PID-3")
	m, _ = press(m, "enter")
	m, _ = retype(m, "999")
	m, _ = press(m, "enter")
	m = sendTo(t, m, p.addr)
	m, _ = press(m, "esc")
	if m.current != 0 || !m.doc().dirty || !strings.Contains(view(m), "modified") {
		t.Errorf("after esc: current %d dirty %v; the origin must still show as modified", m.current, m.doc().dirty)
	}
}

func TestAckKeepsItsStateWhenCycledBackTo(t *testing.T) {
	p := startPeer(t, ackWith(mllp.AA))
	m := sendTo(t, openModel(parseFixture(t, "vxu_v04.hl7"), "", ""), p.addr)
	m = goTo(t, m, "MSA-2")
	m, _ = press(m, "tab") // to the original
	if m.current != 0 {
		t.Fatalf("current %d, want 0", m.current)
	}
	m, _ = press(m, "shift+tab") // back to the ACK
	if m.current != 1 || selectedPath(m) != "MSA-2" {
		t.Errorf("ACK reached again at current %d on %s, want 1 on MSA-2", m.current, selectedPath(m))
	}
}
