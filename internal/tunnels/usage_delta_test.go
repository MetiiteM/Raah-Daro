package tunnels

import (
	"os"
	"testing"
	"time"
)

func TestUsageDeltaCheckpoint(t *testing.T) {
	dir := t.TempDir()
	j := openUsageJournal(dir, t.Errorf)
	start := time.Now().UTC().Add(-time.Hour)
	row := Status{Name: "test", State: "UP"}
	put := func(sec int, state string) {
		row.State = state
		row.RX = int64(sec)
		j.observe([]Status{row}, nil, start.Add(time.Duration(sec)*time.Second))
	}
	put(0, "UP")
	base, err := os.ReadFile(j.path)
	must(t, err)
	put(4, "DOWN")
	put(9, "UP")
	after, err := os.ReadFile(j.path)
	must(t, err)
	if string(base) != string(after) {
		t.Fatal("checkpoint rewritten on flap")
	}
	delta, err := os.ReadFile(j.path + ".delta")
	must(t, err)
	restored := openUsageJournal(dir, t.Errorf)
	if got := restored.history.Profiles["test"]; len(got) != 3 || got[1].State != "DOWN" || got[2].RX != 5 {
		t.Fatal(got)
	}
	put(1801, "UP")
	if _, err = os.Stat(j.path + ".delta"); !os.IsNotExist(err) {
		t.Fatal("delta not compacted")
	}
	// Simulate a crash between replacing the checkpoint and removing its old delta.
	must(t, os.WriteFile(j.path+".delta", delta, 0600))
	h, err := ReadUsageHistory(dir)
	must(t, err)
	if len(h.Profiles["test"]) != 4 {
		t.Fatal("duplicate records")
	}
	must(t, os.WriteFile(j.path+".delta", []byte("{"), 0600))
	if openUsageJournal(dir, nil) != nil {
		t.Fatal("overwrote malformed journal")
	}
}
