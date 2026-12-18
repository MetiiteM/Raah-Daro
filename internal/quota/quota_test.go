package quota

import (
	"path/filepath"
	"testing"
	"time"
)

func TestQuotaTrackerWarnEnforceAndPersistence(t *testing.T) {
	tr, err := NewTracker(Config{
		LimitBytes:   1000,
		WarnPercent:  80,
		Enforce:      true,
		RestartAtUTC: "04:30",
	})
	if err != nil {
		t.Fatalf("NewTracker failed: %v", err)
	}
	fixedNow := time.Date(2026, 11, 27, 3, 0, 0, 0, time.UTC)
	tr.nowFn = func() time.Time { return fixedNow }

	var warned, exceeded int
	tr.SetHooks(
		func(Snapshot) { warned++ },
		func(Snapshot) { exceeded++ },
	)

	if !tr.Add(500, 300) {
		t.Fatal("expected traffic allowed at 80%")
	}
	if warned != 1 || exceeded != 0 {
		t.Fatalf("expected warn=1 exceeded=0, got warn=%d exceeded=%d", warned, exceeded)
	}

	if tr.Add(150, 100) {
		t.Fatal("expected traffic blocked once limit exceeded with Enforce=true")
	}
	if exceeded != 1 {
		t.Fatalf("expected exceeded=1, got %d", exceeded)
	}

	snap := tr.Snapshot()
	if snap.NextRestartAt == nil || snap.NextRestartAt.Hour() != 4 || snap.NextRestartAt.Minute() != 30 {
		t.Fatalf("unexpected NextRestartAt: %v", snap.NextRestartAt)
	}

	stateFile := filepath.Join(t.TempDir(), "quota.json")
	if err := tr.Save(stateFile); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	tr2, _ := NewTracker(Config{LimitBytes: 1000, WarnPercent: 80})
	if err := tr2.Load(stateFile); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if tr2.Snapshot().UsedBytes != 1050 {
		t.Fatalf("expected restored UsedBytes=1050, got %d", tr2.Snapshot().UsedBytes)
	}
}
