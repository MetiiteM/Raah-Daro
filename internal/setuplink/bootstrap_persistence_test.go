package setuplink

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"raah-daro/internal/tunnels"
)

func TestBootstrapProfilePersistence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tunnels.yaml")
	issue := func() string {
		t.Helper()
		token, err := IssueBootstrapToken(dir, "edge", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	consume := func(token, id string) error {
		_, err := ConsumeBootstrapToken(dir, token, id, strings.Repeat("a", 64), "secondary", "127.0.0.1")
		return err
	}
	token := issue()
	if err := consume(token, "remote"); err == nil || !strings.Contains(err.Error(), "no longer exists") {
		t.Fatalf("missing profile: %v", err)
	}
	if err := os.WriteFile(path, []byte("tunnels: ["), 0600); err != nil {
		t.Fatal(err)
	}
	if err := consume(token, "remote"); err == nil || !strings.Contains(err.Error(), "read bootstrap profile") {
		t.Fatalf("invalid YAML: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	p := tunnels.Profile{Name: "edge", Peer: PendingPeerSentinel, Direction: "direct", Endpoint: "127.0.0.1:19443", Preset: "balance"}
	if err := tunnels.EditProfile(path, "empty", "", p, func(tunnels.Profile) error { return nil }); err != nil {
		t.Fatal(err)
	}
	// A directory at the backup path makes the edit fail even when running as root.
	if err := os.Mkdir(path+".bak", 0700); err != nil {
		t.Fatal(err)
	}
	if err := consume(token, "remote"); err == nil || !strings.Contains(err.Error(), "profile binding failed") {
		t.Fatalf("blocked backup: %v", err)
	}
	if err := os.Remove(path + ".bak"); err != nil {
		t.Fatal(err)
	}
	if err := consume(token, "remote"); err == nil || !strings.Contains(err.Error(), "already consumed") {
		t.Fatalf("replayed token: %v", err)
	}
	if err := consume(issue(), "remote"); err != nil {
		t.Fatal(err)
	}
	if err := consume(issue(), "other"); err == nil || !strings.Contains(err.Error(), "different peer") {
		t.Fatalf("conflicting binding: %v", err)
	}
	f, _, _, err := tunnels.ReadProfiles(path)
	if err != nil || len(f.Tunnels) != 1 || f.Tunnels[0].Peer != "remote" {
		t.Fatalf("profile after recovery: %+v, %v", f, err)
	}
}
