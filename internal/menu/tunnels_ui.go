package menu

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
	"raah-daro/internal/managed"
	"raah-daro/internal/panel"
	"raah-daro/internal/setuplink"
	"raah-daro/internal/store"
	"raah-daro/internal/transport"
	"raah-daro/internal/tunnels"
)

// menuTunnelsManager renders the clean BackPack-grade interactive Tunnels Manager.
func (m *Menu) menuTunnelsManager(ctx context.Context) bool {
	th := m.t()
	for {
		if ctx.Err() != nil {
			return false
		}
		m.clearScreen()
		m.renderSubmenuHeader("1", "Tunnels", m.formatRolePill(), []string{
			"Single source of truth: tunnels.yaml · Select a tunnel or add/import one",
		})

		rows, statusMap, rev, offline, err := m.loadTunnelsView(ctx)
		if err != nil {
			m.errMsg("Failed to load tunnels: " + err.Error())
			m.pause()
			return false
		}

		m.println()
		if len(rows) == 0 {
			m.info("No tunnels configured yet. Press [a] to add a new tunnel or [i] to import an rd:// link.")
		} else {
			m.printf("  %s\n", th.title(fmt.Sprintf("%-4s %-16s %-9s %-14s %-10s %-18s %-8s %s",
				"#", "NAME", "DIR", "TRANSPORT", "STATE", "PEER", "RTT", "QUOTA")))
			m.printf("  %s\n", th.muted(strings.Repeat("─", 88)))
			for idx, p := range rows {
				ep, _ := transport.ParseEndpoint(p.Endpoint)
				st := "OFF"
				peerCol := orDash(p.Peer)
				rttCol := "—"
				quotaCol := "unlimited"
				if p.QuotaGB > 0 {
					quotaCol = fmt.Sprintf("%.1fG", p.QuotaGB)
				}
				if p.Enabled == nil || *p.Enabled {
					st = "WAITING"
				}
				if s, ok := statusMap[p.Name]; ok {
					if s.State != "" {
						st = s.State
					}
					if s.PeerIP != "" {
						peerCol = s.PeerIP
					}
					if s.RTT > 0 {
						rttCol = fmt.Sprintf("%.1fms", s.RTT)
					}
					if s.QuotaGB > 0 {
						usedGB := float64(s.UsedBytes) / 1e9
						quotaCol = fmt.Sprintf("%.2f/%.1fG", usedGB, s.QuotaGB)
					}
				}
				if len(peerCol) > 18 {
					peerCol = peerCol[:15] + "..."
				}
				name := p.Name
				if len(name) > 16 {
					name = name[:13] + "..."
				}
				m.printf("  %-4s %-16s %-9s %-14s %-10s %-18s %-8s %s\n",
					fmt.Sprintf("[%d]", idx+1), name, p.Direction, ep.Carrier, st, peerCol, rttCol, quotaCol)
			}
		}

		m.println()
		m.println("  " + th.muted("[1..N] Manage Tunnel   [a] Add New Tunnel   [i] Import rd:// Link   [0] Back"))
		m.println()
		sel, err := m.promptLine("Select", "0")
		if err != nil {
			return m.handleErr(err)
		}
		sel = strings.ToLower(strings.TrimSpace(sel))
		switch sel {
		case "0", "b", "q", "":
			return false
		case "a":
			role := ""
			if id, iErr := store.LoadIdentity(m.opts.DataDir); iErr == nil && id != nil {
				role = strings.ToLower(strings.TrimSpace(id.Role))
			}
			switch role {
			case "secondary":
				if m.runSetupKharej(ctx) {
					return true
				}
			case "primary":
				if m.runSetupIran(ctx, "", "", 0) {
					return true
				}
			default:
				which, wErr := m.promptChoice("This node is not initialized yet — which server is this?", []MenuChoice{
					{Key: "iran", Label: "Iran (primary node)", IsDefault: true},
					{Key: "kharej", Label: "Kharej (secondary node)"},
				}, "iran")
				if wErr != nil {
					return m.handleErr(wErr)
				}
				if which == "kharej" {
					if m.runSetupKharej(ctx) {
						return true
					}
				} else if m.runSetupIran(ctx, "", "", 0) {
					return true
				}
			}
		case "i":
			link, lErr := m.promptLine("Paste rd:// setup link", "")
			if lErr != nil {
				return m.handleErr(lErr)
			}
			if strings.TrimSpace(link) != "" {
				role := "secondary"
				if p, _, aErr := setuplink.ApplyBundle(ctx, m.opts.DataDir, m.opts.SocketPath, link, role); aErr != nil {
					m.errMsg("Import failed: " + aErr.Error())
				} else {
					m.ok(fmt.Sprintf("Imported tunnel %q (%s -> %s).", p.Name, p.Direction, p.Endpoint))
				}
				m.pause()
			}
		default:
			n, nErr := strconv.Atoi(sel)
			if nErr != nil || n < 1 || n > len(rows) {
				m.warn("Invalid selection.")
				continue
			}
			if m.menuSingleTunnel(ctx, rows[n-1], rev, offline) {
				return true
			}
		}
	}
}

