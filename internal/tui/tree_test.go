package tui

import (
	"strings"
	"testing"

	"github.com/austinmoody/svnfld/hl7"
)

// allPaths renders every node's path in tree order, ignoring visibility.
func allPaths(t *tree) []string {
	out := make([]string, len(t.nodes))
	for i := range t.nodes {
		out[i] = t.pathString(i)
	}
	return out
}

func TestBuildTreeStructure(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []string // every node path, in tree order, after the MSH nodes
	}{
		{
			name:  "composite field",
			input: header + "PID|1||123||SMITH^JOHN^A",
			want:  []string{"PID", "PID-1", "PID-2", "PID-3", "PID-4", "PID-5", "PID-5.1", "PID-5.2", "PID-5.3"},
		},
		{
			name:  "repeating field",
			input: header + "PID|1||123^^^MRN~456^^^SSN",
			want: []string{"PID", "PID-1", "PID-2", "PID-3",
				"PID-3(1)", "PID-3(1).1", "PID-3(1).2", "PID-3(1).3", "PID-3(1).4",
				"PID-3(2)", "PID-3(2).1", "PID-3(2).2", "PID-3(2).3", "PID-3(2).4"},
		},
		{
			name:  "subcomponents under a split component",
			input: header + "ZZY|X^A&B",
			want:  []string{"ZZY", "ZZY-1", "ZZY-1.1", "ZZY-1.2", "ZZY-1.2.1", "ZZY-1.2.2"},
		},
		{
			name:  "subcomponents under an unsplit field",
			input: header + "ZZY|D&E&F",
			want:  []string{"ZZY", "ZZY-1", "ZZY-1.1.1", "ZZY-1.1.2", "ZZY-1.1.3"},
		},
		{
			name:  "unknown segment",
			input: header + "ZPD|a|b|c",
			want:  []string{"ZPD", "ZPD-1", "ZPD-2", "ZPD-3"},
		},
		{
			name:  "repeated segment",
			input: header + "OBX|1|ST|x\nOBX|2|ST|y",
			want:  []string{"OBX[1]", "OBX[1]-1", "OBX[1]-2", "OBX[1]-3", "OBX[2]", "OBX[2]-1", "OBX[2]-2", "OBX[2]-3"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tr := buildTree(parseInline(tc.input), dict(t, "2.5.1"), false)
			got := allPaths(tr)
			// Skip the MSH subtree: it is the same in every case.
			i := 0
			for i < len(got) && strings.HasPrefix(got[i], "MSH") {
				i++
			}
			if !equalStrings(got[i:], tc.want) {
				t.Errorf("paths\n got %q\nwant %q", got[i:], tc.want)
			}
		})
	}
}

func TestBuildTreeMSHDelimiterFields(t *testing.T) {
	tr := buildTree(parseInline(header), dict(t, "2.5.1"), false)
	got := allPaths(tr)
	if got[0] != "MSH" || got[1] != "MSH-1" || got[2] != "MSH-2" {
		t.Fatalf("first nodes %q", got[:3])
	}
	for _, i := range []int{1, 2} {
		if len(tr.nodes[i].children) != 0 {
			t.Errorf("%s has children; delimiter fields are leaves", got[i])
		}
	}
	if tr.value(1) != "|" || tr.value(2) != `^~\&` {
		t.Errorf("MSH-1 %q MSH-2 %q", tr.value(1), tr.value(2))
	}
}

func TestBuildTreeVXU(t *testing.T) {
	msg := parseFixture(t, "vxu_v04.hl7")
	tr := buildTree(msg, dict(t, "2.5.1"), false)
	// Segment nodes are the roots, in order, with one node each.
	var roots []string
	for i := range tr.nodes {
		if tr.nodes[i].parent == -1 {
			roots = append(roots, tr.pathString(i))
		}
	}
	want := []string{"MSH", "PID", "PD1", "NK1", "ORC", "RXA", "RXR", "OBX[1]", "OBX[2]", "OBX[3]", "OBX[4]"}
	if !equalStrings(roots, want) {
		t.Errorf("roots %q, want %q", roots, want)
	}
	// Hand-checked positions.
	checks := map[string]string{
		"PID-3.1":    "D26376273",
		"PID-5.1":    "Snow",
		"RXA-5.2":    "Influenza, seasonal, injectable, preservative free",
		"OBX[2]-3.1": "30956-7",
		"MSH-9.3":    "VXU_V04",
	}
	all := allPaths(tr)
	for path, value := range checks {
		found := false
		for i, p := range all {
			if p == path {
				found = true
				if tr.value(i) != value {
					t.Errorf("%s = %q, want %q", path, tr.value(i), value)
				}
			}
		}
		if !found {
			t.Errorf("path %s not in tree", path)
		}
	}
	// Every node's path resolves back to its own span.
	for i := range tr.nodes {
		p, err := hl7.ParsePath(all[i])
		if err != nil {
			t.Errorf("%s does not parse: %v", all[i], err)
			continue
		}
		matches := msg.Resolve(p)
		if len(matches) != 1 || matches[0].Span != tr.nodes[i].span {
			t.Errorf("%s resolves to %v, node span %v", all[i], matches, tr.nodes[i].span)
		}
	}
}

