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

// projectCapsuleView is one title-bar capsule: a local bundle or a
// foreign registry entry, never both.
type projectCapsuleView struct {
	bundle  *projectBundle
	foreign *sharedProject
}

// sharedProjectCapsules is the process-wide project row: every open
// project, in one order for all windows. The entry owned by this
// window carries its live bundle (for the dirty dot and activation);
// the rest are foreign and only route to their owning window.
func (a *App) sharedProjectCapsules() []projectCapsuleView {
	if a == nil {
		return nil
	}
	var out []projectCapsuleView
	seen := map[string]bool{}
	slot := a.slotID()
	if a.hub != nil {
		for _, p := range a.hub.allProjects() {
			if p.Key == "" || seen[p.Key] {
				continue
			}
			seen[p.Key] = true
			if p.OwnerSlot == slot {
				if b := a.ownBundleByKey(p.Key); b != nil {
					out = append(out, projectCapsuleView{bundle: b})
					continue
				}
			}
			p := p
			out = append(out, projectCapsuleView{foreign: &p})
		}
	}
	// Bundles not yet published to the registry (startup, hub-less
	// tests) still need a capsule of their own.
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
		out = append(out, projectCapsuleView{bundle: b})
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
	return ""
}
