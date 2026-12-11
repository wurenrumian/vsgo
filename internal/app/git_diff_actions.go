package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/gitsvc"
	"vsgo/internal/transport"

	"github.com/egoist/mygo/ui/editor"
)

// OpenDiff shows the HEAD diff of the active doc in a DiffView.
func (a *App) OpenDiff() {
	if d := a.activeDoc(); d != nil {
		a.openDiff(d.Rel)
	}
}

// openDiff shows the HEAD diff of rel (opening the file first if needed).
func (a *App) openDiff(rel string) {
	d := a.openRel(rel, nil, false)
	if d == nil {
		return
	}
	ctx := a.gitCtx()
	git := a.git
	bundle := a.activeBundle
	bg.Go(func() {
		base, ok := git.BaseText(ctx, d.Rel)
		if !ok {
			// No HEAD version (untracked/new file): diff against the
			// empty base so every line shows as added, as VS Code's
			// "Open Changes" does — instead of doing nothing.
			base = ""
		}
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			baseBuf := editor.NewBuffer(base)
			baseBuf.SetLanguage(editor.LanguageFor(d.Rel))
			ds := &editor.DiffState{Old: baseBuf, New: d.Buffer, Editable: true, Bindings: a.editorBindings()}
			a.applyEditorFontToDiffState(ds)
			a.diffState = ds
			a.gitState.commitDiff.Set("")
			a.gitState.diffRel.Set(d.Rel)
		})
	})
}

// refreshCommits reloads the Source Control COMMITS list (Log 20).
func (a *App) refreshCommits() {
	if a.git == nil {
		return
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	allBranches := a.settings.ScmAllBranches
	bg.Go(func() {
		cs, err := git.Log(ctx, 20, allBranches)
		if err != nil {
			return
		}
		a.postRun(func() {
			if a.bundleIsActive(bundle) {
				a.gitState.commits.Set(cs)
			}
		})
	})
}

// commitInfo is the parsed head of `git show --stat` output for
// the summary card. The per-file stat lines are dropped — the card
// lists the same paths as clickable rows, so rendering the raw
// block only duplicated them (user screenshot 2026-12-10).
type commitInfo struct {
	Short   string
	Subject string
	Author  string
	Date    string
	Summary string // totals line verbatim ("N files changed, ..."), "" if absent
}

func parseCommitStat(text string) commitInfo {
	var info commitInfo
	var lines []string
	for _, ln := range strings.Split(text, "\n") {
		if strings.TrimSpace(ln) != "" {
			lines = append(lines, ln)
		}
	}
	if len(lines) == 0 {
		return info
	}
	head := strings.TrimSpace(lines[0])
	if i := strings.Index(head, " "); i > 0 {
		info.Short, info.Subject = head[:i], strings.TrimSpace(head[i+1:])
	} else {
		info.Subject = head
	}
	for _, ln := range lines[1:] {
		trimmed := strings.TrimSpace(ln)
		switch {
		case strings.HasPrefix(trimmed, "Author:"):
			info.Author = strings.TrimSpace(strings.TrimPrefix(trimmed, "Author:"))
		case strings.HasPrefix(trimmed, "Date:"):
			info.Date = strings.TrimSpace(strings.TrimPrefix(trimmed, "Date:"))
		case strings.Contains(trimmed, " changed"):
			// Totals line ("N files changed, ..."): the only
			// post-header line carrying " changed" (a subject
			// containing it sits in lines[0], handled above).
			info.Summary = trimmed
		}
	}
	return info
}

// currentProjectID is the identity the commit card records at open
// time: the session projectKey, falling back to the project root
// name before any key was assigned (both are "" with no project).
func (a *App) currentProjectID() string {
	if a.projectKey != "" {
		return a.projectKey
	}
	return a.projectName.Peek()
}

// commitStatVisible gates the card itself (defense in depth behind
// the clear-on-switch in setActivity/openProject, T-0042): only in
// the git view, and only for the project it was opened from.
func (a *App) commitStatVisible() bool {
	return a.gitState.commitStat.Get() != "" && a.activity.Get() == "git" &&
		a.gitState.commitStatProject == a.currentProjectID()
}

// closeCommitStat dismisses the commit summary card (× button, the
// card's global Esc, leaving the git view, and project switches
// alike) and invalidates any in-flight showCommitStat fetch.
func (a *App) closeCommitStat() {
	a.gitState.commitStatGen++
	a.gitState.commitStatProject = ""
	a.gitState.commitStat.Set("")
	a.gitState.commitSel.Set("")
	a.gitState.commitFiles.Set(nil)
}

// showCommitStat fetches `git show --stat` for a history row into the
// summary card.
func (a *App) showCommitStat(hash string) {
	if a.git == nil || hash == "" {
		return
	}
	a.gitState.commitStatGen++
	gen := a.gitState.commitStatGen
	project := a.currentProjectID()
	a.gitState.commitStatProject = project
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		text, err := git.ShowStat(ctx, hash)
		files, ferr := git.CommitFiles(ctx, hash)
		a.postRun(func() {
			// A close, view switch, project switch, or a newer
			// click superseded this fetch while it ran (T-0042).
			if !a.bundleIsActive(bundle) {
				return
			}
			if a.gitState.commitStatGen != gen || a.currentProjectID() != project {
				return
			}
			if err != nil {
				a.toastError("git show: " + err.Error())
				return
			}
			a.gitState.commitStat.Set(text)
			if a.gitState.commitSel.Peek() == hash {
				if ferr != nil {
					a.gitState.commitFiles.Set(nil)
				} else {
					a.gitState.commitFiles.Set(files)
				}
			}
		})
	})
}

