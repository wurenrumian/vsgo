// Package workspace is the project model: a transport plus the lazily
// loaded directory listings that feed the file tree.
package workspace

import (
	"sort"
	"strings"
	"sync"

	"vsgo/internal/transport"
)

// Node is one file-tree entry. It is a comparable value so the tree can
// key rows by Rel and tell unchanged rows apart.
type Node struct {
	Rel   string // project-relative, slash-separated
	Name  string
	IsDir bool
}

// Project is one opened folder (local or remote).
type Project struct {
	T     transport.Transport
	mu    sync.Mutex
	cache map[string][]Node
}

// NewProject wraps a transport as a project.
func NewProject(t transport.Transport) *Project {
	return &Project{T: t, cache: map[string][]Node{}}
}

// Roots returns the top-level tree nodes.
func (p *Project) Roots() []Node { return p.Children(".") }

// Children returns the (cached) children of rel, directories first.
// The first call for a directory lists it synchronously through the
// transport — fast locally; the SSH transport will want a prefetch
// cache here (see roadmap M3 notes). A failed List returns nil and
// caches NOTHING: a transient error (e.g. an SSH glitch) must not
// poison the directory into looking empty forever — the next call
// retries. The lock is never held across List I/O.
func (p *Project) Children(rel string) []Node {
	p.mu.Lock()
	if kids, ok := p.cache[rel]; ok {
		p.mu.Unlock()
		return kids
	}
	p.mu.Unlock()
	ents, err := p.T.List(rel)
	if err != nil {
		return nil
	}
	kids := kidsOf(rel, ents)
	p.mu.Lock()
	defer p.mu.Unlock()
	if existing, ok := p.cache[rel]; ok {
		return existing
	}
	p.cache[rel] = kids
	return kids
}

// kidsOf builds a directory's sorted, .git-pruned child list.
func kidsOf(rel string, ents []transport.DirEntry) []Node {
	kids := make([]Node, 0, len(ents))
	for _, e := range ents {
		if e.Name == ".git" {
			continue
		}
		childRel := e.Name
		if rel != "." {
			childRel = rel + "/" + e.Name
		}
		kids = append(kids, Node{Rel: childRel, Name: e.Name, IsDir: e.IsDir})
	}
	sort.Slice(kids, func(i, j int) bool {
		if kids[i].IsDir != kids[j].IsDir {
			return kids[i].IsDir
		}
		return strings.ToLower(kids[i].Name) < strings.ToLower(kids[j].Name)
	})
	return kids
}

// Find locates a node by rel path, walking cached listings (loading
// directories along the path as needed). Used to resolve a tree
// selection back to its node.
func (p *Project) Find(rel string) (Node, bool) {
	if rel == "." || rel == "" {
		return Node{}, false
	}
	var walk func(nodes []Node) (Node, bool)
	walk = func(nodes []Node) (Node, bool) {
		for _, n := range nodes {
			if n.Rel == rel {
				return n, true
			}
			if n.IsDir && strings.HasPrefix(rel, n.Rel+"/") {
				if found, ok := walk(p.Children(n.Rel)); ok {
					return found, true
				}
			}
		}
		return Node{}, false
	}
	return walk(p.Roots())
}

// Invalidate drops cached listings so the tree re-reads on next paint.
func (p *Project) Invalidate() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cache = map[string][]Node{}
}

// InvalidateDir drops one directory's cached listing (the local
// watcher's per-directory invalidation); other cached listings —
// and their already-rendered rows — stay as they are.
func (p *Project) InvalidateDir(rel string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.cache, rel)
}

// Cached reports whether rel's listing is already in the cache
// (prefetch/test surface). A failed List caches nothing, so Cached
// stays false after an error and the next Children call retries.
func (p *Project) Cached(rel string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, ok := p.cache[rel]
	return ok
}

// Prefetch fills rel's cache off the UI thread. A failed List
// caches nothing (like Children), so the synchronous UI path
// retries when the directory is actually expanded.
func (p *Project) Prefetch(rel string) {
	ents, err := p.T.List(rel)
	if err != nil {
		return
	}
	kids := kidsOf(rel, ents)
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.cache[rel]; !ok {
		p.cache[rel] = kids
	}
}

// WalkAll returns every file under the root (for the file finder when git
// is unavailable), pruning heavy directories. Best-effort: listing
// errors skip the subtree.
func (p *Project) WalkAll() []string {
	prune := map[string]bool{".git": true, "node_modules": true, "target": true, ".mygo": true, "build": true, "vendor": true}
	var out []string
	var walk func(rel string)
	walk = func(rel string) {
		for _, kid := range p.Children(rel) {
			if kid.IsDir {
				if !prune[kid.Name] {
					walk(kid.Rel)
				}
			} else {
				out = append(out, kid.Rel)
			}
		}
	}
	walk(".")
	return out
}
