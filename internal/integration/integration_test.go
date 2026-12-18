package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"raah-daro/internal/forwarder"
)

func TestParseXrayConfigCommentedWithSecretsStripped(t *testing.T) {
	rawXray := []byte(`{
	  // Xray-core real-world config with comments & trailing commas
	  "inbounds": [
	    {
	      "tag": "api",
	      "listen": "127.0.0.1",
	      "port": 62789,
	      "protocol": "dokodemo-door",
	      "settings": { "address": "127.0.0.1" }
	    },
	    {
	      "tag": "vless-reality-443",
	      "listen": "0.0.0.0",
	      "port": 443,
	      "protocol": "vless",
	      "settings": {
	        "clients": [
	          { "id": "11111111-2222-3333-4444-555555555555", "email": "alice@secret.local" }
	        ],
	        "decryption": "none",
	      },
	      "streamSettings": {
	        "network": "tcp",
	        "security": "reality",
	        "realitySettings": {
	          "privateKey": "SUPER_SECRET_REALITY_PRIVKEY_999"
	        },
	        "sockopt": {
	          "acceptProxyProtocol": true
	        }
	      }
	    },
	    {
	      "tag": "ss-dual",
	      "listen": "",
	      "port": "8388",
	      "protocol": "shadowsocks",
	      "settings": {
	        "network": "tcp,udp",
	        "password": "SUPER_SECRET_SS_PASSWORD_888"
	      },
	      "streamSettings": {
	        "network": "tcp",
	      }
	    },
	    {
	      "tag": "ipv6-mkcp",
	      "listen": "::1",
	      "port": "9000-9001",
	      "protocol": "vmess",
	      "streamSettings": {
	        "network": "kcp"
	      }
	    }
	  ]
	}`)

	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.json")
	if err := os.WriteFile(cfgPath, rawXray, 0600); err != nil {
		t.Fatalf("write mock config: %v", err)
	}
	beforeSum := sha256File(t, cfgPath)

	rep, err := DiscoverXrayConfig(cfgPath)
	if err != nil {
		t.Fatalf("DiscoverXrayConfig failed: %v", err)
	}
	if len(rep.Inbounds) != 4 {
		t.Fatalf("expected 4 inbounds, got %d", len(rep.Inbounds))
	}

	// Verify file untouched (strictly read-only inspection)
	afterSum := sha256File(t, cfgPath)
	if beforeSum != afterSum {
		t.Fatalf("DiscoverXrayConfig mutated %s!", cfgPath)
	}

	// Verify zero client secrets / keys leak into DiscoveryReport JSON
	repJSON, _ := json.Marshal(rep)
	for _, secret := range []string{
		"11111111-2222-3333-4444-555555555555",
		"alice@secret.local",
		"SUPER_SECRET_REALITY_PRIVKEY_999",
		"SUPER_SECRET_SS_PASSWORD_888",
	} {
		if strings.Contains(string(repJSON), secret) {
			t.Fatalf("secret %q leaked into discovery report JSON!", secret)
		}
	}

	if !rep.Inbounds[0].Internal {
		t.Fatal("expected inbound[0] tag=api to be marked internal")
	}
	if !rep.Inbounds[1].AcceptProxyProtocol || len(rep.Inbounds[1].TransportProtos) != 1 || rep.Inbounds[1].TransportProtos[0] != "tcp" {
		t.Fatalf("unexpected inbound[1] metadata: %+v", rep.Inbounds[1])
	}
	if len(rep.Inbounds[2].TransportProtos) != 2 || rep.Inbounds[2].Ports[0] != 8388 {
		t.Fatalf("expected dual tcp,udp on ss-dual:8388, got %+v", rep.Inbounds[2])
	}
	if len(rep.Inbounds[3].Ports) != 2 || rep.Inbounds[3].TransportProtos[0] != "udp" {
		t.Fatalf("expected ports [9000 9001] udp on ipv6-mkcp, got %+v", rep.Inbounds[3])
	}
}

