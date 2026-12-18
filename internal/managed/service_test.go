package managed

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/tunnels"
	"testing"
	"time"
)

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func TestDelegation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	var nodes []*Service
	for _, role := range []string{"primary", "secondary"} {
		dir := t.TempDir()
		id, e := identity.GenerateIdentity(role)
		must(t, e)
		ps, e := peer.NewStore(dir)
		must(t, e)
		s, e := New(ctx, dir, filepath.Join(dir, "tunnels.yaml"), id, ps, &tunnels.Monitor{}, t.Logf)
		must(t, e)
		nodes = append(nodes, s)
	}
	a, b := nodes[0], nodes[1]
	for _, s := range nodes {
		ln, e := net.Listen("tcp", "127.0.0.1:0")
		must(t, e)
		s.config.Listen = ln.Addr().String()
		ln.Close()
	}
	for x, y := range map[*Service]*Service{a: b, b: a} {
		must(t, x.peers.AddOrUpdatePeer(&peer.Peer{NodeID: y.id.NodeID, Fingerprint: y.id.Fingerprint, Status: "paired", Role: y.id.Role}))
		x.config.Nodes = map[string]Grant{y.id.NodeID: {Address: y.config.Listen, Read: true, Write: x == b, Endpoints: []string{"127.0.0.1:20226"}}}
	}
	id := b.id.NodeID
	for _, s := range nodes {
		must(t, s.Listen())
	}
	old, e := a.Do(ctx, Request{Action: "list", Node: id})
	must(t, e)
	if old.ID != id || !old.Writable {
		t.Fatal("wrong node")
	}
	if _, e = a.Do(ctx, Request{Action: "test", Node: id}); e == nil {
		t.Fatal("test without permission")
	}
	r := Request{Action: "save", Node: id, Revision: old.Revision, Profile: tunnels.Profile{Name: "demo", Direction: "reverse", Endpoint: "127.0.0.1:20221", Peer: a.id.NodeID}}
	if _, e = a.Do(ctx, r); e == nil {
		t.Fatal("unlisted endpoint")
	}
	r.Profile.Endpoint = "127.0.0.1:20226"
	off := false
	r.Profile.Enabled = &off
	updated, e := a.Do(ctx, r)
	must(t, e)
	if len(updated.Profiles) != 1 {
		t.Fatal("create")
	}
	if _, e = a.Do(ctx, r); e == nil {
		t.Fatal("stale revision")
	}
	r.Original = "demo"
	r.Revision = updated.Revision
	r.Profile.MaxConns = 12
	_, e = a.Do(ctx, r)
	must(t, e)
	if _, e = os.Stat(b.file + ".bak"); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(a.file); !os.IsNotExist(e) {
		t.Fatal("wrong target")
	}
	r.Node = a.id.NodeID
	if _, e = b.Do(ctx, r); e == nil {
		t.Fatal("read only")
	}
	must(t, b.peers.RemovePeer(a.id.NodeID))
	if _, e = a.Do(ctx, Request{Action: "list", Node: id}); e == nil {
		t.Fatal("revoked access")
	}
}
