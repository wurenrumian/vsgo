package app

import (
	"context"
	"encoding/json"
	"path"

	isettings "vsgo/internal/settings"
	"vsgo/internal/transport"
)

// loadFolderPrefs reads .vsgo/settings.json through the project's own transport.
func loadFolderPrefs(t transport.Transport) folderPrefs {
	return loadFolderPrefsCtx(context.Background(), t)
}

func loadFolderPrefsCtx(ctx context.Context, t transport.Transport) folderPrefs {
	if t == nil {
		return folderPrefs{}
	}
	data, err := t.Read(ctx, folderSettingsRel)
	if err != nil {
		return folderPrefs{}
	}
	fp, err := parseFolderPrefs(data)
	if err != nil {
		return folderPrefs{}
	}
	return fp
}

// parseFolderPrefs delegates directly to isettings.ParseFolderPrefs.
func parseFolderPrefs(data []byte) (folderPrefs, error) {
	return isettings.ParseFolderPrefs(data)
}

func writeFolderPrefs(ctx context.Context, t transport.Transport, key string, raw json.RawMessage, clear bool) (folderPrefs, error) {
	m, err := readFolderSettingsMapCtx(ctx, t)
	if err != nil {
		return folderPrefs{}, err
	}
	if clear {
		delete(m, key)
	} else {
		m[key] = append(json.RawMessage(nil), raw...)
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return folderPrefs{}, err
	}
	if err := t.MkdirAll(path.Dir(folderSettingsRel)); err != nil {
		return folderPrefs{}, err
	}
	if err := t.Write(ctx, folderSettingsRel, data); err != nil {
		return folderPrefs{}, err
	}
	fp, err := parseFolderPrefs(data)
	if err != nil {
		return folderPrefs{}, err
	}
	return fp, nil
}

func (a *App) applyFolderPrefs(fp folderPrefs, key string) {
	a.folder = fp
	a.refreshLSPBundleSnapshot(a.activeBundle)
	a.invalidateLSPFolderCache(a.activeBundle)
	a.applySettingsKey(key)
}
