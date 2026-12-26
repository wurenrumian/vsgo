package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"vsgo/internal/bg"
	"vsgo/internal/locales"
	"vsgo/internal/procutil"
	"vsgo/internal/transport"
	"vsgo/internal/workspace"
)

func supportsRecycleBinOn(isLocal bool, goos string) bool {
	return isLocal && (goos == "windows" || goos == "darwin" || goos == "linux")
}

func supportsRecycleBin(isLocal bool) bool {
	return supportsRecycleBinOn(isLocal, runtime.GOOS)
}

func deleteConfirmMessage(rel string, canRecycle bool) string {
	if canRecycle {
		return locales.DialogMoveToRecycleBin(rel)
	}
	return locales.DialogDeletePermanentlyConfirm(rel)
}

func deleteConfirmMessageRemote(rel string) string {
	return locales.DialogMoveToTrash(rel)
}

// confirmPermanentDelete is asked only after a recycle failure; the
// file stays put until the user confirms here.
var confirmPermanentDelete = func(a *App, message string) bool {
	return confirmAction(a, message, locales.DialogDeletePermanently())
}

func (a *App) deleteLifecycleCtx(bundle *projectBundle, fallback context.Context) context.Context {
	if bundle != nil && bundle.ctx != nil {
		return bundle.ctx
	}
	if fallback != nil {
		return fallback
	}
	return a.rootContext()
}

func (a *App) deleteNode(n workspace.Node) {
	if a.treeMulti != nil && a.treeMulti.PeekLen() > 1 && a.treeMulti.PeekHas(n.Rel) {
		a.deleteSelected()
		return
	}
	a.deleteNodeSingle(n)
}

func (a *App) deleteNodeSingle(n workspace.Node) {
	if a.proj == nil {
		return
	}
	if a.bufs != nil {
		for _, d := range a.bufs.Docs() {
			if (d.Rel == n.Rel || strings.HasPrefix(d.Rel, n.Rel+"/")) && d.Buffer.Modified() {
				a.toastMsg(locales.ToastFileSaveOrCloseFirst())
				return
			}
		}
	}
	t := a.proj.T
	bundle := a.activeBundle
	_, isLocal := t.(*transport.Local)
	canRecycle := supportsRecycleBin(isLocal)
	confirmMsg := deleteConfirmMessage(n.Rel, canRecycle)
	if !canRecycle && !isLocal {
		confirmMsg = deleteConfirmMessageRemote(n.Rel)
	}
	if !confirmAction(a, confirmMsg, locales.DialogDelete()) {
		return
	}
	if a.bufs != nil {
		for _, d := range a.bufs.Docs() {
			if d.Rel == n.Rel || strings.HasPrefix(d.Rel, n.Rel+"/") {
				a.closeDocNow(d.Rel)
			}
		}
	}
	lw := a.watcher
	if bundle != nil && bundle.watcher != nil {
		lw = bundle.watcher
	}
	var watchSnap subtreeWatchSnapshot
	if lw != nil {
		watchSnap = lw.snapshotSubtree(n.Rel)
		lw.unwatchSubtree(n.Rel)
	}
	restoreWatches := func() { lw.restoreSubtree(watchSnap) }
	ctx := a.deleteLifecycleCtx(bundle, a.gitCtx())
	bg.Go(func() { a.performDeleteCaptured(ctx, t, bundle, n.Rel, n.IsDir, isLocal, canRecycle, restoreWatches) })
}

// deleteSelected deletes the current tree selection: one row keeps
// single-delete semantics, several rows go through deleteNodes.
func (a *App) deleteSelected() {
	nodes := a.treeSelectedNodes()
	switch {
	case len(nodes) == 0:
	case len(nodes) == 1:
		a.deleteNodeSingle(nodes[0])
	default:
		a.deleteNodes(nodes)
	}
}

func relAtOrUnder(rel, root string) bool {
	return rel == root || strings.HasPrefix(rel, root+"/")
}

