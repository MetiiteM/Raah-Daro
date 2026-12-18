package menu

import (
	"fmt"
	"raah-daro/internal/linktest"
	"strings"
)

func (m *Menu) linkProgress(rep linktest.Report, w, h int) string {
	th := m.t()
	w = min(108, w-1)
	if w < 79 || h < 24 {
		return "Resize to 80x24 for link test progress"
	}
	pct := min(100, max(0, rep.ProgressPct))
	n := (w - 9) * pct / 100
	lines := []string{
		th.brand("  RAAH DARO   /   Link test") + "    " + dashText(rep.Phase, 20),
		fmt.Sprintf("  %s%s %3d%%", th.brand(strings.Repeat("━", n)), th.border(strings.Repeat("─", w-9-n)), pct),
		fmt.Sprintf("  %d / %d finished     Rates in Mbps", rep.FinishedCount, len(rep.Results)),
		"",
		th.muted("  Carrier            Phase         Done      RTT     Loss       RX       TX"),
	}
	val := func(x float64) string {
		if x <= 0 {
			return "--"
		}
		return fmt.Sprintf("%.1f", x)
	}
	for _, r := range rep.Results {
		if len(lines) >= h-3 {
			lines = append(lines, "  More results in final report")
			break
		}
		phase := r.Phase
		if phase == "" {
			phase = string(r.Status)
		}
		loss := "--"
		if r.EchoesDone > 0 || r.LossPct > 0 {
			loss = fmt.Sprintf("%.1f%%", r.LossPct)
		}
		line := fmt.Sprintf("  %-18s %-12s %4d%% %7s %8s %8s %8s", dashText(r.Protocol, 18), dashText(phase, 12), r.ProgressPct, val(r.AvgRTTMs), loss, val(r.DownloadMbps), val(r.UploadMbps))
		lines = append(lines, truncatePlain(line, w))
	}
	return strings.Join(lines, "\n")
}
