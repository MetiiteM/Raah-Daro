package menu

import (
	"context"
	"fmt"
	"net"
	"raah-daro/internal/api"
	"sort"
	"strings"
	"time"
)

var dashItems = []struct{ key, title, short string }{
	{"d", "Overview", "Overview"}, {"t", "Link test", "Link test"}, {"1", "Identity & peers", "Peers"},
	{"2", "Tunnel service", "Service"}, {"3", "Status & doctor", "Doctor"}, {"4", "Carriers & policy", "Policy"},
	{"5", "Ports & Xray sync", "Ports"}, {"6", "Web panel", "Web panel"}, {"7", "Telegram bot", "Bot"},
	{"8", "Backup & restore", "Backup"}, {"9", "Kernel & ops", "Ops"}, {"m", "Profiles & maintenance", "Profiles"}, {"x", "Setup links", "Links"}, {"y", "Local proxy", "Proxy"}, {"w", "Setup wizard", "Setup"},
}

type dashData struct {
	status   *api.StatusResponse
	paths    *api.PathsResponse
	mappings *api.MappingsResponse
	events   *api.EventsResponse
	at       time.Time
}

func readDash(ctx context.Context, c *api.Client) dashData {
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	var d dashData
	d.status, _ = c.GetStatus(ctx)
	d.at = time.Now()
	if d.status != nil && d.status.DaemonRunning {
		d.paths, _ = c.GetPaths(ctx)
		d.mappings, _ = c.GetMappings(ctx)
		from := d.status.LatestEventSeq
		if from > 24 {
			from -= 24
		} else {
			from = 0
		}
		d.events, _ = c.GetEvents(ctx, from, 24)
	}
	return d
}

type dashRate struct{ rx, tx float64 }
type dashboard struct {
	dashData
	history                                   []dashRate
	selected                                  int
	help, privacy, search, paused, eventsOnly bool
	query                                     string
}

func (d *dashboard) update(n dashData) {
	if d.paused {
		return
	}
	prev := d.status
	dt := n.at.Sub(d.at).Seconds()
	d.dashData = n
	if prev == nil || n.status == nil || !prev.DaemonRunning || !n.status.DaemonRunning || dt <= 0 || dt > 5 || prev.NodeID != n.status.NodeID || !prev.StartedAt.Equal(n.status.StartedAt) {
		d.history = nil
		return
	}
	r := n.status.Totals.BytesReceived - prev.Totals.BytesReceived
	t := n.status.Totals.BytesSent - prev.Totals.BytesSent
	if r < 0 || t < 0 {
		d.history = nil
		return
	}
	d.history = append(d.history, dashRate{float64(r) * 8e-6 / dt, float64(t) * 8e-6 / dt})
	if len(d.history) > 30 {
		d.history = d.history[1:]
	}
}

func (d *dashboard) move(step int) bool {
	for i := 1; i <= len(dashItems); i++ {
		j := (d.selected + step*i + len(dashItems)) % len(dashItems)
		if strings.Contains(strings.ToLower(dashItems[j].title), d.query) {
			d.selected = j
			return true
		}
	}
	return false
}

func (d *dashboard) key(k string) string {
	if k == "interrupt" {
		return "q"
	}
	if k == "esc" {
		d.help = false
		d.eventsOnly = false
		d.search = false
		d.query = ""
		d.selected = 0
		return ""
	}
	if k == "up" || k == "down" {
		if k == "up" {
			d.move(-1)
		} else {
			d.move(1)
		}
		return ""
	}
	if d.search && k != "enter" {
		if k == "backspace" && len(d.query) > 0 {
			d.query = d.query[:len(d.query)-1]
		} else if len(k) == 1 && k[0] >= 32 && k[0] < 127 && len(d.query) < 25 {
			d.query += k
		}
		if !strings.Contains(strings.ToLower(dashItems[d.selected].title), d.query) {
			d.move(1)
		}
		return ""
	}
	if k == "enter" {
		if d.search && !strings.Contains(strings.ToLower(dashItems[d.selected].title), d.query) {
			return ""
		}
		k = dashItems[d.selected].key
	}
	switch k {
	case "q", "0":
		return "q"
	case "c":
		return "classic"
	case "?", "h":
		d.help = !d.help
		d.eventsOnly = false
	case "l":
		d.eventsOnly = !d.eventsOnly
		d.help = false
	case "p":
		d.privacy = !d.privacy
	case " ":
		d.paused = !d.paused
	case "/":
		d.search = true
		d.help = false
		d.eventsOnly = false
	default:
		for j, item := range dashItems {
			if item.key == k {
				d.selected = j
				d.search = false
				d.query = ""
				d.help = false
				d.eventsOnly = false
				if k != "d" {
					return k
				}
			}
		}
	}
	return ""
}

