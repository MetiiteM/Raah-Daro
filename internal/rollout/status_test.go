package rollout

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"testing"
	"time"
)

func TestDiagnosticCodesAndSnapshotIsolation(t *testing.T) {
	for e, want := range map[error]string{nil: "", errMismatch: "echo_mismatch", errHTTPStatus: "http_status", context.DeadlineExceeded: "probe_timeout", errors.New("private URL"): "probe_failed"} {
		if got := probeReason(e); got != want {
			t.Fatalf("got %q want %q", got, want)
		}
	}
	g := &gate{checking: true, report: CheckReport{Started: time.Now().Add(-time.Second), Slot: "green", Reuse: true}}
	g.slots = [2]*slot{{name: "blue"}, {name: "green"}}
	g.note("degraded", 0)
	before := g.snapshot()
	g.note("ready", 2)
	if before.Check.Reason != "degraded" || !before.Check.Reuse || before.Check.Elapsed < 900 || g.snapshot().Check.Passed != 2 {
		t.Fatal(before)
	}
}

func TestSnapshotDrainAndFailure(t *testing.T) {
	c, d := net.Pipe()
	defer c.Close()
	defer d.Close()
	g := &gate{active: 1}
	g.slots[0] = &slot{name: "blue", version: "old", deadline: time.Now().Add(time.Minute), clients: map[net.Conn]struct{}{c: {}}}
	g.slots[1] = &slot{name: "green", version: "new"}
	v := g.snapshot()
	if v.Stage != "draining" || v.Active != "green" || v.Slots[0].Clients != 1 || v.Slots[0].State != "draining" || v.Slots[0].Deadline == nil || !v.Slots[0].Deadline.Equal(g.slots[0].deadline) || v.Slots[1].Version != "new" {
		t.Fatal(v)
	}
	g.failed = true
	if v = g.snapshot(); v.Stage != "failed" || v.Slots[0].Clients != 1 || v.Slots[1].State != "active" {
		t.Fatal(v)
	}
	delete(g.slots[0].clients, c)
	g.failed = false
	if v = g.snapshot(); v.Stage != "idle" || v.Slots[0].State != "standby" || v.Slots[0].Deadline != nil || v.Slots[0].Version != "" {
		t.Fatal(v)
	}
}

func TestStatusDuringSwitch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ctl")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	g := &gate{slots: [2]*slot{{name: "blue", version: "1"}, {name: "green"}}}
	requests := make(chan net.Conn)
	go g.control(ctx, l, requests)
	s, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.Write([]byte("S")); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-requests:
		defer r.Close()
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	view, err := Status(ctx, path)
	if err != nil || view.Stage != "checking" || view.Active != "blue" || view.Slots[1].State != "checking" {
		t.Fatal(view, err)
	}
	if e := Switch(path); e == nil || e.Error() != "switch rejected: \"switch in progress\\n\"" {
		t.Fatal(e)
	}
	cancel()
	if _, err = Status(ctx, path); err == nil {
		t.Fatal("accepted canceled context")
	}
}
