package menu

import (
	"errors"
	"fmt"
	"math/bits"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"raah-daro/internal/tunnels"
)

type historyPoint tunnels.UsageSample

type historyRow struct {
	name          string
	points        []historyPoint
	rx, tx        uint64
	gaps, changes int
}

func (p historyPoint) gapAfter(prev historyPoint) bool {
	return p.Break || !p.At.After(prev.At) || p.At.Sub(prev.At) > 90*time.Second
}

func validHistoryLabel(s string) bool {
	return s != "" && strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

func readHistory(dir string) ([]historyRow, error) {
	invalid := errors.New("invalid or unsupported usage history")
	file, err := tunnels.ReadUsageHistory(dir)
	if err != nil {
		return nil, err
	}
	var rows []historyRow
	for name, points := range file.Profiles {
		if len(points) == 0 {
			continue
		}
		if !validHistoryLabel(name) {
			return nil, invalid
		}
		row := historyRow{name: name, points: make([]historyPoint, len(points))}
		for i, sample := range points {
			p := historyPoint(sample)
			row.points[i] = p
			if p.At.IsZero() || !validHistoryLabel(p.State) {
				return nil, invalid
			}
			rx, c1 := bits.Add64(row.rx, p.RX, 0)
			tx, c2 := bits.Add64(row.tx, p.TX, 0)
			if c1+c2 != 0 {
				return nil, invalid
			}
			row.rx, row.tx = rx, tx
			if i == 0 {
				continue
			}
			if p.gapAfter(row.points[i-1]) {
				row.gaps++
			} else if p.State != points[i-1].State {
				row.changes++
			}
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].name < rows[j].name })
	return rows, nil
}

func historyBytes(n uint64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	v := float64(n)
	for _, unit := range []string{"KiB", "MiB", "GiB", "TiB", "PiB", "EiB"} {
		v /= 1024
		if v < 1024 {
			return fmt.Sprintf("%.2f %s", v, unit)
		}
	}
	return fmt.Sprintf("%d B", n)
}

func (m *Menu) manageHistory() bool {
	const stamp = "2006-01-02 15:04:05"
	for {
		m.clearScreen()
		m.renderSectionTitle("8", "Usage history", "UTC · Recorded samples only · Gaps have unknown activity")
		rows, err := readHistory(m.opts.DataDir)
		if errors.Is(err, os.ErrNotExist) || err == nil && len(rows) == 0 {
			m.info("No samples yet. Check again after the daemon records traffic.")
		} else if err != nil {
			m.warn("Cannot read usage-history.json. Check its format and permissions.")
		}
		for i, r := range rows {
			last := r.points[len(r.points)-1]
			m.printf("  [%d] %s · %s · %s UTC\n", i+1, r.name, last.State, last.At.UTC().Format(stamp))
			m.printf("      RX %s · TX %s · %d changes · %d gaps\n", historyBytes(r.rx), historyBytes(r.tx), r.changes, r.gaps)
		}
		choice, err := m.promptLine("Profile number · [r] Refresh · Enter to go back", "")
		if err != nil {
			return m.handleErr(err)
		}
		if choice == "" || choice == "0" || choice == "q" {
			return false
		}
		n, err := strconv.Atoi(choice)
		if err != nil || n < 1 || n > len(rows) {
			continue
		}
		row := rows[n-1]
		for end := len(row.points); end > 0; {
			m.clearScreen()
			m.renderSectionTitle("8", row.name, "Newest first · UTC · Bytes per recorded interval")
			m.printf("  Recorded total · RX %d B · TX %d B\n", row.rx, row.tx)
			start := max(0, end-8)
			for i := end - 1; i >= start; i-- {
				p := row.points[i]
				status := p.State
				if i > 0 {
					prev := row.points[i-1]
					if p.gapAfter(prev) {
						status = m.p().amber("GAP · unknown") + " | " + p.State
					} else if p.State != prev.State {
						status = prev.State + " → " + p.State
					}
				}
				m.printf("  %s · %s\n", p.At.UTC().Format(stamp), status)
				m.printf("      RX %s · TX %s\n", historyBytes(p.RX), historyBytes(p.TX))
				if p.RTT > 0 {
					m.printf("      RTT %.1f ms\n", p.RTT)
				}
				if p.RTT > 0 || p.Loss > 0 {
					m.printf("      Loss %.1f%%\n", p.Loss)
				}
			}
			prompt := "Enter to go back"
			if start > 0 {
				prompt = "[o] Older · " + prompt
			}
			more, err := m.promptLine(prompt, "")
			if err != nil {
				return m.handleErr(err)
			}
			if more != "o" {
				break
			}
			end = start
		}
	}
}
