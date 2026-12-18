package store

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"raah-daro/internal/identity"
)

func TestSaveAndLoadIdentity(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "raah-daro-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	if Exists(tempDir) {
		t.Fatalf("expected Exists to be false on empty dir")
	}

	id, err := identity.GenerateIdentity("primary")
	if err != nil {
		t.Fatalf("failed to generate identity: %v", err)
	}

	// 1. Save identity
	if err := SaveIdentity(tempDir, id, false); err != nil {
		t.Fatalf("SaveIdentity failed: %v", err)
	}

	if !Exists(tempDir) {
		t.Fatalf("expected Exists to be true after save")
	}

	// 2. Prevent accidental overwrite
	if err := SaveIdentity(tempDir, id, false); err == nil {
		t.Fatalf("expected error when saving without overwrite flag")
	}

	// 3. Load identity and verify
	loaded, err := LoadIdentity(tempDir)
	if err != nil {
		t.Fatalf("LoadIdentity failed: %v", err)
	}

	if loaded.NodeID != id.NodeID {
		t.Errorf("NodeID mismatch: %s vs %s", loaded.NodeID, id.NodeID)
	}

	if loaded.Fingerprint != id.Fingerprint {
		t.Errorf("Fingerprint mismatch: %s vs %s", loaded.Fingerprint, id.Fingerprint)
	}

	if loaded.Role != id.Role {
		t.Errorf("Role mismatch: %s vs %s", loaded.Role, id.Role)
	}

	// 4. Test tampering detection
	nodePath := filepath.Join(tempDir, NodeFileName)
	tamperedJSON := []byte(`{
		"version": 1,
		"node_id": "00000000000000000000000000000000",
		"fingerprint": "0000000000000000000000000000000000000000000000000000000000000000",
		"role": "primary"
	}`)
	if err := os.WriteFile(nodePath, tamperedJSON, 0600); err != nil {
		t.Fatalf("failed to write tampered file: %v", err)
	}

	if _, err := LoadIdentity(tempDir); err == nil {
		t.Fatalf("expected LoadIdentity to fail on tampered fingerprint")
	}
}

func TestLoadIdentityRejectsUnsafeKeyPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX file permissions are not enforced on Windows")
	}

	tempDir := t.TempDir()
	id, err := identity.GenerateIdentity("primary")
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	if err := SaveIdentity(tempDir, id, false); err != nil {
		t.Fatalf("SaveIdentity: %v", err)
	}

	keyPath := filepath.Join(tempDir, KeyFileName)

	// Group-readable (0640), world-readable (0644), and other-readable (0604) MUST be refused.
	for _, badMode := range []os.FileMode{0644, 0640, 0604} {
		if err := os.Chmod(keyPath, badMode); err != nil {
			t.Fatalf("chmod %04o: %v", badMode, err)
		}
		_, err := LoadIdentity(tempDir)
		if err == nil {
			t.Fatalf("expected LoadIdentity to refuse key.pem with mode %04o", badMode)
		}
		if !strings.Contains(err.Error(), "unsafe permissions") {
			t.Fatalf("expected unsafe permissions error for mode %04o, got: %v", badMode, err)
		}
	}

	// Owner-only modes (0600 and 0400) MUST succeed.
	for _, goodMode := range []os.FileMode{0600, 0400} {
		if err := os.Chmod(keyPath, goodMode); err != nil {
			t.Fatalf("chmod %04o: %v", goodMode, err)
		}
		if _, err := LoadIdentity(tempDir); err != nil {
			t.Fatalf("expected LoadIdentity to accept key.pem with mode %04o, got: %v", goodMode, err)
		}
	}
}