// Only accept printable identifiers on the live screen, never terminal escapes.
func dashText(s string, n int) string {
	return truncatePlain(strings.Map(func(r rune) rune {
		if r < 32 || r > 126 {
			return '?'
		}
		return r
	}, s), n)
}
func dashFit(s string, n int) string     { return padRightVisible(truncateANSI(s, n), n) }
func dashPair(l, r string, n int) string { return dashFit(l, max(0, n-visibleWidth(r))) + r }
func (d *dashboard) traffic(width int, rx bool) string {
	label := "TX"
	if rx {
		label = "RX"
	}
	if len(d.history) == 0 {
		return label + "   -- Mbps     Waiting for sample"
	}
	vals := d.history[max(0, len(d.history)-width):]
	v := func(a dashRate) float64 {
		if rx {
			return a.rx
		}
		return a.tx
	}
	peak := 0.0
	for _, a := range vals {
		peak = max(peak, v(a))
	}
	bars := []rune("·▁▂▃▄▅▆▇█")
	var b strings.Builder
	for _, a := range vals {
		j := 0
		if peak > 0 && v(a) > 0 {
			j = max(1, int(v(a)/peak*8))
		}
		b.WriteRune(bars[j])
	}
	return fmt.Sprintf("%s %7.1f Mbps  %s", label, v(vals[len(vals)-1]), b.String())
}

func (d *dashboard) detail(th uiTheme, w, h int) []string {
	if d.help {
		return []string{th.title("Keyboard help"), "", "Up / Down   Select a section", "Enter       Open selected section", "1-9, T, M, W   Open directly", "D / Esc     Overview", "/           Find a section", "Space       Freeze / resume snapshot", "L           Recent event history", "P           Mask dashboard IDs & ports", "C           Switch to classic menu", "Q / 0       Return to shell", "", "Submenus use numbered prompts.", "Privacy applies to the dashboard only."}
	}
	st := d.status
	if d.at.IsZero() {
		return []string{th.accent("Reading local daemon ...")}
	}
	if st == nil || !st.DaemonRunning {
		return []string{th.warn("Daemon unavailable"), "", "Check the service or local socket permissions.", "", "[2] Tunnel service    [3] Doctor", "[W] First-run setup", "", th.muted("Retrying every 2 seconds")}
	}
	lines := []string{}
	add := func(s string) { lines = append(lines, s) }
	rule := func(t string) { add(th.accent(t) + " " + th.border(strings.Repeat("─", max(0, w-len(t)-1)))) }
	id := func(s string) string {
		if d.privacy {
			return "hidden"
		}
		if s == "" {
			return "--"
		}
		return dashText(s, 12)
	}
	var paths []api.PathEntry
	if d.paths != nil {
		paths = append(paths, d.paths.ActivePaths...)
	}
	active := func(p api.PathEntry) bool {
		return st.PeerReachable && st.BestPathID != "" && p.Info.PathID == st.BestPathID && !p.Stale
	}
	sort.SliceStable(paths, func(i, j int) bool { return active(paths[i]) && !active(paths[j]) })
	health, carrier, peer := th.warn("No active route"), "--", ""
	if !st.PeerReachable {
		health = th.err("Peer offline")
	} else if d.paths == nil {
		health = th.warn("Paths unavailable")
	} else if len(paths) > 0 && active(paths[0]) {
		p := paths[0].Info
		peer = p.RemoteNodeID
		carrier = dashText(p.Carrier, 18)
		health = th.warn(dashText(string(p.State), 15))
		if string(p.State) == "UP" {
			health = th.ok("Connected")
		}
	}
	if !d.eventsOnly {
		add(dashPair(th.title(id(st.NodeID))+"  "+health, th.title(id(peer)), w))
		link := th.accent(carrier)
		n := max(1, (w-visibleWidth(link)-6)/2)
		add(th.brand("● "+strings.Repeat("─", n)) + " " + link + " " + th.accent(strings.Repeat("─", n)+" ●"))
		add(dashPair(dashText(st.Role, 14)+" / "+dashText(string(st.RoutingMode), 20), "Up "+formatDurationCompact(st.UptimeSeconds), w))
		add("")
		rule("Traffic")
		port := "Ports --"
		if d.mappings != nil {
			count := 0
			last := ""
			for _, m := range d.mappings.Mappings {
				if m.Bound {
					count++
					_, last, _ = net.SplitHostPort(m.BoundAddr)
				}
			}
			port = fmt.Sprintf("%d/%d bound", count, len(d.mappings.Mappings))
			if count == 1 && last != "" && !d.privacy {
				port = ":" + dashText(last, 5) + " bound"
			}
		}
		add(dashPair(th.brand(d.traffic(min(30, w-35), true)), fmt.Sprintf("%d streams", st.Totals.ActiveStreams), w))
		add(dashPair(th.accent(d.traffic(min(30, w-35), false)), port, w))
		add("")
		rule(fmt.Sprintf("Paths (%d)", len(paths)))
		add(th.muted("Carrier          State           RTT       Loss"))
		if d.paths == nil {
			add(th.warn("Path data unavailable"))
		} else if len(paths) == 0 {
			add("No paths reported")
		}
		limit := min(len(paths), max(2, h-17))
		for _, p := range paths[:limit] {
			state := string(p.Info.State)
			if p.Stale {
				state = "Stale"
			} else if active(p) && state == "UP" {
				state = "Active"
			} else if state == "UP" {
				state = "Up"
			}
			rtt := "--"
			if p.Info.EWMARTT > 0 {
				rtt = fmt.Sprintf("%.0fms", p.Info.EWMARTT.Seconds()*1000)
			}
			row := fmt.Sprintf("%-16s %-12s %6s   %7.1f%%", dashText(p.Info.Carrier, 16), dashText(state, 12), rtt, p.Info.LossRate*100)
			if state == "Active" {
				row = th.ok(row)
			} else if state != "Up" {
				row = th.warn(row)
			}
			add(row)
		}
		if len(paths) > limit {
			add(th.muted(fmt.Sprintf("+%d more  [3] Details", len(paths)-limit)))
		}
		add("")
	}
	rule("Recent events / UTC")
	if d.events == nil {
		add("Event data unavailable")
	} else if len(d.events.Events) == 0 {
		add("No events recorded")
	} else {
		for i := len(d.events.Events) - 1; i >= 0 && len(lines) < h; i-- {
			e := d.events.Events[i]
			text := dashPair(e.Timestamp.UTC().Format("15:04:05")+"  "+dashText(e.Type, 26), dashText(e.Carrier, 14), w)
			if e.Severity == "warn" {
				text = th.warn(text)
			}
			add(text)
		}
	}
	return lines
}

