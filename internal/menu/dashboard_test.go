package menu

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"

	"raah-daro/internal/api"
	"raah-daro/internal/setuplink"
	"raah-daro/internal/tunnels"
)

func TestDashboardProfileSummary(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	m := New(Options{Out: &out})
	off := false
	profiles := []tunnels.Profile{
		{Name: "alpha", Direction: "direct", Endpoint: "localhost:1234"},
		{Name: "beta", Peer: setuplink.PendingPeerSentinel},
		{Name: "gamma", Enabled: &off},
		{Name: "delta"},
	}
	live := &api.StatusResponse{Profiles: []tunnels.Status{{Name: "alpha", State: "UP", RTT: 83.1}}}
	for _, width := range []int{40, 80, 104} {
		out.Reset()
		m.profileSummary(width, profiles, live)
		got := out.String()
		for _, want := range []string{"PROFILE", "UP", "UNPAIRED", "OFF", "+1 more"} {
			if !strings.Contains(got, want) {
				t.Fatalf("missing %s in %q", want, got)
			}
		}
		if strings.Contains(got, "\x1b") || strings.Contains(got, "83ms") != (width >= 72) {
			t.Fatal(got)
		}
		for _, line := range strings.Split(got, "\n") {
			if utf8.RuneCountInString(line) > width {
				t.Fatalf("overflow at %d: %q", width, line)
			}
		}
	}
	out.Reset()
	m.profileSummary(80, profiles, nil)
	if !strings.Contains(out.String(), "UNKNOWN") || strings.Contains(out.String(), "UP") {
		t.Fatal(out.String())
	}
}

func TestEmptyDashboardShortcuts(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	m := New(Options{Out: &out})
	m.profileSummary(40, nil, nil)
	if !strings.Contains(out.String(), "[1] Create link   [2] Import link") {
		t.Fatal(out.String())
	}
	for _, line := range strings.Split(out.String(), "\n") {
		if utf8.RuneCountInString(line) > 40 {
			t.Fatal(line)
		}
	}
}
