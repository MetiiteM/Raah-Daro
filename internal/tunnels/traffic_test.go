package tunnels

import (
	"context"
	"os"
	"path/filepath"
	"raah-daro/internal/peer"
	"raah-daro/internal/session"
	"testing"
	"time"
)

func TestQuotaResume(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, b := node(t, "primary"), node(t, "secondary")
	for x, y := range map[*group]*group{a: b, b: a} {
		must(t, x.peers.AddOrUpdatePeer(&peer.Peer{NodeID: y.id.NodeID, Fingerprint: y.id.Fingerprint, Role: y.id.Role, Status: "paired"}))
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "tunnels.yaml")
	link := listen(t)
	addr := link.Addr().String()
	link.Close()
	p := Profile{Name: "sample", Endpoint: addr, Peer: b.id.NodeID, Direction: "reverse", QuotaGB: 1}
	must(t, EditProfile(path, "empty", "", p, func(Profile) error { return nil }))
	must(t, os.WriteFile(filepath.Join(dir, "sample.quota.json"), []byte(`{"used_bytes":1000000000}`), 0600))
	ticks := time.NewTicker(profileInterval)
	defer ticks.Stop()
	done := make(chan struct{})
	go func() { defer close(done); a.watch(ctx, path, ticks.C) }()
	defer func() { cancel(); <-done }()
	wait := func(paused bool) {
		end := time.Now().Add(2 * time.Second)
		for time.Now().Before(end) {
			s := a.monitor.Snapshot()
			if len(s) == 1 && s[0].LimitReached == paused && s[0].State != "ERROR" && s[0].UsedBytes == 1e9 {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("unexpected quota status: %+v", a.monitor.Snapshot())
	}
	wait(true)
	_, rev, _, e := ReadProfiles(path)
	must(t, e)
	start := time.Now()
	p.QuotaGB = 2
	must(t, EditProfile(path, rev, p.Name, p, func(Profile) error { return nil }))
	wait(false)
	if elapsed := time.Since(start); elapsed >= 2*time.Second {
		t.Fatal(elapsed)
	} else {
		t.Logf("quota resume after %v", elapsed)
	}
}
func TestCounterRestart(t *testing.T) {
	m := Monitor{quotaDir: t.TempDir()}
	v, e := m.counter("../test")
	must(t, e)
	v.meter = session.NewTraffic(99)
	must(t, v.save())
	m.counters = nil
	v, e = m.counter("../test")
	must(t, e)
	if v.meter.Used() != 99 {
		t.Fatal("usage lost")
	}
}
