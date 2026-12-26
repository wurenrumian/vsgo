// Package workspace is the project model: a transport plus lazily
// loaded directory listings feeding the file tree.
package workspace

import (
	"context"
	"path/filepath"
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

type listCall struct {
	done chan struct{}
	kids []Node
	ok   bool
}

// Project is one opened folder (local or remote).
type Project struct {
	T        transport.Transport
	mu       sync.Mutex
	cache    map[string][]Node
	inflight map[string]*listCall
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
// Concurrent uncached calls for the same rel share a single List call; a
// leader whose own ctx cancelled does not poison waiters: they retry.
func (p *Project) ChildrenCtx(ctx context.Context, rel string) []Node {
	for {
		p.mu.Lock()
		if kids, ok := p.cache[rel]; ok {
			p.mu.Unlock()
			return kids
		}
		if call, busy := p.inflight[rel]; busy {
			p.mu.Unlock()
			select {
			case <-call.done:
				if call.ok {
					return call.kids
				}
				if ctx.Err() != nil {
					return nil
				}
				continue // leader failed/cancelled: retry as a fresh caller
			case <-ctx.Done():
				return nil
			}
		}
		call := &listCall{done: make(chan struct{})}
		if p.inflight == nil {
			p.inflight = map[string]*listCall{}
		}
		p.inflight[rel] = call
		p.mu.Unlock()

		ents, err := p.T.List(ctx, rel)
		var kids []Node
		ok := err == nil
		if ok {
			kids = kidsOf(rel, ents)
		}
		p.mu.Lock()
		delete(p.inflight, rel)
		if ok {
			if existing, exists := p.cache[rel]; exists {
				kids = existing
			} else {
				p.cache[rel] = kids
			}
		}
		call.kids = kids
		call.ok = ok
		close(call.done)
		p.mu.Unlock()
		if !ok {
			return nil
		}
		return kids
	}
}

// kidsOf builds a directory's sorted, .git-pruned child list.
func kidsOf(rel string, ents []transport.DirEntry) []Node {
	type keyed struct {
		node  Node
		lower string
	}
	items := make([]keyed, 0, len(ents))
	for _, e := range ents {
		if e.Name == ".git" {
			continue
		}
		childRel := e.Name
		if rel != "." && rel != "" {
			childRel = rel + "/" + e.Name
		}
		items = append(items, keyed{
			node:  Node{Rel: childRel, Name: e.Name, IsDir: e.IsDir},
			lower: strings.ToLower(e.Name),
		})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].node.IsDir != items[j].node.IsDir {
			return items[i].node.IsDir
		}
		if items[i].lower != items[j].lower {
			return items[i].lower < items[j].lower
		}
		return items[i].node.Name < items[j].node.Name
	})
	kids := make([]Node, len(items))
	for i, it := range items {
		kids[i] = it.node
	}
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

// PrefetchCtx is Prefetch with cancellation passed through to
// Transport.List; it reuses the cached listing and any in-flight
// ChildrenCtx call instead of issuing a duplicate List.
func (p *Project) PrefetchCtx(ctx context.Context, rel string) {
	_ = p.ChildrenCtx(ctx, rel)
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
	prune := map[string]bool{
		".git": true, "node_modules": true, "target": true, ".mygo": true,
		"build": true, "vendor": true, ".venv": true, "venv": true,
		"__pycache__": true, "dist": true, "out": true, ".next": true,
		".nuxt": true, ".cache": true, ".gradle": true, "bin": true,
		"obj": true, ".tox": true, ".pytest_cache": true,
	}
	_, isLocal := p.T.(*transport.Local)
	visitedDirs := map[string]bool{}
	visitedRel := map[string]bool{}
	// Remote transports cannot resolve symlinks, so bound total visited
	// directories instead: a symlink cycle still terminates and cannot
	// fan out into an unbounded walk.
	maxDirs := 20000
	if maxFiles > 0 && maxFiles*2 < maxDirs {
		maxDirs = maxFiles * 2
	}
	markDir := func(rel string) bool {
		if visitedRel[rel] {
			return false
		}
		if len(visitedRel) >= maxDirs {
			return false
		}
		visitedRel[rel] = true
		if !isLocal || p.T == nil {
			return true
		}
		abs := p.T.RelToAbs(rel)
		if realPath, err := filepath.EvalSymlinks(abs); err == nil {
			if visitedDirs[realPath] {
				return false
			}
			visitedDirs[realPath] = true
		}
		return true
	}
	// walkChildren reuses cached listings but never grows the tree
	// cache: a huge walk would otherwise pin every directory's children.
	walkChildren := func(rel string) []Node {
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
		return kidsOf(rel, ents)
	}
	markDir(".")
	var out []string
	var walk func(rel string, depth int)
	walk = func(rel string, depth int) {
		if ctx.Err() != nil {
			return
		}
		if maxFiles > 0 && len(out) >= maxFiles {
			return
		}
		for _, kid := range walkChildren(rel) {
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
				if !markDir(kid.Rel) {
					continue
				}
				if len(visitedRel) > maxDirs {
					return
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