// blameCurrentFile is the git.blame command: blame the active file.
// With no active file it toasts and the panel stays closed.
func (a *App) blameCurrentFile() {
	d := a.activeDoc()
	if d == nil {
		a.toastMsg("Git: Blame: no active file")
		return
	}
	a.blameFile(d.Rel)
}

// blameFile opens the Blame panel for rel and fetches its committed
// blame off the UI thread. A fetch failure shows in the panel as an
// error row (not also a toast: the panel stays open with the text,
// where a toast would vanish). blameDirty is the dirty state at
// fetch time: blame covers only the committed version, so a file
// with unsaved changes gets the panel's muted note.
func (a *App) blameFile(rel string) {
	if a.git == nil || rel == "" {
		return
	}
	dirty := false
	if a.bufs != nil {
		if d, ok := a.bufs.Get(rel); ok && d.Buffer.Modified() {
			dirty = true
		}
	}
	if !dirty {
		if st := a.gitState.status.Peek(); st != nil {
			if fs, ok := st.Files[rel]; ok && fs.Dirty() {
				dirty = true
			}
		}
	}
	a.clearBlameInlays() // a new target supersedes the old tail
	a.gitState.blameGen++
	gen := a.gitState.blameGen
	a.gitState.blameRel.Set(rel)
	a.gitState.blameLines.Set(nil)
	a.gitState.blameErr.Set("")
	a.gitState.blameDirty.Set(dirty)
	a.gitState.blameSel.Set("")
	a.gitState.blameOpen.Set(true)
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		lines, err := git.Blame(ctx, rel)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if a.gitState.blameGen != gen {
				return // superseded by a newer blame fetch
			}
			if a.gitState.blameRel.Peek() != rel {
				return // superseded by a newer blame target
			}
			if err != nil {
				a.gitState.blameErr.Set(err.Error())
				return
			}
			a.gitState.blameLines.Set(lines)
			a.applyBlameInlays()
		})
	})
}

// blameRowID is the Blame list's row key for one line.
func blameRowID(bl gitsvc.BlameLine) string {
	return fmt.Sprintf("blame-%d", bl.Line)
}

// jumpToBlame permanently opens the blamed file and lands the caret
// on the line — the same landing jumpToProblem uses (openRel plus
// pendingGoto, with an immediate GoTo).
func (a *App) jumpToBlame(bl gitsvc.BlameLine) {
	rel := a.gitState.blameRel.Peek()
	if rel == "" {
		return
	}
	d := a.openRel(rel, nil, true)
	if d == nil {
		return
	}
	pos := editor.Pos{Line: bl.Line - 1, Col: 0}
	a.pendingGoto[rel] = pos
	d.State.GoTo(pos)
	a.applyBlameInlays()
}

