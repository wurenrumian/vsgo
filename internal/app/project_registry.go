package app

import (
	"path"
	"path/filepath"
	"slices"
	"sort"

	isettings "vsgo/internal/settings"
)

// sharedProject is one window's open project as seen by other
// windows; it carries display facts only, never runtime state.
type sharedProject struct {
	Key       string
	Name      string
	OwnerSlot string
	Remote    bool
	Trusted   bool
}

// setWindowProjects replaces slot's registry entries with list and
// reports whether the stored set changed. A key already held by
// another slot is skipped so duplicate syncs cannot ping-pong.
func (h *runtimeHub) setWindowProjects(slot string, list []sharedProject) bool {
	if h == nil {
		return false
	}
	if slot == "" {
		slot = "main"
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.projects == nil {
		h.projects = map[string]sharedProject{}
	}
	before := projectsOfSlotLocked(h.projects, slot)
	for k, p := range h.projects {
		if p.OwnerSlot == slot {
			delete(h.projects, k)
		}
	}
	seen := map[string]bool{}
	for _, p := range list {
		if p.Key == "" || seen[p.Key] {
			continue
		}
		seen[p.Key] = true
		p.OwnerSlot = slot
		if _, held := h.projects[p.Key]; held {
			continue
		}
		h.projects[p.Key] = p
	}
	after := projectsOfSlotLocked(h.projects, slot)
	return !slices.Equal(before, after)
}

func projectsOfSlotLocked(m map[string]sharedProject, slot string) []sharedProject {
	var out []sharedProject
	for _, p := range m {
		if p.OwnerSlot == slot {
			out = append(out, p)
		}
	}
	sortSharedProjects(out)
	return out
}

func sortSharedProjects(list []sharedProject) {
	sort.Slice(list, func(i, j int) bool {
		if list[i].OwnerSlot != list[j].OwnerSlot {
			return list[i].OwnerSlot < list[j].OwnerSlot
		}
		if list[i].Name != list[j].Name {
			return list[i].Name < list[j].Name
		}
		return list[i].Key < list[j].Key
	})
}

// clearWindowProjects drops slot's registry entries.
func (h *runtimeHub) clearWindowProjects(slot string) bool {
	if h == nil {
		return false
	}
	if slot == "" {
		slot = "main"
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	changed := false
	for k, p := range h.projects {
		if p.OwnerSlot == slot {
			delete(h.projects, k)
			changed = true
		}
	}
	return changed
}

// allProjects returns every open project in the process in the order
// shared by all windows: name, then key. Window choice never reorders
// the row, so every window shows the same capsules.
func (h *runtimeHub) allProjects() []sharedProject {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]sharedProject, 0, len(h.projects))
	for _, p := range h.projects {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		if out[i].Key != out[j].Key {
			return out[i].Key < out[j].Key
		}
		return out[i].OwnerSlot < out[j].OwnerSlot
	})
	return out
}

// notifyProjectRegistryChanged bumps other windows so their title
// bars re-read the registry; their own sync then no-ops.
func (h *runtimeHub) notifyProjectRegistryChanged(src *App) {
	if h == nil {
		return
	}
	for _, other := range h.targets() {
		if other == nil || other == src {
			continue
		}
		other.postRun(func() { other.bumpBundlesVer() })
	}
}

// syncProjectRegistry publishes a's non-editor bundles to the hub.
func (a *App) syncProjectRegistry() {
	if a == nil || a.hub == nil || a.registrySyncing {
		return
	}
	a.registrySyncing = true
	defer func() { a.registrySyncing = false }()
	slot := a.slotID()
	list := make([]sharedProject, 0, len(a.bundles))
	for _, b := range a.bundles {
		if b == nil || b.destroyed || b.editorRoot {
			continue
		}
		key := b.key
		if key == "" {
			key = sessionKeyForDesc(b.desc)
		}
		if key == "" {
			continue
		}
		list = append(list, sharedProject{
			Key: key, Name: bundleDisplayName(b), OwnerSlot: slot,
			Remote: a.bundleIsRemote(b), Trusted: bundleTrustedOf(b),
		})
	}
	if a.hub.setWindowProjects(slot, list) {
		a.hub.notifyProjectRegistryChanged(a)
	}
}

// clearProjectRegistry drops a's hub entries and bumps peers.
func (a *App) clearProjectRegistry() {
	if a == nil || a.hub == nil {
		return
	}
	if a.hub.clearWindowProjects(a.slotID()) {
		a.hub.notifyProjectRegistryChanged(a)
	}
}

// projectCapsuleView is one title-bar shortcut chip: the pinned
// project, plus the live bundle (this window) or the owning window's
// registry entry when it is open right now.
type projectCapsuleView struct {
	desc    RecentProject
	bundle  *projectBundle
	foreign *sharedProject
}

