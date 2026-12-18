package linktest

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestQuickAndFullModesReportBothDirections(t *testing.T) {
	server, err := StartServer(ServerConfig{BindAddr: "127.0.0.1", BasePort: 24990})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	for _, tc := range []struct {
		mode       TestMode
		fixedBytes int64
		pings      int
		minDurMs   int64
	}{
		{ModeQuick, 512 * 1024, 3, 0},
		{ModeFull, 0, 20, 14500},
	} {
		t.Run(string(tc.mode), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
			defer cancel()
			phases := make(map[string]bool)
			lastProgress := 0
			result, err := RunWithProgress(ctx, RunConfig{
				Mode: tc.mode, TargetHost: "127.0.0.1", BasePort: server.BasePort(),
				Token: server.Token(), Protocols: []string{"tcp-tls"},
			}, func(report Report) {
				phases[report.Results[0].Phase] = true
				if report.ProgressPct < lastProgress || !report.Done && report.ProgressPct == 100 {
					t.Errorf("invalid progress: %d after %d (done=%t)", report.ProgressPct, lastProgress, report.Done)
				}
				lastProgress = report.ProgressPct
			})
			if err != nil {
				t.Fatal(err)
			}
			row := result.Results[0]
			if result.Mode != tc.mode || result.FinishedCount != 1 || result.Phase != "COMPLETE" || row.EchoesDone != tc.pings {
				t.Fatalf("wrong test profile or result: %+v", result)
			}
			for _, direction := range []DirectionResult{row.Upload, row.Download} {
				if direction.Status != DirectionPass || direction.Bytes <= 0 {
					t.Fatalf("direction result: %+v", direction)
				}
				if tc.fixedBytes > 0 && (direction.Bytes != tc.fixedBytes || direction.TargetBytes != tc.fixedBytes) {
					t.Fatalf("expected fixed %d bytes, got: %+v", tc.fixedBytes, direction)
				}
			}
			if tc.minDurMs > 0 && result.DurationMs < tc.minDurMs {
				t.Fatalf("expected sustained ceiling duration >= %dms, got %dms", tc.minDurMs, result.DurationMs)
			}
			for _, phase := range []string{"STABILITY", "UPLOAD", "DOWNLOAD"} {
				if !phases[phase] {
					t.Errorf("missing progress for %s: %v", phase, phases)
				}
			}
			t.Logf("mode=%s duration_ms=%d echoes=%d upload=%d (%.1f Mbps) download=%d (%.1f Mbps)",
				tc.mode, result.DurationMs, row.EchoesDone, row.Upload.Bytes, row.Upload.Mbps, row.Download.Bytes, row.Download.Mbps)
		})
	}
}

func TestDurationSaturationMode(t *testing.T) {
	server, err := StartServer(ServerConfig{BindAddr: "127.0.0.1", BasePort: 25990})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	rep, err := Run(ctx, RunConfig{
		TargetHost:       "127.0.0.1",
		BasePort:         server.BasePort(),
		Token:            server.Token(),
		Protocols:        []string{"tcp-tls", "wss-tls", "split-http"},
		PingCount:        2,
		StreamCount:      4,
		PayloadBytes:     500_000,
		MinSpeedDuration: 1200 * time.Millisecond,
		SpeedDuration:    2400 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rep.Results {
		if row.Status != StatusPass || row.Upload.Status != DirectionPass || row.Download.Status != DirectionPass {
			t.Fatalf("protocol %s timed saturation failed: %+v", row.Protocol, row)
		}
		if row.Upload.Bytes <= 0 || row.Download.Bytes <= 0 || row.UploadMbps <= 0 || row.DownloadMbps <= 0 {
			t.Fatalf("protocol %s missing timed throughput: up=%+v dn=%+v", row.Protocol, row.Upload, row.Download)
		}
	}
}

func TestQuickModeKeepsPartialDownloadSeparate(t *testing.T) {
	cert, err := generateEphemeralCert()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13, NextProtos: []string{linktestALPN},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			func() {
				defer conn.Close()
				reader := bufio.NewReader(conn)
				line, err := reader.ReadString('\n')
				parts := strings.Fields(line)
				if err != nil || len(parts) != 4 {
					return
				}
				n, _ := strconv.Atoi(parts[3])
				switch parts[2] {
				case "ping":
					for i := 0; i < n; i++ {
						seq, err := reader.ReadString('\n')
						if err != nil {
							return
						}
						_, _ = fmt.Fprint(conn, "PONG "+seq)
					}
				case "upload":
					if transferred, err := io.CopyN(io.Discard, reader, int64(n)); err == nil {
						_, _ = fmt.Fprintf(conn, "OK %d\n", transferred)
					}
				case "download":
					_, _ = conn.Write(make([]byte, n/2))
				}
			}()
		}
	}()

	result, err := Run(context.Background(), RunConfig{
		Mode: ModeQuick, TargetHost: "127.0.0.1", BasePort: listener.Addr().(*net.TCPAddr).Port,
		Token: "LT1-loopback-only", Protocols: []string{"tcp-tls"},
	})
	if err != nil {
		t.Fatal(err)
	}
	row := result.Results[0]
	if row.Upload.Status != DirectionPass || row.Download.Status != DirectionPartial ||
		row.Download.Bytes != 256*1024 || row.Download.Error == "" || result.Recommended != "" {
		t.Fatalf("directions or recommendation mixed: %+v", result)
	}
	if table := RenderTable(result); !strings.Contains(table, "download:") || !strings.Contains(table, "UP(Mbps)") {
		t.Fatalf("terminal hid the partial direction:\n%s", table)
	}
	t.Logf("upload=%s:%d download=%s:%d", row.Upload.Status, row.Upload.Bytes, row.Download.Status, row.Download.Bytes)
}

func TestScoringPrefersFastBalancedCarrierOverLowRTTBottleneck(t *testing.T) {
	rep := Report{
		StartedAt: time.Now().UTC(),
		Results: []ProtocolResult{
			{
				Protocol:     "tcp-tls",
				Status:       StatusPass,
				AvgRTTMs:     78.3,
				JitterMs:     0.4,
				LossPct:      0,
				UploadMbps:   327.8,
				DownloadMbps: 249.3,
				Upload:       DirectionResult{Status: DirectionPass, Bytes: 1},
				Download:     DirectionResult{Status: DirectionPass, Bytes: 1},
			},
			{
				Protocol:     "split-http",
				Status:       StatusPass,
				AvgRTTMs:     72.5,
				JitterMs:     0.5,
				LossPct:      0,
				UploadMbps:   14.0,
				DownloadMbps: 191.6,
				Upload:       DirectionResult{Status: DirectionPass, Bytes: 1},
				Download:     DirectionResult{Status: DirectionPass, Bytes: 1},
			},
		},
	}
	finalizeReport(&rep, RunConfig{Mode: ModeFull})
	if rep.Recommended != "tcp-tls" {
		t.Fatalf("expected tcp-tls to be recommended over bottlenecked split-http, got %q (%+v)", rep.Recommended, rep.Results)
	}
	if rep.Results[0].Score <= rep.Results[1].Score+20 {
		t.Fatalf("expected wide score gap favoring 328/249 Mbps over 14/192 Mbps, got %.1f vs %.1f", rep.Results[0].Score, rep.Results[1].Score)
	}
}