// openCommitDiff shows the parent-vs-commit diff of one file from
// the stat card in the existing DiffView (standalone: no doc is
// opened, both sides are the historical texts). Binary files get a
// named toast, never a fake diff.
func (a *App) openCommitDiff(hash, rel string) {
	if a.git == nil || hash == "" || rel == "" {
		return
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		before, after, err := git.CommitTextPair(ctx, hash, rel)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				if errors.Is(err, gitsvc.ErrBinaryFile) {
					a.toastMsg("Binary file - diff not supported: " + rel)
					return
				}
				a.toastMsg("commit diff: " + err.Error())
				return
			}
			oldBuf := editor.NewBuffer(before)
			oldBuf.SetLanguage(editor.LanguageFor(rel))
			newBuf := editor.NewBuffer(after)
			newBuf.SetLanguage(editor.LanguageFor(rel))
			ds := &editor.DiffState{Old: oldBuf, New: newBuf, Bindings: a.editorBindings()}
			a.applyEditorFontToDiffState(ds)
			a.diffState = ds
			a.gitState.diffRel.Set("")
			a.closeCommitStat()
			a.gitState.commitDiff.Set(rel)
		})
	})
}

// loadFileHunks refreshes the Hunks section for the SCM selection.
// Only tracked files with a worktree change have hunks: untracked
// files have no diff, and conflicted files are resolved in the
// editor, not by hunk apply.
func (a *App) loadFileHunks(rel string) {
	if a.git == nil || rel == "" {
		if a.gitState.hunks != nil {
			a.gitState.hunks.Set(nil)
		}
		return
	}
	if st := a.gitState.status.Peek(); st != nil && !st.NotRepo {
		fs, ok := st.Files[rel]
		if !ok || fs.Untracked || fs.Conflict || fs.Worktree == ' ' || fs.Worktree == '.' || fs.Worktree == 0 {
			a.gitState.hunks.Set(nil)
			return
		}
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		hs, err := git.FileHunks(ctx, rel)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if a.gitState.sel.Peek() != rel {
				return
			}
			if err != nil {
				a.gitState.hunks.Set(nil)
				return
			}
			a.gitState.hunks.Set(hs)
		})
	})
}

// gitStageHunk stages one unstaged hunk of the selected file; the
// hunk then leaves the list and the file gains a staged part.
func (a *App) gitStageHunk(h gitsvc.Hunk) {
	a.gitHunkOp(func(ctx context.Context, git *gitsvc.Service, rel string) error {
		return git.StageHunk(ctx, rel, h)
	})
}

// gitRevertHunk discards one unstaged hunk from the worktree.
func (a *App) gitRevertHunk(h gitsvc.Hunk) {
	a.gitHunkOp(func(ctx context.Context, git *gitsvc.Service, rel string) error {
		return git.RevertHunk(ctx, rel, h)
	})
}

func (a *App) gitHunkOp(op func(context.Context, *gitsvc.Service, string) error) {
	if a.gitWriteBlocked() {
		return
	}
	rel := a.gitState.sel.Peek()
	if rel == "" || a.git == nil {
		a.toastMsg("Select a file in Source Control first.")
		return
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		err := op(ctx, git, rel)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				a.toastMsg("git: " + err.Error())
				return
			}
			a.refreshGitSoon()
			a.loadFileHunks(rel)
		})
	})
}

// sessionOpenFiles returns the persisted open-file list for a
// session key (the files restoreSession is about to open).
func (a *App) sessionOpenFiles(key string) []string {
	ses, ok := a.settings.Sessions[key]
	if !ok {
		return nil
	}
	return append([]string(nil), ses.OpenFiles...)
}

