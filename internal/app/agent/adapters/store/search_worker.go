package store

import (
	"os"
	"strings"
	"sync"
	"time"
)

// Background reconciliation of the session search index
// (docs/designs/harness-borrowing.md §3.2 P2).
//
// A query never waits for the whole session directory to be reconciled: it runs against what the
// index already holds and, when a session file is still pending, reports Complete=false. The
// worker below catches the index up in the background, debounced so a burst of writes (a turn
// saving its session repeatedly) only triggers one scan.
//
// Writes that already carry the session data (SaveSession, RenameSession, …) still update the
// index synchronously, so a session saved through the cache is searchable before the worker ever
// wakes up. The worker exists for the changes the write path cannot see: files written by another
// process, files deleted on disk, and the first scan of a cold index.

const (
	// searchWorkerDebounce coalesces the notifications of a burst of writes into one scan.
	searchWorkerDebounce = 200 * time.Millisecond
	// searchWorkerMinInterval bounds how often the index is reconciled with the session files
	// even when notifications keep arriving.
	searchWorkerMinInterval = time.Second
)

var searchWorkers = struct {
	mu   sync.Mutex
	byID map[*searchIndex]*searchWorker
}{byID: map[*searchIndex]*searchWorker{}}

// searchWorker is the single background goroutine reconciling one index with the session files.
type searchWorker struct {
	idx  *searchIndex
	wake chan struct{}
	// stopCh is closed to terminate the goroutine; done is closed by the goroutine itself once
	// it has returned, so stop can wait for it to leave.
	stopCh   chan struct{}
	done     chan struct{}
	stopOnce sync.Once
}

// searchWorkerFor returns the worker of one index, starting it on first use.
func searchWorkerFor(idx *searchIndex) *searchWorker {
	searchWorkers.mu.Lock()
	defer searchWorkers.mu.Unlock()
	if w, ok := searchWorkers.byID[idx]; ok {
		return w
	}
	w := &searchWorker{
		idx:    idx,
		wake:   make(chan struct{}, 1),
		stopCh: make(chan struct{}),
		done:   make(chan struct{}),
	}
	searchWorkers.byID[idx] = w
	go w.run()
	return w
}

// run reconciles the index after a debounce window every time it is woken up.
func (w *searchWorker) run() {
	defer close(w.done)
	timer := time.NewTimer(searchWorkerDebounce)
	timer.Stop()
	defer timer.Stop()
	for {
		select {
		case <-w.wake:
		case <-w.stopCh:
			return
		}
		// Coalesce the burst of notifications a turn produces into one scan.
		timer.Reset(searchWorkerDebounce)
		select {
		case <-timer.C:
		case <-w.stopCh:
			return
		}
		w.idx.mu.Lock()
		w.idx.loadLocked()
		searchIndexSync(w.idx, 0)
		w.idx.saveLocked()
		w.idx.mu.Unlock()
		// Keep the loop from spinning when notifications keep arriving.
		timer.Reset(searchWorkerMinInterval)
		select {
		case <-timer.C:
		case <-w.stopCh:
			return
		}
	}
}

// notify wakes the worker of this index, coalescing repeated notifications.
func (w *searchWorker) notify() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// stop terminates the worker and waits for its goroutine to return. It is safe to call more
// than once; a stopped index gets a fresh worker on the next notification.
func (w *searchWorker) stop() {
	w.stopOnce.Do(func() {
		searchWorkers.mu.Lock()
		if searchWorkers.byID[w.idx] == w {
			delete(searchWorkers.byID, w.idx)
		}
		searchWorkers.mu.Unlock()
		close(w.stopCh)
		<-w.done
	})
}

// searchIndexNotify schedules a background reconciliation of one data directory's index.
func searchIndexNotify(root string) {
	if strings.TrimSpace(root) == "" {
		return
	}
	searchWorkerFor(searchIndexFor(root)).notify()
}

// searchIndexStopWorker stops the background worker of one data directory. Tests use it to
// leave no goroutine behind; production code does not need it.
func searchIndexStopWorker(root string) {
	searchWorkers.mu.Lock()
	idx := searchIndexes.byDir[searchIndexKey(root)]
	w := searchWorkers.byID[idx]
	searchWorkers.mu.Unlock()
	if w != nil {
		w.stop()
	}
}

// searchIndexHasPendingLocked reports whether any indexed document still has to be re-read from
// its session file: either a write that only knows the session ID (Size == -1) or a file whose
// stat no longer matches the indexed revision. Caller holds idx.mu.
func (idx *searchIndex) hasPendingLocked() bool {
	if !idx.complete {
		return true
	}
	dir := SessionsDir(idx.root)
	if dir == "" {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		doc, ok := idx.docs[id]
		if !ok {
			return true
		}
		if doc.Size == -1 {
			return true
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if doc.Size != info.Size() || doc.ModTime != info.ModTime().UnixNano() {
			return true
		}
	}
	return false
}
