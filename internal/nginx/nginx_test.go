package nginx

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func fileSHA(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestNginxPlanSafetyAndUDPCaveat(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "raah-daro.conf")

	plan, err := Plan(Config{
		OutPath:        outPath,
		ServerName:     "cdn.example.com",
		ListenPort:     443,
		ListenIPv6:     true,
		SSLCert:        "/etc/ssl/certs/site.pem",
		SSLKey:         "/etc/ssl/private/site.key",
		WSPath:         "/v8ws",
		TunnelUpstream: "127.0.0.1:19443",
		PanelUpstream:  "127.0.0.1:8088",
		DecoyTitle:     "Edge Node",
	})
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	if !strings.Contains(plan.Snippet, "location = /v8ws") || !strings.Contains(plan.Snippet, "Upgrade $http_upgrade") {
		t.Fatalf("missing websocket location in snippet:\n%s", plan.Snippet)
	}
	if !strings.Contains(plan.Snippet, "proxy_pass http://127.0.0.1:8088/") {
		t.Fatalf("missing panel upstream in snippet:\n%s", plan.Snippet)
	}
	if !strings.Contains(strings.ToLower(plan.UDPCaveat), "udp") || !strings.Contains(strings.ToLower(plan.UDPCaveat), "quic") {
		t.Fatalf("expected explicit UDP/QUIC caveat, got %q", plan.UDPCaveat)
	}
	if _, err := os.Stat(outPath); !os.IsNotExist(err) {
		t.Fatal("Plan must not write anything to disk")
	}

	// Security checks: reject main nginx.conf & syntax injection
	if _, err := Plan(Config{OutPath: "/etc/nginx/nginx.conf"}); err == nil {
		t.Fatal("expected writing directly to nginx.conf to be rejected")
	}
	if _, err := Plan(Config{OutPath: outPath, WSPath: "/ws; evil_directive 1"}); err == nil {
		t.Fatal("expected semicolon injection in WSPath to be rejected")
	}
	if _, err := Plan(Config{OutPath: outPath, ServerName: "example.com { }"}); err == nil {
		t.Fatal("expected braces injection in ServerName to be rejected")
	}
}

func TestNginxApplyDryRunBackupAutoRollbackAndManualRollback(t *testing.T) {
	dir := t.TempDir()
	confPath := filepath.Join(dir, "raah-daro.conf")
	origContent := "# original nginx site snippet\nserver { listen 8080; }\n"
	if err := os.WriteFile(confPath, []byte(origContent), 0644); err != nil {
		t.Fatalf("write orig conf: %v", err)
	}
	origSHA := fileSHA(t, confPath)

	// 1. DryRun leaves disk untouched
	dryRes, err := Apply(ApplyOptions{
		Config: Config{
			OutPath:        confPath,
			ListenPort:     8443,
			WSPath:         "/secretws",
			TunnelUpstream: "127.0.0.1:19443",
		},
		DryRun: true,
	})
	if err != nil {
		t.Fatalf("DryRun Apply failed: %v", err)
	}
	if dryRes.Status != "dry_run" || fileSHA(t, confPath) != origSHA {
		t.Fatalf("DryRun modified disk or returned wrong status: %+v", dryRes)
	}

	// 2. Failing validation command (simulated nginx -t error) MUST trigger AUTOMATIC ROLLBACK!
	failRes, failErr := Apply(ApplyOptions{
		Config: Config{
			OutPath:        confPath,
			ListenPort:     8443,
			WSPath:         "/secretws",
			TunnelUpstream: "127.0.0.1:19443",
		},
		TestCmd: "echo 'nginx: [emerg] unknown directive' >&2 && exit 1",
	})
	if failErr == nil {
		t.Fatal("expected Apply to fail when test command returns non-zero")
	}
	if !failRes.RolledBack || failRes.Status != "rolled_back" {
		t.Fatalf("expected RolledBack=true, got %+v", failRes)
	}
	if got := fileSHA(t, confPath); got != origSHA {
		t.Fatalf("auto-rollback did not restore original config SHA-256: got=%s want=%s", got, origSHA)
	}
	if st, serr := os.Stat(confPath + ".bak"); serr != nil || !st.Mode().IsRegular() || (runtime.GOOS != "windows" && st.Mode().Perm() != 0600) {
		t.Fatalf("expected 0600 backup file %s.bak, stat=%v err=%v", confPath, st, serr)
	}

	// 3. Failing reload command MUST also trigger AUTOMATIC ROLLBACK!
	relFailRes, relFailErr := Apply(ApplyOptions{
		Config: Config{
			OutPath:        confPath,
			ListenPort:     8443,
			WSPath:         "/secretws",
			TunnelUpstream: "127.0.0.1:19443",
		},
		TestCmd:   "true",
		Reload:    true,
		ReloadCmd: "echo 'reload failed' >&2 && exit 1",
	})
	if relFailErr == nil || !relFailRes.RolledBack {
		t.Fatalf("expected reload failure to auto-rollback, got res=%+v err=%v", relFailRes, relFailErr)
	}
	if got := fileSHA(t, confPath); got != origSHA {
		t.Fatalf("reload failure rollback SHA mismatch: got=%s want=%s", got, origSHA)
	}

	// 4. Healthy apply -> persists new snippet, then manual Rollback restores original!
	checkFile := `test -s "$RAAH_DARO_NGINX_CONF"`
	if runtime.GOOS == "windows" {
		// cmd.exe expands quoted arguments differently. Verify the hook received
		// its environment here and check the actual file with os.Stat below.
		checkFile = `if not defined RAAH_DARO_NGINX_CONF exit /b 1`
	}
	goodRes, err := Apply(ApplyOptions{
		Config: Config{
			OutPath:        confPath,
			ListenPort:     8443,
			WSPath:         "/goodws",
			TunnelUpstream: "127.0.0.1:19443",
		},
		TestCmd: checkFile,
	})
	if err != nil {
		t.Fatalf("healthy Apply failed: %v", err)
	}
	if st, e := os.Stat(confPath); e != nil || st.Size() == 0 {
		t.Fatalf("expected a nonempty configuration: %v", e)
	}
	if goodRes.Status != "applied" || !goodRes.TestPassed || goodRes.ReloadRan {
		t.Fatalf("unexpected healthy Apply result: %+v", goodRes)
	}
	if fileSHA(t, confPath) == origSHA {
		t.Fatal("expected config file digest to update after healthy Apply")
	}

	rbRes, err := Rollback(confPath, "true", "true", false, 0)
	if err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}
	if rbRes.RestoredSHA256 != origSHA || fileSHA(t, confPath) != origSHA {
		t.Fatalf("manual Rollback did not restore exact original digest: got=%s want=%s", fileSHA(t, confPath), origSHA)
	}

	// 5. Fresh snippet (no prior file) failing test-cmd -> removes newly created snippet cleanly
	freshPath := filepath.Join(dir, "fresh-raah-daro.conf")
	freshFailRes, freshFailErr := Apply(ApplyOptions{
		Config: Config{
			OutPath: freshPath,
			WSPath:  "/fresh",
		},
		TestCmd: "exit 2",
	})
	if freshFailErr == nil || !freshFailRes.RolledBack {
		t.Fatalf("expected fresh failed apply to rollback cleanly")
	}
	if _, err := os.Stat(freshPath); !os.IsNotExist(err) {
		t.Fatal("expected fresh failed nginx snippet to be removed during rollback")
	}
}
