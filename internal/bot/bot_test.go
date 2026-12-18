package bot

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"raah-daro/internal/api"
	"raah-daro/internal/core"
	"raah-daro/internal/forwarder"
	"raah-daro/internal/logs"
	"raah-daro/internal/policy"
	"raah-daro/internal/session"
)

type mockBackend struct {
	mu       sync.Mutex
	err      error
	status   api.StatusResponse
	paths    api.PathsResponse
	mappings api.MappingsResponse
	events   api.EventsResponse
	doctor   api.DoctorResponse
}

func (m *mockBackend) GetStatus(context.Context) (*api.StatusResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	cp := m.status
	return &cp, nil
}

func (m *mockBackend) GetPaths(context.Context) (*api.PathsResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	cp := m.paths
	return &cp, nil
}

func (m *mockBackend) GetMappings(context.Context) (*api.MappingsResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	cp := m.mappings
	return &cp, nil
}

func (m *mockBackend) GetPolicy(context.Context) (*api.PolicyResponse, error) {
	return &api.PolicyResponse{Policy: policy.DefaultPolicyConfig()}, nil
}

func (m *mockBackend) GetEvents(_ context.Context, sinceSeq uint64, limit int) (*api.EventsResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	var filtered []core.PathEvent
	for _, ev := range m.events.Events {
		if ev.Seq > sinceSeq {
			filtered = append(filtered, ev)
		}
	}
	if limit > 0 && len(filtered) > limit {
		filtered = filtered[len(filtered)-limit:]
	}
	return &api.EventsResponse{
		NodeID:           m.events.NodeID,
		Role:             m.events.Role,
		Events:           filtered,
		LatestSeq:        m.events.LatestSeq,
		PeerReachable:    m.events.PeerReachable,
		LastPeerSeenAt:   m.events.LastPeerSeenAt,
		UnreachableSince: m.events.UnreachableSince,
		ObservedAt:       time.Now().UTC(),
	}, nil
}

func (m *mockBackend) GetDoctor(context.Context) (*api.DoctorResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	cp := m.doctor
	return &cp, nil
}

type sentTGMsg struct {
	ChatID int64  `json:"chat_id"`
	Text   string `json:"text"`
}