// TestBuildTreeRepetitions checks that a repeated field gets one node per
// repetition; the RSP fixture's PID-3 carries two identifiers.
func TestBuildTreeRepetitions(t *testing.T) {
	tr := buildTree(parseFixture(t, "rsp_k11.hl7"), dict(t, "2.5.1"), false)
	checks := map[string]string{"PID-3(1).1": "123456", "PID-3(2).1": "987633"}
	all := allPaths(tr)
	for path, value := range checks {
		found := false
		for i, p := range all {
			if p == path {
				found = true
				if tr.value(i) != value {
					t.Errorf("%s = %q, want %q", path, tr.value(i), value)
				}
			}
		}
		if !found {
			t.Errorf("path %s not in tree", path)
		}
	}
}

func TestBuildTreeCorpusNoPanic(t *testing.T) {
	for _, path := range corpusFiles(t) {
		for _, item := range hl7.Ingest(readFile(t, path)) {
			if item.Kind != hl7.ItemMessage {
				continue
			}
			for _, showEmpty := range []bool{false, true} {
				tr := buildTree(item.Message, dict(t, "2.5.1"), showEmpty)
				segs := 0
				for i := range tr.nodes {
					if tr.nodes[i].parent == -1 {
						segs++
					}
					_ = tr.pathString(i)
					_ = tr.value(i)
				}
				if segs != len(item.Message.Segments) {
					t.Errorf("%s: %d roots for %d segments", path, segs, len(item.Message.Segments))
				}
			}
		}
	}
}

func TestEmptyFieldRule(t *testing.T) {
	msg := parseInline(header + "PID|||123||SMITH||X")
	hidden := newState(t, msg, false)
	got := paths(hidden)
	// Only populated rows: MSH fields present (MSH-1, 2, 3, 4, 5, 6, 7, 9, 10, 11, 12) and PID 3, 5, 7.
	wantPID := []string{"PID", "PID-3", "PID-5", "PID-7"}
	var gotPID []string
	for _, p := range got {
		if strings.HasPrefix(p, "PID") {
			gotPID = append(gotPID, p)
		}
	}
	if !equalStrings(gotPID, wantPID) {
		t.Errorf("default rows %q, want %q", gotPID, wantPID)
	}
	for _, p := range got {
		if p == "MSH-8" {
			t.Errorf("empty MSH-8 shown with empty fields hidden")
		}
	}

	shown := newState(t, msg, true)
	got = paths(shown)
	gotPID = nil
	for _, p := range got {
		if strings.HasPrefix(p, "PID") {
			gotPID = append(gotPID, p)
		}
	}
	// PID in 2.5.1 defines 39 fields (upstream data); the tree must reach at least the last present field and the dictionary count.
	pidDef, _ := dict(t, "2.5.1").Segment("PID")
	if len(gotPID) != 1+len(pidDef.Fields) {
		t.Errorf("with empties: %d PID rows, want %d (segment + %d fields)", len(gotPID), 1+len(pidDef.Fields), len(pidDef.Fields))
	}
	// Virtual nodes carry the flag and a zero span; present empties do not.
	for _, r := range shown.rows {
		n := shown.tree.nodes[r.node]
		p := shown.tree.pathString(r.node)
		switch p {
		case "PID-1", "PID-2", "PID-4", "PID-6":
			if n.virtual || !n.span.IsEmpty() {
				t.Errorf("%s: present empty field should be non-virtual with an empty span", p)
			}
		case "PID-8", "PID-20":
			if !n.virtual || n.span != (hl7.Span{}) {
				t.Errorf("%s: should be virtual with zero span", p)
			}
		}
	}
}

