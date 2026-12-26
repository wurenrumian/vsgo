package app

import (
	"context"
	"sync"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/gitsvc"
	"vsgo/internal/transport"
)

// baseWarmRev resolves b's HEAD rev once off the UI thread and records it
// in the bundle's base cache (generation-guarded) so base text stored
// afterwards is trusted by cachedBase.
func baseWarmRev(ctx context.Context, b *projectBundle, git *gitsvc.Service, gen int32) (string, bool) {
	if b == nil || git == nil {
		return "", false
	}
	if rev, known := b.baseRev(); known {
		return rev, true
	}
	rev, known := git.HeadRev(ctx)
	if ctx.Err() != nil || !known || b.destroyedAtomic.Load() || b.baseGen.Load() != gen {
		return "", false
	}
	b.setBaseHeadRev(rev, true)
	return rev, true
}

// prefetchBaseRel fetches rel's HEAD text into b's cache off the UI thread.
// Later openRel on the UI thread then hits the cache and installs DiffBase
// on the first frame, avoiding the framework's +6px gutter shift when an
// async base lands after the text is already on screen.
func prefetchBaseRel(ctx context.Context, b *projectBundle, git *gitsvc.Service, rel string) {
	if b == nil || git == nil || rel == "" || b.destroyedAtomic.Load() {
		return
	}
	if _, _, hit := b.cachedBase(rel); hit {
		return
	}
	gen := b.baseGen.Load()
	rev, known := baseWarmRev(ctx, b, git, gen)
	if !known {
		return
	}
	if _, _, hit := b.cachedBase(rel); hit {
		return
	}
	text, ok := git.BaseText(ctx, rel)
	if ctx.Err() != nil || b.destroyedAtomic.Load() || b.baseGen.Load() != gen {
		return
	}
	b.storeBaseAt(rel, text, ok, rev, true)
}

// prefetchBaseRels warms rels' HEAD bases concurrently (bounded) off the
// UI thread, sharing one HEAD rev lookup for the whole batch.
func prefetchBaseRels(ctx context.Context, b *projectBundle, git *gitsvc.Service, rels []string, limit int) {
	if b == nil || git == nil || len(rels) == 0 || b.destroyedAtomic.Load() {
		return
	}
	gen := b.baseGen.Load()
	rev, known := baseWarmRev(ctx, b, git, gen)
	if !known {
		return
	}
	if limit < 1 {
		limit = 1
	}
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for _, rel := range rels {
		if rel == "" {
			continue
		}
		if _, _, hit := b.cachedBase(rel); hit {
			continue
		}
		rel := rel
		wg.Add(1)
		bg.Go(func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			if ctx.Err() != nil {
				return
			}
			text, ok := git.BaseText(ctx, rel)
			if ctx.Err() != nil || b.destroyedAtomic.Load() || b.baseGen.Load() != gen {
				return
			}
			b.storeBaseAt(rel, text, ok, rev, true)
		})
	}
	wg.Wait()
}

// fetchRemoteFileWithBase reads rel over the transport while warming its
// git base in parallel, both off the UI thread.
func fetchRemoteFileWithBase(ctx context.Context, b *projectBundle, bufs *buffers.Manager, rel string) ([]byte, transport.Info, error) {
	var wg sync.WaitGroup
	wg.Add(1)
	bg.Go(func() {
		defer wg.Done()
		if b != nil {
			prefetchBaseRel(ctx, b, b.git, rel)
		}
	})
	data, info, err := bufs.FetchFile(ctx, rel)
	wg.Wait()
	return data, info, err
}