func TestBotConfigYAMLBackupPermissionsAndEnv(t *testing.T) {
	dir, err := os.MkdirTemp("", "rd-bot-cfg-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)

	cfgPath := ConfigPath(dir)
	cfg1 := DefaultConfig()
	cfg1.BotToken = "111111:FirstSecretTokenValueForConfigTest"
	cfg1.AllowedChatIDs = []int64{123456789, -100987654321}
	cfg1.PollInterval = 2 * time.Second
	cfg1.AlertCooldown = 15 * time.Second

	if err := SaveConfig(cfgPath, cfg1); err != nil {
		t.Fatalf("SaveConfig initial: %v", err)
	}

	cfg2 := cfg1
	cfg2.BotToken = "222222:UpdatedSecretTokenValueForConfigTest"
	if err := SaveConfig(cfgPath, cfg2); err != nil {
		t.Fatalf("SaveConfig overwrite: %v", err)
	}

	bakBytes, err := os.ReadFile(cfgPath + ".bak")
	if err != nil {
		t.Fatalf("expected backup file %s.bak: %v", cfgPath, err)
	}
	if !strings.Contains(string(bakBytes), "FirstSecretTokenValueForConfigTest") {
		t.Fatalf("backup file did not retain previous bot config: %s", string(bakBytes))
	}

	if runtime.GOOS != "windows" {
		for _, p := range []string{cfgPath, cfgPath + ".bak"} {
			st, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			if perm := st.Mode().Perm(); perm != 0600 {
				t.Fatalf("expected 0600 on %s, got %o", p, perm)
			}
		}
	}

	t.Setenv(EnvBotToken, "333333:EnvOverrideTokenValue1234567890")
	loaded, _, err := LoadConfig(dir, "")
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded.BotToken != "333333:EnvOverrideTokenValue1234567890" {
		t.Fatalf("expected env override bot token, got %q", loaded.BotToken)
	}
	if len(loaded.AllowedChatIDs) != 2 || loaded.AllowedChatIDs[0] != 123456789 || loaded.AllowedChatIDs[1] != -100987654321 {
		t.Fatalf("unexpected allowed_chat_ids: %v", loaded.AllowedChatIDs)
	}
	if red := loaded.Redacted(); red.BotToken != "[REDACTED:BOT_TOKEN]" {
		t.Fatalf("expected Redacted() token masking, got %q", red.BotToken)
	}

	if _, err := UnmarshalYAML([]byte("version: 1\nunknown_typo: true\n")); err == nil {
		t.Fatal("expected unknown YAML key to fail validation")
	}
}

func TestBotAlertQueueBoundedAndPersistent(t *testing.T) {
	dir, err := os.MkdirTemp("", "rd-bot-q-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)

	qPath := QueuePath(dir)
	q, err := LoadAlertQueue(qPath, 3)
	if err != nil {
		t.Fatalf("LoadAlertQueue: %v", err)
	}

	// Enqueue 1 critical + 4 non-critical alerts -> cap=3 must retain critical alert & evict old non-critical alerts
	_ = q.Enqueue(QueuedAlert{Key: "k1", Severity: "critical", Text: "crit outage"})
	_ = q.Enqueue(QueuedAlert{Key: "k2", Severity: "info", Text: "info 1"})
	_ = q.Enqueue(QueuedAlert{Key: "k3", Severity: "warn", Text: "warn 1"})
	_ = q.Enqueue(QueuedAlert{Key: "k4", Severity: "info", Text: "info 2"})
	_ = q.Enqueue(QueuedAlert{Key: "k5", Severity: "info", Text: "info 3"})

	if q.Len() != 3 {
		t.Fatalf("expected queue length capped at 3, got %d", q.Len())
	}

	reloaded, err := LoadAlertQueue(qPath, 3)
	if err != nil {
		t.Fatalf("reload queue: %v", err)
	}
	items := reloaded.Items()
	if len(items) != 3 || items[0].Key != "k1" || items[0].Severity != "critical" {
		t.Fatalf("expected critical alert retained across bounded eviction and disk reload, got %+v", items)
	}
	if runtime.GOOS != "windows" {
		st, err := os.Stat(qPath)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0600 {
			t.Fatalf("expected 0600 on queue file, got %o", st.Mode().Perm())
		}
	}

	if err := reloaded.MarkFailed(items[0].ID, "Post \"https://api.telegram.org/bot123456:SuperSecretBotToken123456789/sendMessage\": dial tcp: timeout"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(qPath)
	if strings.Contains(string(raw), "SuperSecretBotToken123456789") {
		t.Fatalf("queue persisted unredacted bot token in last_error: %s", string(raw))
	}
}

func TestBotServiceAlertsOutageQueueDrainAndAuthz(t *testing.T) {
	dir, err := os.MkdirTemp("", "rd-bot-svc-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)

	const secretToken = "987654321:BotSecretTokenForUnitTest123456789"
	const ownerChatID int64 = 555111222
	const intruderChatID int64 = 999888777

	var tgMu sync.Mutex
	failSend := false
	sent := make([]sentTGMsg, 0)
	pendingUpdates := []Update{
		{
			UpdateID: 1,
			Message: &Message{
				MessageID: 10,
				Chat:      Chat{ID: intruderChatID, Type: "private"},
				Text:      "/status",
			},
		},
		{
			UpdateID: 2,
			Message: &Message{
				MessageID: 11,
				Chat:      Chat{ID: ownerChatID, Type: "private"},
				Text:      "/status",
			},
		},
		{
			UpdateID: 3,
			Message: &Message{
				MessageID: 12,
				Chat:      Chat{ID: ownerChatID, Type: "private"},
				Text:      "/paths",
			},
		},
		{
			UpdateID: 4,
			Message: &Message{
				MessageID: 13,
				Chat:      Chat{ID: ownerChatID, Type: "private"},
				Text:      "/mappings",
			},
		},
		{
			UpdateID: 5,
			Message: &Message{
				MessageID: 14,
				Chat:      Chat{ID: ownerChatID, Type: "private"},
				Text:      "/doctor",
			},
		},
		{
			UpdateID: 6,
			Message: &Message{
				MessageID: 15,
				Chat:      Chat{ID: ownerChatID, Type: "private"},
				Text:      "/policy",
			},
		},
		{
			UpdateID: 7,
			Message: &Message{
				MessageID: 16,
				Chat:      Chat{ID: ownerChatID, Type: "private"},
				Text:      "/events",
			},
		},
	}

	tgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()
		tgMu.Lock()
		defer tgMu.Unlock()

		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"result": User{ID: 1, IsBot: true, FirstName: "RaahDaro", Username: "raah_daro_test_bot"},
			})
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			var req struct {
				Offset int64 `json:"offset"`
			}
			_ = json.Unmarshal(bodyBytes, &req)
			var out []Update
			for _, u := range pendingUpdates {
				if u.UpdateID >= req.Offset {
					out = append(out, u)
				}
			}
			pendingUpdates = nil
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"result": out,
			})
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			if failSend {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok":          false,
					"error_code":  500,
					"description": "simulated telegram outage with url https://api.telegram.org/bot" + secretToken + "/sendMessage",
				})
				return
			}
			var msg sentTGMsg
			_ = json.Unmarshal(bodyBytes, &msg)
			sent = append(sent, msg)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"message_id": len(sent)}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer tgSrv.Close()

	now := time.Now().UTC()
	seenAt := now.Add(-2 * time.Second)
	backend := &mockBackend{
		status: api.StatusResponse{
			DaemonRunning:    true,
			Version:          "0.5.0-test",
			NodeID:           "node-kharej",
			Role:             "secondary",
			UptimeSeconds:    45,
			MaxWarmPaths:     4,
			ActivePathsCount: 1,
			BestPathID:       "tcp-tls:p1",
			BestPathScore:    98.2,
			RoutingMode:      policy.ModeQuality,
			PeerReachable:    true,
			LastPeerSeenAt:   &seenAt,
			ObservedAt:       now,
		},
		paths: api.PathsResponse{
			NodeID:       "node-kharej",
			Role:         "secondary",
			MaxWarmPaths: 4,
			ActivePaths: []api.PathEntry{{
				PathSnapshot: core.PathSnapshot{
					Info: session.PathInfo{
						PathID:   "tcp-tls:p1",
						Carrier:  "tcp-tls",
						State:    "UP",
						Score:    98.2,
						EWMARTT:  8 * time.Millisecond,
						LossRate: 0.0,
					},
				},
			}},
			ObservedAt: now,
		},
		mappings: api.MappingsResponse{
			Mappings: []api.MappingStatsEntry{{
				Rule: forwarder.MappingRule{
					ID:         "m1",
					Protocol:   "tcp",
					ListenAddr: "127.0.0.1:8080",
					TargetAddr: "127.0.0.1:80",
				},
				Bound: true,
			}},
		},
		doctor: api.DoctorResponse{
			OverallStatus: "PASS",
			PassCount:     3,
		},
		events: api.EventsResponse{
			NodeID:        "node-kharej",
			PeerReachable: true,
			LatestSeq:     1,
			Events: []core.PathEvent{
				{Seq: 1, Timestamp: seenAt, Type: core.EventPathUP, Severity: core.SeverityInfo, PathID: "tcp-tls:p1", Carrier: "tcp-tls", Message: "path established"},
			},
		},
	}

	logger, err := logs.NewLogger(logs.Config{
		Dir:          filepath.Join(dir, "logs"),
		FileName:     "raah-daro-bot.log",
		DedupeWindow: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer logger.Close()

	cfg := DefaultConfig()
	cfg.BotToken = secretToken
	cfg.AllowedChatIDs = []int64{ownerChatID}
	cfg.APIBaseURL = tgSrv.URL
	cfg.PollInterval = 200 * time.Millisecond
	cfg.LongPollTimeout = 1 * time.Second
	cfg.AlertCooldown = 10 * time.Second
	cfg.RequestTimeout = 3 * time.Second

	tgClient, err := NewHTTPTelegramClient(cfg.APIBaseURL, cfg.BotToken, cfg.RequestTimeout, cfg.LongPollTimeout)
	if err != nil {
		t.Fatal(err)
	}
	q, err := LoadAlertQueue(QueuePath(dir), cfg.QueueMaxItems)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := NewService(cfg, backend, tgClient, q, logger)
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	// 1. Baseline poll -> zero unsolicited alerts
	if err := svc.PollOnce(ctx); err != nil {
		t.Fatalf("baseline PollOnce: %v", err)
	}
	if q.Len() != 0 {
		t.Fatalf("expected zero queued alerts on initial healthy baseline, got %d", q.Len())
	}

	// 2. Process updates -> unauthorized chat ignored, authorized commands replied
	if err := svc.ProcessUpdatesOnce(ctx); err != nil {
		t.Fatalf("ProcessUpdatesOnce: %v", err)
	}
	tgMu.Lock()
	gotMsgs := append([]sentTGMsg(nil), sent...)
	sent = nil
	tgMu.Unlock()
	if len(gotMsgs) != 6 {
		t.Fatalf("expected 6 authorized replies (intruder ignored), got %d: %+v", len(gotMsgs), gotMsgs)
	}
	for _, m := range gotMsgs {
		if m.ChatID != ownerChatID {
			t.Fatalf("replied to unauthorized chat_id %d!", m.ChatID)
		}
	}
	if !strings.Contains(gotMsgs[0].Text, "Peer Reachable") || !strings.Contains(gotMsgs[1].Text, "tcp-tls:p1") ||
		!strings.Contains(gotMsgs[2].Text, "127.0.0.1:8080") || !strings.Contains(gotMsgs[3].Text, "PASS") ||
		!strings.Contains(gotMsgs[4].Text, "Routing Policy") || !strings.Contains(gotMsgs[5].Text, "Recent Path Events") {
		t.Fatalf("unexpected command reply payloads: %+v", gotMsgs)
	}

	// 3. Simulate Telegram outage + all_paths_lost + duplicate path_health cooldown suppression
	tgMu.Lock()
	failSend = true
	tgMu.Unlock()

	unreachAt := time.Now().UTC()
	lastSeen := unreachAt.Add(-3 * time.Second)
	backend.mu.Lock()
	backend.status.PeerReachable = false
	backend.status.ActivePathsCount = 0
	backend.status.BestPathID = ""
	backend.status.LastPeerSeenAt = &lastSeen
	backend.status.UnreachableSince = &unreachAt
	backend.events.LatestSeq = 4
	backend.events.PeerReachable = false
	backend.events.Events = []core.PathEvent{
		{Seq: 2, Timestamp: unreachAt, Type: core.EventPathHealth, Severity: core.SeverityCritical, PathID: "tcp-tls:p1", Carrier: "tcp-tls", Message: "ONE_WAY detected"},
		{Seq: 3, Timestamp: unreachAt, Type: core.EventPathHealth, Severity: core.SeverityCritical, PathID: "tcp-tls:p1", Carrier: "tcp-tls", Message: "ONE_WAY repeated"},
		{Seq: 4, Timestamp: unreachAt, Type: core.EventAllPathsLost, Severity: core.SeverityCritical, PathID: "tcp-tls:p1", LastPeerSeenAt: &lastSeen, Message: "all paths lost"},
	}
	backend.mu.Unlock()

	if err := svc.PollOnce(ctx); err != nil {
		t.Fatalf("outage PollOnce: %v", err)
	}
	// Expect one transition, suppress health noise preserved across outage
	if q.Len() != 1 {
		t.Fatalf("expected 1 alert queued safely during Telegram outage, got %d: %+v", q.Len(), q.Items())
	}

	// Query /status command directly when peer is unreachable -> verifies stale/unreachable message format
	unreachReply := svc.handleReadOnlyCommand(ctx, "/status")
	if !strings.Contains(unreachReply, "PEER UNREACHABLE") || !strings.Contains(unreachReply, lastSeen.Format("2006-01-02 15:04:05 UTC")) {
		t.Fatalf("expected PEER UNREACHABLE + last seen timestamp in /status reply, got:\n%s", unreachReply)
	}

	// 4. Restore Telegram connectivity -> queued alerts drain on next PollOnce + recovery alert works
	tgMu.Lock()
	failSend = false
	tgMu.Unlock()

	if err := svc.PollOnce(ctx); err != nil {
		t.Fatalf("drain PollOnce: %v", err)
	}
	if q.Len() != 0 {
		t.Fatalf("expected queue drained to 0 after Telegram recovery, got %d", q.Len())
	}

	// Recover peer
	recAt := time.Now().UTC()
	backend.mu.Lock()
	backend.status.PeerReachable = true
	backend.status.ActivePathsCount = 1
	backend.status.BestPathID = "wss-tls:p2"
	backend.events.LatestSeq = 5
	backend.events.PeerReachable = true
	backend.events.Events = []core.PathEvent{
		{Seq: 5, Timestamp: recAt, Type: core.EventPathsRecovered, Severity: core.SeverityInfo, PathID: "wss-tls:p2", Message: "recovered via wss-tls"},
	}
	backend.mu.Unlock()

	if err := svc.PollOnce(ctx); err != nil {
		t.Fatalf("recovery PollOnce: %v", err)
	}

	tgMu.Lock()
	drainedMsgs := append([]sentTGMsg(nil), sent...)
	tgMu.Unlock()
	if len(drainedMsgs) != 2 {
		t.Fatalf("expected 1 drained alert + 1 recovery alert = 2 messages, got %d: %+v", len(drainedMsgs), drainedMsgs)
	}
	if !strings.Contains(drainedMsgs[0].Text, "All Tunnel Paths Lost") || !strings.Contains(drainedMsgs[0].Text, "Last Peer Seen:") {
		t.Fatalf("expected all_paths_lost alert with exact timestamp, got %q", drainedMsgs[0].Text)
	}
	if !strings.Contains(drainedMsgs[1].Text, "Tunnel Recovered") {
		t.Fatalf("expected paths_recovered alert, got %q", drainedMsgs[1].Text)
	}

	// 5. Verify ZERO bot_token leakage in logs or queue files!
	_ = logger.Close()
	logEntries, err := logs.ReadTail(filepath.Join(dir, "logs", "raah-daro-bot.log"), 100)
	if err != nil {
		t.Fatalf("ReadTail bot log: %v", err)
	}
	for _, e := range logEntries {
		if strings.Contains(e.Message, secretToken) || strings.Contains(e.Message, "BotSecretTokenForUnitTest") {
			t.Fatalf("SECRET LEAK IN BOT LOG: %+v", e)
		}
	}
	if !errors.Is(nil, nil) {
		t.Fatal("unreachable")
	}
}

func TestBotUpdateEnabledPreservesSecretsAndHandlesEnvOverrideSafely(t *testing.T) {
	dir, err := os.MkdirTemp("", "rd-bot-toggle-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)

	cfgPath := ConfigPath(dir)
	orig := DefaultConfig()
	orig.BotToken = "555555:StoredConfigTokenValue"
	orig.AllowedChatIDs = []int64{777888999}
	if err := SaveConfig(cfgPath, orig); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	// Even if RAAH_DARO_BOT_TOKEN is temporarily exported in shell, UpdateEnabled must
	// not bake the ephemeral env secret into bot.yaml on disk.
	t.Setenv(EnvBotToken, "999999:EphemeralEnvSecretMustNotBePersisted")

	disabled, path, changed, err := UpdateEnabled(dir, "", "cli-disable", false)
	if err != nil {
		t.Fatalf("UpdateEnabled(false): %v", err)
	}
	if !changed || disabled.Enabled || path != cfgPath {
		t.Fatalf("unexpected disable result: changed=%v enabled=%v path=%s", changed, disabled.Enabled, path)
	}
	if disabled.BotToken != "555555:StoredConfigTokenValue" || len(disabled.AllowedChatIDs) != 1 || disabled.AllowedChatIDs[0] != 777888999 {
		t.Fatalf("secrets/chatIDs altered unexpectedly on disable: %+v", disabled)
	}

	// Verify idempotent disable skips rewrite cleanly.
	_, _, changedAgain, err := UpdateEnabled(dir, "", "cli-disable", false)
	if err != nil || changedAgain {
		t.Fatalf("expected idempotent no-op on repeat disable, got changed=%v err=%v", changedAgain, err)
	}

	// Re-enable cleanly.
	enabledCfg, _, changedUp, err := UpdateEnabled(dir, "", "cli-enable", true)
	if err != nil || !changedUp || !enabledCfg.Enabled {
		t.Fatalf("expected clean re-enable, got changed=%v cfg=%+v err=%v", changedUp, enabledCfg, err)
	}
	rawDisk, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawDisk), "EphemeralEnvSecretMustNotBePersisted") {
		t.Fatalf("env override leaked onto disk during UpdateEnabled:\n%s", string(rawDisk))
	}
}
