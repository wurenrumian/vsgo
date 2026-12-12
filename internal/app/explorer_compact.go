package app

import "vsgo/internal/workspace"

// compactTreeNodes folds single-child directory chains for display:
// a directory whose only child is a directory renders as one row
// ("a/b/c") keyed by the chain tail's Rel, so expand, context menu,
// rename and delete all act on the tail. children returning nil
// (uncached remote listing) stops the chain at the current node.
func compactTreeNodes(nodes []workspace.Node, children func(string) []workspace.Node) []workspace.Node {
	if children == nil || len(nodes) == 0 {
		return nodes
	}
	out := make([]workspace.Node, 0, len(nodes))
	for _, n := range nodes {
		if !n.IsDir {
			out = append(out, n)
			continue
		}
		name, rel := n.Name, n.Rel
		var seen map[string]bool
		for {
			kids := children(rel)
			if len(kids) != 1 || !kids[0].IsDir {
				break
			}
			if seen == nil {
				seen = map[string]bool{rel: true}
			}
			if seen[kids[0].Rel] {
				break
			}
			seen[kids[0].Rel] = true
			name += "/" + kids[0].Name
			rel = kids[0].Rel
		}
		out = append(out, workspace.Node{Rel: rel, Name: name, IsDir: true})
	}
	return out
}

// cachedTreeChildren lists rel without triggering a remote prefetch;
// an uncached remote directory reports no children, so compaction
// stops there and the row expands (and prefetches) on click.
func (a *App) cachedTreeChildren(rel string) []workspace.Node {
	if a.proj == nil {
		return nil
	}
	if a.remoteHost.Peek() != "" && !a.proj.Cached(rel) {
		return nil
	}
	return a.proj.Children(rel)
}
