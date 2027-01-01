package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"vsgo/internal/bg"
	"vsgo/internal/locales"
	"vsgo/internal/transport"
)

// openWSLPanel opens the connect panel on its distribution list.
func (a *App) openWSLPanel() {
	if a.wslOpen == nil {
		return
	}
	a.closeWSLBrowser()
	a.wslErr.Set("")
	a.showWSLList()
	a.wslOpen.Set(true)
	a.loadWSLDistros()
}

// openWSLPanelPrefilled reopens the panel in its form state with cfg
// filled in, so a failed redial or saved profile can be retried by hand.
func (a *App) openWSLPanelPrefilled(cfg transport.WSLConfig) {
	if a.wslOpen == nil {
		return
	}
	a.closeWSLBrowser()
	a.wslErr.Set("")
	a.wslDistro.Set(strings.TrimSpace(cfg.Distro))
	a.wslUser.Set(strings.TrimSpace(cfg.User))
	a.wslRoot.Set(strings.TrimSpace(cfg.Root))
	a.showWSLForm()
	a.wslOpen.Set(true)
	a.loadWSLDistros()
}

// closeWSLPanel hides the panel and drops its error line and browser.
func (a *App) closeWSLPanel() {
	a.wslOpen.Set(false)
	a.wslErr.Set("")
	a.closeWSLBrowser()
}

// wslFormMode reports the panel state: true = connection form,
// false = distribution list.
func (a *App) wslFormMode() bool {
	return a.wslForm == nil || a.wslForm.Get()
}

// showWSLForm switches the panel to the connection form.
func (a *App) showWSLForm() {
	if a.wslForm != nil {
		a.wslForm.Set(true)
	}
}

// showWSLList switches the panel back to the distribution list.
func (a *App) showWSLList() {
	if a.wslForm != nil {
		a.wslForm.Set(false)
	}
}

// wslRecentProfiles is the panel's recent list: WSL profiles from
// settings, newest first, capped like the SSH panel's recent hosts.
func (a *App) wslRecentProfiles() []RecentProject {
	var out []RecentProject
	for _, r := range a.settings.Recent {
		if r.Kind != remoteKindWSL {
			continue
		}
		out = append(out, r)
		if len(out) == 5 {
			break
		}
	}
	return out
}

// wslRecentLabel is one recent row: [user@]distro, then the folder
// when recorded.
func wslRecentLabel(r RecentProject) string {
	label := remoteHostLabel(r.User, r.Distro)
	if r.Root != "" {
		label += "  " + r.Root
	}
	return label
}

// fillWSLFromDistro picks a distribution row into the form.
func (a *App) fillWSLFromDistro(name string) {
	a.wslDistro.Set(name)
	a.wslUser.Set("")
	a.wslRoot.Set("")
	a.showWSLForm()
}

// fillWSLFromRecent copies a recent WSL profile into the form.
func (a *App) fillWSLFromRecent(r RecentProject) {
	a.wslDistro.Set(r.Distro)
	a.wslUser.Set(r.User)
	a.wslRoot.Set(r.Root)
	a.showWSLForm()
}

// loadWSLDistros refreshes the distribution list off the UI thread.
func (a *App) loadWSLDistros() {
	a.wslLoading.Set(true)
	a.wslErr.Set("")
	ctx := a.gitCtx()
	list := a.listWSLDistros
	if list == nil {
		list = transport.ListWSLDistros
	}
	bg.Go(func() {
		names, err := list(ctx)
		a.postRun(func() {
			if !a.wslOpen.Peek() {
				return
			}
			a.wslLoading.Set(false)
			if err != nil {
				a.wslErr.Set(err.Error())
				return
			}
			a.wslDistros.Set(names)
		})
	})
}

// connectWSL dials the form's distro, user and folder as a remote
// project.
func (a *App) connectWSL() {
	if a.wslConnecting.Peek() {
		return
	}
	distro := strings.TrimSpace(a.wslDistro.Peek())
	if distro == "" {
		a.toastMsg(locales.ToastWslDistroRequired())
		return
	}
	cfg := transport.WSLConfig{
		Distro: distro,
		User:   strings.TrimSpace(a.wslUser.Peek()),
		Root:   strings.TrimSpace(a.wslRoot.Peek()),
	}
	a.closeWSLBrowser()
	a.dialWSLPanel(cfg, distro)
}

