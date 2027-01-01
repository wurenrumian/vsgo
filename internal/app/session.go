package app

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"

	"vsgo/internal/transport"
)

// projectKeyFor is the settings-session key of a transport's project.
func projectKeyFor(t transport.Transport) string {
	switch tt := t.(type) {
	case *transport.SSH:
		return sshSessionKey(tt.Host(), tt.Port(), tt.User(), t.RootAbs())
	case *transport.WSL:
		return wslSessionKey(tt.Distro(), tt.User(), t.RootAbs())
	}
	return localSessionKey(t.RootAbs())
}

// sshSessionKey builds the SSH session key; port 0 normalizes to
// the dial default 22 (transport.NewSSHContext does the same)
func sshSessionKey(host string, port int, user, root string) string {
	if port == 0 {
		port = 22
	}
	return fmt.Sprintf("ssh|%s|%d|%s|%s", host, port, user, root)
}

// wslSessionKey builds the WSL session key: the distro plus the POSIX root.
func wslSessionKey(distro, user, root string) string {
	return fmt.Sprintf("wsl|%s|%s|%s", distro, user, root)
}

// localSessionKey builds the local session key through the same
func localSessionKey(root string) string {
	return "local|" + normalizeLocalRootKey(root)
}

// recordRecent folds r into the persisted recents (and Last) and saves.
func (a *App) recordRecent(r RecentProject) {
	a.settings.RecordRecent(r)
	a.saveSettings()
}

// sessionKeyFor is the plain project key: single-window ownership
// means a project lives in exactly one window at a time, so its
// session needs no per-window scoping.
func (a *App) sessionKeyFor(projectKey string) string {
	return projectKey
}

// currentSessionKey falls back to projectKey for Apps created before
// the orchestrator assigned a window id (tests, headless fixtures).
func (a *App) currentSessionKey() string {
	if a.sessionKey != "" {
		return a.sessionKey
	}
	return a.projectKey
}

// restoreLastProject reopens the project saved from the previous session.
func (a *App) restoreLastProject() {
	if a.restoredLast {
		return
	}
	a.restoredLast = true
	a.consumeCrashNotice()
	a.consumeUpdateNotice()
	if !(a.isEditorOnly() && a.pendingRoot != nil) {
		a.seedStubsFromSettings()
	}
	if a.pendingRoot != nil || len(a.pendingFiles) > 0 {
		return
	}
	if !a.restoreLastEnabled() {
		return // welcome page only; stubs stay clickable in the capsule list
	}
	if len(a.bundles) > 0 {
		target := a.bundleByKey(a.settings.ActiveProject)
		if target == nil {
			target = a.bundles[0]
		}
		a.activateBundle(target)
		return
	}
	last := a.settings.Last
	if last == nil {
		return
	}
	switch last.Kind {
	case "local":
		if lt, err := transport.NewLocal(last.Path); err == nil {
			a.pendingRoot = lt
			a.pendingRootIntent = trustIntentRestore
		}
	case "ssh", "wsl":
		var p remoteProfile
		if last.Kind == "wsl" {
			p = wslRemoteProfile(transport.WSLConfig{Distro: last.Distro, User: last.User, Root: last.Root})
		} else {
			p = sshRemoteProfile(transport.SSHConfig{
				Host: last.Host, User: last.User, Port: last.Port,
				IdentityFile: last.Key, Root: last.Root,
				Logf: a.sshLogf,
			})
		}
		target := p.label()
		dialSeq := a.beginRemoteDial(p.hostLabel())
		a.postRun(func() {
			a.serverText.Set("connecting to " + target + "…")
			a.remoteState.Set(remoteStateConnecting)
		})
		a.dialRemoteHandled(p, func(t transport.Transport) {
			a.endRemoteDial(dialSeq)
			if !a.openProjectIntent(t, trustIntentRestore) {
				return
			}
			a.markRemoteConnected(p, target, t)
			a.serverText.Set(p.serverPrefix() + a.remoteHost.Peek())
		}, func(err error) {
			a.endRemoteDial(dialSeq)
			a.remoteState.Set(remoteStateDisconnected)
			a.toastError(err.Error())
		})
	}
}

// restoreSession gives a reopened project its files back: expanded
func (a *App) restoreSession() {
	if a.activeBundle != nil && a.activeBundle.editorRoot {
		return // synthetic root: never replay a real project's session
	}
	ses, ok := a.settings.Sessions[a.currentSessionKey()]
	if !ok || a.bufs == nil {
		return
	}
	recent := normalizeRecentFiles(ses.Recent)
	for _, rel := range ses.Expanded {
		a.treeOpen.Add(rel)
	}
	if len(ses.Languages) > 0 {
		a.langOverrides = maps.Clone(ses.Languages)
	}
	switch ses.Activity {
	case "explorer", "search", "git":
		a.activity.Set(ses.Activity)
	}
	seen := map[string]bool{}
	var rels []string
	add := func(rel string) {
		if rel == "" || seen[rel] || buffers.IsUntitledKey(rel) || buffers.IsExternalKey(rel) {
			return
		}
		seen[rel] = true
		rels = append(rels, rel)
	}
	for _, rel := range ses.OpenFiles {
		add(rel)
	}
	// Layout-only tabs and a legacy SplitSecond may not be listed in
	// OpenFiles; open them too so no tab is dropped by the doc gate.
	for _, rel := range sessionLayoutRels(ses.Layout) {
		add(rel)
	}
	add(ses.SplitSecond)

	finish := func() {
		for _, rel := range ses.Transient {
			if d, ok := a.bufs.Get(rel); ok {
				d.Transient = true
				a.previewRel = rel
			}
		}
		a.applySessionLayout(ses)
	}
	openAll := func() {
		for _, rel := range rels {
			a.openRelMode(rel, nil, false, true)
		}
		finish()
		if len(recent) > 0 {
			a.mru = mergeRecentFiles(recent, a.mru)
			a.mruVer.Update(func(v int) int { return v + 1 })
			a.saveSessionSoon()
		}
	}
	if !a.saveIsRemote() || len(rels) == 0 {
		openAll()
		return
	}
	// Remote sessions preload every file and its HEAD base concurrently
	// (bounded) off the UI thread, then install them in one UI pass.
	bundle := a.activeBundle
	bufs := a.bufs
	ctx := a.gitCtx()
	bg.Go(func() {
		var basesWG sync.WaitGroup
		basesWG.Add(1)
		bg.Go(func() {
			defer basesWG.Done()
			if bundle != nil {
				prefetchBaseRels(ctx, bundle, bundle.git, rels, sessionPreloadLimit)
			}
		})
		preloaded := preloadSessionFiles(ctx, bufs, rels, sessionPreloadLimit)
		basesWG.Wait()
		a.postRun(func() {
			if !a.bundleIsActive(bundle) || a.bufs != bufs || ctx.Err() != nil {
				return
			}
			for _, pf := range preloaded {
				if pf.ok {
					_, _ = bufs.OpenPreloaded(pf.rel, pf.data, pf.info)
				}
			}
			openAll()
		})
	})
}

