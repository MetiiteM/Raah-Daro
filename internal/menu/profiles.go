package menu

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"raah-daro/internal/backup"
	"raah-daro/internal/managed"
	"raah-daro/internal/tunnels"
	"strconv"
	"time"
)

func (m *Menu) bundlePassword() (string, error) {
	if v := os.Getenv(backup.EnvBackupPassphrase); v != "" {
		return v, nil
	}
	return m.secretLine("Archive passphrase")
}
func (m *Menu) secretLine(label string) (string, error) {
	if f, e := os.Stdin.Stat(); m.opts.In == os.Stdin && e == nil && f.Mode()&os.ModeCharDevice != 0 {
		set := func(mode string) error { c := exec.Command("stty", mode); c.Stdin = os.Stdin; return c.Run() }
		if set("-echo") != nil {
			m.errMsg("Use " + backup.EnvBackupPassphrase + " for encrypted archives")
			return "", fmt.Errorf("terminal echo unavailable")
		}
		defer set("echo")
		defer m.println()
	}
	return m.promptLine(label, "")
}
func (m *Menu) profiles(ctx context.Context) bool {
	m.renderActionBanner("Tunnel profiles", "independent settings")
	k, e := m.promptLine("list / add / toggle / test / logs / update / rollback / back", "list")
	if e != nil {
		return true
	}
	if k == "back" {
		return false
	}
	if k == "logs" || k == "update" || k == "rollback" {
		bin, err := os.Executable()
		if err != nil {
			m.errMsg(err.Error())
			return false
		}
		args := []string{"update", "rollback", "--target-bin", bin, "--yes"}
		if k == "logs" {
			bin = "journalctl"
			args = []string{"--no-pager", "-n", "40", "-f", "-u", m.opts.ServiceName}
		} else {
			if k == "update" {
				file, e := m.promptLine("Candidate binary (with signed manifest)", "")
				if e != nil || file == "" {
					return false
				}
				key, e := m.promptLine("Trusted release public key path", "")
				if e != nil || key == "" {
					return false
				}
				args = []string{"update", "apply", "--bin", file, "--pub", key, "--dir", m.opts.DataDir, "--target-bin", bin, "--yes"}
			}
			ok, e := m.promptConfirm(k+" "+bin+"?", false)
			if e != nil || !ok {
				return false
			}
		}
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Stdout = m.opts.Out
		cmd.Stderr = m.opts.Out
		if err := cmd.Run(); err != nil {
			m.errMsg(err.Error())
		}
		return false
	}
	c := m.client()
	v, e := c.Manage(ctx, managed.Request{Action: "list"})
	if e != nil {
		m.errMsg(e.Error())
		return false
	}
	for i, p := range v.Profiles {
		m.printf("%d · %q · %s · %q · enabled=%v\n", i+1, p.Name, p.Direction, p.Endpoint, p.Enabled == nil || *p.Enabled)
	}
	for _, s := range v.Status {
		m.printf("%q %s %.1f ms ↑%.2f ↓%.2f Mbps\n", s.Name, s.State, s.RTT, s.Up, s.Down)
	}
	choose := func(n int) int {
		a, _ := m.promptLine("Number (0 cancels)", "0")
		i, err := strconv.Atoi(a)
		if err != nil || i < 1 || i > n {
			return -1
		}
		return i - 1
	}
	r := managed.Request{Action: "save", Revision: v.Revision}
	switch k {
	case "test":
		for i, id := range v.Nodes {
			m.printf("%d · %q\n", i+1, id)
		}
		i := choose(len(v.Nodes))
		if i < 0 {
			return false
		}
		node := v.Nodes[i]
		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		q := managed.Request{Action: "test", Node: node}
		for {
			res, e := c.Manage(ctx, q)
			q = managed.Request{Action: "job"}
			if e != nil {
				m.errMsg(e.Error())
				return false
			}
			j := res.Job
			if j == nil || j.Node != node {
				m.errMsg("Job unavailable")
				return false
			}
			m.printf("%s %d%%\n", j.Phase, j.Percent)
			if j.Error != "" {
				m.errMsg(j.Error)
				return false
			}
			if j.Done {
				for _, s := range j.Rows {
					m.printf("%s %s ↑%.2f ↓%.2f Mbps passed=%v\n", s.Direction, s.Protocol, s.Up, s.Down, s.Passed)
				}
				m.println("Best:", j.Best)
				return false
			}
			select {
			case <-ctx.Done():
				return false
			case <-time.After(time.Second):
			}
		}
	case "toggle":
		i := choose(len(v.Profiles))
		if i < 0 {
			return false
		}
		p := v.Profiles[i]
		r.Original = p.Name
		enabled := p.Enabled != nil && !*p.Enabled
		p.Enabled = &enabled
		r.Profile = p
	case "add":
		for i, id := range v.Peers {
			m.printf("%d · %q\n", i+1, id)
		}
		i := choose(len(v.Peers))
		if i < 0 {
			return false
		}
		p := &r.Profile
		p.Peer = v.Peers[i]
		p.Enabled = new(bool)
		p.Name, _ = m.promptLine("Name", "")
		p.Direction, _ = m.promptLine("direct / reverse", "direct")
		p.Endpoint, _ = m.promptLine("Protocol://host:port", "")
		p.Preset, _ = m.promptLine("balance / turbo / aggressive / throughput", "balance")
		for {
			l, _ := m.promptLine("Listen IP:port (blank finishes)", "")
			if l == "" {
				break
			}
			target, _ := m.promptLine("Target host:port", "")
			p.Mappings = append(p.Mappings, tunnels.Mapping{Listen: l, Target: target})
		}
		p.CarryUDP, _ = m.promptConfirm("Carry UDP?", false)
	default:
		return false
	}
	ok, _ := m.promptConfirm(fmt.Sprintf("Save %q enabled=%v?", r.Profile.Name, *r.Profile.Enabled), false)
	if ok {
		if _, e = c.Manage(ctx, r); e != nil {
			m.errMsg(e.Error())
		} else {
			m.ok("Saved")
		}
	}
	return false
}
