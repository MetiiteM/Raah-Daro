package menu

import (
	"context"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
	"raah-daro/internal/setuplink"
	"raah-daro/internal/tunnels"
)

func (m *Menu) promptForward(p *tunnels.Profile) error {
	m.info("Listener = target on the opposite server. Enter to skip.")
	m.info("Example  127.0.0.1:8080=127.0.0.1:80")
	for {
		raw, err := m.promptLine("Optional forward", "")
		if err != nil || raw == "" {
			return err
		}
		listen, target, ok := strings.Cut(raw, "=")
		if !ok || strings.TrimSpace(listen) == "" || strings.TrimSpace(target) == "" {
			m.warn("Enter listener=target with a port on both sides.")
			continue
		}
		p.Mappings = []tunnels.Mapping{{Listen: strings.TrimSpace(listen), Target: strings.TrimSpace(target)}}
		return nil
	}
}

func (m *Menu) previewForwards(rows []tunnels.Mapping) {
	m.println("  Listener -> target on opposite server")
	for _, row := range rows {
		m.printf("  %q -> %q\n", row.Listen, row.Target)
	}
}

// The tunnel dial direction is independent of where clients connect.
func (m *Menu) chooseListeners(p *tunnels.Profile) ([]tunnels.Mapping, error) {
	if len(p.Mappings) == 0 {
		return nil, nil
	}
	m.previewForwards(p.Mappings)
	side, err := m.promptChoice("Where will users connect?", []MenuChoice{
		{Key: "local", Label: "Iran only (this server)"},
		{Key: "peer", Label: "Kharej only (include in setup link)"},
		{Key: "both", Label: "Both servers (same listener on each)"},
	}, "local")
	if err != nil {
		return nil, err
	}
	switch side {
	case "local":
		return nil, nil
	case "both":
		return p.Mappings, nil
	case "peer":
		// Validate before removing the rule from the locally saved profile.
		data, err := yaml.Marshal(tunnels.File{Version: 1, Tunnels: []tunnels.Profile{*p}})
		if err != nil {
			return nil, err
		}
		if _, err = tunnels.Parse(data); err != nil {
			return nil, err
		}
		rows := p.Mappings
		p.Mappings = nil
		return rows, nil
	default:
		return nil, fmt.Errorf("choose Iran, Kharej or both")
	}
}

func (m *Menu) importSetupLink(ctx context.Context, link string) (tunnels.Profile, setuplink.Envelope, error) {
	env, err := setuplink.DecodeBundle(link)
	if err != nil {
		return tunnels.Profile{}, env, err
	}
	if env.Version == 1 {
		return setuplink.ApplyBundle(ctx, m.opts.DataDir, m.opts.SocketPath, link, "secondary")
	}
	accept := false
	if len(env.Profile.Mappings) > 0 {
		m.previewForwards(env.Profile.Mappings)
		accept, err = m.promptConfirm("Open these listeners on this server?", false)
		if err != nil {
			return tunnels.Profile{}, env, err
		}
		if !accept {
			m.info("Importing without local listeners.")
		}
	}
	return setuplink.ApplyBundleWithMappings(ctx, m.opts.DataDir, m.opts.SocketPath, link, "secondary", accept)
}