func TestXUIClientReadOnlyAndSecretRedaction(t *testing.T) {
	const (
		panelUser   = "adminOwnerUser"
		panelPass   = "VerySecretXuiPass!123"
		cookieToken = "3xuiSessionCookieSecretXYZ"
		clientUUID  = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	)

	var mutatingCalled bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mybase/login":
			if r.Method != http.MethodPost {
				http.Error(w, "method", http.StatusMethodNotAllowed)
				return
			}
			var body struct {
				Username string `json:"username"`
				Password string `json:"password"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			if body.Username != panelUser || body.Password != panelPass {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"success":false,"msg":"invalid username or password"}`))
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "3x-ui", Value: cookieToken, Path: "/"})
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"success":true,"msg":"","obj":null}`))
		case "/mybase/panel/api/inbounds/list":
			ck, err := r.Cookie("3x-ui")
			if err != nil || ck.Value != cookieToken {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"success": true,
				"msg": "",
				"obj": [
					{
						"id": 1,
						"enable": true,
						"remark": "vless-main",
						"listen": "",
						"port": 2053,
						"protocol": "vless",
						"settings": "{\"clients\":[{\"id\":\"` + clientUUID + `\",\"email\":\"vip\"}],\"decryption\":\"none\"}",
						"streamSettings": "{\"network\":\"ws\",\"security\":\"tls\",\"wsSettings\":{\"acceptProxyProtocol\":true}}",
						"tag": "inbound-2053"
					},
					{
						"id": 2,
						"enable": false,
						"remark": "disabled-vmess",
						"listen": "0.0.0.0",
						"port": 8443,
						"protocol": "vmess",
						"settings": "{}",
						"streamSettings": "{\"network\":\"tcp\"}",
						"tag": "inbound-8443"
					}
				]
			}`))
		default:
			if strings.Contains(r.URL.Path, "add") || strings.Contains(r.URL.Path, "update") || strings.Contains(r.URL.Path, "del") || strings.Contains(r.URL.Path, "restart") {
				mutatingCalled = true
			}
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Reject bad credentials with scrubbed error
	badClient, err := NewXUIClient(XUIConfig{
		BaseURL:  srv.URL + "/mybase",
		Username: panelUser,
		Password: "WrongPasswordXYZ",
		Timeout:  3 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewXUIClient bad: %v", err)
	}
	if _, err := badClient.Discover(context.Background()); err == nil {
		t.Fatal("expected failed login to error")
	} else if strings.Contains(err.Error(), "WrongPasswordXYZ") || strings.Contains(err.Error(), panelUser) {
		t.Fatalf("error leaked credentials: %v", err)
	}

	client, err := NewXUIClient(XUIConfig{
		BaseURL:  srv.URL + "/mybase/",
		Username: panelUser,
		Password: panelPass,
		Timeout:  3 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewXUIClient: %v", err)
	}

	rep, err := client.Discover(context.Background())
	if err != nil {
		t.Fatalf("Discover failed: %v", err)
	}
	if mutatingCalled {
		t.Fatal("3x-ui mutating endpoint was unexpectedly called!")
	}
	if len(rep.Inbounds) != 2 {
		t.Fatalf("expected 2 inbounds from mock 3x-ui, got %d", len(rep.Inbounds))
	}
	if !rep.Inbounds[0].Enabled || !rep.Inbounds[0].AcceptProxyProtocol || rep.Inbounds[0].AcceptProxySource != "streamSettings.wsSettings.acceptProxyProtocol" {
		t.Fatalf("unexpected first inbound parsed fields: %+v", rep.Inbounds[0])
	}
	if rep.Inbounds[1].Enabled {
		t.Fatalf("expected second inbound disabled")
	}

	rawRep, _ := json.Marshal(rep)
	for _, secret := range []string{panelUser, panelPass, cookieToken, clientUUID} {
		if strings.Contains(string(rawRep), secret) {
			t.Fatalf("secret %q leaked into 3x-ui discovery output!", secret)
		}
	}
}

func TestBuildPlanAndTransactionalApplyWithBackup(t *testing.T) {
	dataDir := t.TempDir()
	ms, err := forwarder.NewMapStore(dataDir)
	if err != nil {
		t.Fatalf("NewMapStore: %v", err)
	}

	// Seed 2 existing rules: one exact match, one conflicting port on 8443
	if _, err := ms.AddRuleWithOptions(forwarder.AddRuleOptions{
		Protocol:      forwarder.ProtoTCP,
		ListenAddr:    "0.0.0.0:443",
		TargetAddr:    "127.0.0.1:443",
		ProxyProtocol: forwarder.ProxyProtocolV2,
	}); err != nil {
		t.Fatalf("seed 443: %v", err)
	}
	if _, err := ms.AddRuleWithOptions(forwarder.AddRuleOptions{
		Protocol:   forwarder.ProtoTCP,
		ListenAddr: "0.0.0.0:8443",
		TargetAddr: "127.0.0.1:9999",
	}); err != nil {
		t.Fatalf("seed 8443: %v", err)
	}
	preApplyBytes, _ := os.ReadFile(filepath.Join(dataDir, forwarder.MappingsFileName))

	rep := &DiscoveryReport{
		Version: IntegrationFormatVersion,
		Source:  Source3xUI,
		Inbounds: []DiscoveredInbound{
			{
				Source:              Source3xUI,
				Tag:                 "api",
				Enabled:             true,
				Internal:            true,
				AppProtocol:         "dokodemo-door",
				Network:             "tcp",
				Listen:              "127.0.0.1",
				PortSpec:            "62789",
				Ports:               []int{62789},
				TransportProtos:     []string{"tcp"},
				AcceptProxyProtocol: false,
			},
			{
				Source:              Source3xUI,
				Tag:                 "vless-443",
				Enabled:             true,
				AppProtocol:         "vless",
				Network:             "tcp",
				Listen:              "",
				PortSpec:            "443",
				Ports:               []int{443},
				TransportProtos:     []string{"tcp"},
				AcceptProxyProtocol: true,
			},
			{
				Source:              Source3xUI,
				Tag:                 "ss-2083",
				Enabled:             true,
				AppProtocol:         "shadowsocks",
				Network:             "tcp,udp",
				Listen:              "0.0.0.0",
				PortSpec:            "2083",
				Ports:               []int{2083},
				TransportProtos:     []string{"tcp", "udp"},
				AcceptProxyProtocol: false,
			},
			{
				Source:              Source3xUI,
				Tag:                 "vless-v6",
				Enabled:             true,
				AppProtocol:         "vless",
				Network:             "tcp",
				Listen:              "::1",
				PortSpec:            "2096",
				Ports:               []int{2096},
				TransportProtos:     []string{"tcp"},
				AcceptProxyProtocol: true,
			},
			{
				Source:          Source3xUI,
				Tag:             "conflict-8443",
				Enabled:         true,
				AppProtocol:     "vmess",
				Network:         "tcp",
				Listen:          "[::]", // overlaps existing 0.0.0.0:8443!
				PortSpec:        "8443",
				Ports:           []int{8443},
				TransportProtos: []string{"tcp"},
			},
			{
				Source:          Source3xUI,
				Tag:             "disabled-inbound",
				Enabled:         false,
				AppProtocol:     "trojan",
				Network:         "tcp",
				PortSpec:        "5000",
				Ports:           []int{5000},
				TransportProtos: []string{"tcp"},
			},
		},
	}

	plan, err := BuildMappingPlan([]*DiscoveryReport{rep}, PlanOptions{
		ProxyMode:     ProxyModeAuto,
		ExistingRules: ms.ListRules(),
	})
	if err != nil {
		t.Fatalf("BuildMappingPlan: %v", err)
	}

	if plan.Summary.AddCount != 3 || plan.Summary.AlreadyMappedCount != 1 || plan.Summary.ConflictCount != 1 || plan.Summary.SkippedCount != 2 {
		t.Fatalf("unexpected plan summary: %+v", plan.Summary)
	}

	// Dry-run & conflict guard
	if _, err := ApplyPlan(plan, ApplyOptions{DataDir: dataDir}); err == nil {
		t.Fatal("expected ApplyPlan without --skip-conflicts to refuse when conflict exists")
	}
	dryRes, err := ApplyPlan(plan, ApplyOptions{DataDir: dataDir, DryRun: true, SkipConflicts: true})
	if err != nil {
		t.Fatalf("DryRun ApplyPlan failed: %v", err)
	}
	if len(dryRes.Added) != 0 {
		t.Fatalf("expected 0 added on dry-run, got %d", len(dryRes.Added))
	}

	// Real transactional apply with SkipConflicts
	res, err := ApplyPlan(plan, ApplyOptions{DataDir: dataDir, SkipConflicts: true})
	if err != nil {
		t.Fatalf("ApplyPlan failed: %v", err)
	}
	if len(res.Added) != 3 || !res.BackupCreated {
		t.Fatalf("unexpected apply result: %+v", res)
	}

	// Verify mappings.json.bak preserved exact pre-apply file & 0600 mode
	bakBytes, err := os.ReadFile(res.BackupFile)
	if err != nil {
		t.Fatalf("read backup file: %v", err)
	}
	if string(bakBytes) != string(preApplyBytes) {
		t.Fatalf("mappings.json.bak did not preserve exact pre-apply contents")
	}
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(res.BackupFile); err != nil || st.Mode().Perm() != 0600 {
			t.Fatalf("expected 0600 backup, got %v err=%v", st.Mode().Perm(), err)
		}
	}

	// Verify IPv6 rule target & PROXY v2 auto-selection
	cmds := RenderMapAddCommands(plan, dataDir)
	if len(cmds) != 3 {
		t.Fatalf("expected 3 CLI commands, got %d", len(cmds))
	}
	foundV6 := false
	for _, r := range res.Added {
		if r.ListenAddr == "[::]:2096" && r.TargetAddr == "[::1]:2096" && r.ProxyProtocol == forwarder.ProxyProtocolV2 {
			foundV6 = true
		}
	}
	if !foundV6 {
		t.Fatalf("expected IPv6 PROXY v2 rule in added set: %+v", res.Added)
	}

	// Re-plan after apply -> 0 new adds (idempotent!)
	msAfter, _ := forwarder.NewMapStore(dataDir)
	plan2, err := BuildMappingPlan([]*DiscoveryReport{rep}, PlanOptions{
		ProxyMode:     ProxyModeAuto,
		ExistingRules: msAfter.ListRules(),
	})
	if err != nil {
		t.Fatalf("re-plan failed: %v", err)
	}
	if plan2.Summary.AddCount != 0 || plan2.Summary.AlreadyMappedCount != 4 {
		t.Fatalf("expected idempotent re-plan (add=0, already=4), got %+v", plan2.Summary)
	}
}

