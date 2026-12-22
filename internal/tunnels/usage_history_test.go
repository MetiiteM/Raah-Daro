package tunnels

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestUsageHistoryIntervalsAndRestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, usageFileName)
	start := time.Now().UTC().Add(-10 * time.Minute)
	j := openUsageJournal(dir, nil)
	r := Status{Name: "main", PeerID: "private-peer", Reason: "secret-detail", State: "UP", RTT: 12.5, Loss: 0.3}
	sample := func(seconds int, state string, rx, tx int64) {
		r.State, r.RX, r.TX = state, rx, tx
		j.observe([]Status{r}, nil, start.Add(time.Duration(seconds)*time.Second))
	}
	sample(0, "UP", 0, 0)
	sample(20, "UP", 25, 10)
	if len(j.history.Profiles["main"]) != 1 {
		t.Fatal("wrote too soon")
	}
	sample(60, "UP", 40, 12)
	sample(63, "RECOVERING", 42, 15)
	sample(64, "UP", 43, 16)
	sample(70, "UP", 49, 17)
	j.finish()
	h, err := ReadUsageHistory(dir)
	must(t, err)
	p := h.Profiles["main"]
	if len(p) != 5 || !p[0].Break || p[1].Break || p[1].RX != 40 || p[1].TX != 12 || p[1].RTT != 12.5 || p[1].Loss != 0.3 || p[2].State != "RECOVERING" || p[2].RX != 2 || p[3].TX != 1 || p[4].RX != 6 || p[4].TX != 1 {
		t.Fatal(p)
	}
	raw, err := os.ReadFile(path)
	must(t, err)
	if bytes.Contains(raw, []byte("private-peer")) || bytes.Contains(raw, []byte("secret-detail")) {
		t.Fatal("sensitive fields persisted")
	}
	st, err := os.Stat(path)
	must(t, err)
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0600 {
		t.Fatal(st.Mode())
	}
	j = openUsageJournal(dir, nil)
	sample(75, "WAITING", 0, 0)
	sample(78, "UP", 9, 13)
	sample(79, "UP", 1, 14)
	sample(181, "UP", 3, 18)
	p = j.history.Profiles["main"]
	if !p[5].Break || p[6].RX != 9 || p[7].RX != 1 || p[7].TX != 1 || !p[7].Break || !p[8].Break {
		t.Fatal(p)
	}
	sample(80, "UP", 4, 19)
	p = j.history.Profiles["main"]
	if !p[len(p)-1].Break || len(p) != 9 {
		t.Fatal(p)
	}
	r.PeerID = "different-peer"
	sample(84, "OFF", 0, 0)
	if p = j.history.Profiles["main"]; len(p) != 1 || p[0].State != "OFF" || !p[0].Break {
		t.Fatal(p)
	}
	j.observe(nil, nil, start.Add(90*time.Second))
	h, err = ReadUsageHistory(dir)
	must(t, err)
	if len(h.Profiles) != 0 {
		t.Fatal("stale profile")
	}
}

func TestUsageHistoryRetentionAndCorruption(t *testing.T) {
	now := time.Now().UTC()
	rows := make([]UsageSample, maxUsagePoints+10)
	for i := range rows {
		rows[i].At = now.Add(time.Duration(i-len(rows)) * time.Second)
	}
	if len(trimUsage(rows, now)) != maxUsagePoints || len(trimUsage(rows, now.Add(usageWindow))) != 0 {
		t.Fatal("retention bounds")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, usageFileName)
	bad := []byte(`{"version":2,"profiles":{}}`)
	must(t, os.WriteFile(path, bad, 0600))
	if openUsageJournal(dir, nil) != nil {
		t.Fatal("accepted unknown version")
	}
	raw, err := os.ReadFile(path)
	must(t, err)
	if !bytes.Equal(raw, bad) {
		t.Fatal("overwrote corrupt journal")
	}
}

func TestUsageHistoryMonitorDisabled(t *testing.T) {
	dir := t.TempDir()
	g := group{monitor: &Monitor{usageLog: openUsageJournal(dir, nil)}}
	off := false
	g.sample(File{Tunnels: []Profile{{Name: "disabled", Enabled: &off}}}, time.Now().UTC())
	h, err := ReadUsageHistory(dir)
	must(t, err)
	if p := h.Profiles["disabled"]; len(p) != 1 || p[0].State != "OFF" {
		t.Fatal(p)
	}
}