// uncoveredTreeNodes sorts parents first and drops nodes a selected
// ancestor already covers.
func uncoveredTreeNodes(nodes []workspace.Node) []workspace.Node {
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Rel < nodes[j].Rel })
	out := nodes[:0]
	for _, n := range nodes {
		covered := false
		for _, m := range out {
			if relAtOrUnder(n.Rel, m.Rel) {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, n)
		}
	}
	return out
}

// removeForDelete is the batch counterpart of performDeleteCaptured's
// core: recycle when supported, else permanent remove. There is no
// per-item fallback prompt; batch failures surface in one summary.
// A remote transport tries its trash first and falls back to a
// permanent remove only when no trash tool exists there.
func removeForDelete(ctx context.Context, t transport.Transport, rel string, isDir, canRecycle bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if t == nil {
		return fmt.Errorf("no project transport")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !canRecycle {
		if _, isLocal := t.(*transport.Local); isLocal {
			return t.Remove(ctx, rel)
		}
		rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := remoteTrash(rctx, t, rel, isDir)
		cancel()
		if errors.Is(err, errRemoteTrashUnavailable) {
			return t.Remove(ctx, rel)
		}
		return err
	}
	rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	err := recycleBin(rctx, t.RelToAbs(rel), isDir)
	cancel()
	return err
}

// deleteNodes removes every node under one confirmation. A failed
// item stays put with its watches restored; the rest still go and
// the failures are reported in a single summary toast.
func (a *App) deleteNodes(nodes []workspace.Node) {
	if a.proj == nil || len(nodes) == 0 {
		return
	}
	nodes = uncoveredTreeNodes(nodes)
	if len(nodes) == 0 {
		return
	}
	if len(nodes) == 1 {
		a.deleteNodeSingle(nodes[0])
		return
	}
	if a.bufs != nil {
		for _, d := range a.bufs.Docs() {
			if !d.Buffer.Modified() {
				continue
			}
			for _, n := range nodes {
				if relAtOrUnder(d.Rel, n.Rel) {
					a.toastMsg(locales.ToastFileSaveOrCloseFirst())
					return
				}
			}
		}
	}
	t := a.proj.T
	bundle := a.activeBundle
	_, isLocal := t.(*transport.Local)
	canRecycle := supportsRecycleBin(isLocal)
	var msg strings.Builder
	msg.WriteString(locales.DialogDeleteSelectedItems(strconv.Itoa(len(nodes))))
	for _, n := range nodes {
		if n.IsDir {
			msg.WriteString(locales.DialogDeleteFoldersContents())
			break
		}
	}
	if !confirmAction(a, msg.String(), locales.DialogDelete()) {
		return
	}
	if a.bufs != nil {
		for _, d := range a.bufs.Docs() {
			for _, n := range nodes {
				if relAtOrUnder(d.Rel, n.Rel) {
					a.closeDocNow(d.Rel)
					break
				}
			}
		}
	}
	lw := a.watcher
	if bundle != nil && bundle.watcher != nil {
		lw = bundle.watcher
	}
	type watchItem struct {
		rel  string
		snap subtreeWatchSnapshot
	}
	var snaps []watchItem
	if lw != nil {
		for _, n := range nodes {
			snaps = append(snaps, watchItem{n.Rel, lw.snapshotSubtree(n.Rel)})
			lw.unwatchSubtree(n.Rel)
		}
	}
	ctx := a.deleteLifecycleCtx(bundle, a.gitCtx())
	bg.Go(func() {
		var failed []string
		restore := func(rel string) {
			if lw == nil {
				return
			}
			for _, s := range snaps {
				if s.rel == rel {
					lw.restoreSubtree(s.snap)
					return
				}
			}
		}
		for i, n := range nodes {
			if err := removeForDelete(ctx, t, n.Rel, n.IsDir, canRecycle); err != nil {
				failed = append(failed, n.Rel)
				restore(n.Rel)
				if ctx.Err() != nil {
					for _, rest := range nodes[i+1:] {
						failed = append(failed, rest.Rel)
						restore(rest.Rel)
					}
					break
				}
			}
		}
		failedSet := map[string]bool{}
		for _, rel := range failed {
			failedSet[rel] = true
		}
		var gone []string
		for _, n := range nodes {
			if !failedSet[n.Rel] {
				gone = append(gone, n.Rel)
			}
		}
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			for _, rel := range gone {
				if a.treeMulti != nil {
					a.treeMulti.Delete(rel)
				}
				if a.treeAnchor == rel {
					a.treeAnchor = ""
				}
			}
			a.pruneMRU(gone...)
			a.invalidateTree()
			a.refreshGitSoon()
			if len(failed) > 0 {
				a.toastMsg(locales.ToastDeletedItemsResult(strconv.Itoa(len(gone)), strconv.Itoa(len(nodes)), strings.Join(failed, ", ")))
			}
		})
	})
}