// sessionPreloadLimit bounds concurrent remote session-restore reads.
const sessionPreloadLimit = 4

// preloadSessionFiles fetches rels concurrently (at most limit in
// flight) and returns them in input order; failures stay empty entries
// so the UI open pass can surface or skip them.
func preloadSessionFiles(ctx context.Context, bufs *buffers.Manager, rels []string, limit int) []preloadedFile {
	out := make([]preloadedFile, len(rels))
	if limit < 1 {
		limit = 1
	}
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for i, rel := range rels {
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
			data, info, err := bufs.FetchFile(ctx, rel)
			if err != nil {
				return
			}
			out[i] = preloadedFile{rel: rel, data: data, info: info, ok: true}
		})
	}
	wg.Wait()
	return out
}

// normalizeRecentFiles keeps non-empty, non-external rels, deduped
// newest first, capped at mruLimit.
func normalizeRecentFiles(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, rel := range in {
		if rel == "" || seen[rel] || buffers.IsUntitledKey(rel) || buffers.IsExternalKey(rel) {
			continue
		}
		seen[rel] = true
		out = append(out, rel)
		if len(out) == mruLimit {
			break
		}
	}
	return out
}

// mergeRecentFiles keeps primary's order and appends any extra rels
// not already present, capped at mruLimit.
func mergeRecentFiles(primary, extra []string) []string {
	out := normalizeRecentFiles(primary)
	for _, rel := range normalizeRecentFiles(extra) {
		if len(out) >= mruLimit {
			break
		}
		if !slices.Contains(out, rel) {
			out = append(out, rel)
		}
	}
	return out
}

// saveSessionSoon persists the current project session snapshot.
func (a *App) saveSessionSoon() {
	if a.activeBundle != nil && a.activeBundle.editorRoot {
		return // synthetic root has no persisted session
	}
	key := a.currentSessionKey()
	if key == "" || a.bufs == nil {
		return
	}
	var files, transient []string
	var cursors map[string]FileCursor
	var scrolls map[string]int
	for _, d := range a.bufs.Docs() {
		if d.External() || d.Untitled() {
			continue // external and untitled docs are never session-persisted
		}
		inLayout := false
		walkGroups(a.layout, func(g *editorGroup) {
			if _, ok := g.fileTab(d.Rel); ok {
				inLayout = true
			}
		})
		if !inLayout && a.editorWindowFor(d.Rel) != nil {
			continue // detached into an editor window: excluded from the session
		}
		files = append(files, d.Rel)
		if d.Transient {
			transient = append(transient, d.Rel)
		}
		if d.State == nil {
			continue
		}
		if cursors == nil {
			cursors = map[string]FileCursor{}
			scrolls = map[string]int{}
		}
		pos := d.State.CursorPos()
		cursors[d.Rel] = FileCursor{Line: pos.Line, Col: pos.Col}
		first, _ := d.State.VisibleLines()
		scrolls[d.Rel] = first
	}
	if a.settings.Sessions == nil {
		a.settings.Sessions = map[string]Session{}
	}
	layout := a.captureLayoutSnapshot()
	active := ""
	if g := a.focusedGroupPeek(); g != nil {
		active = g.activeRel()
	}
	if d, ok := a.bufs.Get(active); ok && (d.External() || d.Untitled()) {
		active = "" // never persist an external/untitled key as the session's active file
	}
	splitOpen, splitSecond, splitRatio := sessionLegacySplit(layout)
	langs := maps.Clone(a.langOverrides)
	for rel := range langs {
		if buffers.IsUntitledKey(rel) {
			delete(langs, rel)
		}
	}
	a.settings.Sessions[key] = Session{
		OpenFiles:   files,
		Transient:   transient,
		Active:      active,
		Expanded:    a.treeOpen.PeekKeys(),
		Activity:    a.activity.Peek(),
		Cursors:     cursors,
		Scrolls:     scrolls,
		Languages:   langs,
		SplitOpen:   splitOpen,
		SplitSecond: splitSecond,
		SplitRatio:  splitRatio,
		Layout:      layout,
		Recent:      normalizeRecentFiles(a.mru),
	}
	a.saveSettingsSoon()
}

// flushSessionAndSettings synchronously snapshots the active
func (a *App) flushSessionAndSettings() {
	a.saveSessionSoon()
	if a.ensureHub().cancelPendingSave(a) {
		a.saveSettingsSync()
	}
}