// cancelWSLConnect aborts the in-flight panel dial; its completion
// callback sees the cancelled context and restores the form.
func (a *App) cancelWSLConnect() {
	if a.wslDialCancel != nil {
		a.wslDialCancel()
	}
}

// dialWSLPanel dials cfg with a cancelable context for the connect form.
func (a *App) dialWSLPanel(cfg transport.WSLConfig, label string) {
	a.showWSLForm()
	prevState := a.remoteState.Peek()
	a.closeWSLBrowser()
	p := wslRemoteProfile(cfg)
	a.dialSeq++
	ctx, cancel := context.WithCancel(a.rootContext())
	a.wslDialGen++
	gen := a.wslDialGen
	a.wslDialCancel = cancel
	a.wslErr.Set("")
	a.wslConnecting.Set(true)
	a.serverText.Set("connecting to " + label + "…")
	a.remoteState.Set(remoteStateConnecting)
	dialSeq := a.beginRemoteDial(remoteHostLabel(cfg.User, label))
	start := time.Now()
	bg.Go(func() {
		t, err := a.dialRemoteCtx(ctx, p)
		a.postRun(func() {
			if gen != a.wslDialGen {
				if t != nil {
					_ = t.Close()
				}
				return
			}
			a.endRemoteDial(dialSeq)
			wasCancelled := errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled)
			a.wslConnecting.Set(false)
			a.wslDialCancel = nil
			cancel()
			if err != nil {
				a.recordOpError("wsl dial", classifySSHError(err), start, err)
				a.serverText.Set("")
				if wasCancelled {
					a.remoteState.Set(prevState)
					a.wslOpen.Set(true)
					a.showWSLForm()
					a.toastMsg(locales.ToastWslConnectionCancelled())
					return
				}
				a.restoreRemoteState(prevState)
				if a.wslOpen.Peek() {
					a.showWSLForm()
					a.wslErr.Set(err.Error())
					return
				}
				a.toastMsg(err.Error())
				return
			}
			a.recordOpSuccess("wsl dial", start)
			a.wslOpen.Set(false)
			if !a.openProjectIntent(t, trustIntentExplicitRemote) {
				a.remoteState.Set(prevState)
				return
			}
			a.recordRecent(p.withRoot(t.RootAbs()).recent())
			a.markRemoteConnected(p, label, t)
			a.serverText.Set(p.serverPrefix() + a.remoteHost.Peek())
		})
	})
}

// openRecentWSL dials a saved WSL recent record.
func (a *App) openRecentWSL(r RecentProject) {
	if a.wslConnecting.Peek() {
		return
	}
	cfg := transport.WSLConfig{Distro: r.Distro, User: r.User, Root: r.Root}
	p := wslRemoteProfile(cfg)
	prevState := a.remoteState.Peek()
	a.serverText.Set("connecting to " + r.Distro + "…")
	a.remoteState.Set(remoteStateConnecting)
	dialSeq := a.beginRemoteDial(p.hostLabel())
	a.dialRemoteHandled(p, func(t transport.Transport) {
		a.endRemoteDial(dialSeq)
		if !a.openProjectIntent(t, trustIntentExplicitRemote) {
			a.remoteState.Set(prevState)
			return
		}
		a.recordRecent(r)
		a.markRemoteConnected(p, r.Distro, t)
		a.serverText.Set(p.serverPrefix() + a.remoteHost.Peek())
	}, func(err error) {
		a.endRemoteDial(dialSeq)
		a.restoreRemoteState(prevState)
		a.serverText.Set("")
		if a.wslOpen.Peek() {
			a.wslErr.Set(err.Error())
			return
		}
		a.toastMsg(err.Error())
	})
}

// restoreRemoteState puts the status bar back to the state before a
// failed or cancelled dial; a still-connecting state falls back to idle.
func (a *App) restoreRemoteState(prev string) {
	if prev == "" || prev == remoteStateConnecting {
		a.remoteState.Set(remoteStateDisconnected)
		return
	}
	a.remoteState.Set(prev)
}

