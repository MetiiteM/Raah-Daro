package linktest

import (
	"context"
	"testing"
	"time"
)

func TestProtocolMetadataAndCarrierMapping(t *testing.T) {
	cfg := RunConfig{
		BasePort: 9990,
		WSSPort:  9991,
		ObfsPort: 9993,
		AsymPort: 9992,
	}
	protos := DefaultProtocols()
	if len(protos) != 12 {
		t.Fatalf("expected 12 default protocols, got %d (%v)", len(protos), protos)
	}

	seen := make(map[string]bool, len(protos))
	for _, p := range protos {
		if seen[p] {
			t.Fatalf("duplicate default protocol %q", p)
		}
		seen[p] = true
		kind, port, pProto := protocolMetadata(p, cfg)
		if kind == "" || port <= 0 || (pProto != "tcp" && pProto != "udp") {
			t.Fatalf("invalid metadata for %q: kind=%q port=%d proto=%q", p, kind, port, pProto)
		}
		if carrier := mapProtocolToCarrier(p); carrier == "" {
			t.Fatalf("empty carrier mapping for %q", p)
		}
	}
}

func TestScoreProtocolPenalizesLossyAndBlocked(t *testing.T) {
	clean := ProtocolResult{
		Protocol:     "tcp-tls",
		Status:       StatusPass,
		AvgRTTMs:     45,
		JitterMs:     1.5,
		LossPct:      0,
		UploadMbps:   120,
		DownloadMbps: 110,
		Upload:       DirectionResult{Status: DirectionPass, Bytes: 1000},
		Download:     DirectionResult{Status: DirectionPass, Bytes: 1000},
	}
	lossy := clean
	lossy.Protocol = "udp-obfs"
	lossy.Status = StatusUnstable
	lossy.LossPct = 8.0

	blocked := clean
	blocked.Protocol = "quic"
	blocked.Status = StatusBlocked

	sClean := scoreProtocolWithRef(clean, 120, 110)
	sLossy := scoreProtocolWithRef(lossy, 120, 110)
	sBlocked := scoreProtocolWithRef(blocked, 120, 110)

	if sBlocked != 0 {
		t.Fatalf("expected blocked score 0, got %.1f", sBlocked)
	}
	if sClean <= sLossy+20 {
		t.Fatalf("expected clean score (%.1f) well above lossy/unstable (%.1f)", sClean, sLossy)
	}
}

func TestJobManagerLifecycleAndCancellation(t *testing.T) {
	jm := NewJobManager()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	initRep, err := jm.StartJob(ctx, RunConfig{
		Mode:       ModeQuick,
		TargetHost: "127.0.0.1",
		BasePort:   59990,
		Token:      "LT1-unit-test",
		Protocols:  []string{"tcp-tls"},
	})
	if err != nil {
		t.Fatalf("StartJob failed: %v", err)
	}
	if initRep.JobID == "" || len(initRep.Results) != 1 {
		t.Fatalf("unexpected initial report: %+v", initRep)
	}

	if _, busyErr := jm.StartJob(ctx, RunConfig{
		Mode:       ModeQuick,
		TargetHost: "127.0.0.1",
		BasePort:   59990,
		Token:      "LT1-unit-test",
	}); busyErr != ErrTestBusy {
		t.Fatalf("expected ErrTestBusy while job running, got %v", busyErr)
	}

	if !jm.CancelJob(initRep.JobID) {
		t.Fatalf("CancelJob(%q) returned false", initRep.JobID)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		snap, ok := jm.GetJob(initRep.JobID)
		if !ok {
			t.Fatalf("GetJob(%q) returned false", initRep.JobID)
		}
		if snap.Done {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("job %q did not finish after cancellation", initRep.JobID)
}
