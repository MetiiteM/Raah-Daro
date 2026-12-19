package linktest

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestBidirectionalMultiProtocolLinkTest(t *testing.T) {
	srv, err := StartServer(ServerConfig{
		BindAddr: "127.0.0.1",
		BasePort: 19990,
		WSSPort:  19991,
		AsymPort: 19992,
	})
	if err != nil {
		t.Fatalf("StartServer failed: %v", err)
	}
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	rep, err := Run(ctx, RunConfig{
		TargetHost:   "127.0.0.1",
		BasePort:     srv.BasePort(),
		WSSPort:      srv.WSSPort(),
		AsymPort:     srv.AsymPort(),
		ObfsPort:     srv.ObfsPort(),
		Token:        srv.Token(),
		PingCount:    3,
		PayloadBytes: 64_000,
		Timeout:      5 * time.Second,
	})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if len(rep.Results) != len(DefaultProtocols()) {
		t.Fatalf("expected %d protocol results, got %d", len(DefaultProtocols()), len(rep.Results))
	}
	nonAsymPorts := make(map[int]string)
	for _, r := range rep.Results {
		if (r.Protocol == "asymmetric-quic" || r.Protocol == "asymmetric-spoof") && r.Status == StatusSkipped {
			t.Logf("asymmetric-quic skipped (expected without CAP_NET_RAW / non-Linux): %s", r.Error)
			continue
		}
		if r.Protocol != "asymmetric-quic" && r.Protocol != "asymmetric-spoof" {
			if prev, dup := nonAsymPorts[r.Port]; dup {
				t.Errorf("protocol %s shares port %d with %s (expected dedicated port per protocol)", r.Protocol, r.Port, prev)
			}
			nonAsymPorts[r.Port] = r.Protocol
		}
		if r.Status != StatusPass {
			t.Errorf("protocol %s failed: status=%s err=%s", r.Protocol, r.Status, r.Error)
		}
		if r.UploadMbps <= 0 || r.DownloadMbps <= 0 {
			t.Errorf("protocol %s missing bidirectional throughput: up=%.1f dn=%.1f", r.Protocol, r.UploadMbps, r.DownloadMbps)
		}
	}
	if rep.Recommended == "" {
		t.Fatal("expected a recommended protocol")
	}

	table := RenderTable(rep)
	if !strings.Contains(table, "Recommended:") {
		t.Fatalf("unexpected rendered table:\n%s", table)
	}
}

func TestJobManagerAndBestSettings(t *testing.T) {
	srv, err := StartServer(ServerConfig{
		BindAddr: "127.0.0.1",
		BasePort: 29990,
		WSSPort:  29991,
		AsymPort: 29992,
	})
	if err != nil {
		t.Fatalf("StartServer failed: %v", err)
	}
	defer srv.Close()

	jm := NewJobManager()
	initRep, err := jm.StartJob(context.Background(), RunConfig{
		TargetHost:   "127.0.0.1",
		BasePort:     srv.BasePort(),
		WSSPort:      srv.WSSPort(),
		AsymPort:     srv.AsymPort(),
		ObfsPort:     srv.ObfsPort(),
		Token:        srv.Token(),
		Preset:       string(PresetQuick),
		PingCount:    4,
		PayloadBytes: 128_000,
		Timeout:      5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if initRep.JobID == "" {
		t.Fatal("expected non-empty job_id")
	}

	var final Report
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		snap, ok := jm.GetJob(initRep.JobID)
		if !ok {
			t.Fatal("job disappeared")
		}
		if snap.Done {
			final = snap
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !final.Done {
		t.Fatal("linktest job did not complete within deadline")
	}
	if final.BestSettings == nil || (runtime.GOOS == "linux" && final.BestSettings.PathMTU != 1500) || (runtime.GOOS != "linux" && final.BestSettings.PathMTU != 0) {
		t.Fatalf("expected valid BestSettings with PathMTU, got %+v", final.BestSettings)
	}
	live := RenderLiveTable(final)
	if !strings.Contains(live, "CONNECTION TEST ->") {
		t.Fatalf("unexpected RenderLiveTable output:\n%s", live)
	}
}

func TestSpoofScanControlAndCandidates(t *testing.T) {
	cands, err := ResolveSpoofCandidates("127.0.0.1", []string{"198.51.100.8/30, 10.20.30.40"})
	if err != nil {
		t.Fatalf("ResolveSpoofCandidates explicit: %v", err)
	}
	if len(cands) == 0 {
		t.Fatal("expected expanded candidates")
	}

	autoCands, err := ResolveSpoofCandidates("127.0.0.1", nil)
	if err != nil || len(autoCands) < 3 {
		t.Fatalf("expected auto candidates, got %v err=%v", autoCands, err)
	}

	srv, err := StartServer(ServerConfig{
		BindAddr: "127.0.0.1",
		BasePort: 30990,
		WSSPort:  30991,
		AsymPort: 30992,
		ObfsPort: 30993,
	})
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}
	defer srv.Close()

	srv.recordSpoofHit("198.51.100.9", "198.51.100.9")
	srv.recordSpoofHit("198.51.100.9", "198.51.100.9")
	srv.recordSpoofHit("10.10.10.10", "203.0.113.5")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rc := RunConfig{
		TargetHost: "127.0.0.1",
		BasePort:   srv.BasePort(),
		Token:      srv.Token(),
		Timeout:    3 * time.Second,
	}
	hits, err := querySpoofControl(ctx, rc, "spoof-hits")
	if err != nil {
		t.Fatalf("spoof-hits: %v", err)
	}
	if hits["198.51.100.9"] != 2 || hits["10.10.10.10|snat:203.0.113.5"] != 1 {
		t.Fatalf("unexpected spoof hits map: %+v", hits)
	}
	if _, err := querySpoofControl(ctx, rc, "spoof-reset"); err != nil {
		t.Fatalf("spoof-reset: %v", err)
	}
	after, err := querySpoofControl(ctx, rc, "spoof-hits")
	if err != nil {
		t.Fatalf("spoof-hits after reset: %v", err)
	}
	if len(after) != 0 {
		t.Fatalf("expected empty hits after reset, got %+v", after)
	}

	// Verify matrix tag recording and spoofMatrixRows formatting cleanly.
	srv.recordSpoofMatrixHit("fake-tcp-syn")
	srv.recordSpoofMatrixHit("udp")
	mHits, err := querySpoofControl(ctx, rc, "spoof-hits")
	if err != nil {
		t.Fatalf("spoof-hits matrix: %v", err)
	}
	mRows := spoofMatrixRows(mHits, srv.AsymPort(), 2)
	if len(mRows) != 3 || mRows[0].Passed || !mRows[1].Passed || !mRows[2].Passed {
		t.Fatalf("unexpected spoofMatrixRows: %+v", mRows)
	}

	rstStatus, rstHint := checkKernelRSTSuppression(srv.AsymPort())
	if rstStatus == "" || rstHint == "" {
		t.Fatalf("expected non-empty kernel RST check status/hint, got status=%q hint=%q", rstStatus, rstHint)
	}
}
