package menu

import (
	"bytes"
	"context"
	"net"
	"raah-daro/internal/setuplink"
	"raah-daro/internal/tunnels"
	"strings"
	"testing"
)

func TestForwardOwnership(t *testing.T) {
	for _, tc := range []struct {
		choice      string
		local, peer int
	}{
		{"", 1, 0}, {"2", 0, 1}, {"3", 1, 1},
	} {
		var out bytes.Buffer
		m := New(Options{DataDir: t.TempDir(), In: strings.NewReader("invalid\n127.0.0.1:8181=127.0.0.1:80\n" + tc.choice + "\n"), Out: &out})
		p := tunnels.Profile{Name: "test", Endpoint: "127.0.0.1:30000", Peer: setuplink.PendingPeerSentinel, Direction: "direct", Preset: "balance"}
		if err := m.promptForward(&p); err != nil {
			t.Fatal(err)
		}
		rows, err := m.chooseListeners(&p)
		if err != nil || len(rows) != tc.peer || len(p.Mappings) != tc.local || !strings.Contains(out.String(), "Enter listener=target") {
			t.Fatalf("choice %q: %v %s", tc.choice, err, out.String())
		}
	}
}

func TestForwardReview(t *testing.T) {
	base := t.TempDir()
	if _, err := setuplink.EnsureIdentity(base, "primary"); err != nil {
		t.Fatal(err)
	}
	p := tunnels.Profile{Name: "review", Endpoint: "127.0.0.1:30000", Peer: setuplink.PendingPeerSentinel, Direction: "direct", Preset: "balance"}
	env, err := setuplink.BuildEnvelopeFromProfile(base, "127.0.0.1", p, 3)
	if err != nil {
		t.Fatal(err)
	}
	env.BootstrapPort = 0
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	env.Profile.Mappings = []tunnels.Mapping{{Listen: addr, Target: "127.0.0.1:80"}}
	link, err := setuplink.EncodeBundle(env)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		answer string
		want   int
	}{{"", 0}, {"y", 1}} {
		var out bytes.Buffer
		m := New(Options{DataDir: t.TempDir(), In: strings.NewReader(tc.answer + "\n"), Out: &out})
		profile, _, err := m.importSetupLink(context.Background(), link)
		if err != nil || len(profile.Mappings) != tc.want || !strings.Contains(out.String(), addr) {
			t.Fatalf("answer %q: %v %s", tc.answer, err, out.String())
		}
	}
}
