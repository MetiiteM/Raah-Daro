package managed

import (
	"context"
	"path/filepath"
	"testing"

	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
	"raah-daro/internal/store"
)

func TestEnsureBootstrapAction(t *testing.T) {
	dir := t.TempDir()
	id, err := identity.GenerateIdentity("primary")
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	if err := store.SaveIdentity(dir, id, true); err != nil {
		t.Fatalf("SaveIdentity: %v", err)
	}
	ps, err := peer.NewStore(dir)
	if err != nil {
		t.Fatalf("peer.NewStore: %v", err)
	}
	svc, err := New(context.Background(), dir, filepath.Join(dir, "tunnels.yaml"), id, ps, nil, func(string, ...any) {})
	if err != nil {
		t.Fatalf("managed.New: %v", err)
	}
	if _, err := svc.Do(context.Background(), Request{Action: "ensure_bootstrap"}); err == nil {
		t.Fatal("expected error when EnsureBootstrapFunc is nil")
	}
	svc.EnsureBootstrapFunc = func() (int, error) { return 41234, nil }
	res, err := svc.Do(context.Background(), Request{Action: "ensure_bootstrap"})
	if err != nil || res.BootstrapPort != 41234 {
		t.Fatalf("expected BootstrapPort=41234, got %+v err=%v", res, err)
	}
}
