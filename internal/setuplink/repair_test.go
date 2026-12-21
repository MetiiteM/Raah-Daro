package setuplink

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"raah-daro/internal/peer"
	"raah-daro/internal/tunnels"
)

func TestRepairPendingOnlyChangesExplicitBinding(t *testing.T) {
	dir := t.TempDir()
	local, err := EnsureIdentity(dir, "primary")
	if err != nil {
		t.Fatal(err)
	}
	remote, err := EnsureIdentity(t.TempDir(), "secondary")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "tunnels.yaml")
	for _, name := range []string{"test", "iran-main"} {
		_, rev, _, err := tunnels.ReadProfiles(path)
		if err != nil {
			t.Fatal(err)
		}
		p := tunnels.Profile{Name: name, Direction: "direct", Endpoint: "127.0.0.1:9898", Peer: PendingPeerSentinel, QuotaGB: 5, Preset: "balance"}
		if err := tunnels.EditProfile(path, rev, "", p, func(tunnels.Profile) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	before, rev, raw, err := tunnels.ReadProfiles(path)
	if err != nil {
		t.Fatal(err)
	}
	reject := func(node, fp, revision string) {
		t.Helper()
		if err := RepairPending(dir, "iran-main", revision, node, fp); err == nil {
			t.Fatal("unexpected repair")
		}
		if data, err := os.ReadFile(path); err != nil || !bytes.Equal(raw, data) {
			t.Fatal("failed repair changed YAML")
		}
	}
	reject(remote.NodeID, remote.Fingerprint, rev)
	ps, err := peer.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	p := &peer.Peer{NodeID: remote.NodeID, Fingerprint: remote.Fingerprint, Status: "revoked"}
	if err := ps.AddOrUpdatePeer(p); err != nil {
		t.Fatal(err)
	}
	reject(remote.NodeID, remote.Fingerprint, rev)
	p.Status = "paired"
	if err := ps.AddOrUpdatePeer(p); err != nil {
		t.Fatal(err)
	}
	reject(local.NodeID, local.Fingerprint, rev)
	reject(remote.NodeID, remote.Fingerprint[:32], rev)
	reject(remote.NodeID, remote.Fingerprint[:32]+strings.Repeat("a", 32), rev)
	reject(remote.NodeID, remote.Fingerprint, "stale")
	trust := filepath.Join(dir, "peers.json")
	peers, err := os.ReadFile(trust)
	if err != nil {
		t.Fatal(err)
	}
	if err := RepairPending(dir, "iran-main", rev, remote.NodeID, remote.Fingerprint); err != nil {
		t.Fatal(err)
	}
	after, err := tunnels.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	before.Tunnels[1].Peer = remote.NodeID
	if !reflect.DeepEqual(before, after) {
		t.Fatal("unexpected profile changes")
	}
	if data, err := os.ReadFile(path + ".bak"); err != nil || !bytes.Equal(raw, data) {
		t.Fatal("backup differs")
	}
	if data, err := os.ReadFile(trust); err != nil || !bytes.Equal(peers, data) {
		t.Fatal("trust changed")
	}
	if err := RepairPending(dir, "iran-main", "", remote.NodeID, remote.Fingerprint); err == nil {
		t.Fatal("repair overwrote existing binding")
	}
}

func TestBootstrapRefusesRevokedOrConflictingPeerBeforeConsumption(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tunnels.yaml")
	p := tunnels.Profile{Name: "edge", Peer: PendingPeerSentinel, Direction: "direct", Endpoint: "127.0.0.1:9090"}
	if err := tunnels.EditProfile(path, "empty", "", p, func(tunnels.Profile) error { return nil }); err != nil {
		t.Fatal(err)
	}
	token, err := IssueBootstrapToken(dir, p.Name, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := peer.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	fp := strings.Repeat("b", 64)
	for _, r := range []peer.Peer{
		{NodeID: fp[:32], Status: "revoked", Fingerprint: fp},
		{NodeID: fp[:32], Status: "paired", Fingerprint: strings.Repeat("a", 64)},
	} {
		if err := ps.AddOrUpdatePeer(&r); err != nil {
			t.Fatal(err)
		}
		if _, err := ConsumeBootstrapToken(dir, token, r.NodeID, fp, "secondary", "127.0.0.1"); err == nil {
			t.Fatal("unexpected binding")
		}
		if !hasUnusedBootstrapTokens(dir) {
			t.Fatal("rejected pairing consumed token")
		}
	}
}

func TestDuplicateImportLeavesPairingUnused(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	ctx := context.Background()
	p := tunnels.Profile{Name: "existing", Peer: PendingPeerSentinel, Direction: "direct", Endpoint: "127.0.0.1:9898"}
	for _, d := range []string{a, b} {
		if err := tunnels.EditProfile(filepath.Join(d, "tunnels.yaml"), "empty", "", p, func(tunnels.Profile) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	defer StopHostedBootstrap(a)
	env, err := BuildPairingEnvelope(ctx, a, filepath.Join(a, "absent.sock"), "127.0.0.1", p)
	if err != nil {
		t.Fatal(err)
	}
	link, err := EncodeBundle(env)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ApplyBundle(ctx, b, filepath.Join(b, "absent.sock"), link, "secondary"); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("duplicate: %v", err)
	}
	if !hasUnusedBootstrapTokens(a) {
		t.Fatal("token consumed")
	}
	if _, err := os.Stat(filepath.Join(b, "node.json")); !os.IsNotExist(err) {
		t.Fatal("created new identity")
	}
}
