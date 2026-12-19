package tui

import "strings"

// matchNodes marks every node whose rendered path contains the query, or
// whose escape-decoded value does when the node is a leaf — a composite's
// value is the concatenation of its children's, so matching it too would
// mark every ancestor of every hit and inflate the count. Matching is
// case-insensitive and considers collapsed nodes, but empty nodes only when
// showEmpty is set — a hidden node must not match, or the count and the
// ancestor closure would point at rows the tree cannot show. An empty query
// returns nil, meaning no filter.
func matchNodes(tr *tree, query string, showEmpty bool) []bool {
	if query == "" || tr == nil {
		return nil
	}
	q := strings.ToLower(query)
	matched := make([]bool, len(tr.nodes))
	for i := range tr.nodes {
		n := &tr.nodes[i]
		if !showEmpty && n.isEmpty() {
			continue
		}
		leaf := len(n.children) == 0
		if strings.Contains(strings.ToLower(tr.pathString(i)), q) ||
			(leaf && strings.Contains(strings.ToLower(tr.value(i)), q)) {
			matched[i] = true
		}
	}
	return matched
}

// countMatches is the number of matched nodes.
func countMatches(matched []bool) int {
	n := 0
	for _, m := range matched {
		if m {
			n++
		}
	}
	return n
}
