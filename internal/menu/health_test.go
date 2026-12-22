package menu

import (
	"os"
	"path/filepath"
	"testing"

	"raah-daro/internal/api"
	"raah-daro/internal/tunnels"
)

func TestInstallationReadiness(t *testing.T) {
	dir := t.TempDir()
	if report := installation(dir, "v1", "unavailable", nil); report.Ready || report.Socket != "unavailable" || report.Identity != "missing" {
		t.Fatal(report)
	}
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("node.json", "{}")
	write("key.pem", "fixture")
	if report := installation(dir, "v1", "inactive", nil); report.Ready || report.Socket != "stopped" {
		t.Fatal(report)
	}
	st := &api.StatusResponse{DaemonRunning: true, Version: "v1"}
	if installation(dir, "v1", "active", st).Ready {
		t.Fatal("empty daemon marked healthy")
	}
	st.PeerReachable = true
	if !installation(dir, "v1", "active", st).Ready {
		t.Fatal("legacy peer not recognized")
	}
	write("tunnels.yaml", "broken")
	if installation(dir, "v1", "active", st).Ready {
		t.Fatal("invalid config accepted")
	}
	write("tunnels.yaml", "tunnels:\n  - name: local\n    peer_id: paired\n    direction: direct\n    endpoint: tcp-tls://127.0.0.1:4567\n")
	if installation(dir, "v1", "active", st).Ready {
		t.Fatal("missing profile marked healthy")
	}
	st.Profiles = []tunnels.Status{{Name: "local", State: "UP"}}
	if report := installation(dir, "v1", "active", st); !report.Ready || report.Up != 1 || report.Enabled != 1 {
		t.Fatal(report)
	}
	if installation(dir, "v2", "active", st).Ready {
		t.Fatal("version skew missed")
	}
	st.Profiles[0].State = "DOWN"
	if installation(dir, "v1", "active", st).Ready {
		t.Fatal("down profile marked healthy")
	}
}
