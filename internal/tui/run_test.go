package tui

import (
	"bytes"
	"errors"
	"os"
	"testing"

	"github.com/austinmoody/svnfld/hl7"
	"github.com/austinmoody/svnfld/internal/cli"
)

func TestRunCannotOpenTerminal(t *testing.T) {
	var stdout, stderr bytes.Buffer
	open := func() (*os.File, error) { return nil, errors.New("no tty") }
	code := run(cli.ViewerInput{Messages: []*hl7.Message{hl7.Parse(nil)}}, open, &stdout, &stderr)
	if code != 2 {
		t.Errorf("exit %d, want 2", code)
	}
	if !bytes.Contains(stderr.Bytes(), []byte("cannot open terminal for input: no tty")) {
		t.Errorf("stderr %q", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout written: %q", stdout.String())
	}
}
