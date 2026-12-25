package cli

import (
	"io"

	"github.com/austinmoody/svnfld/hl7"
	"github.com/austinmoody/svnfld/internal/termtext"
)

// writeQuery prints one line per match of the path in each message, in
// order, and returns the number of matches. Values are escape-decoded unless
// raw is set; a whole-segment match is always its source bytes. When the
// terminal flag is set, the match's bytes are escaped so message text cannot
// control the terminal; in a pipe the bytes are written exactly.
func writeQuery(w io.Writer, messages []*hl7.Message, path hl7.Path, raw, terminal bool) int {
	matched := 0
	for _, m := range messages {
		for _, match := range m.Resolve(path) {
			matched++
			var b []byte
			if raw || match.Field == 0 {
				b = m.Raw(match.Span)
			} else {
				b = []byte(m.Value(match.Span))
			}
			if terminal {
				_, _ = io.WriteString(w, termtext.Value(b))
			} else {
				_, _ = w.Write(b)
			}
			_, _ = io.WriteString(w, "\n")
		}
	}
	return matched
}
