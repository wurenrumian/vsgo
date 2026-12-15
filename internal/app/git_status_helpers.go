package app

import (
	"fmt"
	"path"
	"strings"

	s "github.com/egoist/mygo/style"

	"vsgo/internal/gitsvc"
)

// listHeight sizes a list to its rows up to cap (22px rows, +2 breathing
// room), so a short group does not leave a tall empty box behind.
func listHeight(n, row, cap int) float32 {
	if n <= 0 {
		return 0
	}
	h := float32(n*row + 2)
	if h > float32(cap) {
		h = float32(cap)
	}
	return h
}

// truncRunes cuts s to n runes with an ellipsis tail.
func truncRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// fileStatus reads a path's SCM status (reactive when called inside a binding).
func (a *App) fileStatus(rel string) gitsvc.FileStatus {
	st := a.gitState.status.Get()
	if st == nil || st.NotRepo {
		return gitsvc.FileStatus{}
	}
	return st.Files[rel]
}

// statusBadge maps a gitsvc status to the one-letter SCM/tree badge and
// its semantic color following porcelain v2's XY codes.
func statusBadge(f gitsvc.FileStatus, staged bool) (string, s.Color) {
	if f.Conflict {
		a, b := f.Staged, f.Worktree
		if a >= 'A' && a <= 'Z' && b >= 'A' && b <= 'Z' {
			return string([]byte{a, b}), colorDeleted
		}
		return "!", colorDeleted
	}
	if f.Untracked {
		return "U", colorUntrack
	}
	code := f.Worktree
	if staged {
		code = f.Staged
	} else if code == ' ' || code == '.' || code == 0 {
		code = f.Staged
	}
	switch code {
	case 'M', 'T':
		return "M", colorModified
	case 'A':
		return "A", colorAdded
	case 'D':
		return "D", colorDeleted
	case 'R':
		return "R", colorRenamed
	case 'C':
		return "C", colorRenamed
	case '?':
		return "U", colorUntrack
	}
	return "", s.Palette.Text
}

// gitFileBadge is the tree's single-letter badge for a file.
func (a *App) gitFileBadge(rel string) string {
	letter, _ := statusBadge(a.fileStatus(rel), false)
	return letter
}

func (a *App) gitFileBadgeColor(rel string) s.Color {
	_, ink := statusBadge(a.fileStatus(rel), false)
	return ink
}

// Dirty-directory badge priorities for buildDirtyDirs: conflict
// beats modified beats added/untracked.
const (
	dirtyAdded    byte = 1
	dirtyModified byte = 2
	dirtyConflict byte = 3
)

// dirtyRank tiers one dirty file for buildDirtyDirs.
func dirtyRank(f gitsvc.FileStatus) byte {
	switch {
	case f.Conflict:
		return dirtyConflict
	case f.Untracked:
		return dirtyAdded
	case f.Worktree != ' ' && f.Worktree != '.' && f.Worktree != 0:
		return dirtyModified
	case f.Staged == 'M' || f.Staged == 'T' || f.Staged == 'D' || f.Staged == 'R' || f.Staged == 'C':
		return dirtyModified
	default:
		return dirtyAdded
	}
}

// buildDirtyDirs indexes every ancestor directory of every dirty file.
func buildDirtyDirs(st *gitsvc.Status) map[string]byte {
	dirs := map[string]byte{}
	if st == nil {
		return dirs
	}
	for p, f := range st.Files {
		if !f.Dirty() {
			continue
		}
		rank := dirtyRank(f)
		for d := path.Dir(p); d != "." && d != "/" && d != ""; d = path.Dir(d) {
			if dirs[d] < rank {
				dirs[d] = rank
			}
		}
	}
	return dirs
}

// dirtyDirsFor returns the index for st, rebuilding it only when the
// status snapshot pointer changes (cached on gitState).
func (a *App) dirtyDirsFor(st *gitsvc.Status) map[string]byte {
	if a.gitState.dirtySt == st && a.gitState.dirtyDirs != nil {
		return a.gitState.dirtyDirs
	}
	dirs := buildDirtyDirs(st)
	a.gitState.dirtySt = st
	a.gitState.dirtyDirs = dirs
	return dirs
}

// dirDirty reports whether any changed file lives beneath rel.
func (a *App) dirDirty(rel string) bool {
	st := a.gitState.status.Get()
	if st == nil || st.NotRepo {
		return false
	}
	_, ok := a.dirtyDirsFor(st)[rel]
	return ok
}

// ignoredAt reports whether rel is ignored, or lives under an ignored directory.
func (a *App) ignoredAt(rel string) bool {
	st := a.gitState.status.Get()
	if st == nil || len(st.Ignored) == 0 {
		return false
	}
	for p := rel; ; {
		if st.Ignored[p] {
			return true
		}
		i := strings.LastIndexByte(p, '/')
		if i < 0 {
			return false
		}
		p = p[:i]
	}
}

// gitChangeCount is the SCM badge's source: every dirty file.
func gitChangeCount(st *gitsvc.Status) int {
	if st == nil || st.NotRepo {
		return 0
	}
	n := 0
	for _, f := range st.Files {
		if f.Dirty() {
			n++
		}
	}
	return n
}

func badgeCount(n int) string {
	if n > 99 {
		return "99+"
	}
	return fmt.Sprintf("%d", n)
}

// gitColor maps a rel path's git status to a label color.
func (a *App) gitColor(rel string) s.Color {
	st := a.gitState.status.Get()
	if st == nil || st.NotRepo {
		return s.Palette.Text
	}
	fs, ok := st.Files[rel]
	if !ok {
		if _, dirty := a.dirtyDirsFor(st)[rel]; dirty {
			return colorModified
		}
		return s.Palette.Text
	}
	switch {
	case fs.Untracked:
		return colorUntrack
	case fs.Conflict:
		return s.RGB(0xc0, 0x39, 0x2b)
	case fs.Worktree == 'M' || fs.Worktree == 'A' || fs.Worktree == 'D':
		return colorModified
	case fs.Staged != ' ' && fs.Staged != '.':
		return colorAdded
	}
	return s.Palette.Text
}

// commitFileChip maps a commit file's name-status byte to its badge letter and ink.
func commitFileChip(f gitsvc.CommitFile) (string, s.Color) {
	switch f.Status {
	case 'A':
		return "A", colorAdded
	case 'D':
		return "D", colorDeleted
	case 'R', 'C':
		return "R", colorRenamed
	default:
		return "M", colorModified
	}
}
