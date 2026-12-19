package tui

// treeState is the tree pane's interactive state: the built tree, the rows
// currently visible, the selection, and the expansion set keyed by position
// so it survives rebuilds.
type treeState struct {
	tree      *tree
	rows      []row
	selected  int // index into rows; 0 when there are none
	expanded  map[position]bool
	showEmpty bool
	matched   []bool // nil when no filter is applied
}

// refresh recomputes the visible rows and keeps the selection on the same
// position when it is still visible — the tree may have been rebuilt, so
// node indices are not stable but positions are — otherwise on the nearest
// row.
func (s *treeState) refresh() {
	var keep *position
	if s.selected < len(s.rows) {
		pos := s.tree.nodes[s.rows[s.selected].node].pos
		keep = &pos
	}
	s.rows = s.tree.flatten(s.expanded, s.showEmpty, s.matched)
	if keep != nil {
		for i, r := range s.rows {
			if s.tree.nodes[r.node].pos == *keep {
				s.selected = i
				return
			}
		}
	}
	if s.selected >= len(s.rows) {
		s.selected = max(len(s.rows)-1, 0)
	}
}

// setTree swaps in a rebuilt tree, keeping the selection on the same
// position when it is still visible.
func (s *treeState) setTree(tr *tree) {
	var keep *position
	if s.selected < len(s.rows) {
		pos := s.tree.nodes[s.rows[s.selected].node].pos
		keep = &pos
	}
	s.tree = tr
	s.rows = nil
	s.matched = nil // indexes the old tree; the caller re-filters
	s.refresh()
	if keep != nil {
		for i, r := range s.rows {
			if s.tree.nodes[r.node].pos == *keep {
				s.selected = i
				return
			}
		}
	}
	s.selected = min(s.selected, max(len(s.rows)-1, 0))
}

// selectedNode returns the index of the selected node, or -1 with no rows.
func (s *treeState) selectedNode() int {
	if len(s.rows) == 0 {
		return -1
	}
	return s.rows[s.selected].node
}

func (s *treeState) moveBy(delta int) {
	if len(s.rows) == 0 {
		return
	}
	s.selected = min(max(s.selected+delta, 0), len(s.rows)-1)
}

func (s *treeState) first() { s.selected = 0 }

func (s *treeState) last() { s.selected = max(len(s.rows)-1, 0) }

// expand opens the selected node when it has children.
func (s *treeState) expand() {
	i := s.selectedNode()
	if i < 0 || len(s.tree.nodes[i].children) == 0 {
		return
	}
	s.expanded[s.tree.nodes[i].pos] = true
	s.refresh()
}

// toggle flips the selected node between open and closed.
func (s *treeState) toggle() {
	i := s.selectedNode()
	if i < 0 || len(s.tree.nodes[i].children) == 0 {
		return
	}
	pos := s.tree.nodes[i].pos
	s.expanded[pos] = !s.expanded[pos]
	s.refresh()
}

// collapse closes the selected node when it is open, and otherwise moves the
// selection to its parent.
func (s *treeState) collapse() {
	i := s.selectedNode()
	if i < 0 {
		return
	}
	n := &s.tree.nodes[i]
	if len(n.children) > 0 && s.expanded[n.pos] {
		s.expanded[n.pos] = false
		s.refresh()
		return
	}
	if n.parent < 0 {
		return
	}
	for r, row := range s.rows {
		if row.node == n.parent {
			s.selected = r
			return
		}
	}
}

// selectNode moves the selection to the row showing the node, if visible.
func (s *treeState) selectNode(i int) bool {
	for r, row := range s.rows {
		if row.node == i {
			s.selected = r
			return true
		}
	}
	return false
}