func TestVirtualComponentsUnderUnsplitField(t *testing.T) {
	msg := parseInline(header + "PID|1||123||SMITH")
	s := newState(t, msg, true)
	// Expand PID-5 and expect XPN's components 2..n as virtual rows.
	for i := range s.tree.nodes {
		if s.tree.pathString(i) == "PID-5" {
			s.selectNode(i)
		}
	}
	s.expand()
	got := paths(s)
	xpn, _ := dict(t, "2.5.1").DataType("XPN")
	var comps []string
	for _, p := range got {
		if strings.HasPrefix(p, "PID-5.") {
			comps = append(comps, p)
		}
	}
	if len(comps) != len(xpn.Components)-1 || comps[0] != "PID-5.2" {
		t.Errorf("virtual components %q, want PID-5.2..PID-5.%d", comps, len(xpn.Components))
	}
	// An empty present field gets no components even with the toggle on.
	for _, p := range got {
		if strings.HasPrefix(p, "PID-2.") {
			t.Errorf("empty PID-2 grew components: %s", p)
		}
	}
}

func TestNullValueStaysVisible(t *testing.T) {
	msg := parseInline(header + `PID|1|||""|SMITH`)
	for _, showEmpty := range []bool{false, true} {
		s := newState(t, msg, showEmpty)
		found := false
		for _, r := range s.rows {
			if s.tree.pathString(r.node) == "PID-4" {
				found = true
				if v := s.tree.value(r.node); v != `""` {
					t.Errorf("PID-4 value %q", v)
				}
			}
		}
		if !found {
			t.Errorf("showEmpty=%v: PID-4 = \"\" not visible", showEmpty)
		}
	}
}

func TestNavigation(t *testing.T) {
	msg := parseInline(header + "PID|1||123||SMITH^JOHN^A|||F")
	s := newState(t, msg, false)
	// Initial: segments open, fields closed.
	got := paths(s)
	if got[0] != "MSH" || got[1] != "MSH-1" {
		t.Fatalf("initial rows %q", got)
	}
	for _, p := range got {
		if strings.Contains(p, ".") {
			t.Fatalf("component %s visible before expansion", p)
		}
	}
	var pid5 int
	for i := range s.tree.nodes {
		if s.tree.pathString(i) == "PID-5" {
			pid5 = i
		}
	}
	s.selectNode(pid5)
	s.expand()
	if s.selectedNode() != pid5 {
		t.Errorf("expand moved selection")
	}
	got = paths(s)
	idx := s.selected
	if got[idx+1] != "PID-5.1" || got[idx+2] != "PID-5.2" || got[idx+3] != "PID-5.3" {
		t.Errorf("after expand: %q", got[idx:idx+4])
	}
	// Left on PID-5.2 selects PID-5 and collapses it (parent first, then collapse).
	s.moveBy(2)
	s.collapse()
	if s.selectedNode() != pid5 {
		t.Errorf("collapse from child did not select parent")
	}
	s.collapse()
	for _, p := range paths(s) {
		if strings.HasPrefix(p, "PID-5.") {
			t.Errorf("PID-5 still open after collapse: %s", p)
		}
	}
	// Expansion survives a rebuild after toggling showEmpty.
	s.expand()
	s.showEmpty = true
	s.setTree(buildTree(msg, dict(t, "2.5.1"), true))
	open := false
	for _, p := range paths(s) {
		if p == "PID-5.2" {
			open = true
		}
	}
	if !open || s.tree.pathString(s.selectedNode()) != "PID-5" {
		t.Errorf("expansion or selection lost across rebuild: selected %s", s.tree.pathString(s.selectedNode()))
	}
	// Bounds.
	s.first()
	s.moveBy(-5)
	if s.selected != 0 {
		t.Errorf("moved above first")
	}
	s.last()
	s.moveBy(5)
	if s.selected != len(s.rows)-1 {
		t.Errorf("moved past last")
	}
}

func TestEmptyMessageTree(t *testing.T) {
	s := newState(t, hl7.Parse(nil), false)
	if len(s.rows) != 0 || s.selectedNode() != -1 {
		t.Errorf("empty message produced rows %v", paths(s))
	}
	s.expand()
	s.collapse()
	s.moveBy(1)
}