// prewarmBundleBase fetches HEAD (rev + per-file BaseText) for rels
// into b's cache off the UI thread, then installs into the docs
// that exist by landing time. Generation-guarded: a landing for
// superseded services (baseGen moved) or a destroyed bundle is
// dropped; a landing for a merely parked bundle installs into
// that bundle's own docs only — it never touches the active
// project's screen.
func (a *App) prewarmBundleBase(b *projectBundle, rels []string) {
	if b == nil || b.destroyed || b.git == nil || b.ctx == nil || len(rels) == 0 {
		return
	}
	seen := map[string]bool{}
	uniq := rels[:0]
	for _, rel := range rels {
		if rel == "" || seen[rel] {
			continue
		}
		seen[rel] = true
		uniq = append(uniq, rel)
	}
	if len(uniq) == 0 {
		return
	}
	gen := b.baseGen.Load()
	git, ctx := b.git, b.ctx
	bg.Go(func() {
		rev, revOk := git.HeadRev(ctx)
		if ctx.Err() != nil {
			return
		}
		if b.baseGen.Load() == gen {
			b.setBaseHeadRev(rev, revOk)
		}
		type fetched struct {
			rel, text string
			ok        bool
		}
		var out []fetched
		for _, rel := range uniq {
			if ctx.Err() != nil {
				return
			}
			text, ok := git.BaseText(ctx, rel)
			if revOk && b.baseGen.Load() == gen {
				b.storeBase(rel, text, ok)
			}
			out = append(out, fetched{rel, text, ok})
		}
		if revOk && b.baseGen.Load() == gen {
			b.baseSyncSlow.Store(false)
		}
		a.postRun(func() {
			if b.destroyed || b.baseGen.Load() != gen || b.bufs == nil {
				return
			}
			for _, f := range out {
				d, ok := b.bufs.Get(f.rel)
				if !ok || d.State == nil {
					continue
				}
				if f.ok {
					if d.State.DiffBase != nil && d.State.DiffBase.String() == f.text {
						continue
					}
					baseBuf := editor.NewBuffer(f.text)
					baseBuf.SetLanguage(editor.LanguageFor(d.Rel))
					d.State.DiffBase = baseBuf
				} else {
					d.State.DiffBase = nil
				}
				d.State.Refresh()
			}
		})
	})
}

// baseFlightKey identifies one in-flight async DiffBase fetch:
// bundle + rel + generation, so a superseded generation never
// suppresses a fresh fetch and repeated refreshGit rounds coalesce.
type baseFlightKey struct {
	bundle *projectBundle
	rel    string
	gen    int32
}

func (a *App) claimBaseFlight(k baseFlightKey) bool {
	a.baseFlightMu.Lock()
	defer a.baseFlightMu.Unlock()
	if a.baseInFlight == nil {
		a.baseInFlight = map[baseFlightKey]bool{}
	}
	if a.baseInFlight[k] {
		return false
	}
	a.baseInFlight[k] = true
	return true
}

func (a *App) releaseBaseFlight(k baseFlightKey) {
	a.baseFlightMu.Lock()
	delete(a.baseInFlight, k)
	a.baseFlightMu.Unlock()
}

// baseInstaller builds the generation-guarded DiffBase install for d.
func (a *App) baseInstaller(bundle *projectBundle, gen int32, d *buffers.Doc) func(string, bool) {
	return func(base string, ok bool) {
		if bundle != nil && (bundle.destroyed || bundle.baseGen.Load() != gen) {
			return
		}
		if d == nil || d.State == nil {
			return
		}
		if !ok {
			d.State.DiffBase = nil
		} else {
			if d.State.DiffBase != nil && d.State.DiffBase.String() == base {
				return // already installed (cache-hit refresh loop)
			}
			baseBuf := editor.NewBuffer(base)
			baseBuf.SetLanguage(editor.LanguageFor(d.Rel))
			d.State.DiffBase = baseBuf
		}
		d.State.Refresh()
	}
}