// performDelete is the direct-call seam (tests drive the
// recycle/fallback paths without a dialog): it captures the current
// transport, bundle and lifecycle ctx.
func (a *App) performDelete(rel string, isDir, isLocal bool) {
	var t transport.Transport
	if a.proj != nil {
		t = a.proj.T
	}
	var lw *localWatcher
	var watchSnap subtreeWatchSnapshot
	if isDir && a.watcher != nil {
		lw = a.watcher
		watchSnap = lw.snapshotSubtree(rel)
		lw.unwatchSubtree(rel)
	}
	var restoreWatches func()
	if lw != nil {
		restoreWatches = func() { lw.restoreSubtree(watchSnap) }
	}
	ctx := a.deleteLifecycleCtx(a.activeBundle, a.gitCtx())
	a.performDeleteCaptured(ctx, t, a.activeBundle, rel, isDir, isLocal, isLocal, restoreWatches)
}

// performDeleteCaptured runs against the captured project; a project
// switch must not let its tree/git refresh touch the new project.
// restore brings back the watches removed for the attempt when the
// delete is abandoned or fails; a successful delete leaves them off.
func (a *App) performDeleteCaptured(ctx context.Context, t transport.Transport, bundle *projectBundle, rel string, isDir, isLocal, canRecycle bool, restore func()) {
	if ctx == nil {
		ctx = a.deleteLifecycleCtx(bundle, a.gitCtx())
	}
	abandon := func() {
		if restore != nil {
			restore()
		}
	}
	done := func(err error) {
		if err != nil {
			abandon()
		}
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				a.toastMsg(locales.ToastDeleteError(err.Error()))
				return
			}
			a.pruneMRU(rel)
			a.invalidateTree()
			a.refreshGitSoon()
		})
	}
	if t == nil {
		done(fmt.Errorf("no project transport"))
		return
	}
	// askPermanentDelete toasts (when toast != "") on the UI thread,
	// then asks; the file stays put until the user confirms a
	// permanent remove.
	askPermanentDelete := func(message, toast string) {
		a.postRun(func() {
			if !a.bundleIsActive(bundle) || (bundle != nil && bundle.destroyed) || ctx.Err() != nil {
				abandon()
				return
			}
			if toast != "" {
				a.toastMsg(toast)
			}
			if !confirmPermanentDelete(a, message) {
				abandon()
				return
			}
			if !a.bundleIsActive(bundle) || (bundle != nil && bundle.destroyed) || ctx.Err() != nil {
				abandon()
				return
			}
			bg.Go(func() {
				if ctx.Err() != nil {
					abandon()
					return
				}
				rmCtx, rmCancel := context.WithTimeout(ctx, 30*time.Second)
				defer rmCancel()
				if rmCtx.Err() != nil {
					abandon()
					return
				}
				done(t.Remove(rmCtx, rel))
			})
		})
	}
	if !canRecycle {
		if err := ctx.Err(); err != nil {
			done(err)
			return
		}
		// Remote projects trash first; a *Local transport is never
		// remote, whatever isLocal claims.
		if _, isLocalT := t.(*transport.Local); !isLocal && !isLocalT {
			rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			terr := remoteTrash(rctx, t, rel, isDir)
			cancel()
			if terr == nil {
				done(nil)
				return
			}
			if ctx.Err() != nil {
				abandon()
				return
			}
			if errors.Is(terr, errRemoteTrashUnavailable) {
				askPermanentDelete(locales.DialogRemoteTrashUnavailable(rel), "")
				return
			}
			askPermanentDelete(
				locales.DialogCouldNotMoveToTrashConfirm(rel),
				locales.ToastCouldNotMoveToTrash(rel, terr.Error()))
			return
		}
		done(t.Remove(ctx, rel))
		return
	}
	if err := ctx.Err(); err != nil {
		done(err)
		return
	}
	rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	rerr := recycleBin(rctx, t.RelToAbs(rel), isDir)
	cancel()
	if rerr == nil {
		done(nil)
		return
	}
	if ctx.Err() != nil {
		abandon()
		return
	}
	askPermanentDelete(
		locales.DialogCouldNotMoveToRecycleBinConfirm(rel),
		locales.ToastCouldNotMoveToRecycleBin(rel, rerr.Error()))
}

