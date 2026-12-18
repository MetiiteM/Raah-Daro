package tunnels

import (
	"os"
	"path/filepath"
	"raah-daro/internal/control"
	"testing"
	"time"
)

func TestPersistentMeasurements(t *testing.T) {
	dir := t.TempDir()
	m := new(Monitor)
	must(t, m.OpenHistory(dir, t.Logf))
	now := time.Now().UTC()
	result := &control.Test{Started: now, Done: true, Progress: 100, Results: []control.Result{{Protocol: "tcp-tls", Passed: true, Up: 5, Down: 20}}}
	m.Record("peer", result)
	m.Measurements("peer", nil, result, now)
	n := new(Monitor)
	must(t, n.OpenHistory(dir, t.Logf))
	rows, best := n.Measurements("peer", nil, nil, now)
	if len(rows) != 2 || best == "" {
		t.Fatal(rows, best)
	}
	n.Prune(now.Add(25 * time.Hour))
	restart := new(Monitor)
	must(t, restart.OpenHistory(dir, t.Logf))
	if len(restart.history) != 0 {
		t.Fatal("expired values persisted")
	}
	path := filepath.Join(dir, "link-history.json")
	must(t, os.WriteFile(path, []byte("{"), 0600))
	invalid := new(Monitor)
	if invalid.OpenHistory(dir, t.Logf) == nil {
		t.Fatal("invalid history not reported")
	}
	invalid.Record("peer", result)
	b, _ := os.ReadFile(path)
	if string(b) != "{" {
		t.Fatal("corrupt history replaced")
	}
}