// attachBase fetches the HEAD text for a doc and installs it as DiffBase.
// First-open fast path (openRel/saveAsToDoc): cache hit installs
// instantly; a local miss installs synchronously ONCE for the newly
// opened doc only — installing before the first frame paints keeps
// the framework editor's gutter slot constant (its gutterWidth grows
// 6px once DiffBase lands, so a late install visibly shifted text).
// Batch refreshes (refreshGit after every save, N open tabs) must NOT
// use this path: they go through attachBaseAsync, which never runs
// git show on the UI thread.
//
// Remote (SSH) projects (T-0074): the per-bundle cache is checked
// first — prewarm at materialize/activate fills it for the files
// session restore is about to open, so the common remote open
// installs synchronously at first frame with zero added latency.
// A miss makes one bounded synchronous attempt
// (defaultRemoteBaseSyncBudget); on timeout it falls back to the
// old background fetch, and the bundle stops attempting sync
// until a prewarm succeeds (one bounded stall per slow episode,
// not one per file). Every install is generation-guarded
// (bundle.baseGen): a landing for superseded services or a
// destroyed bundle is dropped; a parked bundle's own docs may
// still receive their base (invisible, and warm for reactivation).
func (a *App) attachBase(d *buffers.Doc) {
	if d == nil || d.State == nil || d.External() {
		return // no git base outside the project (T-0032③)
	}
	bundle := a.activeBundle
	git := a.git
	if git == nil {
		return
	}
	ctx := a.gitCtx()
	var gen int32
	if bundle != nil {
		gen = bundle.baseGen.Load()
	}
	install := a.baseInstaller(bundle, gen, d)
	if bundle != nil {
		if text, ok, hit := bundle.cachedBase(d.Rel); hit {
			install(text, ok)
			return
		}
	}
	// Local predicate along the existing convention
	// (project_bundle.go, fileops.go): bundle.t, falling back to
	// a.proj.T — after a remote disconnect bundle.t is nil while
	// proj.T still points at the closed SSH transport, which is not
	// Local and correctly stays on the async path.
	var t transport.Transport
	if bundle != nil {
		t = bundle.t
	}
	if t == nil && a.proj != nil {
		t = a.proj.T
	}
	if _, isLocal := t.(*transport.Local); isLocal {
		install(git.BaseText(ctx, d.Rel))
		return
	}
	if bundle != nil && !bundle.baseSyncSlow.Load() {
		cctx, cancel := context.WithTimeout(ctx, a.remoteBaseSyncBudget())
		text, ok := git.BaseText(cctx, d.Rel)
		timedOut := cctx.Err() != nil
		cancel()
		if !timedOut {
			if bundle.baseRevIsKnown() {
				bundle.storeBase(d.Rel, text, ok)
			}
			install(text, ok)
			return
		}
		bundle.baseSyncSlow.Store(true)
	}
	bg.Go(func() {
		base, ok := git.BaseText(ctx, d.Rel)
		if bundle != nil && bundle.baseGen.Load() == gen {
			bundle.storeBase(d.Rel, base, ok)
		}
		a.postRun(func() { install(base, ok) })
	})
}

// attachBaseAsync is the refreshGit batch path: a cache hit installs
// instantly on the UI thread; a miss spawns ONE background git show
// per (bundle, rel, generation) — repeated refreshGit rounds while
// it is in flight coalesce instead of stacking subprocesses — and
// installs in postRun only if the bundle is still active, the
// generation still matches, and the doc is still the open one.
func (a *App) attachBaseAsync(d *buffers.Doc) {
	if d == nil || d.State == nil || d.External() {
		return
	}
	bundle := a.activeBundle
	git := a.git
	if git == nil {
		return
	}
	ctx := a.gitCtx()
	var gen int32
	if bundle != nil {
		gen = bundle.baseGen.Load()
		if text, ok, hit := bundle.cachedBase(d.Rel); hit {
			a.baseInstaller(bundle, gen, d)(text, ok)
			return
		}
	}
	flight := baseFlightKey{bundle: bundle, rel: d.Rel, gen: gen}
	if !a.claimBaseFlight(flight) {
		return
	}
	install := a.baseInstaller(bundle, gen, d)
	rel := d.Rel
	bg.Go(func() {
		defer a.releaseBaseFlight(flight)
		base, ok := git.BaseText(ctx, rel)
		if bundle != nil && bundle.baseGen.Load() == gen {
			bundle.storeBase(rel, base, ok)
		}
		a.postRun(func() {
			if bundle != nil && (bundle.destroyed || bundle.baseGen.Load() != gen) {
				return
			}
			if !a.bundleIsActive(bundle) {
				return
			}
			mgr := a.bufs
			if bundle != nil && bundle.bufs != nil {
				mgr = bundle.bufs
			}
			if mgr != nil {
				if cur, open := mgr.Get(rel); !open || cur != d {
					return
				}
			}
			install(base, ok)
		})
	})
}
