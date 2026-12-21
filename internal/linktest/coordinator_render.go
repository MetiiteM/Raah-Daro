package linktest

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultCoordRenderInterval caps live ANSI redraws to avoid terminal flicker or spam.
	DefaultCoordRenderInterval = 200 * time.Millisecond
	ansiCursorHomeClear        = "\033[H\033[J"
)

// CoordinatorRenderer renders live dual-synced coordinator snapshots to a single
// in-place terminal screen (TTY) or emits single-line status transitions (non-TTY).
type CoordinatorRenderer struct {
	mu          sync.Mutex
	w           io.Writer
	isTTY       bool
	minInterval time.Duration
	lastDraw    time.Time
	lastPhase   string
	lastDone    bool
	rowStatus   map[string]string
	nowFn       func() time.Time
}

// NewCoordinatorRenderer constructs a thread-safe throttled renderer.
func NewCoordinatorRenderer(w io.Writer, isTTY bool) *CoordinatorRenderer {
	return &CoordinatorRenderer{
		w:           w,
		isTTY:       isTTY,
		minInterval: DefaultCoordRenderInterval,
		rowStatus:   make(map[string]string),
		nowFn:       time.Now,
	}
}

// Render draws snap respecting the 200ms throttle (always flushing immediately when Done).
func (r *CoordinatorRenderer) Render(snap CoordSnapshot) {
	if r == nil || r.w == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.isTTY {
		r.renderNonTTYLocked(snap)
		return
	}
	now := r.nowFn()
	if !snap.Done && !r.lastDraw.IsZero() && now.Sub(r.lastDraw) < r.minInterval {
		return
	}
	if r.lastDone && snap.Done && now.Sub(r.lastDraw) < r.minInterval {
		return
	}
	r.lastDraw = now
	r.lastDone = snap.Done
	r.lastPhase = snap.Phase
	_, _ = io.WriteString(r.w, FormatCoordinatorFrame(snap, true))
}

func (r *CoordinatorRenderer) renderNonTTYLocked(snap CoordSnapshot) {
	if snap.Phase != r.lastPhase && !snap.Done {
		r.lastPhase = snap.Phase
		fmt.Fprintf(r.w, "[linktest] phase=%s progress=%d%% peer=%v\n", snap.Phase, snap.Percent, snap.PeerConnected)
	}
	emitRows := func(dir string, rows []CoordRow) {
		for _, row := range rows {
			if row.Status == "" || row.Status == "PENDING" || row.Status == "TESTING" {
				continue
			}
			key := dir + ":" + row.Protocol
			if r.rowStatus[key] == row.Status {
				continue
			}
			r.rowStatus[key] = row.Status
			fmt.Fprintf(r.w, "[linktest] dir=%s proto=%s status=%s rtt=%.1fms jitter=%.1fms loss=%.1f%% up=%.1fMbps down=%.1fMbps score=%d\n",
				dir, row.Protocol, row.Status, row.RTTMs, row.JitterMs, row.LossPct, row.UpMbps, row.DownMbps, row.Score)
		}
	}
	emitRows("reverse", snap.ReverseRows)
	emitRows("direct", snap.DirectRows)
	if snap.Done && !r.lastDone {
		r.lastDone = true
		r.lastPhase = snap.Phase
		if snap.Error != "" {
			fmt.Fprintf(r.w, "[linktest] done status=error err=%q\n", snap.Error)
			return
		}
		if snap.Phase == "cancelled" || snap.Best.Winner() == nil {
			fmt.Fprintf(r.w, "[linktest] done status=%s no recommendation\n", snap.Phase)
			return
		}
		bestRev, bestDir := "none", "none"
		if snap.Best.BestReverse != nil {
			bestRev = fmt.Sprintf("%s(score=%d,rtt=%.1fms)", snap.Best.BestReverse.Protocol, snap.Best.BestReverse.Score, snap.Best.BestReverse.RTTMs)
		}
		if snap.Best.BestDirect != nil {
			bestDir = fmt.Sprintf("%s(score=%d,rtt=%.1fms)", snap.Best.BestDirect.Protocol, snap.Best.BestDirect.Score, snap.Best.BestDirect.RTTMs)
		}
		fmt.Fprintf(r.w, "[linktest] done best_reverse=%s best_direct=%s preset=%s mtu=%d mss=%d\n",
			bestRev, bestDir, snap.Best.RecommendedPreset, snap.Best.PathMTU, snap.Best.TCPMSSClamp)
	}
}

// RenderCoordinatorFrame writes one complete coordinator snapshot frame to w.
// When isTTY is true, it prepends ANSI cursor-home + clear-to-end so the terminal
// redraws in place rather than stacking duplicate tables.
func RenderCoordinatorFrame(w io.Writer, snap CoordSnapshot, isTTY bool) {
	if w == nil {
		return
	}
	_, _ = io.WriteString(w, FormatCoordinatorFrame(snap, isTTY))
}