// openWSLBrowser dials a temporary transport for the form's distro,
// rooted at /, and starts browsing the folder from the form's Folder.
func (a *App) openWSLBrowser() {
	a.closeWSLBrowser()
	distro := strings.TrimSpace(a.wslDistro.Peek())
	if distro == "" {
		a.toastMsg(locales.ToastWslDistroRequired())
		return
	}
	formRoot := strings.TrimSpace(a.wslRoot.Peek())
	cfg := transport.WSLConfig{Distro: distro, User: strings.TrimSpace(a.wslUser.Peek()), Root: "/"}
	a.wslBrowse.open.Set(true)
	a.wslBrowse.err.Set("")
	a.wslBrowse.entries.Set(nil)
	a.wslBrowse.path.Set(".")
	a.wslBrowse.loading.Set(true)
	a.wslBrowse.gen++
	gen := a.wslBrowse.gen
	ctx, cancel := context.WithCancel(a.rootContext())
	a.wslBrowse.dialCancel = cancel
	p := wslRemoteProfile(cfg)
	bg.Go(func() {
		t, err := a.dialRemoteCtx(ctx, p)
		a.postRun(func() {
			if gen != a.wslBrowse.gen {
				if t != nil {
					_ = t.Close()
				}
				return
			}
			a.wslBrowse.dialCancel = nil
			cancel()
			if err != nil {
				a.wslBrowse.loading.Set(false)
				a.wslBrowse.err.Set(err.Error())
				return
			}
			a.wslBrowseT = t
			a.loadWSLBrowserDir(sshBrowseInitialRel(formRoot, t), false)
		})
	})
}

// closeWSLBrowser hides the browser and closes its temporary transport.
func (a *App) closeWSLBrowser() {
	if a.wslBrowse != nil && a.wslBrowse.dialCancel != nil {
		a.wslBrowse.dialCancel()
		a.wslBrowse.dialCancel = nil
	}
	if a.wslBrowseT == nil && a.wslBrowse != nil && !a.wslBrowse.open.Peek() {
		return
	}
	if a.wslBrowse != nil {
		a.wslBrowse.gen++
	}
	if a.wslBrowseT != nil {
		_ = a.wslBrowseT.Close()
		a.wslBrowseT = nil
	}
	if a.wslBrowse != nil {
		a.wslBrowse.open.Set(false)
		a.wslBrowse.entries.Set(nil)
		a.wslBrowse.err.Set("")
		a.wslBrowse.loading.Set(false)
		a.wslBrowse.path.Set(".")
	}
}

// loadWSLBrowserDir lists rel (relative to the browser transport root)
// off the UI thread; writeRoot syncs the landed folder into the form's
// Folder field.
func (a *App) loadWSLBrowserDir(rel string, writeRoot bool) {
	t := a.wslBrowseT
	if t == nil {
		return
	}
	rel = cleanSSHRel(rel)
	abs := t.RelToAbs(rel)
	a.wslBrowse.gen++
	gen := a.wslBrowse.gen
	a.wslBrowse.path.Set(rel)
	a.wslBrowse.err.Set("")
	a.wslBrowse.loading.Set(true)
	a.wslBrowse.entries.Set(nil)
	ctx := a.rootContext()
	bg.Go(func() {
		entries, err := t.List(ctx, rel)
		a.postRun(func() {
			if gen != a.wslBrowse.gen {
				return
			}
			a.wslBrowse.loading.Set(false)
			if err != nil {
				a.wslBrowse.err.Set(err.Error())
				return
			}
			var dirs []transport.DirEntry
			for _, e := range entries {
				if e.IsDir {
					dirs = append(dirs, e)
				}
			}
			sortBrowseDirs(dirs)
			if writeRoot {
				a.wslRoot.Set(abs)
			}
			a.wslBrowse.entries.Set(dirs)
		})
	})
}

// navigateWSLBrowser moves within the browsed root and writes the
// landed folder into the form's Folder field.
func (a *App) navigateWSLBrowser(rel string) {
	a.loadWSLBrowserDir(rel, true)
}