func (m *Menu) menuSingleTunnel(ctx context.Context, p tunnels.Profile, rev string, offline bool) bool {
	th := m.t()
	for {
		m.clearScreen()
		enabled := p.Enabled == nil || *p.Enabled
		stateLabel := "enabled"
		if !enabled {
			stateLabel = "disabled"
		}
		m.renderSubmenuHeader("T", "Tunnel: "+p.Name, stateLabel, []string{
			fmt.Sprintf("Direction: %s · Endpoint: %s · Peer: %s", p.Direction, p.Endpoint, orDash(p.Peer)),
		})
		m.println()
		m.renderMenuItem("1", "Show rd:// Link & QR", "export unified v2 link for Kharej")
		toggleText := "Stop / Disable"
		if !enabled {
			toggleText = "Start / Enable"
		}
		m.renderMenuItem("2", toggleText+" (or Restart)", "toggle enabled state & reload daemon")
		m.renderMenuItem("3", "Edit Quick Settings", "quota GB · TCP MSS clamp · preset")
		m.renderMenuItem("4", "Live Logs", "tail systemd journal for raah-daro")
		m.renderMenuItem("5", "Delete Tunnel", "requires confirmation")
		m.renderMenuItem("0", "Back", "")
		m.println()
		c, err := m.promptLine("Select [0-5]", "0")
		if err != nil {
			return m.handleErr(err)
		}
		switch strings.TrimSpace(c) {
		case "0", "b", "q", "":
			return false
		case "1":
			host := detectPublicHintIP()
			env, eErr := setuplink.BuildEnvelopeFromProfile(m.opts.DataDir, host, p, 3)
			if eErr != nil {
				m.errMsg(eErr.Error())
			} else if port, sErr := setuplink.EnsureDaemonBootstrap(ctx, m.opts.DataDir, m.opts.SocketPath); sErr == nil && port > 0 {
				env.BootstrapPort = port
			}
			if link, lErr := setuplink.EncodeBundle(env); lErr != nil {
				m.errMsg(lErr.Error())
			} else {
				m.println()
				m.println("  " + th.accent(link))
				m.printf("\n  %s\n\n", th.brand(fmt.Sprintf("sudo rd addtunnel '%s'", link)))
				if qr, qerr := panel.RenderQRTerminalUTF8(link, !m.opts.NoColor); qerr == nil && qr != "" {
					m.println(qr)
				}
			}
			m.pause()
		case "2":
			next := !enabled
			p.Enabled = &next
			if err := m.persistSingleTunnel(ctx, p.Name, p, rev, offline); err != nil {
				m.errMsg(err.Error())
			} else {
				if m.svc != nil && m.svc.Available() {
					_ = m.svc.Control("restart", m.opts.ServiceName)
				}
				m.ok(fmt.Sprintf("Tunnel %q updated (enabled=%v).", p.Name, next))
				enabled = next
			}
			m.pause()
		case "3":
			if qStr, e := m.promptLine("Quota GB (0 = unlimited)", fmt.Sprintf("%.1f", p.QuotaGB)); e == nil {
				if qv, pe := strconv.ParseFloat(strings.TrimSpace(qStr), 64); pe == nil && qv >= 0 {
					p.QuotaGB = qv
				}
			}
			if mStr, e := m.promptLine("TCP MSS clamp (0 = auto)", strconv.Itoa(p.MSS)); e == nil {
				if mv, pe := strconv.Atoi(strings.TrimSpace(mStr)); pe == nil && (mv == 0 || (mv >= 536 && mv <= 65495)) {
					p.MSS = mv
				}
			}
			if err := m.persistSingleTunnel(ctx, p.Name, p, rev, offline); err != nil {
				m.errMsg(err.Error())
			} else {
				m.ok("Saved tunnel settings.")
			}
			m.pause()
		case "4":
			cmd := exec.CommandContext(ctx, "journalctl", "--no-pager", "-n", "40", "-u", m.opts.ServiceName)
			cmd.Stdout = m.opts.Out
			cmd.Stderr = m.opts.Out
			if err := cmd.Run(); err != nil {
				m.errMsg(err.Error())
			}
			m.pause()
		case "5":
			ok, _ := m.promptConfirm("Delete tunnel "+p.Name+"?", false)
			if ok {
				if err := m.deleteSingleTunnel(ctx, p.Name, rev, offline); err != nil {
					m.errMsg(err.Error())
					m.pause()
				} else {
					m.ok("Deleted tunnel " + p.Name)
					m.pause()
					return false
				}
			}
		}
	}
}

