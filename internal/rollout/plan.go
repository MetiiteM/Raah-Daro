package rollout

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unicode"

	"raah-daro/internal/peer"
	"raah-daro/internal/store"
	"raah-daro/internal/tunnels"
)

const SetupPath = "/etc/raah-daro/rollout.json"

type SlotPlan struct {
	Name    string `json:"name"`
	Profile string `json:"profile"`
	Listen  string `json:"listen"`
	Ready   bool   `json:"ready"`
	Issue   string `json:"issue"`
}

type Plan struct {
	Ready      bool       `json:"ready"`
	Slots      []SlotPlan `json:"slots"`
	Issues     []string   `json:"issues"`
	ConfigJSON string     `json:"config_json"`
	Steps      []string   `json:"steps"`
}

func inspectSlot(dir string, slot *SlotPlan) string {
	path := filepath.Join(dir, slot.Name)
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		slot.Issue = "Create an independent node directory and pair it using rd menu --dir."
		return ""
	}
	for _, file := range []string{"tunnels.yaml", store.NodeFileName, store.KeyFileName, store.CertFileName, peer.PeersFileName} {
		st, e := os.Lstat(filepath.Join(path, file))
		if e != nil || !st.Mode().IsRegular() || st.Size() > 4<<20 {
			slot.Issue = "Check " + file + " and complete enrollment in this slot."
			return ""
		}
	}
	f, err := tunnels.Load(filepath.Join(path, "tunnels.yaml"))
	if err != nil || len(f.Tunnels) != 1 {
		slot.Issue = "Provide exactly one valid profile in tunnels.yaml."
		return ""
	}
	p := f.Tunnels[0]
	if strings.IndexFunc(p.Name, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		slot.Issue = "Use a printable profile name."
		return ""
	}
	slot.Profile = p.Name
	if p.Direction != "direct" || p.CarryUDP || p.Mode == "l3" || p.Enabled != nil && !*p.Enabled || len(p.Mappings) != 1 || p.QuotaGB != 0 {
		slot.Issue = "Use one enabled direct TCP mapping without UDP, L3 or quota."
		return ""
	}
	m := p.Mappings[0]
	a, err := netip.ParseAddrPort(m.Listen)
	if err != nil || !a.Addr().IsLoopback() || a.Port() == 0 || a.Addr().Zone() != "" || m.Proxy != "" && m.Proxy != "off" {
		slot.Issue = "Use a numeric loopback mapping without PROXY protocol."
		return ""
	}
	slot.Listen = a.String()
	id, err := store.LoadIdentity(path)
	if err != nil {
		slot.Issue = "Check the local identity, certificate and key permissions."
		return ""
	}
	// Decode into values so a malformed null peer cannot panic the setup preview.
	var peers []peer.Peer
	data, err := os.ReadFile(filepath.Join(path, peer.PeersFileName))
	if err == nil && json.Unmarshal(data, &peers) == nil {
		matches := 0
		valid := false
		for _, r := range peers {
			if r.NodeID == p.Peer {
				matches++
				fp, e := hex.DecodeString(r.Fingerprint)
				valid = e == nil && len(fp) == 32 && r.Fingerprint[:32] == r.NodeID && r.NodeID != id.NodeID && (r.Status == "paired" || r.Status == "active")
			}
		}
		if valid && matches == 1 {
			slot.Ready = true
			return id.NodeID
		}
	}
	slot.Issue = "Pair the configured peer and check its pin and enrollment status."
	return ""
}

// PlanSetup performs local checks only and never returns keys or peer identifiers.
func PlanSetup(dir string, c Config) (Plan, error) {
	p := Plan{Slots: []SlotPlan{{Name: "blue"}, {Name: "green"}}, Issues: []string{}, Steps: []string{}}
	if dir == "" {
		return p, errors.New("missing rollout data directory")
	}
	first := inspectSlot(dir, &p.Slots[0])
	second := inspectSlot(dir, &p.Slots[1])
	if first != "" && first == second {
		p.Issues = append(p.Issues, "Use different local identities for blue and green.")
	}
	if a, e := netip.ParseAddrPort(c.Listen); e != nil || a.Addr().Zone() != "" || a.Port() == 0 {
		p.Issues = append(p.Issues, "Use a numeric stable listen address and port.")
	}
	if c.DrainSeconds < 1 || c.DrainSeconds > 86400 {
		p.Issues = append(p.Issues, "Drain time must be 1–86400 seconds.")
	}
	if c.Check != "echo" {
		u, e := url.ParseRequestURI(c.Check)
		if len(c.Check) > 2048 || !strings.HasPrefix(c.Check, "/") || strings.HasPrefix(c.Check, "//") || strings.ContainsAny(c.Check, " #\\\r\n\t?") || e != nil || u.IsAbs() || u.Host != "" {
			p.Issues = append(p.Issues, "Use an HTTP readiness path without credentials or query, or echo for a byte echo service.")
		}
	}
	if !p.Slots[0].Ready || !p.Slots[1].Ready {
		p.Steps = append(p.Steps, "Prepare each slot independently and repeat the checks.")
		return p, nil
	}
	if len(p.Issues) == 0 {
		if _, e := prepare(dir, "", c); e != nil || p.Slots[0].Listen == p.Slots[1].Listen {
			p.Issues = append(p.Issues, "Check that both slots use distinct private ports, the same target and a separate stable port.")
		}
	}
	if len(p.Issues) > 0 {
		return p, nil
	}
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return p, err
	}
	p.ConfigJSON = string(raw) + "\n"
	p.Ready = true
	p.Steps = []string{"Verify both application paths independently. Schedule a maintenance window.", "Stop the daemon and any active panel and bot services.", "sudo bash install.sh enable-graceful", "sudo systemctl start raah-daro.service", "sudo rd health", "Verify a real request through the stable listener."}
	return p, nil
}

// SaveSetup publishes a complete file without replacing an existing configuration.
func SaveSetup(dir, path string, c Config) error {
	plan, e := PlanSetup(dir, c)
	if e != nil {
		return e
	}
	if !plan.Ready {
		return errors.New("setup checks failed")
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".rollout-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, e = f.WriteString(plan.ConfigJSON); e != nil {
		return e
	}
	if filepath.Clean(path) == SetupPath && runtime.GOOS == "linux" {
		group, err := user.LookupGroup("raah-daro")
		if err != nil {
			return err
		}
		gid, err := strconv.Atoi(group.Gid)
		if err != nil {
			return err
		}
		if err = f.Chown(0, gid); err != nil {
			return err
		}
		if err = f.Chmod(0640); err != nil {
			return err
		}
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return os.Link(f.Name(), path)
}
