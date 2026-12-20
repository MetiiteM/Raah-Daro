package linktest

import (
	"strings"
	"testing"
	"time"
)

func TestDepthAndDirectionScopePresets(t *testing.T) {
	if d, p, s := NormalizeDepth("quick"); d != "quick" || p != 3 || s != 0 {
		t.Fatalf("quick preset mismatch: %s %d %s", d, p, s)
	}
	if d, p, s := NormalizeDepth("standard"); d != "standard" || p != 6 || s != 3*time.Second {
		t.Fatalf("standard preset mismatch: %s %d %s", d, p, s)
	}
	if d, p, s := NormalizeDepth("deep"); d != "deep" || p != 10 || s != 6*time.Second {
		t.Fatalf("deep preset mismatch: %s %d %s", d, p, s)
	}
	if NormalizeDirectionScope("reverse") != "reverse" || NormalizeDirectionScope("direct") != "direct" || NormalizeDirectionScope("") != "both" {
		t.Fatal("direction scope normalization failed")
	}
}

func TestRendererShowsIPsDepthLegendAndNoteColumn(t *testing.T) {
	out := FormatCoordinatorFrame(CoordSnapshot{
		Host:           "203.0.113.10",
		PeerAddr:       "198.51.100.20",
		Depth:          "deep",
		DirectionScope: "both",
		Phase:          "reverse",
		Percent:        50,
		ElapsedSec:     42,
		PeerConnected:  true,
		ReverseRows: []CoordRow{
			{Direction: "reverse", Protocol: "asymmetric-quic", Status: "SKIPPED", Score: 0, Detail: "needs CAP_NET_RAW (enable in Manage -> System)"},
			{Direction: "reverse", Protocol: "quic", Status: "DOWN", Score: 0, Detail: "handshake timeout"},
		},
	}, true)
	for _, want := range []string{
		"203.0.113.10 <-> 198.51.100.20",
		"Depth: deep",
		"Elapsed: 42s",
		"UP = Dialer->Listener, DOWN = Listener->Dialer",
		"NOTE / REASON",
		"needs CAP_NET_RAW",
		"handshake timeout",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("rendered frame missing %q:\n%s", want, out)
		}
	}
}
