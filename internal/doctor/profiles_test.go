package doctor

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"raah-daro/internal/api"
	"raah-daro/internal/control"
	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/store"
	"raah-daro/internal/tunnels"
)

func TestTunnelHealthEvidence(t *testing.T) {
	now := time.Now().UTC()
	remote := control.Frame{Ports: []control.Port{{Number: 443}}}
	for _, tc := range []struct {
		row    tunnels.Status
		want   Status
		detail string
	}{
		{tunnels.Status{State: "OFF", PeerID: "pending-peer"}, StatusInfo, "disabled"},
		{tunnels.Status{State: "ERROR", PeerID: "pending-peer"}, StatusFail, "PAIRING"},
		{tunnels.Status{State: "ERROR", Reason: "pending_peer"}, StatusFail, "PAIRING"},
		{tunnels.Status{State: "ERROR"}, StatusFail, "did not start"},
		{tunnels.Status{State: "LIMIT_REACHED"}, StatusWarn, "quota"},
		{tunnels.Status{State: "WAITING"}, StatusWarn, "WAITING"},
		{tunnels.Status{State: "ONE_WAY"}, StatusFail, "ONE_WAY"},
		{tunnels.Status{State: "STALLED"}, StatusFail, "STALLED"},
		{tunnels.Status{State: "DEGRADED"}, StatusWarn, "DEGRADED"},
		{tunnels.Status{State: "UP", Observed: now}, StatusWarn, "no confirmed"},
		{tunnels.Status{State: "UP", Paths: 1, Observed: now.Add(-time.Minute), Ports: []int{80}}, StatusWarn, "STALE"},
		{tunnels.Status{State: "UP", Paths: 1, Observed: now, Ports: []int{80}}, StatusPass, "local port"},
		{tunnels.Status{State: "UP", Paths: 1, Observed: now, Mode: "l3"}, StatusPass, "L3"},
		{tunnels.Status{State: "UP", Paths: 1, Observed: now, Peer: &control.View{Frame: remote}}, StatusPass, "remote port"},
		{tunnels.Status{State: "UP", Paths: 1, Observed: now, Peer: &control.View{Frame: remote, Stale: true}}, StatusWarn, "unknown"},
		{tunnels.Status{State: "UP", Paths: 1, Observed: now, Peer: &control.View{}}, StatusWarn, "either node"},
	} {
		c := profileHealth(tc.row, now)
		if c.Status != tc.want || !strings.Contains(c.Summary+c.Suggestion, tc.detail) {
			t.Errorf("%s: %+v", tc.detail, c)
		}
		if (tc.want == StatusFail || tc.want == StatusWarn) && (c.Suggestion == "" || c.SuggestionFA == "") {
			t.Errorf("missing guidance: %+v", c)
		}
	}
}

func TestDoctorProfilesWithStoppedDaemon(t *testing.T) {
	dir := t.TempDir()
	id, e := identity.GenerateIdentity("primary")
	if e != nil {
		t.Fatal(e)
	}
	if e = store.SaveIdentity(dir, id, true); e != nil {
		t.Fatal(e)
	}
	ps, e := peer.NewStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	if e = ps.AddOrUpdatePeer(&peer.Peer{NodeID: "old", Status: "revoked"}); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "tunnels.yaml")
	for _, name := range []string{"pending-peer", "missing", "old"} {
		_, rev, _, err := tunnels.ReadProfiles(path)
		if err != nil {
			t.Fatal(err)
		}
		p := tunnels.Profile{Name: name, Peer: name, Direction: "direct", Endpoint: "127.0.0.1:9898"}
		if err := tunnels.EditProfile(path, rev, "", p, func(tunnels.Profile) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	report := Run(Options{DataDir: dir})
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Fatal("doctor modified config")
	}
	count := 0
	for _, c := range report.Checks {
		if c.Name == "tunnel_health" && c.Status == StatusFail {
			count++
		}
	}
	if report.OverallStatus != StatusFail || count != 3 || report.FailCount < 3 {
		t.Fatalf("unexpected report: %+v", report)
	}
}

func TestDoctorReadsProfileSnapshotOnce(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skipf("unix socket unavailable: %v", err)
	}
	calls := make(chan string, 4)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls <- r.Method + " " + r.URL.Path
		_ = json.NewEncoder(w).Encode(api.StatusResponse{DaemonRunning: true, Version: "v2", Profiles: []tunnels.Status{
			{Name: "edge-192.0.2.42", State: "ERROR", Reason: "pending_peer"},
			{Name: "other", State: "UP", Observed: time.Now(), Paths: 1, Ports: []int{80}},
		}})
	})}
	go srv.Serve(ln)
	defer srv.Close()
	rep := Run(Options{DataDir: dir, SocketPath: sock, ClientVersion: "v1"})
	if len(calls) != 1 || <-calls != "GET /v1/status" {
		t.Fatal("unexpected daemon requests")
	}
	var version, active, pending bool
	for _, c := range rep.Checks {
		switch c.Name {
		case "component_version":
			version = c.Status == StatusWarn
		case "daemon_runtime":
			active = c.Status == StatusPass && strings.Contains(c.Summary, "up=1/2")
		case "tunnel_health":
			if c.Status == StatusFail && strings.Contains(c.Summary, "PAIRING") {
				pending = true
			}
		}
	}
	if !version || !active || !pending {
		t.Fatalf("incorrect status: %+v", rep)
	}
	raw, _ := json.Marshal(ToAPIResponse(MaskReport(rep)))
	if strings.Contains(string(raw), "192.0.2.42") {
		t.Fatal("unmasked address")
	}
}