// sharedProjectCapsules is the process-wide shortcut row: the pinned
// projects in user order, identical in every window. A chip resolves
// to this window's bundle while open here (dirty dot, highlight), to
// the owning window's entry while open elsewhere, and to the bare
// shortcut otherwise.
func (a *App) sharedProjectCapsules() []projectCapsuleView {
	if a == nil {
		return nil
	}
	var out []projectCapsuleView
	seen := map[string]bool{}
	slot := a.slotID()
	for _, r := range a.settings.ProjectShortcuts {
		key := sessionKeyForDesc(r)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		v := projectCapsuleView{desc: r}
		if b := a.ownBundleByKey(key); b != nil {
			v.bundle = b
			out = append(out, v)
			continue
		}
		if a.hub != nil {
			if owner, ok := a.hub.projectOwnerSlot(key); ok && owner != slot {
				for _, p := range a.hub.allProjects() {
					if p.Key != key {
						continue
					}
					p := p
					v.foreign = &p
					break
				}
			}
		}
		out = append(out, v)
	}
	// A project opened before its shortcut was recorded (legacy
	// session, hub-less tests) still needs a chip.
	for _, b := range a.bundles {
		if b == nil || b.destroyed || b.editorRoot {
			continue
		}
		key := b.key
		if key == "" {
			key = sessionKeyForDesc(b.desc)
		}
		if key != "" {
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		out = append(out, projectCapsuleView{desc: b.desc, bundle: b})
	}
	return out
}

// ownBundleByKey is bundleByKey restricted to bundles a title-bar
// capsule may represent (editor-only roots are never projects).
func (a *App) ownBundleByKey(key string) *projectBundle {
	if key == "" {
		return nil
	}
	for _, b := range a.bundles {
		if b == nil || b.destroyed || b.editorRoot {
			continue
		}
		if b.key == key || sessionKeyForDesc(b.desc) == key {
			return b
		}
	}
	return nil
}

func (v projectCapsuleView) name() string {
	if v.bundle != nil {
		return bundleDisplayName(v.bundle)
	}
	if v.foreign != nil {
		return v.foreign.Name
	}
	return recentProjectName(v.desc)
}

// openNow reports whether the chip's project is open in any window.
func (v projectCapsuleView) openNow() bool { return v.bundle != nil || v.foreign != nil }

// projectShortcutIndex returns the settings index of key, or -1.
func (a *App) projectShortcutIndex(key string) int {
	for i, r := range a.settings.ProjectShortcuts {
		if sessionKeyForDesc(r) == key {
			return i
		}
	}
	return -1
}

// pinProjectShortcut records desc in the shortcut row and publishes
// it: other windows see the chip right away. A project already in
// the row keeps its index (its fields may have changed); only a
// genuinely new project prepends, subject to the row cap.
func (a *App) pinProjectShortcut(desc RecentProject) {
	key := sessionKeyForDesc(desc)
	if key == "" {
		return
	}
	if idx := a.projectShortcutIndex(key); idx >= 0 {
		list := append([]RecentProject(nil), a.settings.ProjectShortcuts...)
		list[idx] = desc
		a.settings.ProjectShortcuts = list
		a.saveSettings()
		a.bumpBundlesVer()
		return
	}
	list := make([]RecentProject, 0, len(a.settings.ProjectShortcuts)+1)
	list = append(list, desc)
	for _, r := range a.settings.ProjectShortcuts {
		if sessionKeyForDesc(r) == key {
			continue
		}
		list = append(list, r)
	}
	if len(list) > isettings.MaxProjectShortcuts {
		list = list[:isettings.MaxProjectShortcuts]
	}
	a.settings.ProjectShortcuts = list
	a.saveSettings()
	a.bumpBundlesVer()
}

// moveProjectShortcut moves the entry at from to final index to,
// clamping both into range, then persists and publishes the new
// order so every window shows the same row. It reports whether
// the order changed.
func (a *App) moveProjectShortcut(from, to int) bool {
	n := len(a.settings.ProjectShortcuts)
	if n == 0 || from < 0 || from >= n {
		return false
	}
	if to < 0 {
		to = 0
	}
	if to > n-1 {
		to = n - 1
	}
	if from == to {
		return false
	}
	list := append([]RecentProject(nil), a.settings.ProjectShortcuts...)
	entry := list[from]
	list = append(list[:from], list[from+1:]...)
	list = append(list, RecentProject{})
	copy(list[to+1:], list[to:])
	list[to] = entry
	a.settings.ProjectShortcuts = list
	a.saveSettings()
	a.bumpBundlesVer()
	return true
}

// unpinProjectShortcut drops key from the row; the caller decides
// whether the project stays open.
func (a *App) unpinProjectShortcut(key string) {
	idx := a.projectShortcutIndex(key)
	if idx < 0 {
		return
	}
	a.settings.ProjectShortcuts = append(
		append([]RecentProject(nil), a.settings.ProjectShortcuts[:idx]...),
		a.settings.ProjectShortcuts[idx+1:]...)
	a.saveSettings()
	a.bumpBundlesVer()
}

// recentProjectName is a shortcut chip's label: the folder base for a
// local project, the host/root label for an SSH one.
func recentProjectName(r RecentProject) string {
	if r.Kind == "ssh" {
		if base := path.Base(r.Root); base != "" && base != "." && base != "/" {
			return base
		}
		return r.Host
	}
	base := filepath.Base(filepath.Clean(r.Path))
	if base == "." || base == string(filepath.Separator) || base == "" {
		return r.Path
	}
	return base
}