func (m *Menu) loadTunnelsView(ctx context.Context) ([]tunnels.Profile, map[string]tunnels.Status, string, bool, error) {
	stMap := make(map[string]tunnels.Status)
	_, err := os.Stat(m.opts.SocketPath)
	offline := errors.Is(err, os.ErrNotExist)
	if !offline {
		if v, lErr := m.client().Manage(ctx, managed.Request{Action: "list"}); lErr == nil {
			for _, s := range v.Status {
				stMap[s.Name] = s
			}
			return v.Profiles, stMap, v.Revision, false, nil
		}
	}
	f, rev, _, rErr := tunnels.ReadProfiles(filepath.Join(m.opts.DataDir, "tunnels.yaml"))
	if rErr != nil {
		return nil, stMap, "", true, rErr
	}
	return f.Tunnels, stMap, rev, true, nil
}

func (m *Menu) persistSingleTunnel(ctx context.Context, original string, p tunnels.Profile, rev string, offline bool) error {
	if !offline {
		if _, err := m.client().Manage(ctx, managed.Request{Action: "save", Revision: rev, Original: original, Profile: p}); err == nil {
			return nil
		}
	}
	tPath := filepath.Join(m.opts.DataDir, "tunnels.yaml")
	_, curRev, _, err := tunnels.ReadProfiles(tPath)
	if err != nil {
		return err
	}
	return tunnels.EditProfile(tPath, curRev, original, p, func(tunnels.Profile) error { return nil })
}

func (m *Menu) deleteSingleTunnel(ctx context.Context, name, rev string, offline bool) error {
	if !offline {
		if _, err := m.client().Manage(ctx, managed.Request{Action: "delete", Revision: rev, Original: name}); err == nil {
			return nil
		}
	}
	tPath := filepath.Join(m.opts.DataDir, "tunnels.yaml")
	f, curRev, _, err := tunnels.ReadProfiles(tPath)
	if err != nil {
		return err
	}
	kept := make([]tunnels.Profile, 0, len(f.Tunnels))
	for _, p := range f.Tunnels {
		if p.Name != name {
			kept = append(kept, p)
		}
	}
	if len(kept) == len(f.Tunnels) {
		return errors.New("tunnel not found")
	}
	_ = curRev
	f.Tunnels = kept
	return os.WriteFile(tPath, mustMarshalProfiles(f), 0600)
}

func mustMarshalProfiles(f tunnels.File) []byte {
	b, _ := yaml.Marshal(f)
	return b
}
