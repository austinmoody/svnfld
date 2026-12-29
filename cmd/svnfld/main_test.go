package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
)

// TestResolveVersion covers the --version precedence: the ldflags value
// verbatim, then the VCS stamp of a local build, then the module version of
// a go install binary (leading "v" trimmed), else "dev".
func TestResolveVersion(t *testing.T) {
	rev := "019a46eafcd9a1b2c3d4e5f6a7b8c9d0e1f2a3b4"
	bi := func(main string, settings ...debug.BuildSetting) *debug.BuildInfo {
		return &debug.BuildInfo{Main: debug.Module{Version: main}, Settings: settings}
	}
	vcs := debug.BuildSetting{Key: "vcs.revision", Value: rev}
	dirty := debug.BuildSetting{Key: "vcs.modified", Value: "true"}

	tests := []struct {
		name     string
		injected string
		info     *debug.BuildInfo
		want     string
	}{
		{"ldflags wins over vcs", "1.2.3", bi("(devel)", vcs), "1.2.3"},
		{"ldflags used verbatim", "v9.9.9-custom", bi("v0.1.0"), "v9.9.9-custom"},
		{"nil build info", "", nil, "dev"},
		{"empty everything", "", bi(""), "dev"},
		{"devel module, no vcs", "", bi("(devel)"), "dev"},
		{"module version, no vcs", "", bi("v0.1.0"), "0.1.0"},
		{"pseudo-version, no vcs", "", bi("v0.0.0-20261225160533-019a46eafcd9"), "0.0.0-20261225160533-019a46eafcd9"},
		{"vcs beats module version", "", bi("v0.1.0", vcs), "dev-019a46eafcd9"},
		{"vcs beats pseudo-version", "", bi("v0.0.0-20261225160533-019a46eafcd9", vcs), "dev-019a46eafcd9"},
		{"dirty tree", "", bi("(devel)", vcs, dirty), "dev-019a46eafcd9-dirty"},
		{"short revision", "", bi("(devel)", debug.BuildSetting{Key: "vcs.revision", Value: "abc"}), "dev-abc"},
		{"injected dev falls through", "dev", bi("v0.1.0"), "0.1.0"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveVersion(tc.info, tc.injected); got != tc.want {
				t.Errorf("resolveVersion() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestBinaryVersionChannels builds the real binary the way two install
// channels do and checks --version: no ldflags and no VCS stamp prints
// "dev"; an ldflags value prints verbatim.
func TestBinaryVersionChannels(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary; skipped under -short")
	}
	line := " — Sevenfold, an HL7v2 viewer, editor, and query tool\n"
	tests := []struct {
		name  string
		extra []string
		want  string
	}{
		{"no build info", []string{"-buildvcs=false"}, "svnfld dev" + line},
		{"ldflags", []string{"-buildvcs=false", "-ldflags", "-X main.version=1.2.3"}, "svnfld 1.2.3" + line},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			bin := filepath.Join(t.TempDir(), "svnfld")
			args := append([]string{"build"}, tc.extra...)
			args = append(args, "-o", bin, ".")
			if out, err := exec.Command("go", args...).CombinedOutput(); err != nil {
				t.Fatalf("build: %v\n%s", err, out)
			}
			out, err := exec.Command(bin, "--version").Output()
			if err != nil {
				t.Fatal(err)
			}
			if string(out) != tc.want {
				t.Errorf("--version = %q, want %q", out, tc.want)
			}
		})
	}
}

// TestBinaryAgainstVXU is the project brief §8 gate: CLI query mode works against
// vxu_v04.hl7 through the real binary.
func TestBinaryAgainstVXU(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary; skipped under -short")
	}
	bin := filepath.Join(t.TempDir(), "svnfld")
	build := exec.Command("go", "build", "-ldflags", "-X main.version=test", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	fixture := filepath.Join("..", "..", "testdata", "corpus", "vxu_v04.hl7")

	tests := []struct {
		name     string
		args     []string
		wantOut  string
		wantHas  []string
		wantExit int
	}{
		{name: "version", args: []string{"--version"}, wantOut: "svnfld test — Sevenfold, an HL7v2 viewer, editor, and query tool\n"},
		{name: "MSH-9.1", args: []string{"MSH-9.1", "-f", fixture}, wantOut: "VXU\n"},
		{name: "PID-5.1", args: []string{"PID-5.1", "-f", fixture}, wantOut: "Snow\n"},
		{name: "OBX[*]-3.1", args: []string{"OBX[*]-3.1", "-f", fixture}, wantOut: "64994-7\n30956-7\n29768-9\n29769-7\n"},
		{name: "json", args: []string{"--json", "-f", fixture}, wantHas: []string{`"MSH.9.1":"VXU"`, `"PID.5.1":"Snow"`, `"OBX[2].3.1":"30956-7"`}},
		{name: "no match", args: []string{"ZZZ-1", "-f", fixture}, wantOut: "", wantExit: 1},
		// With stdout redirected (as here) there is no terminal, so a file
		// with no path is a usage error, never the viewer.
		{name: "file without path and no terminal", args: []string{"-f", fixture}, wantOut: "", wantExit: 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(bin, tc.args...)
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err := cmd.Run()
			exit := 0
			if ee, ok := err.(*exec.ExitError); ok {
				exit = ee.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			if exit != tc.wantExit {
				t.Errorf("exit %d, want %d; stderr %q", exit, tc.wantExit, stderr.String())
			}
			if tc.wantHas == nil && stdout.String() != tc.wantOut {
				t.Errorf("stdout %q, want %q", stdout.String(), tc.wantOut)
			}
			for _, s := range tc.wantHas {
				if !strings.Contains(stdout.String(), s) {
					t.Errorf("stdout %q lacks %q", stdout.String(), s)
				}
			}
		})
	}

	// Piped stdin, as in `cat msg.hl7 | svnfld PID-5.1`.
	src, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "PID-5.1")
	cmd.Stdin = bytes.NewReader(src)
	out, err := cmd.Output()
	if err != nil || string(out) != "Snow\n" {
		t.Errorf("piped: %q, %v", out, err)
	}

	// A message holding an OSC 52 sequence: through a pipe (as here) the
	// exact bytes come out, ESC included. On a terminal the same query shows
	// \x1b instead (covered by the internal/cli tests with StdoutIsTerminal).
	osc := []byte("MSH|^~\\&|A|B|C|D|20240101||ADT^A01|1|P|2.5.1\rPID|1||A\x1b]52;c;aGk=\x07B\r")
	oscFile := filepath.Join(t.TempDir(), "osc.hl7")
	if err := os.WriteFile(oscFile, osc, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command(bin, "PID-3", "-f", oscFile)
	out, err = cmd.Output()
	if err != nil || string(out) != "A\x1b]52;c;aGk=\x07B\n" {
		t.Errorf("pipe query of OSC message: %q, %v", out, err)
	}
}

// TestIsTerminal covers the character-device check that decides terminal
// output: a character device (a terminal, and /dev/null) counts, a pipe and
// a regular file do not.
func TestIsTerminal(t *testing.T) {
	devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = devNull.Close() }()
	if !isTerminal(devNull) {
		t.Errorf("isTerminal(%s) = false, want true for a character device", os.DevNull)
	}
	f, err := os.CreateTemp(t.TempDir(), "file")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if isTerminal(f) {
		t.Errorf("isTerminal(regular file) = true, want false")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close(); _ = w.Close() }()
	if isTerminal(r) || isTerminal(w) {
		t.Errorf("isTerminal(pipe) = true, want false")
	}
}
