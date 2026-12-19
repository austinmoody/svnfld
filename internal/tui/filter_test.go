package tui

import (
	"strings"
	"testing"
)

func TestMatchNodes(t *testing.T) {
	d := dict(t, "2.5.1")
	vxu := buildTree(parseFixture(t, "vxu_v04.hl7"), d, false)
	tests := []struct {
		name    string
		tr      *tree
		query   string
		wantAll []string // every matched path must be in this set, and each of these must match
		wantNot []string
	}{
		{name: "value match", tr: vxu, query: "snow",
			wantAll: []string{"PID-5.1"}, wantNot: []string{"PID-6.1", "PID", "PID-5", "OBX[1]"}},
		{name: "path match", tr: vxu, query: "rxa-5",
			wantAll: []string{"RXA-5", "RXA-5.1", "RXA-5.2", "RXA-5.3"}, wantNot: []string{"RXA-4", "RXA", "RXA-50"}},
		{name: "mixed case", tr: vxu, query: "LaM", wantAll: []string{"PID-6.1", "NK1-2.1"}},
		{name: "no hits", tr: vxu, query: "zzzz-not-here"},
		{name: "subcomponent only", tr: buildTree(parseInline(header+"ZZY|X^A&B"), d, false), query: "b",
			wantAll: []string{"ZZY-1.2.2", "MSH-4"}, wantNot: []string{"ZZY", "ZZY-1"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			matched := matchNodes(tc.tr, tc.query, false)
			var got []string
			for i, m := range matched {
				if m {
					got = append(got, tc.tr.pathString(i))
				}
			}
			for _, want := range tc.wantAll {
				if !contains(got, want) {
					t.Errorf("%s did not match; matched %q", want, got)
				}
			}
			for _, not := range tc.wantNot {
				if contains(got, not) {
					t.Errorf("%s matched but must not", not)
				}
			}
			if tc.wantAll == nil && countMatches(matched) != 0 {
				t.Errorf("expected no matches, got %q", got)
			}
			if tc.query == "snow" {
				for _, p := range got {
					if !strings.HasPrefix(p, "PID-5.") {
						t.Errorf("unexpected match %s for snow", p)
					}
				}
			}
		})
	}
	if matchNodes(vxu, "", false) != nil {
		t.Error("empty query must mean no filter")
	}
}

func TestFilterKeepsAncestorsAndOpensThem(t *testing.T) {
	msg := parseInline(header + "ZZY|X^A&B\nPID|1")
	s := newState(t, msg, false)
	s.matched = matchNodes(s.tree, "b", false)
	s.refresh()
	got := paths(s)
	want := []string{"MSH", "MSH-4", "ZZY", "ZZY-1", "ZZY-1.2", "ZZY-1.2.2"}
	if !equalStrings(got, want) {
		t.Errorf("filtered rows %q, want %q", got, want)
	}
	// Clearing the filter restores the closed state of ZZY-1.
	s.matched = nil
	s.refresh()
	for _, p := range paths(s) {
		if strings.HasPrefix(p, "ZZY-1.") {
			t.Errorf("%s visible after the filter cleared", p)
		}
	}
}

func TestFilterSkipsHiddenEmptyNodes(t *testing.T) {
	msg := parseInline(header + "PID|1|||X")
	tr := buildTree(msg, dict(t, "2.5.1"), false)
	// PID-3 is present but empty; with empties hidden it must not match, so
	// no phantom PID ancestor row appears and the count stays honest.
	matched := matchNodes(tr, "pid-3", false)
	if n := countMatches(matched); n != 0 {
		t.Fatalf("%d matches for a hidden empty node, want 0", n)
	}
	s := &treeState{tree: tr, expanded: tr.initialExpansion(), matched: matched}
	s.refresh()
	if len(s.rows) != 0 {
		t.Errorf("phantom rows for an invisible match: %q", paths(s))
	}
	// With the toggle on the same node matches and is shown.
	shown := buildTree(msg, dict(t, "2.5.1"), true)
	matched = matchNodes(shown, "pid-3", true)
	if countMatches(matched) == 0 {
		t.Errorf("empty PID-3 did not match with showEmpty on")
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
