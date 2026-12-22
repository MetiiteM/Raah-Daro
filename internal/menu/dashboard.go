package menu

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"raah-daro/internal/api"
	"raah-daro/internal/bot"
	"raah-daro/internal/tunnels"
)

// Only count an observed transition out of a connected state. Never
// infer a recovery from an administrative stop or across a recording gap.
func lastIncident(points []historyPoint) string {
	var start time.Time
	var result string
	connected := false
	pending := false
	for i, p := range points {
		if i == 0 || p.gapAfter(points[i-1]) {
			connected = false
			pending = false
		}
		switch p.State {
		case "UP", "DEGRADED":
			if pending {
				result = start.UTC().Format("15:04:05") + " · " + p.At.Sub(start).Round(time.Second).String()
			}
			connected = true
			pending = false
		case "OFF", "LIMIT_REACHED":
			connected = false
			pending = false
		default:
			if connected {
				start = p.At
				result = start.UTC().Format("15:04:05") + " · end unknown"
				pending = true
			}
			connected = false
		}
	}
	return result
}

func alertsOverview(dir string) string {
	raw, err := os.ReadFile(bot.ConfigPath(dir))
	if os.IsNotExist(err) {
		return "Telegram not configured"
	}
	if err != nil {
		return "Alert settings unreadable"
	}
	cfg, err := bot.UnmarshalYAML(raw)
	if err != nil {
		return "Alert settings invalid"
	}
	cfg = cfg.WithDefaults()
	mode := "off"
	if cfg.Enabled {
		mode = "on"
	}
	pending := "?"
	if q, e := bot.LoadAlertQueue(bot.QueuePath(dir), cfg.QueueMaxItems); e == nil && q != nil {
		pending = strconv.Itoa(q.Len())
	}
	return fmt.Sprintf("Alerts %s · %d muted · %s queued", mode, len(cfg.MutedEvents), pending)
}

func dashboardLine(text string, width int) string {
	// Profile names can contain wide glyphs. Budget conservatively.
	cells := 0
	for i, r := range text {
		if !unicode.IsPrint(r) {
			return "Invalid label"
		}
		cells++
		if r > 127 && r != '·' {
			cells++
		}
		if cells > width-1 {
			return text[:i] + "…"
		}
	}
	return text
}

func (m *Menu) dashboardPage(width, page int, status *api.StatusResponse, rows []historyRow, historyErr error) int {
	const size = 3
	p := m.p()
	line := func(color func(string) string, s string) { m.println("  " + color(dashboardLine(s, max(2, width-2)))) }
	live := map[string]tunnels.Status{}
	recorded := map[string]historyRow{}
	var names []string
	if status != nil {
		for _, v := range status.Profiles {
			live[v.Name] = v
			names = append(names, v.Name)
		}
		line(p.cyan, fmt.Sprintf("%d paths · %d streams", status.ActivePathsCount, status.Totals.ActiveStreams))
	} else {
		line(p.amber, "Live status unavailable")
	}
	if historyErr != nil {
		line(p.amber, "History unavailable")
	} else {
		for _, r := range rows {
			recorded[r.name] = r
			if _, ok := live[r.name]; !ok {
				names = append(names, r.name)
			}
		}
	}
	line(p.muted, alertsOverview(m.opts.DataDir))
	sort.Strings(names)
	pages := max(1, (len(names)+size-1)/size)
	page = min(max(0, page), pages-1)
	line(p.muted, fmt.Sprintf("UTC · 24h window · Page %d/%d", page+1, pages))
	if len(names) == 0 {
		line(p.muted, "No profile data")
	}
	for _, name := range names[page*size : min(len(names), (page+1)*size)] {
		v, ok := live[name]
		state := v.State
		if !ok || state == "" {
			state = "UNKNOWN"
		}
		tint := p.amber
		switch state {
		case "UP":
			tint = p.emerald
		case "OFF":
			tint = p.muted
		case "ERROR", "DOWN", "LIMIT_REACHED":
			tint = p.danger
		}
		line(tint, state+" · "+name)
		if ok && v.RTT > 0 {
			line(p.muted, fmt.Sprintf("RTT %.0f ms · Loss %.1f%%", v.RTT, v.Loss))
		}
		if r, ok := recorded[name]; ok {
			line(p.cyan, "RX "+historyBytes(r.rx)+" · TX "+historyBytes(r.tx))
			if r.gaps > 0 {
				line(p.muted, fmt.Sprintf("Recording gaps %d", r.gaps))
			}
			if last := lastIncident(r.points); last != "" {
				line(p.amber, "Loss "+last)
			}
		} else {
			line(p.muted, "No recorded samples")
		}
	}
	return page
}

func (m *Menu) runDashboard(ctx context.Context) bool {
	page := 0
	for ctx.Err() == nil {
		m.clearScreen()
		m.renderSectionTitle("D", "Dashboard", "")
		req, cancel := context.WithTimeout(ctx, time.Second)
		status, err := api.NewClient(m.opts.SocketPath).GetStatus(req)
		cancel()
		if err != nil {
			status = nil
		}
		rows, e := readHistory(m.opts.DataDir)
		page = m.dashboardPage(m.width(), page, status, rows, e)
		m.divider()
		m.println("  N Next   P Prev   Enter Refresh")
		m.println("  8 History   9 Alerts   0 Back")
		key, e := m.promptLine("Select", "")
		if e != nil {
			return m.handleErr(e)
		}
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "0", "q", "b":
			return false
		case "n":
			page++
		case "p":
			page--
		case "8":
			if m.manageHistory() {
				return true
			}
		case "9":
			if m.manageAlerts() {
				return true
			}
		}
	}
	return true
}
