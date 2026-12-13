package app

import (
	"slices"
	"sort"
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
func (h *runtimeHub) sharedProjects(excludeSlot string) []sharedProject {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []sharedProject
	for _, p := range h.projects {
		if p.OwnerSlot != excludeSlot {
			out = append(out, p)
		}
	}
	sortSharedProjects(out)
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

// projectCapsuleView is one title-bar capsule: a local bundle or a
// foreign registry entry, never both.
type projectCapsuleView struct {
	bundle  *projectBundle
	foreign *sharedProject
}

// sharedProjectCapsules merges local bundles with other windows'
// registry projects, deduplicated by project key (local wins).
func (a *App) sharedProjectCapsules() []projectCapsuleView {
	var out []projectCapsuleView
	seen := map[string]bool{}
	for _, b := range a.bundles {
		if b == nil || b.destroyed {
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
		out = append(out, projectCapsuleView{bundle: b})
	}
	if a == nil || a.hub == nil {
		return out
	}
	for _, p := range a.hub.sharedProjects(a.slotID()) {
		if seen[p.Key] {
			continue
		}
		seen[p.Key] = true
		p := p
		out = append(out, projectCapsuleView{foreign: &p})
	}
	return out
}

func (v projectCapsuleView) name() string {
	if v.bundle != nil {
		return bundleDisplayName(v.bundle)
	}
	if v.foreign != nil {
		return v.foreign.Name
	}
	return ""
}
