package menu

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"raah-daro/internal/peer"
	"raah-daro/internal/store"
	"raah-daro/internal/tunnels"
)

// MigrateLegacyDaemonEnv converts an existing legacy daemon.env into a clean tunnels.yaml
// profile without mutating or deleting daemon.env. Returns (profile, true, nil) when migrated,
// or (zero, false, nil) when no migration is needed (tunnels.yaml already exists or daemon.env is empty).
func MigrateLegacyDaemonEnv(dataDir, envPath string) (tunnels.Profile, bool, error) {
	tunnelsPath := filepath.Join(dataDir, "tunnels.yaml")
	if _, err := os.Stat(tunnelsPath); err == nil {
		return tunnels.Profile{}, false, nil
	}
	envMap, err := ParseEnvFile(envPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return tunnels.Profile{}, false, nil
		}
		return tunnels.Profile{}, false, err
	}
	rawArgs := strings.TrimSpace(envMap["RAAH_DARO_ARGS"])
	if rawArgs == "" {
		return tunnels.Profile{}, false, nil
	}
	da := ParseDaemonArgs(rawArgs)

	role := "primary"
	if id, iErr := store.LoadIdentity(dataDir); iErr == nil && id != nil && id.Role != "" {
		role = id.Role
	}
	peerID := "pending-peer"
	if ps, pErr := peer.NewStore(dataDir); pErr == nil {
		if peers := ps.ListPeers(); len(peers) > 0 && peers[0].NodeID != "" {
			peerID = peers[0].NodeID
		}
	}

	var direction, endpoint string
	switch {
	case len(da.Connect) > 0:
		endpoint = da.Connect[0]
		if role == "secondary" {
			direction = "reverse"
		} else {
			direction = "direct"
		}
	case da.Listen != "":
		endpoint = da.Listen
		if role == "primary" {
			direction = "reverse"
		} else {
			direction = "direct"
		}
	case da.ListenWSS != "":
		ep := da.ListenWSS
		if !strings.Contains(ep, "://") {
			ep = "wss://" + ep
		}
		endpoint = ep
		if role == "primary" {
			direction = "reverse"
		} else {
			direction = "direct"
		}
	case da.ListenQUIC != "":
		ep := da.ListenQUIC
		if !strings.Contains(ep, "://") {
			ep = "quic://" + ep
		}
		endpoint = ep
		if role == "primary" {
			direction = "reverse"
		} else {
			direction = "direct"
		}
	default:
		return tunnels.Profile{}, false, nil
	}

	on := true
	p := tunnels.Profile{
		Name:      "migrated",
		Peer:      peerID,
		Enabled:   &on,
		Direction: direction,
		Endpoint:  endpoint,
		CarryUDP:  true,
		Preset:    "balance",
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return tunnels.Profile{}, false, err
	}
	_, rev, _, err := tunnels.ReadProfiles(tunnelsPath)
	if err != nil {
		return tunnels.Profile{}, false, fmt.Errorf("read tunnels.yaml: %w", err)
	}
	if err := tunnels.EditProfile(tunnelsPath, rev, "", p, func(tunnels.Profile) error { return nil }); err != nil {
		return tunnels.Profile{}, false, fmt.Errorf("write migrated profile: %w", err)
	}
	return p, true, nil
}
