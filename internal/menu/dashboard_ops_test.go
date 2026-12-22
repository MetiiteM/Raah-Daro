package menu

import (
	"bytes"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"raah-daro/internal/api"
	"raah-daro/internal/tunnels"
)

func TestLastIncidentBoundaries(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	point := func(s string, n int) historyPoint {
		return historyPoint{At: now.Add(time.Duration(n) * time.Second), State: s}
	}
	up, down := point("UP", 0), point("DOWN", 10)
	if s := lastIncident([]historyPoint{up, down, point("UP", 32)}); s != "12:00:10 · 22s" {
		t.Fatal(s)
	}
	for _, v := range []historyPoint{point("OFF", 10), point("LIMIT_REACHED", 10), point("DOWN", 120)} {
		if s := lastIncident([]historyPoint{up, v}); s != "" {
			t.Fatal(s)
		}
	}
	for _, v := range []historyPoint{point("OFF", 15), point("LIMIT_REACHED", 15), point("UP", 120)} {
		if s := lastIncident([]historyPoint{up, down, v, point("UP", 130)}); !strings.HasSuffix(s, "end unknown") {
			t.Fatal(s)
		}
	}
}

func TestDashboardNarrowAndDisconnected(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	m := New(Options{DataDir: t.TempDir(), Out: &out})
	name := strings.Repeat("wide", 30)
	rows := []historyRow{{name: name, rx: 1234, points: []historyPoint{{State: "UP"}}}}
	m.dashboardPage(36, 0, nil, rows, nil)
	if strings.Contains(out.String(), "UP") || !strings.Contains(out.String(), "UNKNOWN") {
		t.Fatal(out.String())
	}
	out.Reset()
	status := &api.StatusResponse{Profiles: []tunnels.Status{{Name: name, State: "UP", RTT: 40, Loss: 1.2}}}
	m.dashboardPage(36, 0, status, rows, nil)
	for _, v := range []string{"UP", "40 ms", "1.2%", "1.21 KiB", "Telegram not configured"} {
		if !strings.Contains(out.String(), v) {
			t.Fatal(out.String())
		}
	}
	for _, s := range strings.Split(out.String(), "\n") {
		if utf8.RuneCountInString(s) > 36 {
			t.Fatal(s)
		}
	}
	if strings.Contains(dashboardLine("bad\x1b[H", 40), "\x1b") {
		t.Fatal("escape")
	}
}
