package menu

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"raah-daro/internal/api"
	"raah-daro/internal/tunnels"
)

// HealthReport contains no paths, node IDs, addresses or raw service errors.
type HealthReport struct {
	Ready    bool   `json:"ready"`
	Client   string `json:"client_version"`
	Daemon   string `json:"daemon_version,omitempty"`
	Unit     string `json:"systemd"`
	Socket   string `json:"daemon"`
	Identity string `json:"identity_files"`
	Config   string `json:"profiles_file"`
	Enabled  int    `json:"enabled"`
	Up       int    `json:"up"`
	Hint     string `json:"hint"`
}

// Health checks the local installation without writing stores or contacting a peer.
func (m *Menu) Health(ctx context.Context) HealthReport {
	unit := "unavailable"
	if m.svc.Available() {
		unit = m.svc.IsActive(m.opts.ServiceName)
	}
	req, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	st, err := api.NewClient(m.opts.SocketPath).GetStatus(req)
	if err != nil {
		st = nil
	}
	return installation(m.opts.DataDir, m.opts.Version, unit, st)
}

func installation(dir, version, unit string, st *api.StatusResponse) HealthReport {
	r := HealthReport{Client: version, Unit: unit, Identity: "present", Config: "valid", Socket: "unavailable"}
	for _, name := range []string{"node.json", "key.pem"} {
		file, err := os.Stat(filepath.Join(dir, name))
		if errors.Is(err, os.ErrNotExist) {
			r.Identity = "missing"
			break
		}
		if err != nil || !file.Mode().IsRegular() || file.Size() == 0 {
			r.Identity = "check files"
			break
		}
	}
	cfg, err := tunnels.Load(filepath.Join(dir, "tunnels.yaml"))
	if errors.Is(err, os.ErrNotExist) {
		r.Config = "absent"
	} else if err != nil {
		r.Config = "invalid or unreadable"
	}
	live := map[string]string{}
	if st != nil && st.DaemonRunning {
		r.Socket = "responding"
		r.Daemon = st.Version
		for _, p := range st.Profiles {
			live[p.Name] = p.State
		}
	} else if unit == "inactive" || unit == "failed" {
		r.Socket = "stopped"
	}
	for _, p := range cfg.Tunnels {
		if p.Enabled != nil && !*p.Enabled {
			continue
		}
		r.Enabled++
		if live[p.Name] == "UP" {
			r.Up++
		}
	}
	switch {
	case r.Identity != "present":
		r.Hint = "Check node setup in rd."
	case r.Config == "invalid or unreadable":
		r.Hint = "Check tunnels.yaml in rd doctor."
	case r.Socket == "stopped":
		r.Hint = "Check the daemon service logs."
	case r.Socket != "responding":
		r.Hint = "Check socket path and access."
	case version != "" && st.Version != "" && version != st.Version:
		r.Hint = "Check daemon version in rd doctor."
	case r.Enabled > 0 && r.Up != r.Enabled:
		r.Hint = "Review profiles in Dashboard."
	case r.Enabled == 0 && !st.PeerReachable:
		r.Hint = "Check setup and peer status."
	default:
		r.Ready = true
		r.Hint = "Verify traffic with a client."
	}
	return r
}

func (m *Menu) ShowHealth(r HealthReport) {
	m.renderSectionTitle("H", "Installation health", "")
	line := func(s string) { m.println("  " + dashboardLine(s, max(2, m.width()-2))) }
	line("CLI " + r.Client)
	line("Systemd unit · " + r.Unit)
	line("Daemon · " + r.Socket + " " + r.Daemon)
	line("Identity files · " + r.Identity)
	line("tunnels.yaml · " + r.Config)
	line(fmt.Sprintf("Profiles up · %d/%d enabled", r.Up, r.Enabled))
	if r.Ready {
		m.ok("Local checks passed")
	} else {
		m.warn("Not ready")
	}
	line(r.Hint)
}
