package panel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProvisionPanelServiceCreatesConfigEnvAndUnit(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	envPath := filepath.Join(tmp, "etc", "panel.env")
	unitPath := filepath.Join(tmp, "systemd", "raah-daro-panel.service")

	res, err := ProvisionPanelService(ProvisionOptions{
		DataDir:    dataDir,
		EnvPath:    envPath,
		UnitPath:   unitPath,
		BinaryPath: "/usr/local/bin/raah-daro",
		Port:       55495,
		Username:   "admin",
	})
	if err != nil {
		t.Fatalf("ProvisionPanelService: %v", err)
	}
	if !res.CreatedCfg || !res.CreatedEnv || !res.CreatedSvc {
		t.Fatalf("expected all 3 artifacts created, got %+v", res)
	}
	if res.Password == "" || !strings.HasPrefix(res.BasePath, "/rd") {
		t.Fatalf("expected generated password and /rd base path, got %+v", res)
	}
	unitBytes, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(unitBytes), "AmbientCapabilities=CAP_NET_RAW CAP_NET_ADMIN") {
		t.Fatalf("unit missing CAP_NET_RAW CAP_NET_ADMIN:\n%s", string(unitBytes))
	}
	if _, err := os.Stat(envPath); err != nil {
		t.Fatalf("expected panel.env created: %v", err)
	}

	// Second call must be idempotent.
	res2, err := ProvisionPanelService(ProvisionOptions{
		DataDir:  dataDir,
		EnvPath:  envPath,
		UnitPath: unitPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res2.CreatedCfg || res2.CreatedEnv || res2.CreatedSvc {
		t.Fatalf("expected idempotent reuse, got %+v", res2)
	}
}
