package tunnels

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"raah-daro/internal/control"
	"slices"
	"sync"
	"time"
)

// ReplaceFile commits a private file in the same directory as its temporary copy.
func ReplaceFile(path string, raw []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".rd-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(raw); e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	SyncFileOwner(f.Name())
	if e = os.Rename(f.Name(), path); e != nil {
		return e
	}
	SyncFileOwner(path)
	if dir, err := os.Open(filepath.Dir(path)); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}

type journal struct {
	mu    sync.Mutex
	path  string
	saved []byte
	logf  func(string, ...any)
}

func (m *Monitor) OpenHistory(dir string, logf func(string, ...any)) error {
	m.store.path = filepath.Join(dir, "link-history.json")
	m.store.logf = logf
	raw, e := os.ReadFile(m.store.path)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		m.store.path = ""
		return e
	}
	var rows map[string][]Sample
	if len(raw) > 8<<20 || json.Unmarshal(raw, &rows) != nil || len(rows) > 512 {
		m.store.path = ""
		return fmt.Errorf("invalid link-history.json, leaving file untouched")
	}
	m.history = rows
	m.store.saved = raw
	m.Prune(time.Now().UTC())
	return nil
}
func (m *Monitor) flushLocked() {
	j := &m.store
	if j.path == "" {
		return
	}
	raw, e := json.Marshal(m.history)
	if e == nil && bytes.Equal(raw, j.saved) {
		return
	}
	if e == nil {
		e = ReplaceFile(j.path, raw)
	}
	if e != nil {
		if j.logf != nil {
			j.logf("saving test history: %v", e)
		}
		return
	}
	j.saved = raw
}
func (m *Monitor) Prune(now time.Time) {
	m.store.mu.Lock()
	defer m.store.mu.Unlock()
	for key, prev := range m.history {
		rows, _ := history(prev, nil, nil, now)
		if len(rows) == 0 {
			delete(m.history, key)
		} else {
			m.history[key] = rows
		}
	}
	m.flushLocked()
}
func (m *Monitor) Measurements(peer string, local, remote *control.Test, now time.Time) ([]Sample, string) {
	m.store.mu.Lock()
	defer m.store.mu.Unlock()
	old := m.history[peer]
	rows, best := history(old, local, remote, now)
	if len(rows) > 0 {
		if m.history == nil {
			m.history = map[string][]Sample{}
		}
		m.history[peer] = rows
	} else {
		delete(m.history, peer)
	}
	if !slices.Equal(rows, old) {
		m.flushLocked()
	}
	return rows, best
}
