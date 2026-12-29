package hl7

import (
	"strings"
	"testing"
)

// BenchmarkFlood parses messages whose worst-case delimiter floods a single
// field or segment at 1 MiB, the shape that dominates parser memory. Run with:
//
//	go test ./hl7 -run '^$' -bench Flood -benchmem
func BenchmarkFlood(b *testing.B) {
	const size = 1 << 20 // 1 MiB
	header := "MSH|^~\\&|A|B|C|D|20240101||ADT^A01|1|P|2.5.1\r"
	cases := []struct {
		name string
		msg  []byte
	}{
		// 1 MiB field of the repetition delimiter ~: one field, ~1 MiB reps.
		{name: "Repetition", msg: []byte(header + "PID|" + strings.Repeat("~", size) + "\r")},
		// 1 MiB field of the component delimiter ^: one field, ~1 MiB components.
		{name: "Component", msg: []byte(header + "PID|" + strings.Repeat("^", size) + "\r")},
		// 1 MiB segment of the field delimiter |: one segment, ~1 MiB fields.
		{name: "Field", msg: []byte(header + "PID" + strings.Repeat("|", size) + "\r")},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(tc.msg)))
			for i := 0; i < b.N; i++ {
				Parse(tc.msg)
			}
		})
	}
}
