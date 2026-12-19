package cli

import (
	"io"

	"github.com/austinmoody/svnfld/hl7"
)

// writeQuery prints one line per match of the path in each message, in
// order, and returns the number of matches. Values are escape-decoded unless
// raw is set; a whole-segment match is always its source bytes.
func writeQuery(w io.Writer, messages []*hl7.Message, path hl7.Path, raw bool) int {
	matched := 0
	for _, m := range messages {
		for _, match := range m.Resolve(path) {
			matched++
			if raw || match.Field == 0 {
				_, _ = w.Write(m.Raw(match.Span))
			} else {
				_, _ = io.WriteString(w, m.Value(match.Span))
			}
			_, _ = io.WriteString(w, "\n")
		}
	}
	return matched
}