func sha256File(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestXUIClientTLSDefaultsAndInsecureWarning(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			_, _ = w.Write([]byte(`{"success":true,"msg":"ok"}`))
		case "/panel/api/inbounds/list":
			_, _ = w.Write([]byte(`{"success":true,"obj":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	defer srv.Close()

	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(origOut)

	// 1. Default XUIConfig MUST keep InsecureSkipVerify=false and reject self-signed TLS certs.
	defaultCli, err := NewXUIClient(XUIConfig{
		BaseURL:  srv.URL,
		Username: "admin",
		Password: "secret-password",
		Timeout:  3 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewXUIClient default: %v", err)
	}
	tr, ok := defaultCli.httpClient.Transport.(*http.Transport)
	if !ok || tr.TLSClientConfig == nil {
		t.Fatalf("expected *http.Transport with TLSClientConfig")
	}
	if tr.TLSClientConfig.InsecureSkipVerify {
		t.Fatalf("expected InsecureSkipVerify to default to false")
	}
	if _, err := defaultCli.Discover(context.Background()); err == nil {
		t.Fatalf("expected default XUIClient to reject self-signed HTTPS server")
	}
	if strings.Contains(logBuf.String(), "InsecureSkipVerify") {
		t.Fatalf("expected no insecure TLS warning when InsecureSkipVerify=false, got: %q", logBuf.String())
	}

	// 2. Explicitly enabling InsecureSkipVerify=true MUST log a clear warning (with redacted URL).
	logBuf.Reset()
	if _, err := NewXUIClient(XUIConfig{
		BaseURL:            srv.URL + "?token=should-not-appear",
		Username:           "admin",
		Password:           "secret-password",
		InsecureSkipVerify: true,
		Timeout:            3 * time.Second,
	}); err != nil {
		t.Fatalf("NewXUIClient insecure redacted check: %v", err)
	}
	warnText := logBuf.String()
	if !strings.Contains(warnText, "WARNING") || !strings.Contains(warnText, "InsecureSkipVerify=true") {
		t.Fatalf("expected clear WARNING log when InsecureSkipVerify=true, got %q", warnText)
	}
	if strings.Contains(warnText, "should-not-appear") || strings.Contains(warnText, "secret-password") {
		t.Fatalf("warning log leaked query/secret: %q", warnText)
	}

	// 3. Explicit InsecureSkipVerify=true connects cleanly to self-signed test server.
	insecCli, err := NewXUIClient(XUIConfig{
		BaseURL:            srv.URL,
		Username:           "admin",
		Password:           "secret-password",
		InsecureSkipVerify: true,
		Timeout:            3 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewXUIClient insecure: %v", err)
	}
	if _, err := insecCli.Discover(context.Background()); err != nil {
		t.Fatalf("expected insecure XUIClient to connect to self-signed test server, got: %v", err)
	}
}
