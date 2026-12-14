// Package workspace is the project model: a transport plus lazily
// loaded directory listings feeding the file tree.
package workspace

import (
	"context"
	"sort"
	"strings"
	"sync"

	"vsgo/internal/transport"
)

// Node is one file-tree entry; comparable so rows key by Rel.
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

func NewProject(t transport.Transport) *Project {
	return &Project{T: t, cache: map[string][]Node{}}
}

func (p *Project) Roots() []Node { return p.Children(".") }

// Children returns cached children of rel, directories first. A
// failed List caches nothing (next call retries); lock never spans I/O.
func (p *Project) Children(rel string) []Node {
	return p.ChildrenCtx(context.Background(), rel)
}

// ChildrenCtx is Children with cancellation passed through to Transport.List.
func (p *Project) ChildrenCtx(ctx context.Context, rel string) []Node {
	p.mu.Lock()
	if kids, ok := p.cache[rel]; ok {
		p.mu.Unlock()
		return kids
	}
	p.mu.Unlock()
	ents, err := p.T.List(ctx, rel)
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

// Find locates a node by rel, loading listings along the path.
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

// InvalidateDir drops one directory's cached listing only.
func (p *Project) InvalidateDir(rel string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.cache, rel)
}

// Cached reports whether rel is cached; a failed List stays uncached.
func (p *Project) Cached(rel string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, ok := p.cache[rel]
	return ok
}

// Prefetch fills rel's cache off the UI thread; failures stay uncached.
func (p *Project) Prefetch(rel string) {
	p.PrefetchCtx(context.Background(), rel)
}

// PrefetchCtx is Prefetch with cancellation passed through to Transport.List.
func (p *Project) PrefetchCtx(ctx context.Context, rel string) {
	ents, err := p.T.List(ctx, rel)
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

// WalkAll returns every file under the root, bounded by WalkAllCtx(16, 20000).
func (p *Project) WalkAll() []string {
	return p.WalkAllCtx(context.Background(), 16, 20000)
}

// WalkAllCtx walks with cancellation and bounds: stops at ctx done,
// depth > maxDepth (if >0; root "." is depth 0), or maxFiles (if >0).
func (p *Project) WalkAllCtx(ctx context.Context, maxDepth, maxFiles int) []string {
	if ctx == nil {
		ctx = context.Background()
	}
	prune := map[string]bool{".git": true, "node_modules": true, "target": true, ".mygo": true, "build": true, "vendor": true}
	var out []string
	var walk func(rel string, depth int)
	walk = func(rel string, depth int) {
		if ctx.Err() != nil {
			return
		}
		if maxFiles > 0 && len(out) >= maxFiles {
			return
		}
		for _, kid := range p.ChildrenCtx(ctx, rel) {
			if ctx.Err() != nil {
				return
			}
			if maxFiles > 0 && len(out) >= maxFiles {
				return
			}
			if kid.IsDir {
				if prune[kid.Name] {
					continue
				}
				if maxDepth > 0 && depth >= maxDepth {
					continue
				}
				walk(kid.Rel, depth+1)
			} else {
				out = append(out, kid.Rel)
			}
		}
	}
	walk(".", 0)
	return out
}
