package setuplink

import (
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"

	"raah-daro/internal/peer"
	"raah-daro/internal/store"
	"raah-daro/internal/tunnels"
)

func checkedPeer(dir, nodeID, fingerprint string) (*peer.Store, bool, error) {
	ps, err := peer.NewStore(dir)
	if err != nil {
		return nil, false, err
	}
	p, ok := ps.GetPeer(nodeID)
	if ok && (p.NodeID != nodeID || (p.Status != "paired" && p.Status != "active") || !strings.EqualFold(p.Fingerprint, fingerprint)) {
		return nil, false, errors.New("existing peer is inactive or fingerprint differs")
	}
	return ps, ok, nil
}

// RepairPending binds one local pending profile to an explicitly verified,
// already paired peer. It never creates an identity or modifies trust records.
func RepairPending(dir, name, revision, nodeID, fingerprint string) error {
	path := filepath.Join(dir, "tunnels.yaml")
	f, current, _, err := tunnels.ReadProfiles(path)
	if err != nil {
		return err
	}
	if revision != "" && current != revision {
		return errors.New("profile changed, refresh before repairing")
	}
	var target *tunnels.Profile
	for i := range f.Tunnels {
		if f.Tunnels[i].Name == name {
			target = &f.Tunnels[i]
			break
		}
	}
	if target == nil || target.Peer != PendingPeerSentinel {
		return errors.New("repair requires an existing pending-peer profile")
	}
	local, err := store.LoadIdentity(dir)
	if err != nil {
		return err
	}
	fingerprint = strings.ToLower(strings.TrimSpace(fingerprint))
	raw, err := hex.DecodeString(fingerprint)
	if err != nil || len(raw) != 32 || nodeID != fingerprint[:32] || nodeID == local.NodeID {
		return errors.New("check the remote node ID and its full fingerprint")
	}
	_, ok, err := checkedPeer(dir, nodeID, fingerprint)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("no active pairing matches this node ID and fingerprint")
	}
	target.Peer = nodeID
	return tunnels.EditProfile(path, current, name, *target, func(p tunnels.Profile) error {
		if p.Name != name || (p.Peer != nodeID && p.Peer != PendingPeerSentinel) {
			return errors.New("unexpected profile binding")
		}
		return nil
	})
}