// recycleBin moves abs (a local absolute path) to the OS trash/Recycle Bin.
var recycleBin = func(ctx context.Context, abs string, isDir bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	switch runtime.GOOS {
	case "windows":
		const script = `Add-Type -AssemblyName Microsoft.VisualBasic; ` +
			`if ($env:VSGO_DELETE_ISDIR -eq '1') { [Microsoft.VisualBasic.FileIO.FileSystem]::DeleteDirectory($env:VSGO_DELETE_PATH, [Microsoft.VisualBasic.FileIO.UIOption]::OnlyErrorDialogs, [Microsoft.VisualBasic.FileIO.RecycleOption]::SendToRecycleBin) } ` +
			`else { [Microsoft.VisualBasic.FileIO.FileSystem]::DeleteFile($env:VSGO_DELETE_PATH, [Microsoft.VisualBasic.FileIO.UIOption]::OnlyErrorDialogs, [Microsoft.VisualBasic.FileIO.RecycleOption]::SendToRecycleBin) }`
		dirFlag := "0"
		if isDir {
			dirFlag = "1"
		}
		cmd := procutil.NoWindow(exec.CommandContext(ctx, "powershell",
			"-NoProfile", "-NonInteractive", "-Command", script))
		cmd.Env = append(os.Environ(),
			"VSGO_DELETE_PATH="+abs,
			"VSGO_DELETE_ISDIR="+dirFlag,
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	case "darwin":
		if _, err := exec.LookPath("trash"); err == nil {
			out, err := exec.CommandContext(ctx, "trash", "--", abs).CombinedOutput()
			if err != nil {
				return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
			}
			return nil
		}
		cmd := exec.CommandContext(ctx, "osascript",
			"-e", "on run argv",
			"-e", `tell application "Finder" to delete POSIX file (item 1 of argv)`,
			"-e", "end run",
			"--", abs)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	case "linux":
		if _, err := exec.LookPath("gio"); err == nil {
			out, err := exec.CommandContext(ctx, "gio", "trash", "--", abs).CombinedOutput()
			if err != nil {
				return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
			}
			return nil
		}
		if _, err := exec.LookPath("trash-put"); err == nil {
			out, err := exec.CommandContext(ctx, "trash-put", "--", abs).CombinedOutput()
			if err != nil {
				return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
			}
			return nil
		}
		return fmt.Errorf("no local trash utility found (install gio or trash-cli)")
	default:
		return fmt.Errorf("local trash is not supported on %s", runtime.GOOS)
	}
}