func (d *dashboard) frame(th uiTheme, version string, w, h int) []string {
	if w < 80 || h < 24 {
		return []string{truncatePlain("Resize to 80x24  C Classic  Q Quit", max(1, w-1))}
	}
	w = min(w-1, 135)
	h = min(h, 36)
	side := 21
	if w >= 105 {
		side = 27
	}
	state := "LIVE"
	if d.paused {
		state = "PAUSED"
	} else if d.at.IsZero() {
		state = "LOADING"
	} else if d.status == nil || !d.status.DaemonRunning {
		state = "OFFLINE"
	}
	if d.privacy {
		state += " / PRIVATE"
	}
	header := dashPair(th.brand("  ╭∩╮  RAAH DARO  ")+th.muted(dashText(version, 19)), th.accent(state)+"   "+time.Now().UTC().Format("15:04:05 UTC")+" ", w)
	frame := []string{header, th.border(strings.Repeat("─", w))}
	data := d.detail(th, w-side-4, h-4)
	for i := 0; i < h-4; i++ {
		left, right := "", ""
		j := i
		if h >= 4+2*len(dashItems) {
			if i%2 == 1 {
				j = -1
			} else {
				j = i / 2
			}
		}
		if j >= 0 && j < len(dashItems) {
			item := dashItems[j]
			name := item.title
			if side == 21 {
				name = item.short
			}
			left = "   " + strings.ToUpper(item.key) + "  " + name
			if d.search && !strings.Contains(strings.ToLower(item.title), d.query) {
				left = th.muted(left)
			} else if j == d.selected {
				left = th.brand(" >" + left[2:])
			}
		}
		if i < len(data) {
			right = data[i]
		}
		frame = append(frame, dashFit(left, side)+th.border("│")+"  "+truncateANSI(right, w-side-4))
	}
	footer := " ↑↓ Move  Enter Open  / Find  L Events  P Mask  Space Pause  ? Help  Q Quit"
	if d.paused {
		footer = strings.Replace(footer, "Pause", "Resume", 1)
	}
	if d.search {
		footer = " / " + d.query + "_   Enter Open   Esc Cancel"
		if !strings.Contains(strings.ToLower(dashItems[d.selected].title), d.query) {
			footer += "   No matches"
		}
	}
	return append(frame, th.border(strings.Repeat("─", w)), th.title(footer))
}
