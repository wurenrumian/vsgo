package app

import (
	"encoding/json"

	"vsgo/internal/bg"
	"vsgo/internal/locales"
)

type hubPublishJob struct {
	src         *App
	pubSettings Settings
	curPrefs    map[string]json.RawMessage
	curState    map[string]json.RawMessage
	done        chan struct{}
}

func (h *runtimeHub) startWorker() {
	h.workerOnce.Do(func() {
		bg.Go(func() {
			for {
				select {
				case <-h.stopCh:
					return
				case job := <-h.writeCh:
					if job != nil {
						h.publishJob(job)
						if job.done != nil {
							close(job.done)
						}
					}
				}
			}
		})
	})
}

func (h *runtimeHub) snapshotPublish(src *App) *hubPublishJob {
	if src == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.file == "" {
		return nil
	}
	pubSettings := src.settings
	if len(h.winStates) > 0 {
		pubSettings.Windows = cloneWindowStates(h.winStates)
		pubSettings.ApplyMainWindowMirror()
		src.settings.Windows = pubSettings.Windows
	}
	curPrefs, curState := partitionSettingsMaps(pubSettings)
	return &hubPublishJob{src: src, pubSettings: pubSettings, curPrefs: curPrefs, curState: curState}
}

// publishAll saves src's dirty partitions. Production saves run on the
// hub's single background writer so disk IO and retry sleeps never block
// the UI thread; tests stay synchronous for deterministic assertions.
func (h *runtimeHub) publishAll(src *App) {
	if src == nil || h.file == "" {
		return
	}
	job := h.snapshotPublish(src)
	if job == nil {
		return
	}
	if runningUnderTest() {
		h.publishJob(job)
		return
	}
	h.startWorker()
	select {
	case h.writeCh <- job:
	case <-h.stopCh:
		h.publishJob(job)
	}
}

// publishAllSync waits for the write to land; quit/flush paths use it.
func (h *runtimeHub) publishAllSync(src *App) {
	if src == nil || h.file == "" {
		return
	}
	job := h.snapshotPublish(src)
	if job == nil {
		return
	}
	if runningUnderTest() {
		h.publishJob(job)
		return
	}
	done := make(chan struct{})
	job.done = done
	h.startWorker()
	select {
	case h.writeCh <- job:
		<-done
	case <-h.stopCh:
		h.publishJob(job)
	}
}

func (h *runtimeHub) publishJob(job *hubPublishJob) {
	if job == nil || job.src == nil {
		return
	}
	h.publishMu.Lock()
	defer h.publishMu.Unlock()
	src := job.src
	curPrefs, curState := job.curPrefs, job.curState
	h.mu.Lock()
	basis := h.basis[src]
	snapPrefs := basis.prefs
	if snapPrefs == nil {
		snapPrefs = h.snapPrefs
	}
	snapState := basis.state
	if snapState == nil {
		snapState = h.snapState
	}
	if snapPrefs == nil {
		snapPrefs = map[string]json.RawMessage{}
	}
	if snapState == nil {
		snapState = map[string]json.RawMessage{}
	}
	h.mu.Unlock()

	writeWhole := func() (map[string]json.RawMessage, map[string]json.RawMessage, []byte, bool) {
		prefs, state := partitionSettingsMaps(job.pubSettings)
		data, err := writeSettingsPartitionsData(h.file, prefs, state)
		if err != nil {
			return nil, nil, nil, false
		}
		return prefs, state, data, true
	}

	diskPrefs, diskState, err := readDiskPartitions(h.file)
	var finalPrefs, finalState map[string]json.RawMessage
	var prefsData []byte
	refusedFuture := false
	wrote := false
	switch {
	case err != nil && isFutureVersion(err):
		refusedFuture = true
	case err != nil:
		if p, st, data, ok := writeWhole(); ok {
			finalPrefs, finalState, prefsData, wrote = p, st, data, true
		}
	default:
		outPrefs, outState, merr := mergeSettingsPartitions(diskPrefs, diskState, curPrefs, curState, snapPrefs, snapState)
		if merr != nil {
			if p, st, data, ok := writeWhole(); ok {
				finalPrefs, finalState, prefsData, wrote = p, st, data, true
			}
		} else if data, werr := writeSettingsPartitionsData(h.file, outPrefs, outState); werr == nil {
			finalPrefs, finalState, prefsData, wrote = outPrefs, outState, data, true
		}
	}
	if !refusedFuture && !wrote {
		return
	}
	h.mu.Lock()
	if h.saveSrc == src && h.saveTimer != nil {
		h.saveTimer.Stop()
		h.saveTimer = nil
		h.saveSrc = nil
	}
	if wrote {
		h.snapPrefs, h.snapState = cloneRawMap(finalPrefs), cloneRawMap(finalState)
		h.basis[src] = hubBasis{prefs: cloneRawMap(curPrefs), state: cloneRawMap(curState)}
		src.settingsMod = settingsFileModTime(h.file)
		h.hash.Store(prefsData)
	}
	targets := append([]*App(nil), h.order...)
	h.mu.Unlock()

	if refusedFuture {
		msg := locales.ToastSettingsNotSavedNewer(h.file)
		src.postRun(func() { src.toastMsg(msg) })
		return
	}
	loaded := settingsFromPartitionMaps(finalPrefs, finalState)
	for _, other := range targets {
		if other == src {
			continue
		}
		other.postRun(func() { other.applyBroadcast(loaded) })
	}
}
