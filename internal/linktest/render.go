package linktest

import (
	"fmt"
	"strings"
)

func progressBar(pct, width int) string {
	filled := min(100, max(0, pct)) * width / 100
	return strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
}

func testReportLabel(rep Report) string {
	if rep.Mode != "" {
		return string(rep.Mode)
	}
	if rep.Preset != "" {
		return rep.Preset
	}
	return string(PresetQuick)
}

func directionCell(result DirectionResult, legacyMbps float64) string {
	switch result.Status {
	case DirectionRunning:
		if result.TargetBytes > 0 {
			return fmt.Sprintf("%d%%", min(100, result.Bytes*100/result.TargetBytes))
		}
		return "running"
	case DirectionPass:
		return fmt.Sprintf("%.1f", result.Mbps)
	case DirectionPartial:
		return fmt.Sprintf("~%.1f", result.Mbps)
	case DirectionFailed:
		return "failed"
	case DirectionCancelled:
		return "cancelled"
	case "":
		if legacyMbps > 0 {
			return fmt.Sprintf("%.1f", legacyMbps)
		}
	}
	return "-"
}

// RenderLiveTable formats live protocol progress and each direction separately.
func RenderLiveTable(rep Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "CONNECTION TEST -> %s  [%s | %s | %d%% | %d/%d finished]\n",
		rep.TargetHost, testReportLabel(rep), rep.Phase, rep.ProgressPct, rep.FinishedCount, len(rep.Results))
	fmt.Fprintf(&b, "  %-17s %-7s %-12s %-7s %-13s %9s %9s\n",
		"PROTOCOL", "DIR", "PHASE", "ECHOES", "PROGRESS", "UP(Mbps)", "DN(Mbps)")
	if rep.PathMTU > 0 {
		fmt.Fprintf(&b, "Path MTU %d · Recommended MSS %d\n", rep.PathMTU, rep.RecommendedMSS)
	}
	for _, row := range rep.Results {
		echoes := fmt.Sprintf("%d/%d", row.EchoesDone, row.EchoesTotal)
		bar := fmt.Sprintf("%s %3d%%", progressBar(row.ProgressPct, 7), row.ProgressPct)
		fmt.Fprintf(&b, "  %-17s %-7s %-12s %-7s %-13s %9s %9s\n",
			row.Protocol, row.Direction, row.Phase, echoes, bar, directionCell(row.Upload, row.UploadMbps), directionCell(row.Download, row.DownloadMbps))
	}
	return b.String()
}

// RenderTable formats a completed Report including the independent transfer outcomes.
func RenderTable(rep Report) string {
	var b strings.Builder
	if rep.PathMTU > 0 {
		fmt.Fprintf(&b, "Path MTU %d · Recommended MSS %d\n", rep.PathMTU, rep.RecommendedMSS)
	} else {
		b.WriteString("Path MTU / MSS: unavailable\n")
	}
	fmt.Fprintf(&b, "Bidirectional Link Test -> %s (%s, %s, %d ms)\n\n",
		rep.TargetHost, testReportLabel(rep), rep.Phase, rep.DurationMs)
	fmt.Fprintf(&b, "  %-17s %-7s %-10s %-9s %7s %7s %6s %9s %9s %6s\n",
		"PROTOCOL", "DIR", "PORT", "STATUS", "RTT(ms)", "JIT(ms)", "LOSS%", "UP(Mbps)", "DN(Mbps)", "SCORE")
	fmt.Fprintf(&b, "  %s\n", strings.Repeat("-", 88))

	for _, row := range rep.Results {
		mark := " "
		if row.Recommended {
			mark = "*"
		}
		port := fmt.Sprint(row.Port)
		if row.PortProto != "" {
			port += "/" + row.PortProto
		}
		rtt, jitter, loss := "-", "-", "-"
		if row.EchoesDone > 0 || row.AvgRTTMs > 0 {
			rtt = fmt.Sprintf("%.1f", row.AvgRTTMs)
			jitter = fmt.Sprintf("%.1f", row.JitterMs)
			loss = fmt.Sprintf("%.1f%%", row.LossPct)
		}
		fmt.Fprintf(&b, "%s %-17s %-7s %-10s %-9s %7s %7s %6s %9s %9s %6.0f\n",
			mark, row.Protocol, row.Direction, port, row.Status, rtt, jitter, loss,
			directionCell(row.Upload, row.UploadMbps), directionCell(row.Download, row.DownloadMbps), row.Score)
		if row.Error != "" {
			fmt.Fprintf(&b, "    reason: %s\n", row.Error)
		}
		if row.Upload.Error != "" {
			fmt.Fprintf(&b, "    upload: %s\n", row.Upload.Error)
		}
		if row.Download.Error != "" {
			fmt.Fprintf(&b, "    download: %s\n", row.Download.Error)
		}
	}
	if len(rep.Notes) > 0 {
		b.WriteString("\nNotes:\n")
		for _, note := range rep.Notes {
			fmt.Fprintf(&b, "  - %s\n", note)
		}
	}

	if rep.Recommended == "" {
		b.WriteString("\n  Recommended: none\n")
		return b.String()
	}
	fmt.Fprintf(&b, "\n  Recommended: %s %s (%s)\n", rep.Recommended, rep.RecommendedDirection, rep.RecommendedNote)
	if bs := rep.BestSettings; bs != nil {
		b.WriteString("\nBEST SETTINGS:\n")
		fmt.Fprintf(&b, "  Transport     : %s (carrier: %s on port %d)\n", bs.Protocol, bs.Carrier, bs.Port)
		fmt.Fprintf(&b, "  Throughput    : avg ↓ %.1f / ↑ %.1f Mbps (peak ↓ %.1f / ↑ %.1f Mbps)\n",
			bs.SustainedDownMbps, bs.SustainedUpMbps, bs.PeakDownMbps, bs.PeakUpMbps)
		fmt.Fprintf(&b, "  Perf Profile  : %s\n", bs.PerfProfile)

		fmt.Fprintf(&b, "  Keepalive     : %ds   |   Heartbeat: %ds\n", bs.KeepaliveSec, bs.HeartbeatSec)
		fmt.Fprintf(&b, "  FEC Hint      : %s\n", bs.FECHint)
	}
	return b.String()
}
