package menu

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"raah-daro/internal/store"
)

type uiTone int

const (
	toneNormal uiTone = iota
	toneBrand
	toneBrandMid
	toneBrandDeep
	toneAccent
	toneTitle
	toneMuted
	toneBorder
	toneOK
	toneWarn
	toneErr
)

type uiTheme struct {
	noColor bool
	c256    bool
}

func newUITheme(noColor bool, out io.Writer) uiTheme {
	if noColor {
		return uiTheme{noColor: true}
	}
	return uiTheme{
		noColor: false,
		c256:    supports256Color(out),
	}
}

func supports256Color(out io.Writer) bool {
	if _, ok := out.(*os.File); !ok {
		return false
	}
	term := strings.ToLower(strings.TrimSpace(os.Getenv("TERM")))
	if term == "dumb" {
		return false
	}
	ct := strings.ToLower(strings.TrimSpace(os.Getenv("COLORTERM")))
	if strings.Contains(ct, "truecolor") || strings.Contains(ct, "24bit") {
		return true
	}
	return strings.Contains(term, "256color") ||
		strings.Contains(term, "kitty") ||
		strings.Contains(term, "alacritty") ||
		strings.Contains(term, "wezterm")
}

func (t uiTheme) style(tone uiTone, text string) string {
	if t.noColor || text == "" {
		return text
	}
	var code string
	if t.c256 {
		switch tone {
		case toneBrand:
			code = "1;38;5;79"
		case toneBrandMid:
			code = "38;5;26"
		case toneBrandDeep:
			code = "38;5;24"
		case toneAccent:
			code = "1;38;5;111"
		case toneTitle:
			code = "1;38;5;255"
		case toneMuted:
			code = "38;5;245"
		case toneBorder:
			code = "38;5;238"
		case toneOK:
			code = "38;5;78"
		case toneWarn:
			code = "38;5;214"
		case toneErr:
			code = "38;5;203"
		default:
			return text
		}
	} else {
		switch tone {
		case toneBrand:
			code = "1;94"
		case toneBrandMid:
			code = "34"
		case toneBrandDeep:
			code = "34"
		case toneAccent:
			code = "1;34"
		case toneTitle:
			code = "1;97"
		case toneMuted:
			code = "90"
		case toneBorder:
			code = "90"
		case toneOK:
			code = "92"
		case toneWarn:
			code = "93"
		case toneErr:
			code = "91"
		default:
			return text
		}
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func (t uiTheme) brand(s string) string     { return t.style(toneBrand, s) }
func (t uiTheme) brandMid(s string) string  { return t.style(toneBrandMid, s) }
func (t uiTheme) brandDeep(s string) string { return t.style(toneBrandDeep, s) }
func (t uiTheme) accent(s string) string    { return t.style(toneAccent, s) }
func (t uiTheme) title(s string) string     { return t.style(toneTitle, s) }
func (t uiTheme) muted(s string) string     { return t.style(toneMuted, s) }
func (t uiTheme) border(s string) string    { return t.style(toneBorder, s) }
func (t uiTheme) ok(s string) string        { return t.style(toneOK, s) }
func (t uiTheme) warn(s string) string      { return t.style(toneWarn, s) }
func (t uiTheme) err(s string) string       { return t.style(toneErr, s) }

func (m *Menu) t() uiTheme {
	return newUITheme(m.opts.NoColor, m.out)
}

func detectTermDimensions(out io.Writer) (cols, rows int) {
	cols = 76
	rows = 24
	if f, ok := out.(*os.File); ok {
		if c, r, err := fdTermSize(f.Fd()); err == nil && c > 0 && r > 0 {
			return c, r
		}
	}
	if raw := strings.TrimSpace(os.Getenv("COLUMNS")); raw != "" {
		if w, err := strconv.Atoi(raw); err == nil && w > 0 {
			cols = w
		}
	}
	if raw := strings.TrimSpace(os.Getenv("LINES")); raw != "" {
		if r, err := strconv.Atoi(raw); err == nil && r > 0 {
			rows = r
		}
	}
	return cols, rows
}

func detectTermCols(out io.Writer) int {
	cols, _ := detectTermDimensions(out)
	return cols
}

// uiBoxWidth returns a calm, balanced box width that avoids wrapping on 80-column SSH terminals.
func (m *Menu) uiBoxWidth() int {
	cols := detectTermCols(m.out)
	w := cols - 4
	if w < 64 {
		w = 64
	}
	if w > 76 {
		w = 76
	}
	return w
}

func (m *Menu) clearScreen() {
	m.options = nil
	if m.opts.ClearScreen && (m.live || !m.opts.NoColor) {
		_, _ = io.WriteString(m.out, "\x1b[H\x1b[2J")
	}
}

// stripANSI removes CSI ANSI escape sequences so display widths can be measured accurately.
func stripANSI(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	i := 0
	for i < len(s) {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && !(s[j] >= '@' && s[j] <= '~') {
				j++
			}
			if j < len(s) {
				i = j + 1
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func runeDisplayWidth(r rune) int {
	if r == 0 || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
		return 0
	}
	// Keep narrow box drawing, block elements, geometric shapes, arrows, and Latin at width 1.
	if (r >= 0x1100 && r <= 0x115F) ||
		(r >= 0x2E80 && r <= 0xA4CF && r != 0x303F) ||
		(r >= 0xAC00 && r <= 0xD7A3) ||
		(r >= 0xF900 && r <= 0xFAFF) ||
		(r >= 0xFE10 && r <= 0xFE6F) ||
		(r >= 0xFF00 && r <= 0xFF60) ||
		(r >= 0xFFE0 && r <= 0xFFE6) ||
		(r >= 0x1F300 && r <= 0x1FAFF) {
		return 2
	}
	return 1
}

func visibleWidth(s string) int {
	plain := stripANSI(s)
	w := 0
	for _, r := range plain {
		w += runeDisplayWidth(r)
	}
	return w
}

func truncatePlain(s string, maxCols int) string {
	if maxCols <= 0 {
		return ""
	}
	if visibleWidth(s) <= maxCols {
		return s
	}
	if maxCols == 1 {
		return "…"
	}
	var b strings.Builder
	cur := 0
	for _, r := range s {
		rw := runeDisplayWidth(r)
		if cur+rw > maxCols-1 {
			b.WriteRune('…')
			break
		}
		b.WriteRune(r)
		cur += rw
	}
	return b.String()
}

func truncateANSI(s string, maxCols int) string {
	if maxCols <= 0 {
		return ""
	}
	if visibleWidth(s) <= maxCols {
		return s
	}
	if maxCols == 1 {
		return "…"
	}
	var out strings.Builder
	cur := 0
	hasCSI := false
	i := 0
	for i < len(s) {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && !(s[j] >= '@' && s[j] <= '~') {
				j++
			}
			if j < len(s) {
				out.WriteString(s[i : j+1])
				hasCSI = true
				i = j + 1
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		rw := runeDisplayWidth(r)
		if cur+rw > maxCols-1 {
			out.WriteRune('…')
			break
		}
		out.WriteString(s[i : i+size])
		cur += rw
		i += size
	}
	if hasCSI {
		out.WriteString("\x1b[0m")
	}
	return out.String()
}

func padRightVisible(s string, width int) string {
	vw := visibleWidth(s)
	if vw >= width {
		return s
	}
	return s + strings.Repeat(" ", width-vw)
}

func (m *Menu) renderWordmarkHeader(ver string, roleLabel string, roleTone uiTone) {
	th := m.t()
	w := m.uiBoxWidth()

	const (
		logo1 = "  █▀▀▄ ▄▀▀▄ ▄▀▀▄ █  █    █▀▀▄ ▄▀▀▄ █▀▀▄ ▄▀▀▄"
		logo2 = "  █▄▄▀ █▄▄█ █▄▄█ █▀▀█ ━━ █  █ █▄▄█ █▄▄▀ █  █"
		logo3 = "  █  █ █  █ █  █ █  █    █▄▄▀ █  █ █  █ ▀▄▄▀"
	)
	logoW := visibleWidth(logo1) // 44 with 2-space indent

	verTag := "v" + strings.TrimPrefix(ver, "v")
	if verTag == "v" {
		verTag = "dev"
	}
	right1 := th.brand(verTag)
	right2 := th.style(roleTone, roleLabel)
	right3 := th.muted("Resilient Mesh Tunnel")

	totalEdge := w + 2 // aligns right edge cleanly with "  " + uiBoxWidth card
	availRight := totalEdge - logoW
	compose := func(leftStyled, rightStyled string) string {
		lw := visibleWidth(leftStyled)
		rw := visibleWidth(rightStyled)
		if availRight < rw+2 {
			return leftStyled
		}
		gap := totalEdge - lw - rw
		if gap < 2 {
			gap = 2
		}
		return leftStyled + strings.Repeat(" ", gap) + rightStyled
	}

	m.println()
	m.println(compose(th.brand(logo1), right1))
	m.println(compose(th.brandMid(logo2), right2))
	m.println(compose(th.brandDeep(logo3), right3))
	m.println()
}

func (m *Menu) renderBoxCard(title, topRightBadge string, lines []string, footerLeft, footerRight string) {
	th := m.t()
	w := m.uiBoxWidth()
	inner := w - 2 // inside │ ... │

	// Top border: ╭─ Title ────────────── [Badge] ─╮
	leftPart := "╭─ "
	titlePlain := truncatePlain(title, inner-8)
	topLeftVis := visibleWidth(leftPart) + visibleWidth(titlePlain) + 1
	badgeVis := 0
	if topRightBadge != "" {
		badgeVis = visibleWidth(topRightBadge) + 3
	}
	dashes := w - topLeftVis - badgeVis - 1
	if dashes < 2 {
		dashes = 2
	}
	var topLine strings.Builder
	topLine.WriteString(th.border("╭─ "))
	topLine.WriteString(th.title(titlePlain))
	topLine.WriteString(" ")
	topLine.WriteString(th.border(strings.Repeat("─", dashes)))
	if topRightBadge != "" {
		topLine.WriteString(" ")
		topLine.WriteString(topRightBadge)
		topLine.WriteString(th.border(" ─╮"))
	} else {
		topLine.WriteString(th.border("╮"))
	}
	m.println("  " + topLine.String())

	// Body lines: │ <content> │
	contentWidth := inner - 2
	for _, rawLine := range lines {
		clipped := truncateANSI(rawLine, contentWidth)
		padded := padRightVisible(clipped, contentWidth)
		m.println("  " + th.border("│") + " " + padded + " " + th.border("│"))
	}

	// Bottom border: ╰─ footerLeft ────────────── footerRight ─╯
	if footerLeft == "" && footerRight == "" {
		m.println("  " + th.border("╰"+strings.Repeat("─", inner)+"╯"))
		return
	}
	fLeftPlain := truncatePlain(footerLeft, inner-24)
	if inner-24 < 10 {
		fLeftPlain = truncatePlain(footerLeft, inner/2)
	}
	fRightPlain := truncatePlain(footerRight, inner-visibleWidth(fLeftPlain)-8)

	var bot strings.Builder
	used := 1 // ╰
	if fLeftPlain != "" {
		bot.WriteString(th.border("╰─ "))
		bot.WriteString(th.muted(fLeftPlain))
		bot.WriteString(" ")
		used += 3 + visibleWidth(fLeftPlain)
	} else {
		bot.WriteString(th.border("╰"))
	}
	rightUsed := 1 // ╯
	if fRightPlain != "" {
		rightUsed += 3 + visibleWidth(fRightPlain)
	}
	midDashes := w - used - rightUsed
	if midDashes < 2 {
		midDashes = 2
	}
	bot.WriteString(th.border(strings.Repeat("─", midDashes)))
	if fRightPlain != "" {
		bot.WriteString(" ")
		bot.WriteString(th.muted(fRightPlain))
		bot.WriteString(th.border(" ─╯"))
	} else {
		bot.WriteString(th.border("╯"))
	}
	m.println("  " + bot.String())
}

// formatBoxTwoCol formats two balanced cells inside the card's content width (inner - 2).
func (m *Menu) formatBoxTwoCol(lk, lv, rk, rv string) string {
	th := m.t()
	contentW := m.uiBoxWidth() - 4
	gutter := 2
	colW := (contentW - gutter) / 2
	const keyW = 9
	valW := colW - keyW - 1
	if valW < 10 {
		valW = 10
	}

	renderCell := func(k, v string) string {
		if k == "" && v == "" {
			return strings.Repeat(" ", colW)
		}
		kStr := th.muted(padRightVisible(truncatePlain(k, keyW), keyW))
		vStr := truncateANSI(v, valW)
		return padRightVisible(kStr+" "+vStr, colW)
	}

	return renderCell(lk, lv) + strings.Repeat(" ", gutter) + renderCell(rk, rv)
}

func (m *Menu) formatBoxOneCol(k, v string) string {
	th := m.t()
	contentW := m.uiBoxWidth() - 4
	const keyW = 9
	valW := contentW - keyW - 1
	kStr := th.muted(padRightVisible(truncatePlain(k, keyW), keyW))
	vStr := truncateANSI(v, valW)
	return kStr + " " + vStr
}

func (m *Menu) renderGroupHeading(label string) {
	th := m.t()
	m.println("  " + th.brandMid(label))
}

func (m *Menu) renderMenuItem(key, label, hint string) {
	if m.live {
		m.options = append(m.options, MenuChoice{Key: key, Label: label})
	}
	th := m.t()
	keyBadge := fmt.Sprintf("[%s]", key)
	if len(key) == 1 {
		keyBadge = fmt.Sprintf("[%s] ", key)
	}
	const labelCol = 29
	labelTrim := truncatePlain(label, labelCol)
	styledKey := th.accent(keyBadge)
	if key == "0" {
		styledKey = th.muted(keyBadge)
	}
	styledLabel := th.title(padRightVisible(labelTrim, labelCol))
	if key == "0" {
		styledLabel = th.muted(padRightVisible(labelTrim, labelCol))
	}
	if hint == "" {
		m.println("  " + styledKey + " " + styledLabel)
		return
	}
	maxHint := m.uiBoxWidth() - 35
	if maxHint > 12 {
		hint = truncatePlain(hint, maxHint)
	}
	m.println("  " + styledKey + " " + styledLabel + " " + th.muted(hint))
}

func (m *Menu) renderRule() {
	th := m.t()
	m.println("  " + th.border(strings.Repeat("─", m.uiBoxWidth())))
}

func (m *Menu) renderCommandBlock(title string, cmds []string) {
	th := m.t()
	if title != "" {
		m.println("  " + th.muted(title))
	}
	for _, cmd := range cmds {
		m.println("  " + th.border("│") + " " + th.brand(cmd))
	}
}

func (m *Menu) renderTable(headers []string, widths []int, rows [][]string) {
	th := m.t()
	if len(headers) == 0 || len(headers) != len(widths) {
		return
	}
	formatRow := func(cols []string, header bool) string {
		var parts []string
		for i, w := range widths {
			val := ""
			if i < len(cols) {
				val = cols[i]
			}
			clipped := truncateANSI(val, w)
			padded := padRightVisible(clipped, w)
			if header {
				padded = th.muted(padded)
			}
			parts = append(parts, padded)
		}
		return "  " + strings.Join(parts, "  ")
	}
	hdrLine := formatRow(headers, true)
	m.println(hdrLine)
	ruleLen := visibleWidth(hdrLine) - 2
	if ruleLen < m.uiBoxWidth() {
		ruleLen = m.uiBoxWidth()
	}
	if maxR := detectTermCols(m.out) - 4; maxR > 20 && ruleLen > maxR {
		ruleLen = maxR
	}
	m.println("  " + th.border(strings.Repeat("─", ruleLen)))
	for _, r := range rows {
		m.println(formatRow(r, false))
	}
}

func (m *Menu) renderSubmenuHeader(num, title, roleBadge string, ctxLines []string) {
	th := m.t()
	m.clearScreen()
	w := m.uiBoxWidth()
	crumb := th.muted("Raah-Daro  ›  ") + th.accent("["+num+"] ") + th.title(title)
	if roleBadge != "" {
		gap := w - visibleWidth(crumb) - visibleWidth(roleBadge)
		if gap < 2 {
			gap = 2
		}
		m.println()
		m.println("  " + crumb + strings.Repeat(" ", gap) + roleBadge)
	} else {
		m.println()
		m.println("  " + crumb)
	}
	if len(ctxLines) > 0 {
		m.renderBoxCard("Context", "", ctxLines, "", "")
	} else {
		m.renderRule()
	}
	m.println()
}

func (m *Menu) renderActionBanner(title string, subtitle string) {
	th := m.t()
	m.println()
	if subtitle != "" {
		m.println("  " + th.accent("▸ "+title) + "  " + th.muted(subtitle))
	} else {
		m.println("  " + th.accent("▸ "+title))
	}
	m.renderRule()
}

func (m *Menu) ok(msg string) {
	th := m.t()
	m.println("  " + th.ok("✓ ") + th.ok(msg))
}

func (m *Menu) warn(msg string) {
	th := m.t()
	m.println("  " + th.warn("▲ ") + th.warn(msg))
}

func (m *Menu) errMsg(msg string) {
	th := m.t()
	m.println("  " + th.err("✕ ") + th.err(msg))
}

func (m *Menu) info(msg string) {
	th := m.t()
	m.println("  " + th.brand("• ") + msg)
}

func (m *Menu) statusPill(activeLabel string) string {
	th := m.t()
	switch strings.ToLower(strings.TrimSpace(activeLabel)) {
	case "active", "running", "reachable", "enabled", "pass", "ready", "true":
		return th.ok("● " + activeLabel)
	case "activating", "deactivating", "waiting", "warn", "degraded", "reconnecting":
		return th.warn("◐ " + activeLabel)
	case "inactive", "failed", "stopped", "unreachable", "disabled", "fail", "false":
		return th.err("○ " + activeLabel)
	default:
		return th.muted("○ " + activeLabel)
	}
}

func (m *Menu) renderRoleBadge() (string, uiTone) {
	if store.Exists(m.opts.DataDir) {
		if id, err := store.LoadIdentity(m.opts.DataDir); err == nil {
			if id.Role == "primary" {
				return "IRAN · PRIMARY", toneOK
			}
			if id.Role == "secondary" {
				return "KHAREJ · SECONDARY", toneBrand
			}
			return strings.ToUpper(id.Role), toneBrand
		}
	}
	return "UNINITIALIZED", toneWarn
}

func (m *Menu) formatRolePill() string {
	th := m.t()
	lbl, tone := m.renderRoleBadge()
	return th.style(tone, "["+lbl+"]")
}

func formatDurationCompact(sec float64) string {
	if sec < 0 {
		sec = 0
	}
	d := int64(sec)
	if d < 60 {
		return fmt.Sprintf("%ds", d)
	}
	if d < 3600 {
		return fmt.Sprintf("%dm %ds", d/60, d%60)
	}
	if d < 86400 {
		return fmt.Sprintf("%dh %dm", d/3600, (d%3600)/60)
	}
	return fmt.Sprintf("%dd %dh", d/86400, (d%86400)/3600)
}

func formatBytesIEC(b int64) string {
	if b < 0 {
		b = 0
	}
	const unit = 1000
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}
