package rollout

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUntrustedOperation(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "control.sock")
	op := Operation{strings.Repeat("a", 32), "update", "v2.0.3", strings.Repeat("f", 64), "waiting", time.Now().Add(-time.Second)}
	if record(socket, op) != nil || CurrentOperation(socket).State != "expired" {
		t.Fatal("stale operation")
	}
	op.Target = "v2\x1b[0m"
	if record(socket, op) != nil || CurrentOperation(socket) != nil {
		t.Fatal("unsafe target")
	}
}

func TestOneDecisionOnly(t *testing.T) {
	for _, yes := range []bool{true, false} {
		dir := t.TempDir()
		socket := filepath.Join(dir, "control.sock")
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- AwaitApproval(ctx, socket, "rollback", "v2.0.3", strings.Repeat("a", 64)) }()
		var op *Operation
		for op == nil {
			select {
			case e := <-done:
				t.Fatalf("start: %v", e)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(time.Millisecond * 10):
				op = CurrentOperation(socket)
			}
		}
		if op.State != "waiting" || Decide(ctx, socket, strings.Repeat("z", 32), true) == nil {
			t.Fatal("stale request accepted")
		}
		if e := Decide(ctx, socket, op.ID, yes); e != nil {
			t.Fatal(e)
		}
		if e := <-done; (e == nil) != yes {
			t.Fatalf("decision: %v", e)
		}
		if Decide(ctx, socket, op.ID, yes) == nil {
			t.Fatal("replay")
		}
		if yes {
			if e := FinishOperation(socket, "restored"); e != nil || CurrentOperation(socket).State != "restored" {
				t.Fatal("restore status")
			}
		} else if CurrentOperation(socket).State != "cancelled" {
			t.Fatal("cancel status")
		}
	}
}
func TestRejectUntrustedAction(t *testing.T) {
	if AwaitApproval(context.Background(), "", "shell", "v1", strings.Repeat("a", 64)) == nil {
		t.Fatal("bad action")
	}
}
