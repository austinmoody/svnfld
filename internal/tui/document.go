package tui

import (
	"github.com/austinmoody/svnfld/hl7"
	"github.com/austinmoody/svnfld/hl7/mllp"
	"github.com/austinmoody/svnfld/hl7/spec"
)

// document is everything derived from one open message: its detection, the
// current override and the dictionary that follows from it, the tree state,
// and the raw rendering. The model holds a list of these and shows one; this
// change never has more than the input's messages and never switches
// between them, but nothing here assumes a single message.
type document struct {
	msg      *hl7.Message
	filename string
	det      spec.Detection
	override string
	layer    *spec.Dictionary
	tree     *treeState
	raw      *rawView

	// openedSource is the message source as first opened, before any edit —
	// what the save-safety check compares the file on disk against.
	openedSource []byte
	// dirty is set by a committed edit and cleared by a save.
	dirty bool
	// ackOf is the index of the document this one acknowledges, or -1 for a
	// document opened from the input.
	ackOf int
	// ackResult is the acknowledgement's classification when ackOf >= 0.
	ackResult mllp.Result
}

// newDocument opens a message with an optional, already validated override.
// Detection always runs against the message itself — never the override —
// so cycling the override back to "no override" restores the true detected
// (or fallback) version, and the unknown-version diagnostic is attached
// from the first frame even when a seed hides the fallback initially.
// DetectVersion is idempotent, so re-running it after dispatch is harmless.
func newDocument(msg *hl7.Message, filename, override string) *document {
	d := &document{msg: msg, filename: filename, override: override, openedSource: msg.Source, ackOf: -1}
	d.det = spec.DetectVersion(msg)
	d.layer = loadDictionary(effectiveVersion(d.det, override))
	tr := buildTree(msg, d.layer, false)
	d.tree = &treeState{tree: tr, expanded: tr.initialExpansion()}
	d.tree.refresh()
	d.raw = buildRaw(msg.Source)
	return d
}

// loadDictionary loads a shipped version. The versions that reach here are
// detection results or validated overrides, so failure is a build defect.
func loadDictionary(version string) *spec.Dictionary {
	dict, err := spec.Load(version)
	if err != nil {
		panic("tui: version does not load: " + err.Error())
	}
	return dict
}

// version is the effective dictionary version.
func (d *document) version() string {
	return effectiveVersion(d.det, d.override)
}

// cycleVersion steps the override: none → first shipped → … → last shipped
// → none. The dictionary follows; the tree is rebuilt against it (virtual
// nodes depend on the dictionary) with selection and expansion preserved,
// and the message is not reparsed.
func (d *document) cycleVersion() {
	d.override = nextOverride(d.override)
	d.layer = loadDictionary(d.version())
}

// nextOverride returns the override after current in cycle order.
func nextOverride(current string) string {
	versions := spec.Versions()
	if current == "" {
		return versions[0]
	}
	for i, v := range versions {
		if v == current {
			if i+1 < len(versions) {
				return versions[i+1]
			}
			return ""
		}
	}
	return ""
}

// rebuild reconstructs the tree for the current dictionary and empty-field
// setting, re-applies the filter, and recomputes the visible rows — always
// in that order, so a filter sees the nodes a toggle just added.
func (d *document) rebuild(query string) {
	d.tree.setTree(buildTree(d.msg, d.layer, d.tree.showEmpty))
	d.tree.matched = matchNodes(d.tree.tree, query, d.tree.showEmpty)
	d.tree.refresh()
}

// commit swaps in the message produced by committing an edit and re-derives
// everything from it: detection re-runs (the edit may have changed MSH-12;
// the override, when set, still wins), the dictionary follows the effective
// version, and the raw view and tree are rebuilt — old spans are dead after
// a reparse. Selection and expansion survive by position through rebuild.
func (d *document) commit(msg *hl7.Message, query string) {
	d.msg = msg
	d.det = spec.DetectVersion(msg)
	d.layer = loadDictionary(d.version())
	d.raw = buildRaw(msg.Source)
	d.rebuild(query)
	d.dirty = true
}

// selectedSpan is the span of the selected node, or an empty span when
// nothing is selected or the node is virtual.
func (d *document) selectedSpan() hl7.Span {
	i := d.tree.selectedNode()
	if i < 0 || d.tree.tree.nodes[i].virtual {
		return hl7.Span{}
	}
	return d.tree.tree.nodes[i].span
}
