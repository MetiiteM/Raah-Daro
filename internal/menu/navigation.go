package menu

import (
	"fmt"
	"strings"
	"unicode"
)

// Fit untrusted names and status labels before adding terminal escapes.
// Reserve two cells for non-ASCII glyphs to tolerate wide terminal fonts.
func navField(s string, width int) string {
	if width <= 0 {
		return ""
	}
	var b strings.Builder
	used := 0
	for i, r := range s {
		if !unicode.IsPrint(r) {
			r = '?'
		}
		size := 1
		if r > 127 {
			size = 2
		}
		if used+size > width || (used+size == width && i+len(string(r)) < len(s)) {
			b.WriteString("…")
			used++
			break
		}
		b.WriteRune(r)
		used += size
	}
	b.WriteString(strings.Repeat(" ", width-used))
	return b.String()
}

func (m *Menu) navHeading(width int, title string) {
	p := m.p()
	m.println("  " + p.cyan(title) + p.muted("  "+strings.Repeat("─", max(0, width-len(title)-6))))
}

func (m *Menu) navItem(width int, key, label, hint string) {
	p := m.p()
	line := "  " + p.emerald("["+key+"]") + "  "
	if width >= 60 && hint != "" {
		line += p.bold(navField(label, 22)) + p.muted(strings.TrimRight(navField(hint, width-31), " "))
	} else {
		line += p.bold(strings.TrimRight(navField(label, width-8), " "))
	}
	m.println(line)
}

func (m *Menu) shortcuts(width int, items ...string) {
	p := m.p()
	var row string
	used := 0
	for _, item := range items {
		if used != 0 && used+len(item)+3 > width-4 {
			m.println("  " + row)
			used, row = 0, ""
		}
		if used > 0 {
			row += "   "
			used += 3
		}
		row += p.emerald(item[:1]) + p.muted(item[1:])
		used += len(item)
	}
	m.println("  " + row)
}

func (m *Menu) homeActions(width int) {
	m.navHeading(width, "MAIN MENU")
	m.navItem(width, "1", "Setup Iran", "Create a tunnel and share an rd:// link or QR")
	m.navItem(width, "2", "Setup Kharej", "Import a link or configure the peer manually")
	m.navItem(width, "3", "Manage", "Tunnels, tests, alerts and system settings")
	m.navHeading(width, "SHORTCUTS")
	m.shortcuts(width, "D Dashboard", "H Health", "T Connection test", "W Web panel")
	m.shortcuts(width, "B Backup", "G Graceful setup", "U Updates")
	m.println("  " + m.p().muted("[0] Exit   ? Help   q Quit"))
}

func (m *Menu) manageActions(width int) {
	m.println("  " + m.p().emerald("RD") + "  " + m.p().bold("Manage"))
	m.navHeading(width, "ROUTING")
	m.navItem(width, "1", "Tunnels", "Add, import, edit and verify")
	m.navItem(width, "2", "Connection Test", "Compare both directions and review results")
	m.navItem(width, "4", "Local Proxy", "SOCKS5 and HTTP settings")
	m.navHeading(width, "ACCESS & ALERTS")
	m.navItem(width, "3", "Web Panel", "Address, service and password")
	m.navItem(width, "9", "Telegram alerts", "Mute events, set cooldown or view queue")
	m.navHeading(width, "MONITORING")
	m.navItem(width, "5", "Doctor & Diagnostics", "Run checks and export a masked report")
	m.navItem(width, "8", "Usage history", "Traffic, state changes and recording gaps")
	m.navHeading(width, "MAINTENANCE")
	m.navItem(width, "6", "Backup & Restore", "Encrypted .rdbak archives")
	m.navItem(width, "7", "System", "Services, logs, sync and migration")
	m.println("  " + m.p().muted("[0] Back   Enter to return"))
}

func (m *Menu) tunnelRow(width int, num, name, direction, proto, state, peer, quota string) {
	p := m.p()
	if width >= 76 {
		m.printf("  %-3s %s %-8s %s %-6s %s %s\n", num, navField(name, width-63), direction, navField(proto, 15), state, navField(peer, 13), strings.TrimSpace(navField(quota, 8)))
		return
	}
	m.printf("  %-3s %s %s\n", num, navField(name, width-15), state)
	if num != "#" {
		for _, v := range []string{fmt.Sprintf("%s / %s", direction, proto), fmt.Sprintf("%s / %s", shortHex(peer, 12), quota)} {
			m.println("      " + p.muted(strings.TrimSpace(navField(v, width-7))))
		}
	}
}
