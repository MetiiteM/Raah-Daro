package linktest

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestRenderCoordinatorFrameTTYAndNonTTY(t *testing.T) {
	snap := CoordSnapshot{
		Phase:         "testing_reverse",
		Percent:       40,
		PeerConnected: true,
		PathMTU:       1420,
		TCPMSSClamp:   1380,
		ReverseRows: []CoordRow{
			{Protocol: "tcp-tls", Status: "OK", RTTMs: 42.3, JitterMs: 1.2, LossPct: 0, UpMbps: 120.5, DownMbps: 110.2, Score: 92},
		},
		DirectRows: []CoordRow{
			{Protocol: "tcp-tls", Status: "PENDING"},
		},
	}

	// TTY frame must start with ANSI cursor-home + clear-to-end and separate Reverse/Direct.
	var tty bytes.Buffer
	RenderCoordinatorFrame(&tty, snap, true)
	out := tty.String()
	if !strings.HasPrefix(out, "\033[H\033[J") {
		t.Fatalf("expected ANSI cursor-home prefix on TTY, got %q", out[:min(12, len(out))])
	}
	if !strings.Contains(out, "REVERSE (Kharej -> Iran)") || !strings.Contains(out, "DIRECT (Iran -> Kharej)") {
		t.Fatalf("expected separated Reverse/Direct tables in TTY output:\n%s", out)
	}
	if !strings.Contains(out, "Path MTU: 1420") || !strings.Contains(out, "1380") {
		t.Fatalf("expected Path MTU/MSS in TTY output:\n%s", out)
	}

	// Non-TTY must emit a single concise line without ANSI escapes.
	var plain bytes.Buffer
	RenderCoordinatorFrame(&plain, snap, false)
	pout := plain.String()
	if strings.Contains(pout, "\033[") {
		t.Fatalf("non-TTY output must not contain ANSI escapes: %q", pout)
	}
	if strings.Count(pout, "\n") != 1 {
		t.Fatalf("expected single-line non-TTY output, got %q", pout)
	}
}

func TestCoordinatorRendererThrottleAndFlushOnDone(t *testing.T) {
	now := time.Now()
	var buf bytes.Buffer
	r := NewCoordinatorRenderer(&buf, true)
	r.nowFn = func() time.Time { return now }

	s1 := CoordSnapshot{Phase: "testing_reverse", Percent: 10, PeerConnected: true}
	r.Render(s1)
	if cnt := strings.Count(buf.String(), "\033[H\033[J"); cnt != 1 {
		t.Fatalf("expected 1 redraw after first render, got %d", cnt)
	}

	// Update within 200ms must be throttled.
	now = now.Add(50 * time.Millisecond)
	s2 := CoordSnapshot{Phase: "testing_reverse", Percent: 20, PeerConnected: true}
	r.Render(s2)
	if cnt := strings.Count(buf.String(), "\033[H\033[J"); cnt != 1 {
		t.Fatalf("expected throttled redraw count=1, got %d", cnt)
	}

	// Done=true must flush immediately even inside the 200ms window.
	now = now.Add(10 * time.Millisecond)
	s3 := CoordSnapshot{
		Phase:         "done",
		Percent:       100,
		PeerConnected: true,
		Done:          true,
		Best: CoordBestSummary{
			RecommendedPreset: "turbo",
			PathMTU:           1420,
			TCPMSSClamp:       1380,
			HeartbeatSec:      15,
			BestReverse:       &CoordRow{Protocol: "tcp-tls", RTTMs: 40, Score: 95},
		},
	}
	r.Render(s3)
	if cnt := strings.Count(buf.String(), "\033[H\033[J"); cnt != 2 {
		t.Fatalf("expected immediate Done redraw count=2, got %d", cnt)
	}
	if !strings.Contains(buf.String(), "BEST SETTINGS") {
		t.Fatalf("expected BEST SETTINGS on Done frame:\n%s", buf.String())
	}
}
