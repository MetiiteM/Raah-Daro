package rollout

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/store"
)

func TestPlanAndSave(t *testing.T) {
	dir := t.TempDir()
	c := Config{Listen: "127.0.0.1:18100", Check: "/ready", DrainSeconds: 300}
	plan, err := PlanSetup(dir, c)
	if err != nil || plan.Ready || len(plan.Slots) != 2 || plan.Slots[0].Issue == "" {
		t.Fatal(plan, err)
	}
	remote, e := identity.GenerateIdentity("primary")
	if e != nil {
		t.Fatal(e)
	}
	for i, name := range []string{"blue", "green"} {
		d := filepath.Join(dir, name)
		id, e := identity.GenerateIdentity("secondary")
		if e != nil {
			t.Fatal(e)
		}
		if e = store.SaveIdentity(d, id, false); e != nil {
			t.Fatal(e)
		}
		ps, e := peer.NewStore(d)
		if e != nil {
			t.Fatal(e)
		}
		if e = ps.AddOrUpdatePeer(&peer.Peer{NodeID: remote.NodeID, Fingerprint: remote.Fingerprint, Status: "paired", Role: "primary"}); e != nil {
			t.Fatal(e)
		}
		data := fmt.Sprintf("tunnels:\n  - name: app\n    direction: direct\n    endpoint: 127.0.0.1:9020\n    peer_id: %s\n    preset: balance\n    mappings:\n      - listen: 127.0.0.1:%d\n        target: 127.0.0.1:8080\n", remote.NodeID, 18101+i)
		if e = os.WriteFile(filepath.Join(d, "tunnels.yaml"), []byte(data), 0600); e != nil {
			t.Fatal(e)
		}
	}
	plan, err = PlanSetup(dir, c)
	if err != nil || !plan.Ready || plan.ConfigJSON == "" || len(plan.Steps) == 0 {
		t.Fatal(plan, err)
	}
	raw, _ := json.Marshal(plan)
	if strings.Contains(string(raw), remote.NodeID) {
		t.Fatal("peer identifier in setup response")
	}
	for _, bad := range []Config{{c.Listen, "//outside", 1}, {c.Listen, "/ready?token=x", 1}, {c.Listen, "echo", 0}, {"127.0.0.1:18101", "echo", 5}} {
		if preview, _ := PlanSetup(dir, bad); preview.Ready {
			t.Fatal(bad)
		}
	}
	path := filepath.Join(dir, "rollout.json")
	if e = SaveSetup(dir, path, c); e != nil {
		t.Fatal(e)
	}
	c.DrainSeconds++
	if e = SaveSetup(dir, path, c); !errors.Is(e, os.ErrExist) {
		t.Fatal(e)
	}
	data, e := os.ReadFile(path)
	if e != nil || string(data) != plan.ConfigJSON {
		t.Fatal("file replaced", e)
	}
	ps, e := peer.NewStore(filepath.Join(dir, "green"))
	if e != nil {
		t.Fatal(e)
	}
	if e = ps.AddOrUpdatePeer(&peer.Peer{NodeID: remote.NodeID, Fingerprint: remote.Fingerprint, Status: "revoked"}); e != nil {
		t.Fatal(e)
	}
	if preview, _ := PlanSetup(dir, c); preview.Ready || preview.Slots[1].Ready {
		t.Fatal("accepted revoked peer")
	}
	if e = SaveSetup(dir, filepath.Join(dir, "other.json"), c); e == nil {
		t.Fatal("saved invalid plan")
	}
}