// FormatCoordinatorFrame formats a coordinator snapshot for TTY in-place rendering
// or concise single-line non-TTY output.
func FormatCoordinatorFrame(snap CoordSnapshot, isTTY bool) string {
	if !isTTY {
		bestRev, bestDir := "none", "none"
		if snap.Best.BestReverse != nil {
			bestRev = fmt.Sprintf("%s(%d)", snap.Best.BestReverse.Protocol, snap.Best.BestReverse.Score)
		}
		if snap.Best.BestDirect != nil {
			bestDir = fmt.Sprintf("%s(%d)", snap.Best.BestDirect.Protocol, snap.Best.BestDirect.Score)
		}
		if snap.Done {
			if snap.Error != "" {
				return fmt.Sprintf("[linktest] done status=error err=%q\n", snap.Error)
			}
			return fmt.Sprintf("[linktest] done phase=%s progress=%d%% best_reverse=%s best_direct=%s mtu=%d mss=%d\n",
				snap.Phase, snap.Percent, bestRev, bestDir, snap.Best.PathMTU, snap.Best.TCPMSSClamp)
		}
		return fmt.Sprintf("[linktest] phase=%s progress=%d%% peer=%v\n", snap.Phase, snap.Percent, snap.PeerConnected)
	}

	var b strings.Builder
	b.WriteString(ansiCursorHomeClear)
	peerLabel := "waiting"
	if snap.PeerConnected {
		peerLabel = "connected"
	}
	iranHost := snap.Host
	if iranHost == "" {
		iranHost = "iran"
	}
	kharejHost := snap.PeerAddr
	if kharejHost == "" {
		kharejHost = "waiting"
	}
	depth := snap.Depth
	if depth == "" {
		depth = "standard"
	}
	scope := snap.DirectionScope
	if scope == "" {
		scope = "both"
	}
	bar := progressBar(snap.Percent, 20)
	fmt.Fprintf(&b, "RAAH-DARO v2 CONNECTION TEST  |  %s <-> %s\n", iranHost, kharejHost)
	fmt.Fprintf(&b, "Phase: %-12s | Peer: %-9s | Depth: %-8s | Scope: %-7s | Elapsed: %ds\n",
		snap.Phase, peerLabel, depth, scope, snap.ElapsedSec)
	fmt.Fprintf(&b, "Progress: [%s] %3d%%   (UP = Dialer->Listener, DOWN = Listener->Dialer)\n", bar, snap.Percent)
	if snap.JoinCommand != "" && !snap.PeerConnected {
		fmt.Fprintf(&b, "Join on Kharej: %s\n", snap.JoinCommand)
	}
	if snap.PathMTU > 0 || snap.TCPMSSClamp > 0 {
		fmt.Fprintf(&b, "Path MTU: %d  ·  Recommended TCP MSS: %d\n", snap.PathMTU, snap.TCPMSSClamp)
	}
	b.WriteString("\nREVERSE (Kharej -> Iran)\n")
	writeCoordTable(&b, snap.ReverseRows)
	b.WriteString("\nDIRECT (Iran -> Kharej)\n")
	writeCoordTable(&b, snap.DirectRows)

	if snap.Done {
		b.WriteString("\nBEST SETTINGS\n")
		if snap.Error != "" {
			fmt.Fprintf(&b, "  Error        : %s\n", snap.Error)
		} else {
			for _, item := range []struct {
				label string
				row   *CoordRow
			}{{"Best Reverse", snap.Best.BestReverse}, {"Best Direct", snap.Best.BestDirect}} {
				row := item.row
				if row == nil {
					continue
				}
				rates := fmt.Sprintf("Up %.1f / Down %.1f Mbps", row.UpMbps, row.DownMbps)
				if snap.Depth == "quick" {
					rates = "Echo only"
				}
				fmt.Fprintf(&b, "  %-13s: %s (RTT %.1f ms · %s · Score %d)\n", item.label, row.Protocol, row.RTTMs, rates, row.Score)
			}
			if snap.Best.Winner() == nil {
				b.WriteString("  No eligible measurements.\n")
				return b.String()
			}
			if snap.Best.RecommendedDirection != "" {
				fmt.Fprintf(&b, "  Recommended  : %s\n", snap.Best.RecommendedDirection)
			}
			fmt.Fprintf(&b, "  Preset       : %s  |  MTU: %d  |  MSS Clamp: %d  |  Heartbeat: %ds\n",
				snap.Best.RecommendedPreset, snap.Best.PathMTU, snap.Best.TCPMSSClamp, snap.Best.HeartbeatSec)
		}
	}
	return b.String()
}

func writeCoordTable(b *strings.Builder, rows []CoordRow) {
	fmt.Fprintf(b, "  %-16s %-9s %7s %7s %6s %8s %8s %5s  %s\n",
		"PROTOCOL", "STATUS", "RTT", "JITTER", "LOSS", "UP", "DOWN", "SCORE", "NOTE / REASON")
	fmt.Fprintf(b, "  %s\n", strings.Repeat("-", 98))
	if len(rows) == 0 {
		b.WriteString("  (waiting for measurements)\n")
		return
	}
	for _, row := range rows {
		rtt, jit, loss, up, dn := "-", "-", "-", "-", "-"
		if row.RTTMs > 0 || row.Status == "OK" || row.Status == "UNSTABLE" {
			rtt = fmt.Sprintf("%.1fms", row.RTTMs)
			jit = fmt.Sprintf("%.1fms", row.JitterMs)
			loss = fmt.Sprintf("%.1f%%", row.LossPct)
		}
		if row.UpMbps > 0 {
			up = fmt.Sprintf("%.1fM", row.UpMbps)
		}
		if row.DownMbps > 0 {
			dn = fmt.Sprintf("%.1fM", row.DownMbps)
		}
		note := strings.TrimSpace(row.Detail)
		if note == "" {
			switch row.Status {
			case "OK":
				note = "ok"
			case "DOWN":
				note = "unreachable"
			case "SKIPPED":
				note = "skipped"
			}
		}
		fmt.Fprintf(b, "  %-16s %-9s %7s %7s %6s %8s %8s %5d  %s\n",
			row.Protocol, row.Status, rtt, jit, loss, up, dn, row.Score, note)
	}
}
