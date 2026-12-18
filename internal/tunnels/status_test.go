package tunnels

import (
	"raah-daro/internal/control"
	"testing"
	"time"
)

func TestMeasurementWindow(t *testing.T) {
	now := time.Now()
	trial := &control.Test{Started: now.Add(-time.Minute), Done: true, Progress: 100, Results: []control.Result{{Protocol: "quic", Passed: true, Up: 10, Down: 20, Score: 70}}}
	remote := &control.Test{Started: now, Done: true, Progress: 100, Results: []control.Result{{Protocol: "tcp-tls", Passed: true, Up: 10, Down: 20, Score: 90}, {Protocol: "h2-tls", Score: 99, Up: 10}}}
	a, b := history(nil, trial, remote, now)
	if b != "tcp-tls / reverse" || len(a) != 3 {
		t.Fatal(a, b)
	}
	faster := *trial
	faster.Results = []control.Result{{Protocol: "quic", Passed: true, Up: 200, Down: 500, Score: 1}}
	if _, best := history(nil, &faster, remote, now); best != "quic / direct" {
		t.Fatal("relied on incomparable per-run scores", best)
	}
	a, _ = history(a, trial, remote, now)
	if len(a) != 3 {
		t.Fatal("duplicate")
	}
	if a, b = history(a, trial, remote, now.Add(25*time.Hour)); len(a) > 0 || b != "" {
		t.Fatal("expired")
	}
	m := new(Monitor)
	m.Record("one", remote)
	m.Record("one", trial)
	if m.recent("one", now) != remote || m.recent("two", now) != nil {
		t.Fatal("scope")
	}
}
